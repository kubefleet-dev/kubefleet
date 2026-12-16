#!/usr/bin/env bash
source ./adv.sh
# AV9: provisionerName is immutable, so an admin deletes the class to re-create it under the same
# name with another provisioner, while a claim of it is being provisioned. Correct: the class stays,
# terminating, as long as the first provider holds the claim, re-creating it is refused, and the class
# goes once the claim is released.
av9_held() {
  hub get $CPC "$1" -o json | jq -e --arg p "$TRANSIENT" '.metadata.deletionTimestamp!=null and .spec.provisionerName==$p' >/dev/null || { echo "the class is gone or changed"; return 1; }
  claim_uid_is "$1" pp "$2" && claim_has_no_cond "$1" pp Completed
}
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted by the first provider" claim_cond "$n" pp Accepted True || return
  local uid; uid=$(claim_uid "$n" pp)
  must "delete the class" hub delete $CPC "$n" --wait=false || return
  expect_fail "re-creating the class with another provisioner is refused" "immutable" mkclass "$n" "$REF"
  hold_for 60 "the class keeps its provisioner, and the first provider keeps the claim" av9_held "$n" "$uid"
  must "delete the policy" hub delete $PP pp -n "$n" --wait=false || return
  wait_for 240 "claim released: the class is gone" gone "$HUB" $CPC "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
