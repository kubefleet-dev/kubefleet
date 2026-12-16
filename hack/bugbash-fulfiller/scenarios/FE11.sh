#!/usr/bin/env bash
# FE11: the provisioned cluster joins but cannot satisfy the selector (it asks for 1000 nodes). The claim
# expires as NotMatching and is held; the cluster stays a member in its own right and is not bound.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  joinTimeout: 40s
  failurePolicy: {action: Retry, retryAfter: 10s}" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy_sel "$n" pp "$n" "  - terms:
    - matchLabels: {region: $n}
      matchClusterPropertyExpressions: [{key: $NODECOUNT, operator: Ge, values: [\"1000\"]}]
    count: 1" >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fulfilled" claim_cond_is "$n" pp Completed True Fulfilled || return
  local uid; uid=$(claim_uid "$n" pp)
  wait_for 180 "claim expires as NotMatching" claim_cond_is "$n" pp Expired True NotMatching || return
  evidence "expired claim" claims_brief "$n" pp
  hold_for 40 "held even under failurePolicy.action: Retry (retryAfter 10s): same claim, exactly one cluster, still a member" bash -c "source $BB/scenarios/lib.sh; claim_uid_is $n pp $uid && clusters_count_is $n 1"
  bindings_count_is "$n" pp 0 >/dev/null && pass "the non-matching cluster is not bound" || fail "the non-matching cluster is not bound" "bindings exist"
  note "Scheduled message" "$(sched_msg "$n" pp)"
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
