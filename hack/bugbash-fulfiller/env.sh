# Settings of the cluster claim bug bash. Sourced by every script. Your own values go into the
# environment or into env.local.sh next to this file, which is never committed.
BB="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
[[ -f "$BB/env.local.sh" ]] && source "$BB/env.local.sh"
: "${SUB:?set SUB to your Azure subscription ID}" "${ACR:?set ACR to a globally unique registry name}"
LOC="${LOC:-eastus2}"
PREFIX="${PREFIX:-claim-bugbash}"
# SHARD picks one of three identical fleets, so that scenarios can run side by side (a fleet runs one at a time).
SHARD="${SHARD:-a}"
RG="$PREFIX-$SHARD"
RG_ACR="$PREFIX-acr"
VM="${VM:-Standard_D2as_v5}"
HUB="ful-hub"
MEMBERS=(ful-east-1 ful-east-2 ful-west-1)
REGIONS=(east east west)
SRC="${SRC:-$(cd "$BB/../.." && pwd)}"   # the KubeFleet checkout under test
KC="$BB/out/kubeconfigs-$SHARD"
mkdir -p "$KC"
