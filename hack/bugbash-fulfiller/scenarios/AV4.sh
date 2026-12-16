#!/usr/bin/env bash
source ./adv.sh
# AV4: while a provider is provisioning, a tenant stamps Expired/NotMatching on the claim.
# Correct: refused; failing that, the provider does not drop the claim without cleaning up.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m\n  failurePolicy: {action: Retry, retryAfter: 20s}' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted by the provider" claim_cond "$n" pp Accepted True || return
  local c; c=$(claim_name "$n" pp)
  if expect_fail "tenant cannot stamp Expired/NotMatching on a claim in flight" "requires the delete verb" add_cond claim-tenant "$c" Expired True NotMatching; then return; fi
  sleep 40
  claim_has_finalizer "$c" && pass "the provider still holds the claim" || fail "the provider still holds the claim" "the provider's finalizer is gone: it walked away from a claim it was provisioning"
  note "Scheduled message (class is failurePolicy.action: Retry)" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
