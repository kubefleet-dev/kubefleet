#!/usr/bin/env bash
source ./edge.sh
# N44: bad edits to a class. Correct: another provisioner, zero or negative timers and unknown modes are refused.
run() {
  local n; n=$(id)
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  expect_fail "another provisioner" "immutable" hub patch $CPC "$n" --type=merge -p '{"spec":{"provisionerName":"x"}}'
  expect_fail "a zero joinTimeout" "positive duration" hub patch $CPC "$n" --type=merge -p '{"spec":{"joinTimeout":"0s"}}'
  expect_fail "a negative acceptanceTimeout" "positive duration" hub patch $CPC "$n" --type=merge -p '{"spec":{"acceptanceTimeout":"-5m"}}'
  expect_fail "a provisioningTimeout that is not a duration" "positive duration" hub patch $CPC "$n" --type=merge -p '{"spec":{"provisioningTimeout":"soon"}}'
  expect_fail "an unknown approval mode" "Unsupported value" hub patch $CPC "$n" --type=merge -p '{"spec":{"approvalMode":"Maybe"}}'
  expect_fail "an unknown failure action" "Unsupported value" hub patch $CPC "$n" --type=merge -p '{"spec":{"failurePolicy":{"action":"Panic"}}}'
  expect_fail "a zero retryAfter" "positive duration" hub patch $CPC "$n" --type=merge -p '{"spec":{"failurePolicy":{"retryAfter":"0s"}}}'
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
