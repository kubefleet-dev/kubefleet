#!/usr/bin/env bash
source ./edge.sh
# N29: the claim is deleted three times, 15 seconds apart. Correct: it settles on one claim, one cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local u m i; u=$(claim_uid "$n" pp); m=$(live "$n"); for i in 1 2 3; do hub delete $CC "$(claim_name "$n" pp)" --ignore-not-found --wait=false >/dev/null 2>&1; sleep 15; done
  wait_for 300 "the first cluster is gone" mc_gone "$m"; wait_for 240 "fresh claim, one cluster" fresh_and_one "$n" pp "$u" "$n"
  hold_for 90 "stays at one" live_is "$n" 1; clusters_count_is "$n" 1 >/dev/null && pass "no orphan" || fail "no orphan" "$(hub get $MC -l region="$n" -o name | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
