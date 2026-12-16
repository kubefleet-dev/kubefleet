#!/usr/bin/env bash
source ./edge.sh
# N31: a held, failed claim is deleted. Correct: one fresh attempt, which fails and is held again.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $FAILPERM >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 120 "failed" claim_cond_is "$n" pp Completed False Failed || return; local u; u=$(claim_uid "$n" pp); hub delete $CC --all --wait=false >/dev/null
  wait_for 90 "fresh claim" claim_uid_differs "$n" pp "$u" || return; wait_for 90 "failed again" claim_cond_is "$n" pp Completed False Failed
  u=$(claim_uid "$n" pp); hold_for 45 "and held" claim_uid_is "$n" pp "$u"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
