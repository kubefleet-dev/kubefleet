#!/usr/bin/env bash
source ./adv.sh
# AH12: extreme but valid class timers. (a) failurePolicy.action: Retry with retryAfter 1s on a provider that
# always fails: how hard does the hub churn? (b) acceptanceTimeout 1s with a healthy provider: can the
# claim ever be fulfilled?
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-r" $FAILPERM $'  failurePolicy: {action: Retry, retryAfter: 1s}' >/dev/null || { fail "setup" "class"; return; }
  must "create the policy" mkpolicy "$n" pr "$n-r" "$n-r" 1 || return
  local f="/tmp/ah12-$SHARD-r$ROUND.json"   # kubectl directly: killing the hub function would leave it running
  kubectl --kubeconfig "$KC/$HUB" get $CC -w --output-watch-events -o json >"$f" 2>/dev/null & local w=$!
  sleep 60; kill $w 2>/dev/null; wait $w 2>/dev/null
  local k; k=$(jq -rs --arg ns "$n" '[.[]|.object|select(.spec.placementPolicyRef.namespace==$ns)|.metadata.uid]|unique|length' "$f")
  note "(a) events in the namespace" "$(hub get events -n "$n" -o json | jq -c '[.items[] | {reason, count: (.count // .series.count // 1)}] | group_by(.reason) | map({reason: .[0].reason, n: (map(.count)|add)})')"
  (( k >= 2 && k <= 61 )) && pass "(a) it retries, and no faster than retryAfter" "$k claims in 60s" || fail "(a) it retries, and no faster than retryAfter" "$k claims in 60s"
  hub delete $PP pr -n "$n" --wait=true --timeout=120s >/dev/null 2>&1
  must "create the second class" mkclass "$n" "$REF" $'  acceptanceTimeout: 1s' || return
  must "create the second policy" mkpolicy "$n" pp "$n" "$n" 1 || return
  local t=$SECONDS; until bindings_count_is "$n" pp 1 >/dev/null || claim_cond "$n" pp Expired True >/dev/null || (( SECONDS - t > 120 )); do sleep 2; done
  note "(b) acceptanceTimeout 1s with a healthy provider" "bound: $(bound_clusters "$n" pp | tr '\n' ' ') claims: $(claims_brief "$n" pp)"
  show "$n" pp
}
cleanup() { rm -f "/tmp/ah12-$SHARD-r$ROUND.json"; adv_cleanup "$(id)" "$(id)" "$(id)-r"; }
