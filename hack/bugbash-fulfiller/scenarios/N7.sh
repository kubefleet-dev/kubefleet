#!/usr/bin/env bash
source ./edge.sh
# N7: a fulfilled claim is denied, then the user corrects the selector. Correct: the old cluster goes and a
# fresh, unapproved claim for the new selector replaces the denied one.
run() {
  local n; n=$(id)
  registered "$n" || return
  local u; u=$(claim_uid "$n" pp); must "deny" deny claim-approver "$C"
  mkpolicy "$n" pp "$n" "$n-b" 1 >/dev/null
  wait_for 240 "a fresh claim is issued" claim_uid_differs "$n" pp "$u" || return
  claim_has_no_cond "$n" pp Approved >/dev/null && pass "the fresh claim is not approved" || fail "the fresh claim is not approved" "$(claims_brief "$n" pp)"
  mc_gone "$M" >/dev/null && pass "the old cluster is gone" || fail "the old cluster is gone" "$M"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
