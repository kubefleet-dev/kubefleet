#!/usr/bin/env bash
# FE9: the provider accepts the claim but provisioning never finishes (stuck infrastructure). Its transient
# errors become permanent at provisioningTimeout and the claim fails.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" transient.fulfiller.kubefleet.dev "  provisioningTimeout: 25s" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "provider accepts the claim" claim_cond_is "$n" pp Accepted True Accepted || return
  evidence "in-progress claim" claims_brief "$n" pp
  wait_for 150 "claim fails once provisioningTimeout has passed" claim_cond_is "$n" pp Completed False Failed || return
  evidence "failed claim" claims_brief "$n" pp
  clusters_count_is "$n" 0 >/dev/null && pass "no cluster was registered" || fail "no cluster was registered" "$(hub get $MC -l region=$n -o name)"
  note "Scheduled message" "$(sched_msg "$n" pp)"
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
