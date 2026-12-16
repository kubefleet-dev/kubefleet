#!/usr/bin/env bash
source ./edge.sh
# N34: a claim is deleted the moment it appears. Correct: the policy still ends on exactly one cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  local s=$SECONDS c=""; until c=$(claim_name "$n" pp); [[ -n "$c" ]] || (( SECONDS - s > 30 )); do :; done
  [[ -n "$c" ]] || { fail "setup" "no claim appeared"; return; }
  hub delete $CC "$c" --ignore-not-found --wait=false >/dev/null 2>&1
  wait_for 300 "bound" bindings_count_is "$n" pp 1 || return; hold_for 60 "exactly one live cluster" live_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
