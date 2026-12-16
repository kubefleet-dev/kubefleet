#!/usr/bin/env bash
source ./edge.sh
# N57: a policy with three selectors has two claims in flight when its limit drops from 2 to 1.
# Correct: both claims carry on, and no third one is issued.
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  must "create the policy" mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n-1}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n-2}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n-3}}], count: 1, whenUnfulfilled: AddClusterClaim}" $'  maxConcurrentClusterClaims: 2' || return
  wait_for 120 "two claims in flight" claim_count_is "$n" pp 2 || return
  sleep 10; local u; u=$(claim_uids "$n" pp)
  must "lower the limit" hub patch $PP pp -n "$n" --type=merge -p '{"spec":{"maxConcurrentClusterClaims":1}}' || return
  hold_for 60 "the same two claims carry on, and there is no third" claim_uids_are "$n" pp "$u"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
