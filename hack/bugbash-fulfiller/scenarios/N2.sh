#!/usr/bin/env bash
source ./edge.sh
# N2: a fulfilled claim is denied, its cluster removed, then the policy is deleted.
# Correct: cluster, claim and policy all go.
run() {
  local n; n=$(id)
  registered "$n" || return
  deny claim-approver "$C" >/dev/null || { fail "deny" ""; return; }
  wait_for 180 "the cluster is removed" mc_gone "$M" || return
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 240 "policy deleted: claim, policy and cluster are gone" all_gone "$n" pp "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
