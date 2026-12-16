#!/usr/bin/env bash
source ./edge.sh
# N16: the tainted bound cluster then leaves the fleet. Correct: now a claim is issued and served.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; taint "$n-m1"; hold_for 30 "no claim while tainted" no_claims "$n"
  hub delete $MC "$n-m1" --wait=false >/dev/null
  n16() { bindings_count_is "$1" pp 1 && ! is_bound_to "$1" pp "$1-m1" >/dev/null; }
  wait_for 300 "the cluster left: a replacement is provisioned and bound" n16 "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
