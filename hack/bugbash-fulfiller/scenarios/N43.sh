#!/usr/bin/env bash
source ./edge.sh
# N43: an admin edits a claim's spec. Correct: terms, class and policy reference are all refused.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "claim issued" claim_count_is "$n" pp 1 || return; local c; c=$(claim_name "$n" pp)
  expect_fail "terms are immutable" "field is immutable" hub patch $CC "$c" --type=merge -p '{"spec":{"clusterSelectorTerms":[{"matchLabels":{"region":"x"}}]}}'
  expect_fail "terms cannot be removed" "cannot be added or removed" hub patch $CC "$c" --type=merge -p '{"spec":{"clusterSelectorTerms":null}}'
  expect_fail "class is immutable" "field is immutable" hub patch $CC "$c" --type=merge -p '{"spec":{"clusterProviderClassName":"x"}}'
  expect_fail "policy reference is immutable" "field is immutable" hub patch $CC "$c" --type=merge -p '{"spec":{"placementPolicyRef":{"name":"x"}}}'
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
