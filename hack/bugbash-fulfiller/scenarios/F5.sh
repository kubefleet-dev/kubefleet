#!/usr/bin/env bash
# F5: a ClusterPlacementPolicy (cluster-scoped) issues claims the same way; its claim carries an empty
# policy-namespace label.
f5_claims() { claims "" "$1"; }
f5_done() { hub get $CPP "$1" -o json | jq -e '.status.scheduledClusters==1 and any(.status.conditions[]?; .type=="Scheduled" and .status=="True")' >/dev/null || { echo "status: $(hub get $CPP "$1" -o json | jq -c .status)"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual" >/dev/null || { fail "setup" "class"; return; }
  hub apply -f - >/dev/null <<EOF2 || { fail "setup" "policy"; return; }
apiVersion: placement.kubefleet.dev/v1alpha1
kind: ClusterPlacementPolicy
metadata: {name: $n}
spec:
  resourceSelectors: [{apiVersion: v1, kind: Namespace, name: $n}]
  clusterSelectors:
  - terms: [{matchLabels: {region: $n}}]
    count: 1
    whenUnfulfilled: AddClusterClaim
  clusterProviderClassName: $n
EOF2
  wait_for 90 "a claim is issued for the cluster policy" bash -c "[[ \$(kubectl --kubeconfig $KC/$HUB get $CC -o json | jq --arg p $n '[.items[]|select(.spec.placementPolicyRef.name==\$p)]|length') == 1 ]]" || return
  evidence "claim ref and labels" bash -c "kubectl --kubeconfig $KC/$HUB get $CC -o json | jq -c --arg p $n '.items[]|select(.spec.placementPolicyRef.name==\$p)|{ref:.spec.placementPolicyRef,labels:.metadata.labels,class:.spec.clusterProviderClassName}'"
  local c; c=$(f5_claims "$n" | jq -r '.[0].metadata.name')
  approve claim-approver "$c" >/dev/null 2>&1 && pass "approver approves" || { fail "approver approves" "patch failed"; return; }
  wait_for 300 "cluster provisioned, joined and scheduled" f5_done "$n"
  wait_for 60 "cluster joined" joined_clusters_is "$n" 1
  evidence "policy status" bash -c "kubectl --kubeconfig $KC/$HUB get $CPP $n -o json | jq -c .status"
}
cleanup() {
  local n; n=$(id)
  hub delete $CPP "$n" --ignore-not-found --wait=true --timeout=120s >/dev/null 2>&1
  hub get $CC -o json 2>/dev/null | jq -r --arg p "$n" '.items[]|select(.spec.placementPolicyRef.name==$p)|.metadata.name' | while read -r c; do hub delete $CC "$c" --wait=false >/dev/null 2>&1; done
  ful_cleanup "$n" "$n"
}
