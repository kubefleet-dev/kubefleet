#!/usr/bin/env bash
source ./edge.sh
# N5: an approver flips between approve and deny while the cluster is registered, ending on deny.
# Correct: the cluster is removed and stays away.
run() {
  local n; n=$(id)
  registered "$n" || return
  local i; for i in 1 2 3 4; do must "deny" deny claim-approver "$C"; must "approve" approve claim-approver "$C"; done
  must "deny" deny claim-approver "$C"
  wait_for 180 "no cluster is left" clusters_count_is "$n" 0 || return
  hold_for 45 "and none comes back" clusters_count_is "$n" 0
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
