#!/usr/bin/env bash
source ./adv.sh
# C18: a platform team has a ClusterPlacementPolicy called "shared" and an app team has a
# PlacementPolicy with the same name in its namespace; both need a new cluster. Correct: each gets
# its own claim and its own cluster; neither blocks or steals from the other.
c18_cpp_claims() { claims "" "$1" | jq length; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  hub apply -f - >/dev/null <<EOF2 || { fail "setup" "cluster policy"; return; }
apiVersion: placement.kubefleet.dev/v1alpha1
kind: ClusterPlacementPolicy
metadata: {name: $n}
spec:
  resourceSelectors: [{apiVersion: v1, kind: Namespace, name: $n}]
  clusterSelectors:
  - terms: [{matchLabels: {region: $n-c}}]
    count: 1
    whenUnfulfilled: AddClusterClaim
  clusterProviderClassName: $n
EOF2
  mkpolicy "$n" "$n" "$n" "$n-n" 1 >/dev/null
  wait_for 420 "the namespaced policy is bound" bindings_count_is "$n" "$n" 1
  wait_for 420 "the cluster policy's cluster joined" joined_clusters_is "$n-c" 1
  wait_for 120 "the cluster policy is Scheduled" cond_is $CPP "" "$n" Scheduled True
  hold_for 30 "one cluster for the namespaced policy" clusters_count_is "$n-n" 1
  hold_for 30 "one cluster for the cluster policy" clusters_count_is "$n-c" 1
  note "claims left (namespaced / cluster)" "$(claims "$n" "$n" | jq length) / $(c18_cpp_claims "$n")"
}
cleanup() {
  local n; n=$(id)
  hub delete $CPP "$n" --ignore-not-found --wait=true --timeout=120s >/dev/null 2>&1
  hub get $CC -o json 2>/dev/null | jq -r --arg p "$n" '.items[]|select(.spec.placementPolicyRef.name==$p)|.metadata.name' | while read -r c; do hub delete $CC "$c" --wait=false >/dev/null 2>&1; done
  adv_cleanup "$n" "$n"
}
