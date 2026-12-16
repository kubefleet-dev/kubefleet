#!/usr/bin/env bash
source ./edge.sh
# N22: two selectors: the first is served by a tainted cluster, the second needs a new one.
# Correct: one cluster, for the second selector only.
run() {
  local n; n=$(id)
  one_seeded "$n" || return; taint "$n-m1"
  mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n}}], count: 1, whenUnfulfilled: AddClusterClaim}
  - {terms: [{matchLabels: {region: $n-b}}], count: 1, whenUnfulfilled: AddClusterClaim}" >/dev/null
  wait_for 240 "the second selector gets its cluster" joined_clusters_is "$n-b" 1
  hold_for 60 "none for the first" clusters_count_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
