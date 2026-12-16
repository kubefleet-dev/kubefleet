#!/usr/bin/env bash
source ./adv.sh
# C9: a GitOps tool re-applies the unchanged policy every few seconds and stamps a sync annotation
# on it, while the claim is being provisioned. Correct: the claim is left alone.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "claim accepted by the provider" claim_cond "$n" pp Accepted True || return
  local uid; uid=$(claim_uid "$n" pp)
  local i; for i in $(seq 1 15); do
    mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
    hub annotate $PP pp -n "$n" "gitops/last-sync=$i" --overwrite >/dev/null
    hub label $PP pp -n "$n" "gitops/rev=r$i" --overwrite >/dev/null
    sleep 3
  done
  claim_uid_is "$n" pp "$uid" >/dev/null && pass "the same claim after 15 re-applies" || fail "the same claim after 15 re-applies" "$(claim_uid_is "$n" pp "$uid")"
  claim_cond "$n" pp Accepted True >/dev/null && pass "still accepted, not restarted" || fail "still accepted, not restarted" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
