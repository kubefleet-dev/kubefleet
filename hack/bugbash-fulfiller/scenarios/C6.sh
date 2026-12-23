#!/usr/bin/env bash
source ./adv.sh
# C6: "the approver is on vacation, so I added a cluster myself". A claim waits for approval; an
# admin labels an existing member so that it matches. Correct: the policy uses that member, the
# ConfigMap really lands on it, and the pending claim is withdrawn.
c6_class() { mkclass "$1" "$2" "  approvalMode: $3
  joinTimeout: 20m" >/dev/null; }
c6_policy() { mkpolicy_sel "$1" pp "$1" "  - terms: [{matchLabels: {bb-pool: $1}}]
    count: 1
    whenUnfulfilled: AddClusterClaim" >/dev/null; }
run() {
  local n; n=$(id); ns_setup "$n"
  c6_class "$n" "$REF" Manual || { fail "setup" "class"; return; }
  c6_policy "$n"
  wait_for 90 "claim waiting for approval" claim_count_is "$n" pp 1 || return
  hub label $MC ful-west-1 "bb-pool=$n" --overwrite >/dev/null
  wait_for 120 "policy bound to the member the admin labelled" is_bound_to "$n" pp ful-west-1
  wait_for 180 "the ConfigMap is on that member" has_cm ful-west-1 "$n"
  wait_for 90 "the pending claim is withdrawn" claim_count_is "$n" pp 0
  wait_for 60 "policy Scheduled=True" cond_is $PP "$n" pp Scheduled True
}
cleanup() { hub label $MC ful-west-1 bb-pool- >/dev/null 2>&1; adv_cleanup "$(id)" "$(id)"; rm_clusters_sel "bb-pool=$(id)" ful-west-1; mem ful-west-1 delete ns "$(id)" --ignore-not-found --wait=false >/dev/null 2>&1; }
