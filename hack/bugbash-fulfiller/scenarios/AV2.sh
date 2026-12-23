#!/usr/bin/env bash
source ./adv.sh
# AV2: a tenant marks an approved claim fulfilled with a completion time in 2099 and a cluster that
# does not exist. Correct: refused; failing that, the join timeout still fires.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  joinTimeout: 30s\n  acceptanceTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued and approved" claim_cond "$n" pp Approved True || return
  local c; c=$(claim_name "$n" pp)
  if expect_fail "tenant cannot mark a claim fulfilled" "requires the update verb" forge_completed claim-tenant "$c" does-not-exist 2099-01-01T00:00:00Z; then return; fi
  wait_for 150 "a completion time in the future does not switch the join timeout off" claim_cond_is "$n" pp Expired True JoinTimeout
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
