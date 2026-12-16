#!/usr/bin/env bash
source ./edge.sh
# N24: the selector of a policy on a tainted cluster is edited to other labels the same cluster has.
# Correct: it stays bound and no claim is issued.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n" "tier: $n"; wait_for 120 "member joined" joined_clusters_is "$n" 1 || return
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 90 "bound" is_bound_to "$n" pp "$n-m1" || return
  taint "$n-m1"; mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {tier: $n}}], count: 1, whenUnfulfilled: AddClusterClaim}" >/dev/null
  hold_for 75 "no claim is issued" no_claims "$n"; is_bound_to "$n" pp "$n-m1" >/dev/null && pass "still bound" || fail "still bound" "$(bound_clusters "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
