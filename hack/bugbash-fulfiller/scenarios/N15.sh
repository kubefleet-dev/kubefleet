#!/usr/bin/env bash
source ./edge.sh
# N15: count 2: one cluster is bound and tainted, the other is missing. Correct: exactly one new cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n"; wait_for 120 "existing member joined" joined_clusters_is "$n" 1 || return
  mkpolicy "$n" pp "" "$n" 1 $'  clusterProviderClassName: '"$n" >/dev/null; wait_for 90 "bound" is_bound_to "$n" pp "$n-m1" || return
  taint "$n-m1"; mkpolicy "$n" pp "$n" "$n" 2 >/dev/null
  wait_for 240 "a second cluster is provisioned and bound" bindings_count_is "$n" pp 2 || return
  hold_for 90 "no third cluster" clusters_count_is "$n" 2
  no_claims "$n" >/dev/null && pass "no claim is left" || fail "no claim is left" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
