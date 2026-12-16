#!/usr/bin/env bash
source ./edge.sh
# N58: a narrow selector is listed before a broader one that the same cluster satisfies, with one
# claim at a time. Correct: one new cluster serves both.
n58_one() { live_is "$1" 1 && bindings_count_is "$1" pp 1; }
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  must "create the policy" mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n, tier: gold}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n}}], count: 1, whenUnfulfilled: AddClusterClaim}" || return
  wait_for 300 "both selectors are served: Scheduled=True" scheduled "$n" pp || return
  wait_for 60 "no claim left" no_claims "$n"
  hold_for 60 "one cluster, one binding" n58_one "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
