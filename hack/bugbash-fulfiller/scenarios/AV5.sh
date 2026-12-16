#!/usr/bin/env bash
source ./adv.sh
# AV5: a fulfilled claim is re-pointed at a different cluster. Correct: refused.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fulfilled" claim_cond_is "$n" pp Completed True Fulfilled || return
  local c real; c=$(claim_name "$n" pp); real=$(hub get $CC "$c" -o jsonpath='{.status.provisionedClusterName}')
  if expect_fail "provisionedClusterName cannot change once the claim is fulfilled" "cannot be changed once set" hub --as claim-tenant patch $CC "$c" --subresource=status --type=merge -p '{"status":{"provisionedClusterName":"ful-east-1"}}'; then return; fi
  sleep 45
  note "after the re-point" "claim now: $(claims_brief "$n" pp); real cluster $real: $(hub get $MC "$real" -o name 2>&1 | tail -c 120)"
  hub get $MC "$real" >/dev/null 2>&1 && pass "the real cluster survives the re-point" || fail "the real cluster survives the re-point" "$real was deprovisioned"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
