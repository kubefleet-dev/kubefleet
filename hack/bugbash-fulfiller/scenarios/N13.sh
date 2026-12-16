#!/usr/bin/env bash
source ./edge.sh
# N13: the only matching, bound cluster is tainted, then untainted.
# Correct: it stays bound, no claim is issued, the status says why, and it recovers.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; taint "$n-m1"
  wait_for 60 "the status names the tainted cluster" sched_msg_has "$n" pp "$n-m1.*taints" 
  hold_for 100 "no claim is issued" no_claims "$n"
  is_bound_to "$n" pp "$n-m1" >/dev/null && pass "still bound" || fail "still bound" "$(is_bound_to "$n" pp "$n-m1")"
  untaint "$n-m1"; wait_for 60 "untainted: Scheduled=True" scheduled "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
