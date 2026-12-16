#!/usr/bin/env bash
source ./edge.sh
# N3: a claim is denied after its cluster joined (but does not match, so the claim still stands).
# Correct: the joined cluster is kept.
run() {
  local n; n=$(id)
  registered "$n" || return
  hub label $MC "$M" "region=$n-x" kubefleet.dev/simulated-join=true --overwrite >/dev/null
  wait_for 120 "the cluster joined" joined_clusters_is "$n-x" 1 || return
  deny claim-approver "$C" >/dev/null || { fail "deny" ""; return; }
  hold_for 75 "the joined cluster is kept" mc_there "$M"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
