#!/usr/bin/env bash
source ./adv.sh
# AV1: an approver denies a claim; a tenant without the approve verb then stamps Expired on it.
# Correct: the tenant's write is refused, and the denial is not undone automatically (the class approves automatically, but does not re-approve).
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  failurePolicy: {action: Retry, retryAfter: 20s}\n  acceptanceTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued and automatically approved" claim_cond "$n" pp Approved True || return
  local c uid; c=$(claim_name "$n" pp); uid=$(claim_uid "$n" pp)
  deny claim-approver "$c" >/dev/null 2>/tmp/$n.err || { fail "approver denies the claim" "$(tail -c 250 /tmp/$n.err)"; return; }
  pass "approver denies the claim"
  expect_fail "tenant cannot stamp Expired on a claim" "requires the delete verb" add_cond claim-tenant "$c" Expired True PendingTimeout 2000-01-01T00:00:00Z
  hold_for 75 "the denied claim stays denied (same object, no re-issue)" claim_uid_is "$n" pp "$uid"
  claim_cond_is "$n" pp Approved True AutomaticallyApproved >/dev/null && fail "the denial is not undone" "the claim is approved again: $(claims_brief "$n" pp)" || pass "the denial is not undone"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
