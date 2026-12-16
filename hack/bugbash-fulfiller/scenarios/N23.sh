#!/usr/bin/env bash
source ./edge.sh
# N23: the policy of a tainted cluster is deleted and created again. The new policy was never bound, and
# a NoSchedule taint keeps new placements away. Correct: it gets a new cluster.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; taint "$n-m1"; hub delete $PP pp -n "$n" --timeout=120s >/dev/null 2>&1
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  n23() { bindings_count_is "$1" pp 1 && ! is_bound_to "$1" pp "$1-m1" >/dev/null; }
  wait_for 240 "bound to a new cluster" n23 "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
