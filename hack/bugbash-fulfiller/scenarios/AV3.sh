#!/usr/bin/env bash
source ./adv.sh
# AV3: a 33,000-character provisionedClusterName on a claim. Correct: refused at admission; failing
# that, the hub still expires the claim and keeps reconciling the policy.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  joinTimeout: 30s\n  acceptanceTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued and approved" claim_cond "$n" pp Approved True || return
  local c big; c=$(claim_name "$n" pp); big=$(printf 'a%.0s' $(seq 33000))
  if expect_fail "a 33,000-character cluster name is refused" "Too long" forge_completed claim-tenant "$c" "$big"; then return; fi
  wait_for 150 "the hub still expires the claim" claim_cond "$n" pp Expired True
  evidence "hub agent log: Too long" bash -c "kubectl --kubeconfig '$KC/$HUB' -n fleet-system logs deploy/hub-agent --since=5m | grep -i 'too long' | tail -5 | cut -c1-600"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
