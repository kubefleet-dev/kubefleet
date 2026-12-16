#!/usr/bin/env bash
source ./adv.sh
# AH1: the provider dies right after accepting. Correct: the claim fails around
# provisioningTimeout, and does not hold its slot for ever. The API does not say who fails it when the
# provider is gone, so a failure here is a design question.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 30s\n  acceptanceTimeout: 30s' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted by the provider" claim_cond "$n" pp Accepted True || return
  prov_scale ref-transient 0
  wait_for 240 "provider gone after accepting: the claim still ends" claim_ended "$n" pp
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
