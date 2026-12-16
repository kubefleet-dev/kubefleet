#!/usr/bin/env bash
source ./edge.sh
# N14: the bound cluster is tainted while another matching cluster exists. Correct: the other one takes
# over without a claim, the tainted one keeps its binding.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; seed "$n-m2" "$n"; wait_for 120 "second member joined" joined_clusters_is "$n" 2 || return
  taint "$n-m1"; wait_for 60 "the other member is bound" is_bound_to "$n" pp "$n-m2"
  is_bound_to "$n" pp "$n-m1" >/dev/null && pass "the tainted member stays bound" || fail "the tainted member stays bound" ""
  hold_for 45 "no claim is issued" no_claims "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
