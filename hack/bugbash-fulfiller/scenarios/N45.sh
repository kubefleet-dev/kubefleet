#!/usr/bin/env bash
source ./edge.sh
# N45: acceptanceTimeout is shortened while a claim waits for a provider. Correct: the new value applies.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $GHOST $'  acceptanceTimeout: 30m' >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 90 "approved" claim_cond "$n" pp Approved True || return
  hub patch $CPC "$n" --type=merge -p '{"spec":{"acceptanceTimeout":"20s"}}' >/dev/null; wait_for 60 "expires as PendingTimeout" claim_cond_is "$n" pp Expired True PendingTimeout
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
