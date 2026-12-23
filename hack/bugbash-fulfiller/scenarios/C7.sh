#!/usr/bin/env bash
source ./adv.sh
# C7: same as C6, but the claim is already being served: the provider registered a cluster that has
# not joined yet when the admin labels an existing member. Correct: the policy uses the member, the
# claim is withdrawn, and the half-provisioned cluster is cleaned up, not left to bill.
source ./C6.sh
run() {
  local n; n=$(id); ns_setup "$n"
  c6_class "$n" $NEVERJOIN Automatic || { fail "setup" "class"; return; }
  c6_policy "$n"
  wait_for 120 "provider registered a cluster that has not joined" clusters_sel_count_is "bb-pool=$n" 1 || return
  hub label $MC ful-west-1 "bb-pool=$n" --overwrite >/dev/null
  wait_for 120 "policy bound to the member the admin labelled" is_bound_to "$n" pp ful-west-1
  wait_for 90 "the claim is withdrawn" claim_count_is "$n" pp 0
  wait_for 300 "the half-provisioned cluster is cleaned up" clusters_sel_count_is "bb-pool=$n" 1
  [[ "$(clusters_sel "bb-pool=$n")" == ful-west-1 ]] && pass "only the real member carries the label" || fail "only the real member carries the label" "$(clusters_sel "bb-pool=$n" | tr '\n' ' ')"
}
