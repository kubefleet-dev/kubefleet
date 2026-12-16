#!/usr/bin/env bash
source ./adv.sh
# C3: "I typed the region wrong". The selector is corrected while the cluster for the wrong region
# is registered but has not joined. Correct: the wrong cluster is cleaned up, one cluster for the
# right region is requested, and nothing for the wrong region is left.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n-wset" 1 >/dev/null
  wait_for 120 "cluster for the mistyped region registered" clusters_count_is "$n-wset" 1 || return
  local old; old=$(claim_uid "$n" pp)
  mkpolicy "$n" pp "$n" "$n-west" 1 >/dev/null
  wait_for 120 "a new claim replaces the old one" claim_uid_differs "$n" pp "$old"
  wait_for 300 "the cluster for the mistyped region is cleaned up" clusters_count_is "$n-wset" 0
  wait_for 120 "a cluster for the corrected region is registered" clusters_count_is "$n-west" 1
  hold_for 30 "exactly one claim" claim_count_is "$n" pp 1
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
