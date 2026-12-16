#!/usr/bin/env bash
source ./edge.sh
# N6: a fulfilled claim of a Retry class is denied. Correct: cluster removed, and the denial is never retried.
run() {
  local n; n=$(id)
  registered "$n" $'  joinTimeout: 20m\n  failurePolicy: {action: Retry, retryAfter: 10s}' || return
  local u; u=$(claim_uid "$n" pp); must "deny" deny claim-approver "$C"
  wait_for 180 "the cluster is removed" mc_gone "$M"
  hold_for 60 "the denied claim is not re-issued" claim_uid_is "$n" pp "$u"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
