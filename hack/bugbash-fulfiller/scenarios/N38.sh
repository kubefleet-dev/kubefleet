#!/usr/bin/env bash
source ./edge.sh
# N38: minCount 0, count 1, no cluster. Correct: the desired count is still worth a claim, and is served.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; mkpolicy_sel "$n" pp "$n" "  - {terms: [{matchLabels: {region: $n}}], count: 1, minCount: 0, whenUnfulfilled: AddClusterClaim}" >/dev/null
  wait_for 240 "bound" bindings_count_is "$n" pp 1; wait_for 60 "Scheduled=True" scheduled "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
