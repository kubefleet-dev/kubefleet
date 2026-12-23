#!/usr/bin/env bash
source ./adv.sh
# AP4: the class is deleted while a provider holds its claim, then the policy is deleted.
# Correct: the claim, the policy and the class go away.
ap4_gone() { total_claims_is "$1" 0 && gone "$HUB" $PP pp "$1" && gone "$HUB" $CPC "$1"; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted by the provider" claim_cond "$n" pp Accepted True || return
  must "delete the class" hub delete $CPC "$n" --wait=false || return
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 240 "class and policy deleted: claim, policy and class are gone" ap4_gone "$n"
  evidence "provider log" bash -c "kubectl --kubeconfig '$KC/$HUB' -n $FUL_NS logs deploy/ref-transient --since=5m | tail -15 | cut -c1-400"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
