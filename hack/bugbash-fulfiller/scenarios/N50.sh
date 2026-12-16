#!/usr/bin/env bash
source ./edge.sh
# N50: a ClusterPlacementPolicy's claim is denied after its cluster registered, then the policy is deleted.
# Correct: as for a namespaced policy, the cluster goes, then the claim and the policy.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  approvalMode: Manual\n  joinTimeout: 20m' >/dev/null
  hub apply -f - >/dev/null <<EOF2 || { fail "setup" "cluster policy"; return; }
apiVersion: placement.kubefleet.dev/v1alpha1
kind: ClusterPlacementPolicy
metadata: {name: $n}
spec:
  resourceSelectors: [{apiVersion: v1, kind: Namespace, name: $n}]
  clusterSelectors: [{terms: [{matchLabels: {region: $n}}], count: 1, whenUnfulfilled: AddClusterClaim}]
  clusterProviderClassName: $n
EOF2
  wait_for 90 "claim issued" claim_count_is "" "$n" 1 || return; local c; c=$(claim_name "" "$n"); must "approve" approve claim-approver "$c"
  wait_for 120 "fulfilled" claim_cond_is "" "$n" Completed True Fulfilled || return; must "deny" deny claim-approver "$c"
  wait_for 180 "the cluster is removed" clusters_count_is "$n" 0; hub delete $CPP "$n" --wait=false >/dev/null
  n50() { gone "$HUB" $CPP "$1" && claim_count_is "" "$1" 0; }; wait_for 120 "claim and policy are gone" n50 "$n"
}
cleanup() { hub delete $CPP "$(id)" --ignore-not-found --timeout=90s >/dev/null 2>&1; adv_cleanup "$(id)" "$(id)"; }
