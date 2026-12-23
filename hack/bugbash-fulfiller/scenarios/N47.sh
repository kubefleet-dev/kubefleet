#!/usr/bin/env bash
source ./edge.sh
# N47: a class is switched from Hold to Retry while it holds a failed claim. Correct: the claim is retried.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $FAILPERM >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 90 "failed" claim_cond_is "$n" pp Completed False Failed || return
  local u; u=$(claim_uid "$n" pp); hold_for 20 "held" claim_uid_is "$n" pp "$u"; hub patch $CPC "$n" --type=merge -p '{"spec":{"failurePolicy":{"action":"Retry","retryAfter":"10s"}}}' >/dev/null
  wait_for 90 "retried" claim_uid_differs "$n" pp "$u"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
