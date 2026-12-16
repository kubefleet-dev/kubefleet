#!/usr/bin/env bash
source ./edge.sh
# N20: the user tolerates the taint. Correct: Scheduled=True again on the same cluster, no claim.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; taint "$n-m1"; wait_for 60 "not fully scheduled while tainted" cond_is $PP "$n" pp Scheduled False
  mkpolicy "$n" pp "$n" "$n" 1 "$TOL" >/dev/null
  wait_for 60 "tolerated: Scheduled=True" scheduled "$n" pp; is_bound_to "$n" pp "$n-m1" >/dev/null && pass "same cluster" || fail "same cluster" ""
  no_claims "$n" >/dev/null && pass "no claim" || fail "no claim" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
