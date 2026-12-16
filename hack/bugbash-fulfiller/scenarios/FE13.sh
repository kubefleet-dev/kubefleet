#!/usr/bin/env bash
# FE13: an admin deletes the class while a claim of it is outstanding (the API doc says not to). The claim
# is kept, not torn down; the policy says what is wrong; re-creating the class lets it finish.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "a claim is issued" claim_count_is "$n" pp 1 || return
  local c uid; c=$(claim_name "$n" pp); uid=$(claim_uid "$n" pp)
  hub delete $CPC "$n" --wait=true --timeout=60s >/dev/null 2>&1 && pass "class deleted while its claim is outstanding (nothing blocks the delete)" || { fail "class deleted while its claim is outstanding (nothing blocks the delete)" "not gone after 60s"; return; }
  hold_for 30 "the outstanding claim is kept while the class is gone" claim_uid_is "$n" pp "$uid"
  wait_for 30 "the status says the class does not exist" sched_msg_has "$n" pp "does not exist"
  if approve claim-approver "$c" >/dev/null 2>/tmp/$n.err; then note "approving a claim whose class is gone" "accepted"; else note "approving a claim whose class is gone" "refused: $(tail -c 200 /tmp/$n.err)"; fi
  hold_for 20 "no provider acts while the class is gone" claim_has_no_cond "$n" pp Accepted
  mkclass "$n" "$REF" "  approvalMode: Manual" >/dev/null
  claim_has_no_cond "$n" pp Approved >/dev/null && approve claim-approver "$c" >/dev/null 2>&1
  wait_for 300 "class re-created: the same policy gets its cluster" bindings_count_is "$n" pp 1
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
