#!/usr/bin/env bash
source ./edge.sh
# N32: a claim is deleted with --force --grace-period=0. Correct: the provider still cleans up its cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local u m; u=$(claim_uid "$n" pp); m=$(live "$n"); hub delete $CC "$(claim_name "$n" pp)" --force --grace-period=0 --wait=false >/dev/null 2>&1
  wait_for 240 "the old cluster is gone" mc_gone "$m"; wait_for 120 "fresh claim, one cluster" fresh_and_one "$n" pp "$u" "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
