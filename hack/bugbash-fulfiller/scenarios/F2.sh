#!/usr/bin/env bash
# F2: Manual class. The claim waits untouched until an approver (a user with the approve verb) approves it;
# an unapproved claim does not expire even past acceptanceTimeout. After approval it is fulfilled and bound.
f2_idle() { claim_count_is "$1" pp 1 && claim_has_no_cond "$1" pp Accepted && claim_has_no_cond "$1" pp Expired && claim_has_no_cond "$1" pp Approved; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual
  acceptanceTimeout: 15s" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "a claim is issued" claim_count_is "$n" pp 1 || return
  hold_for 40 "unapproved claim: not approved, not accepted, not expired (past the 15s acceptanceTimeout)" f2_idle "$n"
  note "Scheduled while waiting for approval" "$(sched_msg "$n" pp)"
  local c; c=$(claim_name "$n" pp)
  if approve claim-approver "$c" >/dev/null 2>/tmp/$n.err; then pass "approver approves the claim through the status subresource"
  else fail "approver approves the claim" "$(cat /tmp/$n.err)"; return; fi
  wait_for 300 "cluster provisioned and bound after approval" bindings_count_is "$n" pp 1
  wait_for 90 "claim withdrawn" claim_count_is "$n" pp 0
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
