#!/usr/bin/env bash
source ./edge.sh
# N21: count 2: a claim for the second cluster is in flight when the first one is tainted.
# Correct: the claim is left alone.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  seed "$n-m1" "$n"; wait_for 120 "member joined" joined_clusters_is "$n" 1 || return
  mkpolicy "$n" pp "$n" "$n" 2 >/dev/null; wait_for 120 "claim in flight" claim_cond_is "$n" pp Completed True Fulfilled || return
  local u; u=$(claim_uid "$n" pp); taint "$n-m1"; hold_for 75 "same claim" claim_uid_is "$n" pp "$u"; clusters_count_is "$n" 2 >/dev/null && pass "no extra cluster" || fail "no extra cluster" "$(live "$n" | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
