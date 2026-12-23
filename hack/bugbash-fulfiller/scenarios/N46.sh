#!/usr/bin/env bash
source ./edge.sh
# N46: joinTimeout is shortened while a registered cluster has not joined. Correct: the claim expires by the
# new value and the cluster is removed.
run() {
  local n; n=$(id)
  registered "$n" || return; hub patch $CPC "$n" --type=merge -p '{"spec":{"joinTimeout":"20s"}}' >/dev/null
  wait_for 60 "expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout; wait_for 180 "the cluster is removed" mc_gone "$M"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
