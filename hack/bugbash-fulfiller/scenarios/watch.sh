#!/usr/bin/env bash
# watch.sh <ns> <policy> <samples> [interval]: a timeline of one policy (Scheduled, bindings, its
# claims, every non-seed member cluster with its region label). Read-only.
cd "$(dirname "$0")"; SCN=watch ROUND=0; source ./lib.sh
ns=$1 p=$2 n=${3:-20} iv=${4:-20}
for _ in $(seq 1 "$n"); do
  echo "== $(date -u +%T)"
  hub -n "$ns" get $PP "$p" -o json 2>/dev/null | jq -c '{active:.status.activeClusterClaims, scheduled:(.status.conditions[]? | select(.type=="Scheduled") | "\(.status) \(.message)")}'
  hub -n "$ns" get $PB -o json 2>/dev/null | jq -c '[.items[] | {cluster:.spec.clusterName, deleting:(.metadata.deletionTimestamp!=null)}]'
  hub get $CC -o json | jq -c --arg ns "$ns" '[.items[] | select(.spec.placementPolicyRef.namespace==$ns) | {name:.metadata.name, uid:.metadata.uid[0:8], deleting:(.metadata.deletionTimestamp!=null), finalizers:.metadata.finalizers, marker:.status.lastObservedMostRecentClusterCreationTimestamp, conds:[.status.conditions[]? | "\(.type)=\(.status)/\(.reason)"]}]'
  hub get $MC -o json | jq -c '[.items[] | select(.metadata.name|startswith("ful-")|not) | {name:.metadata.name, region:.metadata.labels.region, created:.metadata.creationTimestamp, joined:([.status.conditions[]? | select(.type=="Joined") | .status][0])}]'
  sleep "$iv"
done
