#!/usr/bin/env bash
source ./edge.sh
# N49: a tenant deletes the namespace while a cluster is registered for it. Correct: namespace, claim and cluster go.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  hub delete ns "$n" --wait=false >/dev/null; n49() { gone "$HUB" ns "$1" && no_claims "$1" && clusters_count_is "$1" 0; }; wait_for 300 "namespace, claim and cluster are gone" n49 "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
