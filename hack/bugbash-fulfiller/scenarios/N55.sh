#!/usr/bin/env bash
source ./edge.sh
# N55: a claim is denied while it is being provisioned, and approved again after the original
# provisioningTimeout has passed. Correct: it gets a full new timeout, and fails only at the end of that.
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  approvalMode: Manual\n  provisioningTimeout: 90s' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued" claim_count_is "$n" pp 1 || return
  C=$(claim_name "$n" pp); must "approve" approve claim-approver "$C" || return
  wait_for 60 "accepted" claim_cond "$n" pp Accepted True || return
  must "deny" deny claim-approver "$C" || return
  hold_for 100 "denied: it does not fail" claim_has_no_cond "$n" pp Completed
  must "approve again" approve claim-approver "$C" || return
  hold_for 60 "approved again: a new timeout runs" claim_has_no_cond "$n" pp Completed
  wait_for 90 "it fails at the end of the new timeout" claim_cond_is "$n" pp Completed False Failed
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
