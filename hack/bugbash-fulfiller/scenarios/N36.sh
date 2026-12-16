#!/usr/bin/env bash
source ./edge.sh
# N36: one selector wants 3 clusters and the policy allows 3 claims at once. A claim serves one selector.
# Correct: one claim at a time, ending with exactly 3 clusters.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; mkpolicy "$n" pp "$n" "$n" 3 $'  maxConcurrentClusterClaims: 3' >/dev/null
  local s=$SECONDS max=0 k; while ! bindings_count_is "$n" pp 3 >/dev/null && (( SECONDS - s < 420 )); do k=$(claims "$n" pp | jq length); (( k > max )) && max=$k; sleep 2; done
  bindings_count_is "$n" pp 3 >/dev/null && pass "three bound" "after $((SECONDS - s))s" || fail "three bound" "not after 420s"; [[ "$max" == 1 ]] && pass "one claim at a time" "max $max" || fail "one claim at a time" "max $max"; hold_for 45 "exactly three clusters" clusters_count_is "$n" 3
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
