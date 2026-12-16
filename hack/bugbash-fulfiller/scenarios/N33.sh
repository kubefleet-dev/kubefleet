#!/usr/bin/env bash
source ./edge.sh
# N33: the claim and its policy are deleted at the same moment. Correct: claim, policy and cluster go.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null & 
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 240 "policy deleted: claim, policy and cluster are gone" all_gone "$n" pp "$n"
  hold_for 30 "no claim comes back" no_claims "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
