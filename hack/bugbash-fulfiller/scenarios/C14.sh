#!/usr/bin/env bash
source ./adv.sh
# C14: a policy is moved from the "dev" class (automatic) to the "prod" class (manual approval)
# while the dev provider's cluster is registered but has not joined. Correct: the dev cluster is
# cleaned up, the prod claim waits for approval, and after approval there is exactly one cluster.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-dev" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkclass "$n-prod" "$REF" $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n-dev" "$n" 1 >/dev/null
  wait_for 120 "dev provider registered a cluster" clusters_count_is "$n" 1 || return
  local old; old=$(claim_uid "$n" pp)
  mkpolicy "$n" pp "$n-prod" "$n" 1 >/dev/null
  wait_for 120 "a new claim replaces the dev claim" claim_uid_differs "$n" pp "$old"
  claim_has_no_cond "$n" pp Approved >/dev/null && pass "the prod claim waits for approval" || fail "the prod claim waits for approval" "$(claims_brief "$n" pp)"
  wait_for 300 "the dev cluster is cleaned up" clusters_count_is "$n" 0
  approve claim-approver "$(claim_name "$n" pp)" >/dev/null || { fail "approver approves" "refused"; return; }
  wait_for 300 "approved: bound to one cluster" bindings_count_is "$n" pp 1
  hold_for 30 "exactly one cluster" clusters_count_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)-dev" "$(id)-prod"; }
