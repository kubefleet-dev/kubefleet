#!/usr/bin/env bash
source ./edge.sh
# N56: count All and no cluster matches. Correct: one claim, one cluster, and then no more.
n56_one() { live_is "$1" 1 && no_claims "$1"; }
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  must "create the policy" mkpolicy "$n" pp "$n" "$n" All || return
  wait_for 300 "one cluster is bound" bindings_count_is "$n" pp 1 || return
  wait_for 60 "no claim left" no_claims "$n"
  hold_for 60 "it stays at one cluster and no claim" n56_one "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
