#!/usr/bin/env bash
source ./adv.sh
# C11: maintenance. An admin taints the only matching member (NoSchedule) for an hour of
# maintenance. Correct: the app stays where it is, and the fleet does not buy a replacement
# cluster because of a maintenance taint.
c11_extra() { hub get $MC -l region=west -o json | jq -r '.items[].metadata.name | select(.!="ful-west-1")'; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" west 1 >/dev/null
  wait_for 120 "policy bound to ful-west-1" is_bound_to "$n" pp ful-west-1 || return
  wait_for 180 "the ConfigMap is on ful-west-1" has_cm ful-west-1 "$n" || return
  hub patch $MC ful-west-1 --type=merge -p '{"spec":{"taints":[{"key":"maintenance","value":"true","effect":"NoSchedule"}]}}' >/dev/null || { fail "taint the member" "refused"; return; }
  hold_for 150 "the member stays bound during maintenance" is_bound_to "$n" pp ful-west-1
  has_cm ful-west-1 "$n" >/dev/null && pass "the ConfigMap is still on the member" || fail "the ConfigMap is still on the member" "gone"
  local extra; extra=$(c11_extra | tr '\n' ' ')
  [[ -z "$extra" ]] && pass "no replacement cluster was provisioned for a maintenance taint" || fail "no replacement cluster was provisioned for a maintenance taint" "$extra"
  note "claims during maintenance" "$(claims_brief "$n" pp)"
  note "Scheduled message during maintenance" "$(sched_msg "$n" pp)"
  hub patch $MC ful-west-1 --type=merge -p '{"spec":{"taints":null}}' >/dev/null
  wait_for 120 "taint removed: policy Scheduled=True" cond_is $PP "$n" pp Scheduled True
}
cleanup() {
  hub patch $MC ful-west-1 --type=merge -p '{"spec":{"taints":null}}' >/dev/null 2>&1
  adv_cleanup "$(id)" "$(id)"
  local m; for m in $(c11_extra); do hub delete $MC "$m" --ignore-not-found --wait=false >/dev/null 2>&1; done
  local s=$SECONDS; while [[ -n "$(c11_extra)" ]] && (( SECONDS - s < 240 )); do sleep 5; done
  mem ful-west-1 delete ns "$(id)" --ignore-not-found --wait=false >/dev/null 2>&1
}
