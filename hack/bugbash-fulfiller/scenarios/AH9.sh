#!/usr/bin/env bash
source ./adv.sh
# AH9: a policy has two selectors; the claim for the first fails for good and is held. A held
# claim takes one of the policy's slots, and the default is one. Correct: the second selector waits, the
# status names the held claim, and raising the limit to 2 gets the second selector its claim.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $FAILPERM >/dev/null || { fail "setup" "class"; return; }
  mkpolicy_sel "$n" pp "$n" "  - terms: [{matchLabels: {region: $n-x}}]
    count: 1
  - terms: [{matchLabels: {region: $n-y}}]
    count: 1" >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "first claim fails and is held" claim_cond_is "$n" pp Completed False Failed || return
  hold_for 60 "limit 1: the second selector waits" claim_count_is "$n" pp 1
  wait_for 30 "the status names the held claim" sched_msg_has "$n" pp "$(claim_name "$n" pp).*held as Completed/Failed"
  must "raise the limit" hub patch $PP pp -n "$n" --type=merge -p '{"spec":{"maxConcurrentClusterClaims":2}}' || return
  wait_for 90 "limit 2: the second selector gets its claim" claim_count_is "$n" pp 2
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
