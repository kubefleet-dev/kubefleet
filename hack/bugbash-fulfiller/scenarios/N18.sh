#!/usr/bin/env bash
source ./edge.sh
# N18: count 2: both bound clusters are tainted. Correct: no claim, both stay bound.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n"; seed "$n-m2" "$n"; wait_for 120 "members joined" joined_clusters_is "$n" 2 || return
  mkpolicy "$n" pp "$n" "$n" 2 >/dev/null; wait_for 90 "both bound" bindings_count_is "$n" pp 2 || return
  taint "$n-m1"; taint "$n-m2"; hold_for 75 "no claim is issued" no_claims "$n"; bindings_count_is "$n" pp 2 >/dev/null && pass "both stay bound" || fail "both stay bound" ""
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
