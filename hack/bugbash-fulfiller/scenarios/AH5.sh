#!/usr/bin/env bash
source ./adv.sh
# AH5: an admin flips a class from Manual to Automatic while four claims wait for approval, on a hub
# with a fleet-wide limit of 2. Correct: exactly 2 claims are approved.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  approvalMode: Manual\n  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  local p; for p in p1 p2 p3 p4; do mkpolicy "$n" "$p" "$n" "$n-$p" 1 >/dev/null; done
  wait_for 120 "four unapproved claims are outstanding" total_claims_is "$n" 4 || return
  hub patch $CPC "$n" --type=merge -p '{"spec":{"approvalMode":"Automatic"}}' >/dev/null || { fail "flip class to Automatic" "patch refused"; return; }
  sleep 45
  local a; a=$(approved_in_ns "$n")
  [[ "$a" == 2 ]] && pass "after the flip exactly 2 claims are approved (fleet-wide limit 2)" "approved=$a" || fail "after the flip exactly 2 claims are approved (fleet-wide limit 2)" "approved=$a of $(ns_claims "$n" | jq length)"
  evidence "claims after the flip" bash -c "kubectl --kubeconfig '$KC/$HUB' get $CC -o json | jq -c '.items[] | {name:.metadata.name, conds:[.status.conditions[]?|{type,status,reason}]}'"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
