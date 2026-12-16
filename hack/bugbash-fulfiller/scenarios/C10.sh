#!/usr/bin/env bash
source ./adv.sh
# C10: budget freeze. An admin switches a class from Automatic back to Manual while one claim is
# being provisioned. Correct: the claim in flight keeps its approval; a new policy's claim waits
# for an approver.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" p1 "$n" "$n-1" 1 >/dev/null
  wait_for 90 "first claim approved and accepted" claim_cond "$n" p1 Accepted True || return
  hub patch $CPC "$n" --type=merge -p '{"spec":{"approvalMode":"Manual"}}' >/dev/null || { fail "switch the class to Manual" "refused"; return; }
  mkpolicy "$n" p2 "$n" "$n-2" 1 >/dev/null
  wait_for 90 "second claim issued" claim_count_is "$n" p2 1 || return
  hold_for 45 "the new claim waits for an approver" claim_has_no_cond "$n" p2 Approved
  claim_cond "$n" p1 Approved True >/dev/null && pass "the claim in flight keeps its approval" || fail "the claim in flight keeps its approval" "$(claims_brief "$n" p1)"
  note "Scheduled message of the waiting policy" "$(sched_msg "$n" p2)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
