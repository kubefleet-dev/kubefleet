#!/usr/bin/env bash
source ./edge.sh
# N12: a claim is denied before anybody approved it, then approved after all.
# Correct: nothing happens while denied; the approval gets the cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "claim issued" claim_count_is "$n" pp 1 || return
  local c; c=$(claim_name "$n" pp); must "deny" deny claim-approver "$c"
  hold_for 30 "no cluster while denied" clusters_count_is "$n" 0
  must "approve" approve claim-approver "$c"
  wait_for 240 "approved after all: bound to one cluster" bindings_count_is "$n" pp 1
  live_is "$n" 1 >/dev/null && pass "exactly one cluster" || fail "exactly one cluster" "$(live "$n" | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
