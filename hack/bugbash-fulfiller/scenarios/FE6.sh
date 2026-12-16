#!/usr/bin/env bash
# FE6: no provider is running for the class (wrong provisionerName, or the provider is down). The approved
# claim expires as PendingTimeout after acceptanceTimeout and is held as the record.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" nobody.fulfiller.kubefleet.dev "  acceptanceTimeout: 20s" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 60 "claim issued and approved automatically" claim_cond_is "$n" pp Approved True AutomaticallyApproved || return
  local uid; uid=$(claim_uid "$n" pp)
  wait_for 120 "claim expires as PendingTimeout" claim_cond_is "$n" pp Expired True PendingTimeout || return
  hold_for 30 "expired claim is held (same claim, no re-issue under the default Hold)" claim_uid_is "$n" pp "$uid"
  note "Scheduled message" "$(sched_msg "$n" pp)"
  wait_for 30 "ClusterClaimExpired event" event_seen "$n" ClusterClaimExpired
  wait_for 30 "ClusterClaimHeld event" event_seen "$n" ClusterClaimHeld
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
