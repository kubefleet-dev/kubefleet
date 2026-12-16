#!/usr/bin/env bash
source ./edge.sh
# N10: two policies have a registered cluster each; one claim is denied.
# Correct: only that claim's cluster is removed.
run() {
  local n; n=$(id)
  registered "$n" || return
  local c1=$C m1=$M; mkpolicy "$n" p2 "$n" "$n-2" 1 >/dev/null
  wait_for 90 "second claim issued" claim_count_is "$n" p2 1 || return
  must "approve" approve claim-approver "$(claim_name "$n" p2)"
  wait_for 120 "second claim fulfilled" claim_cond_is "$n" p2 Completed True Fulfilled || return
  local m2; m2=$(live "$n-2"); must "deny" deny claim-approver "$c1"
  wait_for 180 "the denied claim's cluster is removed" mc_gone "$m1"
  mc_there "$m2" >/dev/null && pass "the other cluster is untouched" || fail "the other cluster is untouched" "$m2"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
