#!/usr/bin/env bash
source ./edge.sh
# N39: a selector with two alternatives; an existing cluster matches the second. Correct: no claim.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n-b"; wait_for 120 "member joined" joined_clusters_is "$n-b" 1 || return
  mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n-a}}, {matchLabels: {region: $n-b}}], count: 1, whenUnfulfilled: AddClusterClaim}" >/dev/null
  wait_for 90 "bound to the existing member" is_bound_to "$n" pp "$n-m1"; hold_for 30 "no claim" no_claims "$n"; clusters_count_is "$n-a" 0 >/dev/null && pass "no new cluster" || fail "no new cluster" ""
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
