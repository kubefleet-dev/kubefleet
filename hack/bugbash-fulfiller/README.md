# Cluster claim fulfillment bug bash

**This directory is not for merging.** It holds the bug bash we run against the FEP-0001 cluster
claim stack, kept on a draft pull request so that reviewers can see how the stack was tested and
rerun any scenario. Every scenario, and every check it makes, is listed in
[scenarios.md](scenarios.md), which also explains the fleet and how results are judged.

The hub and the three members are real AKS clusters. Clusters that a claim creates are simulated:
the reference provider registers a `MemberCluster` and sends its heartbeats, so claims, joins,
bindings and cleanup are real, but nothing is applied on a provisioned cluster. Only the
provisioning scripts are specific to Azure.

## What it needs

- `az` (logged in), `kubectl`, `helm`, `jq`, `python3` and bash.
- The right to create AKS clusters, a container registry and role assignments (Owner or User
  Access Administrator). `setup.sh` grants each cluster pull access to the registry. Without that
  right, the pods cannot pull their images, and the install fails after 15 minutes.
- A KubeFleet checkout with the stack. By default this is the checkout around this directory. To
  test another checkout, set `SRC`; that checkout must also contain `hack/bugbash-fulfiller/`.

Put your own values in `env.local.sh` next to this file. Git ignores it, together with `out/`.
Delete the optional lines you do not set: a line in this file overrides the same variable given on
the command line.

```bash
SUB=<subscription ID>
ACR=<globally unique registry name>
LOC=eastus2              # optional
PREFIX=claim-bugbash     # optional: resource group prefix
AKS_EXTRA_ARGS=          # optional: extra flags for az aks create, if your subscription's policy requires any
```

## How to run it

```bash
cd hack/bugbash-fulfiller

# 1. Three identical fleets (shards a, b, c): a hub with two nodes and three members each.
#    This returns before the clusters exist; setup.sh waits for them.
for s in a b c; do SHARD=$s ./provision.sh; done

# 2. Images of the checkout under test: hub agent, member agent, and the reference provider.
TAG=<new tag> ./build-images.sh

# 3. Install everything on every fleet. Safe to rerun; it fails unless all eight pods run TAG.
for s in a b c; do TAG=<same tag> SHARD=$s ./setup.sh; done

# 4. Every scenario once. The fleets take scenarios off one queue, one scenario per fleet at a time.
./queue.sh full 1 $(ls scenarios | sed -n 's/^\([A-Z][A-Z]*[0-9][0-9]*\)\.sh$/\1/p')

# 5. Rounds 2 and 3 of every scenario that failed, each from a clean fleet.
ROUND_START=2 ./queue.sh full-rerun 3 <failed scenario IDs>
```

A full pass takes about three hours on three fleets. AH2 waits for a 30-minute default and may
take 45 minutes. A run name can be used only once. To run one scenario on one fleet:
`SHARD=a SCENARIOS=N13 ROUNDS=1 bash scenarios/run.sh`.

## What comes out

| File | Contents |
|---|---|
| `out/results-<run>-<shard>.txt` | One `PASS`, `FAIL` or `NOTE` line per check, and one `DONE` line per scenario and round. A scenario in which no check ran, or that hit its time limit, also gets a `FAIL` line of its own. |
| `out/evidence-<run>-<shard>.txt` | Objects, events and logs saved when a check fails or a scenario asks for them |
| `out/run-<run>-<shard>.log` | Everything a fleet printed |
| `out/images-<shard>.txt` | The image digest of each pod, and the commit and status of the checkout |
| `out/build-*.log` | The image builds |

`out/` also holds admin kubeconfigs and service account tokens of the fleets. Do not share it.

## How a result is judged

See "How to read the results" in [scenarios.md](scenarios.md). In short:

- A scenario starts only on a clean fleet. Otherwise the fleet is reset first, and a `NOTE` says
  so.
- A failure becomes a finding only when the same check fails the same way in the first run and in
  both reruns, each from a clean fleet. A failure that does not repeat is listed as intermittent.
- A failure that repeats is then sorted into one of three kinds:
  - **Script mistake:** the script was wrong, so it is fixed.
  - **Design question:** nothing written down says what should happen.
  - **Defect.**

## Changing the scenarios

Each scenario is one script in `scenarios/`. The comment at its top says what it does and what is
correct, and its `pass`, `fail` and `wait_for` calls are its checks. `scenarios.md` is generated
from the scripts and `scenarios.preamble.md`:

```bash
python3 gen-scenarios.py
```

`main.go` and the three Dockerfiles build the reference provider as a standalone binary, and the
agents for `linux/amd64`. They are bug bash scaffolding, not part of the stack.
