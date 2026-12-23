# Bug bash: cluster claim fulfillment

How we test cluster claim fulfillment (FEP-0001) on AKS, and every scenario we run. The hub and the three members are real AKS clusters; clusters that a claim creates are simulated (see below).

A placement policy that cannot find enough member clusters asks for one with a `ClusterClaim`. An approver approves it, or KubeFleet does for a class with `approvalMode: Automatic`; a provider creates the cluster, the cluster joins, and the policy binds to it. A claim ends in one of a few ways, which the scenarios call by name:

- **Fulfilled:** the provider registered a cluster. The claim is withdrawn once that cluster is eligible and matches the selector, and the policy binds to it.
- **Failed:** the provider gave up, at once or at `provisioningTimeout`.
- **Expired:** `PendingTimeout` (approved, but no provider accepted it within `acceptanceTimeout`), `JoinTimeout` (the cluster never joined) or `NotMatching` (it joined but cannot serve the selector).
- **Denied:** an approver said no.

A claim that failed, expired or was denied is **held**: it stays as the record, and no new claim is issued for its selector until the selector or the class changes or an administrator deletes it. With `failurePolicy.action: Retry`, KubeFleet withdraws it after `retryAfter` and issues a fresh one, except after a denial or a `NotMatching` expiry. An approver may still approve a claim they denied.

The bug bash checks that flow when things go right, when people change their minds, and when parts of the system are down.

The catalog below is generated from the scenario scripts (`gen-scenarios.py`), so the checks listed are the checks that run. To change it, edit the scripts or `scenarios.preamble.md` and run the generator.

## The fleet

Scenarios run side by side on three identical fleets. One fleet runs one scenario at a time, because many scenarios stop the hub agent, a provider or a member agent.

| Part | What runs there |
|---|---|
| `ful-hub` | Hub agent, with the placement policy APIs and the admission policies on; four provider Deployments |
| `ful-east-1`, `ful-east-2` | Real members, label `region=east` |
| `ful-west-1` | Real member, label `region=west` |

Clusters that providers create are not real: the reference provider registers a `MemberCluster` and sends its heartbeats. So claims, joins, bindings and cleanup are real, but nothing is applied on a provisioned cluster. Scenarios that check applied resources use the three real members.

The four providers run the same code with different behaviour:

| Deployment | Provisioner name | Behaviour |
|---|---|---|
| `ref` | `reference.fulfiller.kubefleet.dev` | Provisions a cluster that joins |
| `ref-neverjoin` | `neverjoin.fulfiller.kubefleet.dev` | Registers a cluster that never joins |
| `ref-transient` | `transient.fulfiller.kubefleet.dev` | Accepts the claim and never finishes; the claim fails at `provisioningTimeout` |
| `ref-failperm` | `failperm.fulfiller.kubefleet.dev` | Fails every claim for good |

No provider serves `ghost.fulfiller.kubefleet.dev`.

All four keep sending heartbeats for every simulated cluster, so stopping one provider does not make its clusters go silent.

Three users take part. Each may do only what the table says:

| User | May |
|---|---|
| `claim-approver` | Write claim status, and approve or deny (the `approve` verb) |
| `claim-tenant` | Write claim status by its role, but the admission policy refuses changes to `Approved`, `Accepted`, `Completed`, `Expired` and the cluster name |
| `claim-editor` | Update claims, but not their status and not approve |

The settings that most change what a scenario sees:

| Setting | Here | Default | Why |
|---|---|---|---|
| `maxConcurrentClusterClaims` | 2 | 1 | To test the fleet-wide limit separately from the per-policy limit |
| `forceDeleteWaitTime` | 1m | 15m | A never-joined cluster is removed in about a minute instead of 15 |
| `restrictClusterClaimApproval` | on | off | To test who may approve. Not a chart value: an opt-in entry of the admission policy manager, set through `additionalConfigData` |

The hub and the members also run with `enablePlacementPolicyAPIs`, and the hub with `enableAnnotationBasedPlacement` and `enableAdmissionPolicyManager` (with `denyPlacementAnnotationIfNoPlacementPolicyAPIAccess`), all off by default. The real members send a heartbeat every 15 seconds (default 60), and the providers look at their claims every 2 seconds.

## How to run it

You need `az`, `kubectl`, `helm`, `jq` and `python3`, and the right to create AKS clusters, a container registry and role assignments. Put your own values in `env.local.sh` next to `env.sh`: `SUB` (subscription ID) and `ACR` (a registry name), and if you want `LOC` and `PREFIX`. Each fleet has four small clusters with five nodes in total.

1. Create the clusters and the registry: `SHARD=a ./provision.sh`, then the same for `b` and `c`.
2. Build the hub agent, member agent and provider images from the checkout under test: `TAG=<new tag> ./build-images.sh`. It refuses a tag that exists, because pods do not restart when the tag stays the same.
3. Install everything: `TAG=<that tag> SHARD=a ./setup.sh`, then the same for `b` and `c`. It is safe to run again. It fails unless all eight pods run that tag, and it saves their image digests.
4. Run every scenario once, spread over the three fleets: `./queue.sh <run name> 1 <ID>...`. It refuses a run name that was used before, and exits with an error if a scenario did not run.
5. Run every scenario that failed twice more: `ROUND_START=2 ./queue.sh <new run name> 3 <ID>...`.

To run one scenario: `SHARD=a SCENARIOS=N13 ROUNDS=1 bash scenarios/run.sh`.

## How to read the results

- Each check states the **correct** behaviour. A `FAIL` is a possible defect, not yet a finding.
- `NOTE` lines record what was seen. They never pass or fail.
- "within 90s" means the check is repeated until it holds, and fails after 90 seconds. "for 60s" means it must hold the whole time.
- "refused" means refused for the expected reason. Any other error, such as a timeout or an unrelated missing permission, fails the check.
- A step that only prepares the scenario is recorded when it fails, as `FAIL setup: ...`. That is a problem with the test, not with KubeFleet.
- Every scenario cleans up before and after itself. Before it starts, the runner checks that the fleet is clean: no claims, no classes, only the three real members (joined, untainted), and the hub agent and all four providers ready. If not, it resets the fleet and says so; if it is still not clean, the scenario does not run and records `FAIL setup: the fleet is clean before the scenario`. Cleaning up removes finalizers by force if it has to, so nothing seen after the last check counts as a result.
- A scenario is stopped, and counted as failed, after 25 minutes, unless its script sets its own `# Time limit:`. AH2 waits for a 30-minute default and may take 45 minutes.

A failure becomes a **confirmed finding** only when:

1. The same check fails with the same symptom in the first run and in both reruns, each from a clean fleet.
2. The script is ruled out: its setup worked, and the check tests what it says.
3. The expected behaviour is written down somewhere: in the API documentation, the proposal, or the implementation notes. If not, it is a design question, not a defect.
4. The raw output is kept with the finding.

A failure that does not repeat is listed as intermittent, with all its results.

Passing needs the same care. For a scenario that passes for the first time, read its output once and check that it did what it claims.

A result counts only for the build it ran on. When the code changes, build new images, run `setup.sh` again and start over.

## What is not covered

- Real cluster provisioning. The providers simulate it; the Cluster API bridge has its own tests.
- Scale. The largest scenario has five provisioned clusters.
- Upgrades from a hub that already holds claims of an older API version.
- More than one hub agent replica, so leader handover is not tested.
