#!/usr/bin/env bash
source ./edge.sh
# N4: a fulfilled claim is denied, its cluster removed, and the approver then approves again. The claim
# cannot go back to unfulfilled. Correct: it expires as JoinTimeout and, under Retry, a fresh claim is issued.
run() {
  local n; n=$(id)
  registered "$n" $'  joinTimeout: 150s\n  failurePolicy: {action: Retry, retryAfter: 45s}' || return
  local u; u=$(claim_uid "$n" pp)
  must "deny" deny claim-approver "$C"; wait_for 140 "the cluster is removed" mc_gone "$M" || return
  approve claim-approver "$C" >/dev/null || { fail "approve again" ""; return; }
  wait_for 240 "approved again: the claim expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout || return
  wait_for 180 "a fresh claim replaces it" claim_uid_differs "$n" pp "$u"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
