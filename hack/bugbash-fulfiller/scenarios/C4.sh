#!/usr/bin/env bash
source ./adv.sh
# C4: "never mind, don't buy a cluster". A policy waiting for approval of its claim is switched
# from AddClusterClaim to KeepSearching. Correct: the claim is withdrawn and none comes back.
c4_policy() { mkpolicy_sel "$1" pp "$1" "  - terms: [{matchLabels: {region: $1}}]
    count: 1
    whenUnfulfilled: $2" >/dev/null; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  c4_policy "$n" AddClusterClaim
  wait_for 90 "claim waiting for approval" claim_count_is "$n" pp 1 || return
  c4_policy "$n" KeepSearching
  wait_for 90 "switched to KeepSearching: the claim is withdrawn" claim_count_is "$n" pp 0
  hold_for 45 "no claim comes back" claim_count_is "$n" pp 0
  note "Scheduled message" "$(sched_msg "$n" pp)"
  c4_policy "$n" AddClusterClaim
  wait_for 90 "switched back: a claim is issued again" claim_count_is "$n" pp 1
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
