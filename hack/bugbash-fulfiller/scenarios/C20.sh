#!/usr/bin/env bash
source ./adv.sh
# C20: an admin removes the default-class marker for a while (moving it, or by mistake), then puts
# it back. Correct: a policy already served is not disturbed, a new policy waits and says why, and
# gets its cluster once the marker is back.
DEF=cluster.kubefleet.dev/is-default-class
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  hub annotate $CPC "$n" $DEF=true --overwrite >/dev/null
  mkpolicy "$n" pa "" "$n-a" 1 >/dev/null
  wait_for 300 "first policy served through the default class" bindings_count_is "$n" pa 1 || return
  hub annotate $CPC "$n" $DEF- >/dev/null
  mkpolicy "$n" pb "" "$n-b" 1 >/dev/null
  hold_for 45 "without a default class the new policy issues no claim" claim_count_is "$n" pb 0
  sched_msg_has "$n" pb "default" >/dev/null && pass "the new policy says there is no default class" || fail "the new policy says there is no default class" "$(sched_msg "$n" pb)"
  bindings_count_is "$n" pa 1 >/dev/null && cond_is $PP "$n" pa Scheduled True >/dev/null && pass "the served policy is not disturbed" || fail "the served policy is not disturbed" "$(sched_msg "$n" pa)"
  hub annotate $CPC "$n" $DEF=true --overwrite >/dev/null
  wait_for 300 "marker back: the new policy gets its cluster" bindings_count_is "$n" pb 1
}
cleanup() { hub annotate $CPC "$(id)" cluster.kubefleet.dev/is-default-class- >/dev/null 2>&1; adv_cleanup "$(id)" "$(id)"; }
