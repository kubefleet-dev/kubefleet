#!/usr/bin/env bash
source ./edge.sh
# N35: a claim is deleted while the hub agent is down. Correct: once it is back, the old cluster is gone
# and there is one fresh claim with one cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local u m; u=$(claim_uid "$n" pp); m=$(live "$n"); hub_scale 0; hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null; sleep 20; hub_scale 1
  wait_for 300 "the old cluster is gone" mc_gone "$m"; wait_for 240 "fresh claim, one cluster" fresh_and_one "$n" pp "$u" "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
