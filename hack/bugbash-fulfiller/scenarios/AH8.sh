#!/usr/bin/env bash
source ./adv.sh
# AH8: two claims that belong to no policy (hand-made, or left behind by a force-removed namespace)
# exist on a hub with a fleet-wide limit of 2. Correct: they do not block real policies for ever.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-g" $GHOST $'  acceptanceTimeout: 30s' >/dev/null
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  local i; for i in 1 2; do hub apply -f - >/dev/null <<EOF || { fail "setup" "orphan claim $i refused"; return; }
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterClaim
metadata: {name: $n-orphan-$i}
spec:
  placementPolicyRef: {apiVersion: placement.kubefleet.dev/v1alpha1, kind: PlacementPolicy, name: no-such-policy, namespace: $n}
  clusterSelectorTerms: [{matchLabels: {region: $n-o$i}}]
  clusterProviderClassName: $n-g
EOF
  done
  sleep 10
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 240 "a real policy still gets its cluster despite two ownerless claims" bindings_count_is "$n" pp 1
  note "Scheduled message" "$(sched_msg "$n" pp)"
  note "the ownerless claims" "$(ns_claims "$n" | jq -c '[.[] | select(.metadata.name|test("orphan")) | {name:.metadata.name, conds:[.status.conditions[]?|{type,status,reason}]}]')"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-g"; }
