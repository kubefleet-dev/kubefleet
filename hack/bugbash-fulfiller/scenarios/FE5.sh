#!/usr/bin/env bash
# FE5: an approver denies a claim, then changes their mind. Denied is held (nothing provisioned, policy says
# so, ClusterClaimHeld warning) but not pinned: approving the same claim lets it through.
fe5_held() { claim_uid_is "$1" pp "$2" && claim_has_no_cond "$1" pp Accepted && clusters_count_is "$1" 0; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual
  failurePolicy: {action: Retry, retryAfter: 10s}" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "a claim is issued" claim_count_is "$n" pp 1 || return
  local c uid; c=$(claim_name "$n" pp); uid=$(claim_uid "$n" pp)
  deny claim-approver "$c" >/dev/null 2>/tmp/$n.err && pass "approver denies" || { fail "approver denies" "$(cat /tmp/$n.err)"; return; }
  hold_for 40 "denied claim is held: same claim, not accepted, no cluster (even with failurePolicy.action: Retry, retryAfter 10s)" fe5_held "$n" "$uid"
  wait_for 30 "the status says the claim is denied" sched_msg_has "$n" pp "held as Approved/Denied"
  wait_for 30 "ClusterClaimHeld warning event" event_seen "$n" ClusterClaimHeld
  approve claim-approver "$c" >/dev/null 2>/tmp/$n.err && pass "approver approves the claim it denied" || { fail "approver approves the claim it denied" "$(cat /tmp/$n.err)"; return; }
  wait_for 300 "cluster bound after the reversal" bindings_count_is "$n" pp 1
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
