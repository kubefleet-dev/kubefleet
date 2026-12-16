#!/usr/bin/env bash
source ./adv.sh
# AV6: a tenant who can write only claim status adds the provider's finalizer to a claim no provider
# serves. Correct: refused. A user with update on claims can do it, and the finalizer counts as
# acceptance; what that does to the claim is recorded.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  acceptanceTimeout: 30s' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued and approved" claim_cond "$n" pp Approved True || return
  local c; c=$(claim_name "$n" pp)
  expect_fail "tenant cannot add the provider finalizer" "cannot patch resource .clusterclaims." hub --as claim-tenant patch $CC "$c" --type=merge -p "{\"metadata\":{\"finalizers\":[\"$FIN\"]}}"
  must "claim editor adds the finalizer" hub --as claim-editor patch $CC "$c" --type=merge -p "{\"metadata\":{\"finalizers\":[\"$FIN\"]}}" || return
  sleep 90
  note "claim 90s after a claim editor added the finalizer (acceptanceTimeout 30s)" "$(claims_brief "$n" pp)"
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
