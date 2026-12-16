#!/usr/bin/env bash
source ./edge.sh
# N30: every claim is deleted once the policy is served. Correct: nothing changes.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 240 "bound" bindings_count_is "$n" pp 1 || return; local m; m=$(bound_clusters "$n" pp); hub delete $CC --all --wait=false >/dev/null 2>&1
  hold_for 60 "still bound to the same cluster" is_bound_to "$n" pp "$m"; clusters_count_is "$n" 1 >/dev/null && pass "one cluster" || fail "one cluster" ""
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
