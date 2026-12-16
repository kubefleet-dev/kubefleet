#!/usr/bin/env bash
# FE10: the provider registers the cluster but its member agent never comes up. The claim expires as
# JoinTimeout, the provider deprovisions the never-joined cluster, and the record is held.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" neverjoin.fulfiller.kubefleet.dev "  joinTimeout: 20s" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fulfilled: cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local uid; uid=$(claim_uid "$n" pp)
  wait_for 120 "claim expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout || return
  wait_for 300 "the never-joined cluster is deprovisioned" clusters_count_is "$n" 0
  hold_for 20 "the record is held" claim_uid_is "$n" pp "$uid"
  bindings_count_is "$n" pp 0 >/dev/null && pass "nothing was bound" || fail "nothing was bound" "bindings exist"
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
