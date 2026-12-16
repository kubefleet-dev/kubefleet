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

## Scenarios

145 scenarios with 643 checks.

| Group | IDs | Scenarios |
|---|---|---|
| Placement basics | `H1` to `H5` | 5 |
| Placement edge cases | `E1` to `E9` | 6 |
| Fulfillment basics | `F1` to `F5` | 5 |
| Fulfillment edge cases | `FE1` to `FE14` | 14 |
| Adversarial: hub | `AH1` to `AH15` | 15 |
| Adversarial: validation and permissions | `AV1` to `AV11` | 11 |
| Adversarial: provider | `AP2` to `AP14` | 11 |
| User stories | `C1` to `C20` | 20 |
| More edge cases | `N1` to `N58` | 58 |

### Placement basics (5)

Placement without claims, to show that the rest of the system works.

**H1.** A policy places a ConfigMap and a Deployment on two `region=east` clusters.

*Correct:* Both arrive on both east members and not on the west one, and deleting the policy removes them.

<details><summary>Checks</summary>

- ConfigMap v=1 and Deployment available on both east clusters (within 240s)
- objects absent on ful-west-1 (for 20s)
- policy ResourceCollected/Scheduled/Synchronized/Available all True (within 180s)
- policy status counts desired/scheduled/synchronized/available == 2 (within 60s)
- after policy delete: objects removed from east members (within 180s)
- policy object gone (within 120s)

</details>

**H2.** A cluster-wide policy has one selector that a member matches and one that none does.

*Correct:* The first is served. The second gets a claim only once a default class exists, and deleting the policy removes the claim.

<details><summary>Checks</summary>

- namespace, ClusterRole, ConfigMap placed on ful-west-1 (within 180s)
- nothing placed on east clusters (for 20s)
- no class in the fleet: no claim for the selector nobody matches (for 20s)
- default class created: ClusterClaim exists for the selector nobody matches (within 120s)
- policy status.activeClusterClaims == 1 (within 60s)
- ClusterClaim removed after policy delete (within 180s)
- placed objects removed from ful-west-1 (within 180s)

</details>

**H3.** A Deployment is placed with an annotation instead of a policy.

*Correct:* A policy is generated and the Deployment reaches the named clusters.

<details><summary>Checks</summary>

- member clusters carry the cluster-alias label (within 120s)
- exactly one generated PlacementPolicy exists (within 60s)
- generated policy is owned by the Deployment (within 30s)
- Deployment available on both east clusters (within 240s)
- Deployment absent on ful-west-1 (for 15s)
- after change to west: Deployment available on ful-west-1 (within 240s)
- after change to west: Deployment left both east clusters (within 180s)
- still exactly one generated policy (within 30s)
- annotation removed: generated policy deleted (within 90s)
- annotation removed: Deployment withdrawn from all members (within 180s)

</details>

**H4.** A change is rolled out with a canary stage that needs approval.

*Correct:* The change reaches the canary first, and the rest only after approval.

<details><summary>Checks</summary>

- member clusters carry the cluster-alias label (within 120s)
- initial v=1 on all 3 clusters (no run needed) (within 240s)
- run Initialized (within 120s)
- canary ful-east-1 has v=2, others still v=1 (within 300s)
- ApprovalRequest for canary stage created (within 300s)
- while waiting for approvalMode: others hold v=1, canary v=2 (for 30s)
- approve the ApprovalRequest (within 60s)
- all clusters v=2 (within 300s)
- run Completed=True (within 300s)
- the run hands the rollout back (within 120s)

</details>

**H5.** A policy rolls out changes by itself, with a minimum wait between rollouts.

*Correct:* A second change is held until the wait is over, then arrives everywhere.

<details><summary>Checks</summary>

- initial v=1 on all clusters (within 240s)
- policy Synchronized (within 120s)
- no auto-rollout attempt for initial placement
- v=2 reaches all members without a staged update run (within 300s)
- last-rollout-attempt timestamp annotation appears (within 60s)
- policy Synchronized after first auto-rollout (within 120s)
- second change reported ResourcesChangedPendingRollout (within 60s)
- members keep v=2 until 45s after the first attempt (for the whole window)
- v=3 reaches all members after the minimum wait (within 180s)
- second attempt >= 60s after first
- policy Synchronized at end (within 120s)

</details>

### Placement edge cases (6)

Members, rollouts and drift around a placement policy.

**E1.** A member is deleted while a policy places on all clusters, then created again.

*Correct:* It rejoins, gets a new binding and the ConfigMap, and the policy is synchronized again.

<details><summary>Checks</summary>

- ConfigMap placed on all 3 clusters (within 240s)
- policy Synchronized (within 120s)
- MemberCluster ful-west-1 re-created and Joined+Healthy (within 600s)
- new binding for ful-west-1 (different UID than before) (within 300s)
- ConfigMap present on ful-west-1 again (within 300s)
- policy Synchronized after rejoin (within 180s)

</details>

**E2.** A `ClusterResourcePlacement` and a `PlacementPolicy` place the same ConfigMap, in both orders.

*Correct:* The first one keeps it, the second one reports the conflict, and neither disturbs the other.

<details><summary>Checks</summary>

- A: ClusterResourcePlacement applied and available, and it owns the ConfigMap on ful-east-1 (within 240s)
- A: policy binding reports OwnedByOtherKubeFleetAPIObjects (within 180s)
- A: policy Synchronized=False (within 60s)
- A: ClusterResourcePlacement stays applied and still owns the ConfigMap (for 30s)
- A: policy deleted (within 180s)
- A: after policy delete, its objects stay on the member and the ClusterResourcePlacement stays applied (for 30s)
- B: the policy owns the ConfigMap on ful-east-1 (within 240s)
- B: policy Synchronized=True (within 120s)
- B: ClusterResourcePlacement reports OwnedByOtherKubeFleetAPIObjects (within 240s)
- B: the policy keeps the ConfigMap and stays Synchronized (for 30s)

</details>

**E3.** A user without access to placement policies uses the placement annotation; reserved kinds are annotated too.

*Correct:* The admission policies refuse what the user may not do.

<details><summary>Checks</summary>

- restricted-user can create ConfigMaps in the namespace (within 60s)
- 1: restricted-user cannot create a ConfigMap with the cluster-selectors annotation (refused)
- 1: restricted-user can create the same ConfigMap without the annotation
- 1: restricted-user cannot add the annotation by update (refused)
- 1: no policy generated for the unannotated ConfigMap (for 15s)
- 1: admin can add the annotation
- 1: policy generated for the annotated ConfigMap (within 90s)
- 1: ConfigMap placed on ful-east-1 (within 180s)
- 2: Warning event AnnotationPlacementBlocked on the admission policy (within 90s)
- 2: no ClusterPlacementPolicy generated for the admission policy (for 20s)
- 2: the admission policy is on none of the members (for 5s)

</details>

**E5.** A staged rollout and an automatic one compete, then the hub agent restarts mid-rollout.

*Correct:* The automatic rollout waits for the staged one, and the change still arrives after the restart.

<details><summary>Checks</summary>

- initial v=1 on all clusters (within 240s)
- policy Synchronized (within 120s)
- run waits for approval (ApprovalRequest created) (within 300s)
- policy shows staged-update-run in charge of the rollout (within 60s)
- change reported ResourcesChangedPendingRollout (within 60s)
- while the run waits: auto-rollout does not roll out (members v=1, no attempt recorded, the run stays in charge) (for 45s)
- approve the stage (within 60s)
- run Completed=True (within 300s)
- auto-rollout then rolls v=2 out to all members (it retries for up to 4 minutes) (within 300s)
- nothing is in charge of the rollout any more (within 60s)
- deleted hub-agent pod(s)
- hub-agent Deployment ready again with new pod(s) (within 300s)
- v=3 reaches all members after the restart (within 300s)
- policy Synchronized after restart (within 180s)
- nothing is left in charge after the restart (within 120s)
- exactly one binding per cluster (no duplicates) (within 60s)

</details>

**E8.** Someone edits, then deletes, a placed ConfigMap on a member.

*Correct:* The hub's version is restored both times.

<details><summary>Checks</summary>

- ful-east-1 carries the cluster-alias label (within 120s)
- ConfigMap v=1 placed on ful-east-1 (within 240s)
- policy Synchronized (within 120s)
- ConfigMap owned by KubeFleet (within 60s)
- not placed on ful-east-2
- drift overwritten: v back to 1 (WhenDrifted default ApplyAnyway)
- ConfigMap deleted on ful-east-1 is re-created with v=1 (within 300s)

</details>

**E9.** The member agent restarts right after a change on the hub.

*Correct:* The change still reaches every member.

<details><summary>Checks</summary>

- initial v=1 on all 3 clusters (within 240s)
- policy Synchronized (within 120s)
- deleted member-agent pod(s) on ful-east-2
- member-agent Deployment on ful-east-2 ready again with a new pod (within 180s)
- v=2 on all 3 members (within 300s)

</details>

### Fulfillment basics (5)

The main path from a missing cluster to a bound one.

**F1.** A policy asks for two clusters nobody has, with automatic approval.

*Correct:* Two claims are served one at a time, two clusters join and are bound, and no claim is left.

<details><summary>Checks</summary>

- two clusters provisioned, joined and bound
- one claim at a time
- no claim left once the selector is satisfied (within 90s)
- policy Scheduled=True (within 90s)

</details>

**F2.** The class needs manual approval.

*Correct:* The claim waits without expiring until an approver approves it, then it is served.

<details><summary>Checks</summary>

- a claim is issued (within 90s)
- unapproved claim: not approved, not accepted, not expired (past the 15s acceptanceTimeout) (for 40s)
- approver approves the claim through the status subresource
- cluster provisioned and bound after approval (within 300s)
- claim withdrawn (within 90s)

</details>

**F3.** A policy names no class and the fleet has a default one.

*Correct:* The default class serves it.

<details><summary>Checks</summary>

- policy without a class gets a cluster through the default class (within 300s)
- cluster joined (within 60s)

</details>

**F4.** A policy wants three east clusters and two exist.

*Correct:* Both existing ones are used and one claim covers the third.

<details><summary>Checks</summary>

- both real east members bound plus exactly one provisioned cluster (within 300s)
- ConfigMap really placed on the two real members (within 180s)
- no further claim or cluster once satisfied (for 30s)
- no claim left (within 30s)
- nothing placed on the west member

</details>

**F5.** A cluster-wide policy needs a new cluster.

*Correct:* It gets a claim and a cluster like a namespaced one.

<details><summary>Checks</summary>

- a claim is issued for the cluster policy (within 90s)
- approver approves
- cluster provisioned, joined and scheduled (within 300s)
- cluster joined (within 60s)

</details>

### Fulfillment edge cases (14)

Wrong classes, approvals, timeouts, limits and cleanup.

**FE1.** The policy names a class that does not exist.

*Correct:* No claim is issued and the status says why. Creating the class is enough to unblock it.

<details><summary>Checks</summary>

- policy reports Scheduled=False (within 60s)
- no claim while the class is missing (for 20s)
- the Scheduled message names the class problem
- ClusterClaimNotIssued warning event (within 30s)
- class created later: claim issued, cluster bound (within 300s)

</details>

**FE2.** There is no default class, then there are two.

*Correct:* No claim is issued in either case. With one default left, the claim is issued.

<details><summary>Checks</summary>

- (a) policy reports Scheduled=False (within 60s)
- (a) no default class: no claim (for 20s)
- (b) two default classes: still no claim (for 30s)
- (b) the message says more than one class is the default (within 30s)
- one default left: claim issued, cluster bound (within 300s)

</details>

**FE3.** Selectors a provider may not understand: an unknown label key, an expression, a property.

*Correct:* KubeFleet issues the claim and leaves the judgement to the provider. Nothing is provisioned without approval.

<details><summary>Checks</summary>

- unknown label key: a claim is issued (within 90s)
- label expression: a claim is issued (within 90s)
- property: a claim is issued (within 90s)
- nothing is approved, accepted or provisioned without an approver (for 20s)

</details>

**FE4.** A user who can write claim status, but may not approve, tries to approve and to deny.

*Correct:* Both are refused, and the approver succeeds.

<details><summary>Checks</summary>

- a claim is issued (within 90s)
- tenant cannot approve (refused)
- tenant cannot deny (refused)
- claim untouched after the refused writes (for 15s)
- approver can approve
- cluster bound after approval (within 300s)

</details>

**FE5.** An approver denies a claim, then approves the same claim.

*Correct:* While denied nothing is provisioned and the status says so. After approval it is served.

<details><summary>Checks</summary>

- a claim is issued (within 90s)
- approver denies
- denied claim is held: same claim, not accepted, no cluster (even with failurePolicy.action: Retry, retryAfter 10s) (for 40s)
- the status says the claim is denied (within 30s)
- ClusterClaimHeld warning event (within 30s)
- approver approves the claim it denied
- cluster bound after the reversal (within 300s)

</details>

**FE6.** No provider runs for the class.

*Correct:* The approved claim expires as `PendingTimeout` and is kept as the record.

<details><summary>Checks</summary>

- claim issued and approved automatically (within 60s)
- claim expires as PendingTimeout (within 120s)
- expired claim is held (same claim, no re-issue under the default Hold) (for 30s)
- ClusterClaimExpired event (within 30s)
- ClusterClaimHeld event (within 30s)

</details>

**FE7.** The provider fails the claim for good.

*Correct:* The claim is held and not retried. Correcting the selector, or deleting the claim, gives a fresh one.

<details><summary>Checks</summary>

- claim fails: Completed=False/Failed (within 120s)
- failed claim is held, not retried (for 30s)
- admin deletes the held claim: a fresh claim is issued (within 120s)
- selector edited: the old claim is replaced by one for the new terms (within 120s)
- the replacement is a new claim object

</details>

**FE8.** Deletions: a policy with an unapproved claim, a policy with a provisioned cluster, and the cluster itself.

*Correct:* Claims go with their policy, and a policy that loses its cluster claims another.

<details><summary>Checks</summary>

- (a) unapproved claim outstanding (within 90s)
- (a) policy deleted: its claim is withdrawn (within 120s)
- (a) policy object gone (within 120s)
- (b) cluster provisioned and bound (within 300s)
- (b) policy object gone (within 120s)
- (b) policy re-created: bound again (within 300s)
- (c) bound cluster deleted by an admin: a replacement is claimed and bound (within 420s)

</details>

**FE9.** The provider accepts the claim and never finishes.

*Correct:* The claim fails at `provisioningTimeout`.

<details><summary>Checks</summary>

- provider accepts the claim (within 90s)
- claim fails once provisioningTimeout has passed (within 150s)
- no cluster was registered

</details>

**FE10.** The cluster is registered but never joins.

*Correct:* The claim expires as `JoinTimeout`, the cluster is removed and the claim is kept as the record.

<details><summary>Checks</summary>

- claim fulfilled: cluster registered (within 120s)
- claim expires as JoinTimeout (within 120s)
- the never-joined cluster is deprovisioned (within 300s)
- the record is held (for 20s)
- nothing was bound

</details>

**FE11.** The new cluster joins but does not match the selector.

*Correct:* The claim expires as `NotMatching` and is kept; the cluster stays a member and is not bound.

<details><summary>Checks</summary>

- claim fulfilled (within 120s)
- claim expires as NotMatching (within 180s)
- held even under failurePolicy.action: Retry (retryAfter 10s): same claim, exactly one cluster, still a member (for 40s)
- the non-matching cluster is not bound

</details>

**FE12.** Invalid classes, policies and claim edits are sent to the API server.

*Correct:* All are refused.

<details><summary>Checks</summary>

- class: provisionerName is immutable (refused)
- class: acceptanceTimeout 0s refused (refused)
- class: unknown approval mode refused (refused)
- class: unknown failurePolicy.action refused (refused)
- policy: maxConcurrentClusterClaims 0 refused (refused)
- policy: maxConcurrentClusterClaims 11 refused (refused)
- a claim fails (the record to tamper with) (within 120s)
- claim: a failed claim cannot be marked fulfilled (admin) (refused)
- claim: spec.clusterProviderClassName is immutable (refused)
- claim: spec.clusterSelectorTerms are immutable (refused)
- the failed record is unchanged

</details>

**FE13.** The class is deleted while a claim of it is in flight, then created again.

*Correct:* The claim survives, the status says what is wrong, and re-creating the class lets it finish.

<details><summary>Checks</summary>

- a claim is issued (within 90s)
- class deleted while its claim is outstanding (nothing blocks the delete)
- the outstanding claim is kept while the class is gone (for 30s)
- the status says the class does not exist (within 30s)
- no provider acts while the class is gone (for 20s)
- class re-created: the same policy gets its cluster (within 300s)

</details>

**FE14.** More claims are wanted than the per-policy and fleet-wide limits allow.

*Correct:* Both limits hold, the waiting policy says so, and it gets its claim when a slot frees up.

<details><summary>Checks</summary>

- per-policy: first claim issued (within 90s)
- per-policy: default limit 1 keeps the second selector waiting (for 30s)
- per-policy: limit raised to 2, second claim issued (within 90s)
- fleet-wide: two claims in flight (within 120s)
- fleet-wide: never more than 2 claims across the three policies (for 40s)
- the waiting policy says it is held at the limit
- a slot frees: the waiting policy gets its claim (within 180s)
- still 2 claims in flight

</details>

### Adversarial: hub (15)

Outages, races and odd configuration on the hub side.

**AH1.** The provider dies right after accepting.

*Correct:* The claim fails around provisioningTimeout, and does not hold its slot for ever. The API does not say who fails it when the provider is gone, so a failure here is a design question.

<details><summary>Checks</summary>

- claim accepted by the provider (within 120s)
- provider gone after accepting: the claim still ends (within 240s)

</details>

**AH2.** The class is deleted while its approved claim waits for a provider.

*Correct:* The pending timeout still fires (or the claim is withdrawn); the claim does not sit approved for ever. The class takes its 30s timer with it, so the 30-minute default applies.

<details><summary>Checks</summary>

- claim issued and approved (within 90s)
- class gone: the claim still expires or is withdrawn (within 2100s)

</details>

**AH3.** A second class is marked default while a fulfilled claim waits for its cluster to join.

*Correct:* The join timeout still fires and the never-joined cluster is deprovisioned.

<details><summary>Checks</summary>

- claim fulfilled, cluster registered but not joined (within 120s)
- two defaults: the claim still expires as JoinTimeout (within 180s)
- the never-joined cluster is deprovisioned (within 240s)

</details>

**AH4.** The member agent of the only matching cluster is down for 8 minutes (a node pool upgrade, a network blip).

*Correct:* Nothing is claimed while the cluster still counts as healthy (5 minutes without a heartbeat). After that one claim fills the gap, the silent cluster keeps its binding, and once it is back the policy ends on that cluster alone.

<details><summary>Checks</summary>

- policy bound to the existing west cluster (within 180s)
- no claim while the selector is satisfied
- first 4 minutes of the outage: no claim is issued (for 240s)
- up to 8 minutes: at most one extra cluster, and ful-west-1 keeps its binding (for 240s)
- agent back: policy Synchronized again (within 300s)
- agent back: only ful-west-1 stays bound (within 240s)

</details>

**AH5.** An admin flips a class from Manual to Automatic while four claims wait for approval, on a hub with a fleet-wide limit of 2.

*Correct:* Exactly 2 claims are approved.

<details><summary>Checks</summary>

- four unapproved claims are outstanding (within 120s)
- after the flip exactly 2 claims are approved (fleet-wide limit 2)

</details>

**AH6.** The hub agent is down across a pending deadline, and is killed in the middle of a healthy fulfillment.

*Correct:* The overdue claim expires once the hub is back, the policy created while the hub was down is served, and the kill produces exactly one cluster.

<details><summary>Checks</summary>

- claim issued and approved (no provider will take it) (within 90s)
- hub back after the deadline: the overdue claim expires as PendingTimeout (within 180s)
- policy created while the hub was down gets its cluster (within 300s)
- hub killed mid-fulfillment: the policy still gets its cluster (within 300s)
- exactly one cluster was provisioned for it (for 30s)

</details>

**AH7.** A user reorders the selectors of a policy while both claims are being provisioned. A claim belongs to the policy and the position of its selector.

*Correct:* The claims may be replaced, but the policy settles on one claim per selector with the right terms, never more than two at once, and no cluster is left over.

<details><summary>Checks</summary>

- two claims in flight (within 120s)
- selectors swapped: one claim per selector, with the right terms (within 120s)
- it stays that way, with never more than two claims (for 45s)
- no cluster is left over (for 10s)

</details>

**AH8.** Two claims that belong to no policy (hand-made, or left behind by a force-removed namespace) exist on a hub with a fleet-wide limit of 2.

*Correct:* They do not block real policies for ever.

<details><summary>Checks</summary>

- a real policy still gets its cluster despite two ownerless claims (within 240s)

</details>

**AH9.** A policy has two selectors; the claim for the first fails for good and is held. A held claim takes one of the policy's slots, and the default is one.

*Correct:* The second selector waits, the status names the held claim, and raising the limit to 2 gets the second selector its claim.

<details><summary>Checks</summary>

- first claim fails and is held (within 120s)
- limit 1: the second selector waits (for 60s)
- the status names the held claim (within 30s)
- limit 2: the second selector gets its claim (within 90s)

</details>

**AH10.** A tenant deletes their namespace while a claim is held by a provider that is not running.

*Correct:* Something visible names the claim that blocks the deletion, and it finishes once the provider is back.

<details><summary>Checks</summary>

- claim accepted by the provider (within 120s)
- namespace deletion finishes, or the blocking claim is named somewhere (within 180s)
- provider back: the namespace deletion finishes (within 240s)

</details>

**AH11.** Two held (failed) claims on one policy.

*Correct:* Once settled, the policy status stops changing, and no new warning events are created: repeats are folded into the existing ones.

<details><summary>Checks</summary>

- two claims issued (fleet limit 2 caps the policy) (within 120s)
- both claims failed and are held (within 120s)
- the policy status does not change for 3 minutes
- no new ClusterClaimHeld event objects in 3 minutes (repeats are folded)

</details>

**AH12.** Extreme but valid timers: retry after 1 second on a provider that always fails, and 1 second to accept a claim on a healthy one.

*Correct:* The first keeps retrying, no faster than once a second. What happens to the second is recorded.

<details><summary>Checks</summary>

- (a) it retries, and no faster than retryAfter

</details>

**AH13.** The cluster a claim provisioned is deleted by an admin after the policy is bound to it, and (second policy) relabelled so it no longer matches.

*Correct:* A deleted cluster is replaced. A relabelled one stays bound, and nothing is claimed, until the selector changes.

<details><summary>Checks</summary>

- policy bound to the provisioned cluster (within 300s)
- provisioned cluster deleted: the policy gets a cluster again (within 420s)
- relabelled away: it stays bound and no claim is issued (for 120s)

</details>

**AH14.** Two policies ask for the same kind of cluster at the same time.

*Correct:* Both end up bound, no claim stays in flight, and no provisioned cluster is left without a use.

<details><summary>Checks</summary>

- first policy bound (within 300s)
- second policy bound (within 300s)
- no claim stays in flight (within 60s)
- every provisioned cluster is in use

</details>

**AH15.** An admin deletes a fulfilled-but-not-joined claim by hand, three times in a row.

*Correct:* Each deletion cleans up its cluster; at the end at most one cluster exists.

<details><summary>Checks</summary>

- claim fulfilled, cluster registered (three times) (within 120s)
- deleted claim is replaced (three times) (within 180s)
- the replacement is fulfilled (within 120s)
- only the current claim's cluster exists (within 240s)
- policy deleted: no cluster is left behind (within 300s)

</details>

### Adversarial: validation and permissions (11)

Writes that should be refused, and what happens if they are not.

**AV1.** An approver denies a claim; a tenant without the approve verb then stamps Expired on it.

*Correct:* The tenant's write is refused, and the denial is not undone automatically (the class approves automatically, but does not re-approve).

<details><summary>Checks</summary>

- claim issued and automatically approved (within 90s)
- approver denies the claim
- tenant cannot stamp Expired on a claim (refused)
- the denied claim stays denied (same object, no re-issue) (for 75s)
- the denial is not undone

</details>

**AV2.** A tenant marks an approved claim fulfilled with a completion time in 2099 and a cluster that does not exist.

*Correct:* Refused; failing that, the join timeout still fires.

<details><summary>Checks</summary>

- claim issued and approved (within 90s)
- tenant cannot mark a claim fulfilled (refused)
- a completion time in the future does not switch the join timeout off (within 150s)

</details>

**AV3.** A 33,000-character provisionedClusterName on a claim.

*Correct:* Refused at admission; failing that, the hub still expires the claim and keeps reconciling the policy.

<details><summary>Checks</summary>

- claim issued and approved (within 90s)
- a 33,000-character cluster name is refused (refused)
- the hub still expires the claim (within 150s)

</details>

**AV4.** While a provider is provisioning, a tenant stamps Expired/NotMatching on the claim.

*Correct:* Refused; failing that, the provider does not drop the claim without cleaning up.

<details><summary>Checks</summary>

- claim accepted by the provider (within 120s)
- tenant cannot stamp Expired/NotMatching on a claim in flight (refused)
- the provider still holds the claim

</details>

**AV5.** A fulfilled claim is re-pointed at a different cluster.

*Correct:* Refused.

<details><summary>Checks</summary>

- claim fulfilled (within 120s)
- provisionedClusterName cannot change once the claim is fulfilled (refused)
- the real cluster survives the re-point

</details>

**AV6.** A tenant who can write only claim status adds the provider's finalizer to a claim no provider serves.

*Correct:* Refused. A user with update on claims can do it, and the finalizer counts as acceptance; what that does to the claim is recorded.

<details><summary>Checks</summary>

- claim issued and approved (within 90s)
- tenant cannot add the provider finalizer (refused)

</details>

**AV7.** A tenant marks a claim nobody approved as accepted and fulfilled by an existing cluster.

*Correct:* Refused; a tenant cannot complete a claim.

<details><summary>Checks</summary>

- an unapproved claim is outstanding (within 90s)
- tenant cannot complete an unapproved claim (refused)
- nothing is bound on the strength of the forged claim

</details>

**AV8.** A provider's identity writes to a claim of a class it does not serve.

*Correct:* It cannot approve the claim. Whether it can fail it, and what else the example permissions allow, is recorded: the admission policy asks only for the update verb on claims, not for the class.

<details><summary>Checks</summary>

- a claim of a class this provider does not serve (within 90s)
- a provider cannot approve a claim (refused)

</details>

**AV9.** ProvisionerName is immutable, so an admin deletes the class to re-create it under the same name with another provisioner, while a claim of it is being provisioned.

*Correct:* The class stays, terminating, as long as the first provider holds the claim, re-creating it is refused, and the class goes once the claim is released.

<details><summary>Checks</summary>

- claim accepted by the first provider (within 120s)
- re-creating the class with another provisioner is refused (refused)
- the class keeps its provisioner, and the first provider keeps the claim (for 60s)
- claim released: the class is gone (within 240s)

</details>

**AV10.** Odd but accepted values, such as a default-class annotation of `True`, and tenant edits to a claim in flight.

*Correct:* `True` with a capital letter is not a default, and the tenant can change neither the finalizer nor the cluster name.

<details><summary>Checks</summary>

- default-class annotation "True" (capital T) is not a default: no claim (for 20s)
- claim accepted by the provider (within 120s)
- tenant cannot remove the provider's finalizer from a claim in flight (refused)
- tenant cannot choose the cluster name through the claim annotation (refused)

</details>

**AV11.** A tenant who can write claim status rewrites the one field the admission policy does not cover, lastObservedMostRecentClusterCreationTimestamp, to a date in 2099.

*Correct:* The claim is still served, with exactly one cluster.

<details><summary>Checks</summary>

- claim issued (within 90s)
- the claim is still served: the policy is bound (within 300s)
- exactly one cluster (for 45s)

</details>

### Adversarial: provider (11)

Providers that fail, disagree or lose permissions.

**AP2.** How long the cleanup of a never-joined cluster takes, and how it is reported. This hub runs with forceDeleteWaitTime 1m (chart default: 15m).

*Correct:* The cluster is gone within minutes, the claim is retried, and the repeated cleanup warnings are folded into a few events.

<details><summary>Checks</summary>

- claim fulfilled, cluster registered (within 120s)
- claim expires as JoinTimeout (within 120s)
- the never-joined cluster is removed (within 300s)
- failurePolicy.action: Retry re-issues the claim after cleanup (within 300s)
- the cleanup warnings are folded, at most 5 event objects

</details>

**AP3.** An approver denies a claim after the provider already registered its cluster (a change of mind, a wrong click).

*Correct:* The cluster the provider made is cleaned up.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- denied after provisioning: the cluster is cleaned up (within 240s)

</details>

**AP4.** The class is deleted while a provider holds its claim, then the policy is deleted.

*Correct:* The claim, the policy and the class go away.

<details><summary>Checks</summary>

- claim accepted by the provider (within 120s)
- class and policy deleted: claim, policy and class are gone (within 240s)

</details>

**AP7.** The provisioned-cluster-name annotation on a claim. (a) set to an existing member before approval; (b) overwritten with a bogus name after the cluster exists.

*Correct:* The provider uses and cleans up the cluster it derived, whatever the annotation says.

<details><summary>Checks</summary>

- (a) unapproved claim outstanding (within 90s)
- (a) the annotation cannot be set by hand
- (a) the approved claim is still fulfilled with a cluster of its own (within 300s)
- (a) the existing member is untouched
- (b) claim fulfilled, cluster registered (within 120s)
- (b) the annotation cannot be overwritten
- (b) claim expires as JoinTimeout (within 120s)
- (b) the never-joined cluster is still cleaned up (within 300s)

</details>

**AP8.** Two provider Deployments serve the same provisionerName and disagree (one fulfils, one fails for good): a bad rollout, or two teams installing "the" provider.

*Correct:* Every claim ends either fulfilled with one cluster or failed with none.

<details><summary>Checks</summary>

- every claim ended fulfilled with one cluster or failed with none

</details>

**AP9.** A class whose identity parameter cannot be a ServiceAccount name (a typo). The identity has to exist before the class is used.

*Correct:* The claim ends, as failed or as JoinTimeout, the policy says so, and no cluster is left.

<details><summary>Checks</summary>

- the claim ends, failed or expired (within 240s)
- no cluster is left (within 240s)
- the policy says the claim is held (within 30s)

</details>

**AP10.** The provider lost the permission to create MemberClusters (an RBAC change).

*Correct:* The create is retried until provisioningTimeout (90s here), then the claim fails with the reason, and a class that retries gets the cluster once the permission is back.

<details><summary>Checks</summary>

- claim accepted (within 120s)
- the claim fails at provisioningTimeout and says forbidden (within 180s)
- permission restored: the policy gets its cluster (within 300s)

</details>

**AP11.** The provider is down for 7 minutes while a policy is bound to a cluster it provisioned.

*Correct:* No second cluster is claimed, and nothing extra is left once the provider is back.

<details><summary>Checks</summary>

- policy bound to the provisioned cluster (within 300s)
- provider down 7 minutes: the policy's claims do not change
- provider back: one cluster, bound (within 120s)
- exactly one cluster exists for the policy

</details>

**AP12.** A selector that needs three new clusters, with the default limit of one claim at a time.

*Correct:* Exactly three clusters, one after the other, all bound; the provider is killed once mid-way and nothing is duplicated.

<details><summary>Checks</summary>

- first cluster bound (within 300s)
- all three clusters bound
- one claim at a time
- exactly three clusters exist (for 45s)
- no claim is left once the selector is satisfied
- policy reports Scheduled=True

</details>

**AP13.** Selectors the provider cannot copy onto a cluster as labels: an expression, and a property.

*Correct:* Each policy is either served, or held as NotMatching with the reason; one cluster each, and no second attempt.

<details><summary>Checks</summary>

- label expression: served, or held as NotMatching (within 300s)
- property: served, or held as NotMatching (within 300s)
- one cluster per policy, no second attempt (for 60s)

</details>

**AP14.** Long names. The same 200-character dotted policy name in two namespaces.

*Correct:* Both are served, with two distinct clusters whose names and labels are valid.

<details><summary>Checks</summary>

- long-named policy in the first namespace bound (within 300s)
- same name in the second namespace bound (within 300s)
- two different clusters, names within 63 characters

</details>

### User stories (20)

What a user of the feature would do, written without looking at the code.

**C1.** "traffic doubled, give me more clusters". A policy serving one provisioned cluster is scaled from 1 to 3.

*Correct:* The cluster already in use stays in use, two more arrive, nothing extra.

<details><summary>Checks</summary>

- first cluster provisioned and bound (within 300s)
- scaled to 3: three clusters bound (within 420s)
- the first cluster is still in use
- no claim left (within 90s)
- exactly three clusters, no more (for 45s)

</details>

**C2.** "peak is over, scale back". A policy on three provisioned clusters is scaled to 1.

*Correct:* One binding remains, and it is the oldest cluster; what happens to the other two clusters (and their cost) is recorded.

<details><summary>Checks</summary>

- first cluster bound (within 300s)
- three clusters bound (within 420s)
- scaled to 1: one binding left (within 180s)
- the oldest cluster is the one kept
- no claim is issued by a scale-down (for 30s)

</details>

**C3.** "I typed the region wrong". The selector is corrected while the cluster for the wrong region is registered but has not joined.

*Correct:* The wrong cluster is cleaned up, one cluster for the right region is requested, and nothing for the wrong region is left.

<details><summary>Checks</summary>

- cluster for the mistyped region registered (within 120s)
- a new claim replaces the old one (within 120s)
- the cluster for the mistyped region is cleaned up (within 300s)
- a cluster for the corrected region is registered (within 120s)
- exactly one claim (for 30s)

</details>

**C4.** "never mind, don't buy a cluster". A policy waiting for approval of its claim is switched from AddClusterClaim to KeepSearching.

*Correct:* The claim is withdrawn and none comes back.

<details><summary>Checks</summary>

- claim waiting for approval (within 90s)
- switched to KeepSearching: the claim is withdrawn (within 90s)
- no claim comes back (for 45s)
- switched back: a claim is issued again (within 90s)

</details>

**C5.** Two teams want the same kind of cluster, one after the other. Team A's policy provisions a cluster; team B then asks for the same selector from another namespace.

*Correct:* B is served by the cluster that already exists; no second cluster is bought.

<details><summary>Checks</summary>

- team A: cluster provisioned and bound (within 300s)
- team B: bound (within 120s)
- team B uses team A's cluster
- no second cluster is provisioned (for 45s)
- team B issued no claim

</details>

**C6.** "the approver is on vacation, so I added a cluster myself". A claim waits for approval; an admin labels an existing member so that it matches.

*Correct:* The policy uses that member, the ConfigMap really lands on it, and the pending claim is withdrawn.

<details><summary>Checks</summary>

- claim waiting for approval (within 90s)
- policy bound to the member the admin labelled (within 120s)
- the ConfigMap is on that member (within 180s)
- the pending claim is withdrawn (within 90s)
- policy Scheduled=True (within 60s)

</details>

**C7.** Same as C6, but the claim is already being served: the provider registered a cluster that has not joined yet when the admin labels an existing member.

*Correct:* The policy uses the member, the claim is withdrawn, and the half-provisioned cluster is cleaned up, not left to bill.

<details><summary>Checks</summary>

- provider registered a cluster that has not joined (within 120s)
- policy bound to the member the admin labelled (within 120s)
- the claim is withdrawn (within 90s)
- the half-provisioned cluster is cleaned up (within 300s)
- only the real member carries the label

</details>

**C8.** A GitOps tool (or kubectl replace --force) deletes the policy and re-creates it under the same name a moment later, while its claim is being served.

*Correct:* One cluster, bound, no leftovers from the first incarnation.

<details><summary>Checks</summary>

- the re-created policy is bound to one cluster (within 420s)
- no claim left (within 90s)
- one cluster in total

</details>

**C9.** A GitOps tool re-applies the unchanged policy every few seconds and stamps a sync annotation on it, while the claim is being provisioned.

*Correct:* The claim is left alone.

<details><summary>Checks</summary>

- claim accepted by the provider (within 90s)
- the same claim after 15 re-applies
- still accepted, not restarted

</details>

**C10.** Budget freeze. An admin switches a class from Automatic back to Manual while one claim is being provisioned.

*Correct:* The claim in flight keeps its approval; a new policy's claim waits for an approver.

<details><summary>Checks</summary>

- first claim approved and accepted (within 90s)
- second claim issued (within 90s)
- the new claim waits for an approver (for 45s)
- the claim in flight keeps its approval

</details>

**C11.** Maintenance. An admin taints the only matching member (NoSchedule) for an hour of maintenance.

*Correct:* The app stays where it is, and the fleet does not buy a replacement cluster because of a maintenance taint.

<details><summary>Checks</summary>

- policy bound to ful-west-1 (within 120s)
- the ConfigMap is on ful-west-1 (within 180s)
- the member stays bound during maintenance (for 150s)
- the ConfigMap is still on the member
- no replacement cluster was provisioned for a maintenance taint
- taint removed: policy Scheduled=True (within 120s)

</details>

**C12.** The hub agent is upgraded (rolling restart) while three teams' clusters are being provisioned.

*Correct:* Every team ends with exactly one cluster, bound; nothing is duplicated.

<details><summary>Checks</summary>

- all three policies bound after the upgrade (within 600s)
- no claim left (within 120s)
- exactly one cluster per team

</details>

**C13.** A mixed policy: two existing east members plus one cluster of a region nobody has. Later the user drops the new region from the policy.

*Correct:* The app reaches all three, and after the edit it stays on the two east members and leaves only the dropped one.

<details><summary>Checks</summary>

- bound to the two east members and one provisioned cluster (within 300s)
- the ConfigMap is on ful-east-1 (within 180s)
- the ConfigMap is on ful-east-2 (within 60s)
- new region dropped: two bindings left (within 180s)
- both east members are still bound
- the ConfigMap stays on ful-east-1 (for 30s)
- no claim is issued by dropping a selector (for 30s)

</details>

**C14.** A policy is moved from the "dev" class (automatic) to the "prod" class (manual approval) while the dev provider's cluster is registered but has not joined.

*Correct:* The dev cluster is cleaned up, the prod claim waits for approval, and after approval there is exactly one cluster.

<details><summary>Checks</summary>

- dev provider registered a cluster (within 120s)
- a new claim replaces the dev claim (within 120s)
- the prod claim waits for approval
- the dev cluster is cleaned up (within 300s)
- approved: bound to one cluster (within 300s)
- exactly one cluster (for 30s)

</details>

**C15.** One tenant asks for five clusters in five regions and sets its own limit to 10; the platform's fleet-wide limit is 2.

*Correct:* Never more than two claims at once, and all five clusters arrive.

<details><summary>Checks</summary>

- five clusters bound
- never more than two claims at once
- exactly five clusters (for 45s)

</details>

**C16.** An approver double-clicks: approve, deny, approve, deny ... five times in a row, ending on approve.

*Correct:* The policy ends bound to exactly one cluster.

<details><summary>Checks</summary>

- claim waiting for approval (within 90s)
- ends bound to one cluster (within 300s)
- exactly one cluster

</details>

**C17.** A confused admin runs "kubectl delete clusterclaims --all" while two teams' clusters are registered but have not joined.

*Correct:* The fleet recovers on its own with one cluster per team and no orphaned cluster.

<details><summary>Checks</summary>

- both teams' clusters registered (within 180s)
- the clusters of the deleted claims were cleaned up (within 300s)
- team 1 has a fresh claim and one cluster (within 240s)
- team 2 has a fresh claim and one cluster (within 240s)
- stays at one cluster per team (for 150s)

</details>

**C18.** A platform team has a ClusterPlacementPolicy called "shared" and an app team has a PlacementPolicy with the same name in its namespace; both need a new cluster.

*Correct:* Each gets its own claim and its own cluster; neither blocks or steals from the other.

<details><summary>Checks</summary>

- the namespaced policy is bound (within 420s)
- the cluster policy's cluster joined (within 420s)
- the cluster policy is Scheduled (within 120s)
- one cluster for the namespaced policy (for 30s)
- one cluster for the cluster policy (for 30s)

</details>

**C19.** The simple path. A developer only annotates a Deployment with a region no cluster has; the platform has a default class.

*Correct:* A cluster for that region is provisioned and the Deployment's generated policy is bound to it, without the developer writing a policy.

<details><summary>Checks</summary>

- a policy is generated for the Deployment (within 90s)
- a cluster for the region is provisioned (within 300s)
- the generated policy is bound to it (within 300s)

</details>

**C20.** An admin removes the default-class marker for a while (moving it, or by mistake), then puts it back.

*Correct:* A policy already served is not disturbed, a new policy waits and says why, and gets its cluster once the marker is back.

<details><summary>Checks</summary>

- first policy served through the default class (within 300s)
- without a default class the new policy issues no claim (for 45s)
- the new policy says there is no default class
- the served policy is not disturbed
- marker back: the new policy gets its cluster (within 300s)

</details>

### More edge cases (58)

N1 to N12 denial, N13 to N26 taints, N27 to N35 deleted claims, N36 to N50 counts, limits, class edits and deletions, N51 to N58 recovery.

**N1.** A claim is denied while the provider is still provisioning, then the policy is deleted.

*Correct:* Nothing is provisioned, the claim is kept as the record, and everything goes with the policy.

<details><summary>Checks</summary>

- claim accepted (within 120s)
- the denied claim is kept (for 45s)
- no cluster
- policy deleted: claim, policy and cluster are gone (within 240s)

</details>

**N2.** A fulfilled claim is denied, its cluster removed, then the policy is deleted.

*Correct:* Cluster, claim and policy all go.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster is removed (within 180s)
- policy deleted: claim, policy and cluster are gone (within 240s)

</details>

**N3.** A claim is denied after its cluster joined (but does not match, so the claim still stands).

*Correct:* The joined cluster is kept.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster joined (within 120s)
- the joined cluster is kept (for 75s)

</details>

**N4.** A fulfilled claim is denied, its cluster removed, and the approver then approves again. The claim cannot go back to unfulfilled.

*Correct:* It expires as JoinTimeout and, under Retry, a fresh claim is issued.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster is removed (within 140s)
- approved again: the claim expires as JoinTimeout (within 240s)
- a fresh claim replaces it (within 180s)

</details>

**N5.** An approver flips between approve and deny while the cluster is registered, ending on deny.

*Correct:* The cluster is removed and stays away.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- no cluster is left (within 180s)
- and none comes back (for 45s)

</details>

**N6.** A fulfilled claim of a Retry class is denied.

*Correct:* Cluster removed, and the denial is never retried.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster is removed (within 180s)
- the denied claim is not re-issued (for 60s)

</details>

**N7.** A fulfilled claim is denied, then the user corrects the selector.

*Correct:* The old cluster goes and a fresh, unapproved claim for the new selector replaces the denied one.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- a fresh claim is issued (within 240s)
- the fresh claim is not approved
- the old cluster is gone

</details>

**N8.** The provider is down when a fulfilled claim is denied.

*Correct:* The cluster is removed once it is back.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster waits for the provider
- provider back: the cluster is removed (within 180s)

</details>

**N9.** A fulfilled claim is denied, then its class and the policy are deleted.

*Correct:* Cluster, claim, policy and class all go.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster is removed (within 180s)
- policy deleted: claim, policy and cluster are gone (within 240s)
- the class is released (within 60s)

</details>

**N10.** Two policies have a registered cluster each; one claim is denied.

*Correct:* Only that claim's cluster is removed.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- second claim issued (within 90s)
- second claim fulfilled (within 120s)
- the denied claim's cluster is removed (within 180s)
- the other cluster is untouched

</details>

**N11.** A claim is denied and the admin then adds a matching cluster.

*Correct:* The policy uses it and the denied record is withdrawn.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the cluster is removed (within 180s)
- policy bound to the added member (within 150s)
- the denied claim is withdrawn (within 90s)

</details>

**N12.** A claim is denied before anybody approved it, then approved after all.

*Correct:* Nothing happens while denied; the approval gets the cluster.

<details><summary>Checks</summary>

- claim issued (within 90s)
- no cluster while denied (for 30s)
- approved after all: bound to one cluster (within 240s)
- exactly one cluster

</details>

**N13.** The only matching, bound cluster is tainted, then untainted.

*Correct:* It stays bound, no claim is issued, the status says why, and it recovers.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- the status names the tainted cluster (within 60s)
- no claim is issued (for 100s)
- still bound
- untainted: Scheduled=True (within 60s)

</details>

**N14.** The bound cluster is tainted while another matching cluster exists.

*Correct:* The other one takes over without a claim, the tainted one keeps its binding.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- second member joined (within 120s)
- the other member is bound (within 60s)
- the tainted member stays bound
- no claim is issued (for 45s)

</details>

**N15.** Count 2: one cluster is bound and tainted, the other is missing.

*Correct:* Exactly one new cluster.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- bound (within 90s)
- a second cluster is provisioned and bound (within 240s)
- no third cluster (for 90s)
- no claim is left

</details>

**N16.** The tainted bound cluster then leaves the fleet.

*Correct:* Now a claim is issued and served.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- no claim while tainted (for 30s)
- the cluster left: a replacement is provisioned and bound (within 300s)

</details>

**N17.** Count All: the only cluster is bound and tainted.

*Correct:* No claim.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- bound (within 90s)
- no claim is issued (for 75s)

</details>

**N18.** Count 2: both bound clusters are tainted.

*Correct:* No claim, both stay bound.

<details><summary>Checks</summary>

- members joined (within 120s)
- both bound (within 90s)
- no claim is issued (for 75s)
- both stay bound

</details>

**N19.** The only matching cluster was tainted before the policy existed, so it was never bound.

*Correct:* A claim is issued and its cluster is bound.

<details><summary>Checks</summary>

- member joined (within 120s)
- bound to a new cluster (within 240s)
- not bound to the tainted one

</details>

**N20.** The user tolerates the taint.

*Correct:* Scheduled=True again on the same cluster, no claim.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- not fully scheduled while tainted (within 60s)
- tolerated: Scheduled=True (within 60s)
- same cluster
- no claim

</details>

**N21.** Count 2: a claim for the second cluster is in flight when the first one is tainted.

*Correct:* The claim is left alone.

<details><summary>Checks</summary>

- member joined (within 120s)
- claim in flight (within 120s)
- same claim (for 75s)
- no extra cluster

</details>

**N22.** Two selectors: the first is served by a tainted cluster, the second needs a new one.

*Correct:* One cluster, for the second selector only.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- the second selector gets its cluster (within 240s)
- none for the first (for 60s)

</details>

**N23.** The policy of a tainted cluster is deleted and created again. The new policy was never bound, and a NoSchedule taint keeps new placements away.

*Correct:* It gets a new cluster.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- bound to a new cluster (within 240s)

</details>

**N24.** The selector of a policy on a tainted cluster is edited to other labels the same cluster has.

*Correct:* It stays bound and no claim is issued.

<details><summary>Checks</summary>

- member joined (within 120s)
- bound (within 90s)
- no claim is issued (for 75s)
- still bound

</details>

**N25.** A policy tolerated the taint and the user removes the toleration.

*Correct:* It stays bound and no claim is issued.

<details><summary>Checks</summary>

- existing member joined (within 120s)
- policy bound to the existing member (within 90s)
- Scheduled=True while tolerated (for 20s)
- no claim is issued (for 75s)
- still bound

</details>

**N26.** A cluster a claim just provisioned is tainted as soon as it is bound.

*Correct:* No second cluster.

<details><summary>Checks</summary>

- bound to the provisioned cluster (within 240s)
- no second cluster (for 90s)
- no claim

</details>

**N27.** Every claim is deleted while waiting for approval.

*Correct:* One fresh claim per policy, no cluster.

<details><summary>Checks</summary>

- two claims (within 90s)
- fresh claim for the first (within 90s)
- fresh claim for the second (within 90s)
- no cluster

</details>

**N28.** Claims are deleted while the provider is down.

*Correct:* Once it is back, the old cluster goes and the policy gets exactly one new one.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- the claim waits for the provider (for 30s)
- old cluster gone (within 240s)
- fresh claim, one cluster (within 180s)

</details>

**N29.** The claim is deleted three times, 15 seconds apart.

*Correct:* It settles on one claim, one cluster.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- the first cluster is gone (within 300s)
- fresh claim, one cluster (within 240s)
- stays at one (for 90s)
- no orphan

</details>

**N30.** Every claim is deleted once the policy is served.

*Correct:* Nothing changes.

<details><summary>Checks</summary>

- bound (within 240s)
- still bound to the same cluster (for 60s)
- one cluster

</details>

**N31.** A held, failed claim is deleted.

*Correct:* One fresh attempt, which fails and is held again.

<details><summary>Checks</summary>

- failed (within 120s)
- fresh claim (within 90s)
- failed again (within 90s)
- and held (for 45s)

</details>

**N32.** A claim is deleted with --force --grace-period=0.

*Correct:* The provider still cleans up its cluster.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- the old cluster is gone (within 240s)
- fresh claim, one cluster (within 120s)

</details>

**N33.** The claim and its policy are deleted at the same moment.

*Correct:* Claim, policy and cluster go.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- policy deleted: claim, policy and cluster are gone (within 240s)
- no claim comes back (for 30s)

</details>

**N34.** A claim is deleted the moment it appears.

*Correct:* The policy still ends on exactly one cluster.

<details><summary>Checks</summary>

- bound (within 300s)
- exactly one live cluster (for 60s)

</details>

**N35.** A claim is deleted while the hub agent is down.

*Correct:* Once it is back, the old cluster is gone and there is one fresh claim with one cluster.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- the old cluster is gone (within 300s)
- fresh claim, one cluster (within 240s)

</details>

**N36.** One selector wants 3 clusters and the policy allows 3 claims at once. A claim serves one selector.

*Correct:* One claim at a time, ending with exactly 3 clusters.

<details><summary>Checks</summary>

- three bound
- one claim at a time
- exactly three clusters (for 45s)

</details>

**N37.** Three selectors, 3 claims allowed by the policy, fleet-wide limit 2.

*Correct:* Never more than 2 at once, all three served.

<details><summary>Checks</summary>

- three bound
- two claims at once, never more

</details>

**N38.** MinCount 0, count 1, no cluster.

*Correct:* The desired count is still worth a claim, and is served.

<details><summary>Checks</summary>

- bound (within 240s)
- Scheduled=True (within 60s)

</details>

**N39.** A selector with two alternatives; an existing cluster matches the second.

*Correct:* No claim.

<details><summary>Checks</summary>

- member joined (within 120s)
- bound to the existing member (within 90s)
- no claim (for 30s)
- no new cluster

</details>

**N40.** The class lacks a parameter the provider needs.

*Correct:* The claim fails at once, names the parameter, the policy repeats it, and fixing the class plus deleting the claim recovers.

<details><summary>Checks</summary>

- failed (within 90s)
- the policy names the parameter (within 60s)
- fixed: bound (within 240s)

</details>

**N41.** The policy names a class that does not exist yet.

*Correct:* No claim and a status that says so; creating the class is enough to be served.

<details><summary>Checks</summary>

- the status names the class (within 60s)
- no claim (for 30s)
- class created: bound (within 300s)

</details>

**N42.** A policy waiting for approval moves to another class.

*Correct:* The claim is replaced by one of the new class and served.

<details><summary>Checks</summary>

- claim waits (within 90s)
- served by the new class (within 240s)
- one cluster (for 30s)

</details>

**N43.** An admin edits a claim's spec.

*Correct:* Terms, class and policy reference are all refused.

<details><summary>Checks</summary>

- claim issued (within 90s)
- terms are immutable (refused)
- terms cannot be removed (refused)
- class is immutable (refused)
- policy reference is immutable (refused)

</details>

**N44.** Bad edits to a class.

*Correct:* Another provisioner, zero or negative timers and unknown modes are refused.

<details><summary>Checks</summary>

- another provisioner (refused)
- a zero joinTimeout (refused)
- a negative acceptanceTimeout (refused)
- a provisioningTimeout that is not a duration (refused)
- an unknown approval mode (refused)
- an unknown failure action (refused)
- a zero retryAfter (refused)

</details>

**N45.** AcceptanceTimeout is shortened while a claim waits for a provider.

*Correct:* The new value applies.

<details><summary>Checks</summary>

- approved (within 90s)
- expires as PendingTimeout (within 60s)

</details>

**N46.** JoinTimeout is shortened while a registered cluster has not joined.

*Correct:* The claim expires by the new value and the cluster is removed.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- expires as JoinTimeout (within 60s)
- the cluster is removed (within 180s)

</details>

**N47.** A class is switched from Hold to Retry while it holds a failed claim.

*Correct:* The claim is retried.

<details><summary>Checks</summary>

- failed (within 90s)
- held (for 20s)
- retried (within 90s)

</details>

**N48.** A policy whose claim no provider serves is deleted.

*Correct:* Claim and policy go at once.

<details><summary>Checks</summary>

- approved (within 90s)
- claim and policy are gone (within 30s)

</details>

**N49.** A tenant deletes the namespace while a cluster is registered for it.

*Correct:* Namespace, claim and cluster go.

<details><summary>Checks</summary>

- cluster registered (within 120s)
- namespace, claim and cluster are gone (within 300s)

</details>

**N50.** A ClusterPlacementPolicy's claim is denied after its cluster registered, then the policy is deleted.

*Correct:* As for a namespaced policy, the cluster goes, then the claim and the policy.

<details><summary>Checks</summary>

- claim issued (within 90s)
- fulfilled (within 120s)
- the cluster is removed (within 180s)
- claim and policy are gone (within 120s)

</details>

**N51.** Every provider is down until the provisioned cluster a policy is bound to has been silent for so long that KubeFleet asks for another one.

*Correct:* The cluster keeps its binding, and once the providers are back it is repaired and stays the only one.

<details><summary>Checks</summary>

- bound to the provisioned cluster (within 300s)
- providers down: the silent cluster leads to a claim (within 540s)
- the silent cluster keeps its binding
- providers back: no claim left, Scheduled=True (within 240s)
- one cluster, the same one, bound (for 60s)

</details>

**N52.** A class that retries has no provider running, so the claim expires; then the provider comes back.

*Correct:* A fresh claim is served with exactly one cluster.

<details><summary>Checks</summary>

- the claim expires as PendingTimeout (within 120s)
- a fresh claim replaces it (within 120s)
- provider back: the policy is bound (within 300s)
- exactly one cluster (for 45s)

</details>

**N53.** The claim expires as JoinTimeout while its provider is down, and the cluster joins before the provider is back.

*Correct:* The late cluster is bound and kept, and the expired record is withdrawn.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the claim expires as JoinTimeout (within 180s)
- the late cluster is bound (within 120s)
- the record is withdrawn (within 120s)
- the cluster is kept and stays bound (for 60s)

</details>

**N54.** A new cluster is tainted before it is bound, so the claim expires; then the taint is removed.

*Correct:* It expires as NotMatching and the message names the taints; afterwards the cluster is bound and the record is withdrawn.

<details><summary>Checks</summary>

- claim issued (within 90s)
- claim fulfilled: cluster registered, not joined (within 120s)
- the claim expires as NotMatching (within 180s)
- the message names the taints (within 10s)
- untainted: the cluster is bound (within 120s)
- the record is withdrawn (within 60s)

</details>

**N55.** A claim is denied while it is being provisioned, and approved again after the original provisioningTimeout has passed.

*Correct:* It gets a full new timeout, and fails only at the end of that.

<details><summary>Checks</summary>

- claim issued (within 90s)
- accepted (within 60s)
- denied: it does not fail (for 100s)
- approved again: a new timeout runs (for 60s)
- it fails at the end of the new timeout (within 90s)

</details>

**N56.** Count All and no cluster matches.

*Correct:* One claim, one cluster, and then no more.

<details><summary>Checks</summary>

- one cluster is bound (within 300s)
- no claim left (within 60s)
- it stays at one cluster and no claim (for 60s)

</details>

**N57.** A policy with three selectors has two claims in flight when its limit drops from 2 to 1.

*Correct:* Both claims carry on, and no third one is issued.

<details><summary>Checks</summary>

- two claims in flight (within 120s)
- the same two claims carry on, and there is no third (for 60s)

</details>

**N58.** A narrow selector is listed before a broader one that the same cluster satisfies, with one claim at a time.

*Correct:* One new cluster serves both.

<details><summary>Checks</summary>

- both selectors are served: Scheduled=True (within 300s)
- no claim left (within 60s)
- one cluster, one binding (for 60s)

</details>
