#!/usr/bin/env bash
source ./adv.sh
# AH2: the class is deleted while its approved claim waits for a provider. Correct: the pending
# timeout still fires (or the claim is withdrawn); the claim does not sit approved for ever. The class
# takes its 30s timer with it, so the 30-minute default applies.
# Time limit: 2700s
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  acceptanceTimeout: 30s' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued and approved" claim_cond "$n" pp Approved True || return
  must "delete the class" hub delete $CPC "$n" --timeout=60s || return
  wait_for 2100 "class gone: the claim still expires or is withdrawn" claim_ended "$n" pp
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
