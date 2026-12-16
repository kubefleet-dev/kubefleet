#!/usr/bin/env bash
source ./edge.sh
# N8: the provider is down when a fulfilled claim is denied. Correct: the cluster is removed once it is back.
run() {
  local n; n=$(id)
  registered "$n" || return
  prov_scale ref-neverjoin 0; must "deny" deny claim-approver "$C"; sleep 10
  mc_there "$M" >/dev/null && pass "the cluster waits for the provider" || fail "the cluster waits for the provider" "gone"
  prov_scale ref-neverjoin 1
  wait_for 180 "provider back: the cluster is removed" mc_gone "$M"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
