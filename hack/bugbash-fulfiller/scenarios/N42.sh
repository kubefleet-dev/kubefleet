#!/usr/bin/env bash
source ./edge.sh
# N42: a policy waiting for approval moves to another class. Correct: the claim is replaced by one of the new class and served.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null; mkclass "$n-2" "$REF" >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "claim waits" claim_count_is "$n" pp 1 || return; mkpolicy "$n" pp "$n-2" "$n" 1 >/dev/null
  wait_for 240 "served by the new class" bindings_count_is "$n" pp 1; hold_for 30 "one cluster" clusters_count_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
