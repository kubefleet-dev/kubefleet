#!/usr/bin/env bash
source ./adv.sh
# AP13: selectors the provider cannot copy onto a cluster as labels: an expression, and a property.
# Correct: each policy is either served, or held as NotMatching with the reason; one cluster each, and
# no second attempt.
ap13_ended() { bindings_count_is "$1" "$2" 1 >/dev/null || claim_cond_is "$1" "$2" Expired True NotMatching; }
ap13_two() { local k; k=$(hub get $MC -l kubefleet.dev/fulfilled-claim-name -o json | jq '.items|length'); [[ "$k" == 2 ]] || { echo "provisioned clusters=$k, want 2"; return 1; }; }
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" "$REF" $'  joinTimeout: 60s' >/dev/null || { fail "setup" "class"; return; }
  must "expression policy" mkpolicy_sel "$n" pe "$n" "  - terms: [{matchLabelExpressions: [{key: region, operator: In, values: [$n-e]}]}]
    count: 1
    whenUnfulfilled: AddClusterClaim" || return
  must "property policy" mkpolicy_sel "$n" pq "$n" "  - terms: [{matchLabels: {region: $n-q}, matchClusterPropertyExpressions: [{key: $NODECOUNT, operator: Ge, values: [\"50\"]}]}]
    count: 1
    whenUnfulfilled: AddClusterClaim" || return
  wait_for 300 "label expression: served, or held as NotMatching" ap13_ended "$n" pe
  wait_for 300 "property: served, or held as NotMatching" ap13_ended "$n" pq
  note "label expression: outcome" "$(claims_brief "$n" pe) | $(sched_msg "$n" pe)"
  note "property: outcome" "$(claims_brief "$n" pq) | $(sched_msg "$n" pq)"
  hold_for 60 "one cluster per policy, no second attempt" ap13_two
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
