#!/usr/bin/env bash
source ./edge.sh
# N37: three selectors, 3 claims allowed by the policy, fleet-wide limit 2.
# Correct: never more than 2 at once, all three served.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; 
  mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n-1}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n-2}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n-3}}], count: 1, whenUnfulfilled: AddClusterClaim}" $'  maxConcurrentClusterClaims: 3' >/dev/null || { fail "setup" "policy"; return; }
  local s=$SECONDS max=0 k; while ! bindings_count_is "$n" pp 3 >/dev/null && (( SECONDS - s < 420 )); do k=$(claims "$n" pp | jq '[.[]|select(.metadata.deletionTimestamp==null)]|length'); (( k > max )) && max=$k; sleep 2; done
  bindings_count_is "$n" pp 3 >/dev/null && pass "three bound" "after $((SECONDS - s))s" || fail "three bound" "not after 420s"; [[ "$max" == 2 ]] && pass "two claims at once, never more" "max $max" || fail "two claims at once, never more" "max $max"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
