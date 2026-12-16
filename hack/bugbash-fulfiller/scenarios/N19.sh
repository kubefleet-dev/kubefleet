#!/usr/bin/env bash
source ./edge.sh
# N19: the only matching cluster was tainted before the policy existed, so it was never bound.
# Correct: a claim is issued and its cluster is bound.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n"; wait_for 120 "member joined" joined_clusters_is "$n" 1 || return
  taint "$n-m1"; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 240 "bound to a new cluster" bindings_count_is "$n" pp 1 || return
  is_bound_to "$n" pp "$n-m1" >/dev/null && fail "not bound to the tainted one" "" || pass "not bound to the tainted one"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
