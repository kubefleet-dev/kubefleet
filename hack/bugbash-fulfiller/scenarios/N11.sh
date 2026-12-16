#!/usr/bin/env bash
source ./edge.sh
# N11: a claim is denied and the admin then adds a matching cluster. Correct: the policy uses it and the
# denied record is withdrawn.
run() {
  local n; n=$(id)
  registered "$n" || return
  must "deny" deny claim-approver "$C"; wait_for 180 "the cluster is removed" mc_gone "$M" || return
  seed "$n-m1" "$n"
  wait_for 150 "policy bound to the added member" is_bound_to "$n" pp "$n-m1"
  wait_for 90 "the denied claim is withdrawn" no_claims "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
