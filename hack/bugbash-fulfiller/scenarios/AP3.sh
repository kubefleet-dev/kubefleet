#!/usr/bin/env bash
source ./adv.sh
# AP3: an approver denies a claim after the provider already registered its cluster (a change of
# mind, a wrong click). Correct: the cluster the provider made is cleaned up.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  approvalMode: Manual\n  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued" claim_count_is "$n" pp 1 || return
  local c; c=$(claim_name "$n" pp)
  approve claim-approver "$c" >/dev/null || { fail "setup" "approve"; return; }
  wait_for 120 "claim fulfilled: cluster registered, not joined" claim_cond_is "$n" pp Completed True Fulfilled || return
  must "deny the fulfilled claim" deny claim-approver "$c" || return
  wait_for 240 "denied after provisioning: the cluster is cleaned up" clusters_count_is "$n" 0
  note "claim" "$(claims_brief "$n" pp)"
  note "Scheduled message" "$(sched_msg "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
