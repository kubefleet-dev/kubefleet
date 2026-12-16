#!/usr/bin/env bash
source ./edge.sh
# N28: claims are deleted while the provider is down. Correct: once it is back, the old cluster goes and
# the policy gets exactly one new one.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 120 "cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local u m; u=$(claim_uid "$n" pp); m=$(live "$n"); prov_scale ref-neverjoin 0
  hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null; hold_for 30 "the claim waits for the provider" claim_uid_is "$n" pp "$u"
  prov_scale ref-neverjoin 1; wait_for 240 "old cluster gone" mc_gone "$m"; wait_for 180 "fresh claim, one cluster" fresh_and_one "$n" pp "$u" "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
