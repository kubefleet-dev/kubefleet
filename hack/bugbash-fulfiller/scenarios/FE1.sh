#!/usr/bin/env bash
# FE1: the policy names a class that does not exist (typo, or the admin has not created it yet).
# No claim is issued, the policy says why, and creating the class later unblocks it without touching the policy.
run() {
  local n; n=$(id); ns_setup "$n"
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 60 "policy reports Scheduled=False" cond_is $PP "$n" pp Scheduled False
  hold_for 20 "no claim while the class is missing" claim_count_is "$n" pp 0
  note "Scheduled message" "$(sched_msg "$n" pp)"
  sched_msg_has "$n" pp "class" >/dev/null && pass "the Scheduled message names the class problem" || fail "the Scheduled message names the class problem" "$(sched_msg "$n" pp)"
  wait_for 30 "ClusterClaimNotIssued warning event" event_seen "$n" ClusterClaimNotIssued
  mkclass "$n" "$REF" >/dev/null
  wait_for 300 "class created later: claim issued, cluster bound" bindings_count_is "$n" pp 1
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
