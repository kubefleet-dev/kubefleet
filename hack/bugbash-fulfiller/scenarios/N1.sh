#!/usr/bin/env bash
source ./edge.sh
# N1: a claim is denied while the provider is still provisioning, then the policy is deleted.
# Correct: nothing is provisioned, the claim is kept as the record, and everything goes with the policy.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 120 "claim accepted" claim_cond "$n" pp Accepted True || return
  local u; u=$(claim_uid "$n" pp); deny claim-approver "$(claim_name "$n" pp)" >/dev/null || { fail "deny" ""; return; }
  hold_for 45 "the denied claim is kept" claim_uid_is "$n" pp "$u"
  live_is "$n" 0 >/dev/null && pass "no cluster" || fail "no cluster" "$(live "$n")"
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 240 "policy deleted: claim, policy and cluster are gone" all_gone "$n" pp "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
