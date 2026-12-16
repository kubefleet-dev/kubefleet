#!/usr/bin/env bash
source ./edge.sh
# N9: a fulfilled claim is denied, then its class and the policy are deleted.
# Correct: cluster, claim, policy and class all go.
run() {
  local n; n=$(id)
  registered "$n" || return
  must "deny" deny claim-approver "$C"; hub delete $CPC "$n" --wait=false >/dev/null
  wait_for 180 "the cluster is removed" mc_gone "$M"
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 240 "policy deleted: claim, policy and cluster are gone" all_gone "$n" pp "$n"
  n9_class() { gone "$HUB" $CPC "$1"; }
  wait_for 60 "the class is released" n9_class "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
