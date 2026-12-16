#!/usr/bin/env bash
source ./edge.sh
# N48: a policy whose claim no provider serves is deleted. Correct: claim and policy go at once.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $GHOST >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 90 "approved" claim_cond "$n" pp Approved True || return
  hub delete $PP pp -n "$n" --wait=false >/dev/null; wait_for 30 "claim and policy are gone" all_gone "$n" pp "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
