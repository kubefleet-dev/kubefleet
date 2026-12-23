#!/usr/bin/env bash
source ./edge.sh
# C17: a confused admin runs "kubectl delete clusterclaims --all" while two teams' clusters are
# registered but have not joined. Correct: the fleet recovers on its own with one cluster per team
# and no orphaned cluster.
c17_settled() { clusters_count_is "$1-p1" 1 && clusters_count_is "$1-p2" 1 && total_claims_is "$1" 2; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" p1 "$n" "$n-p1" 1 >/dev/null; mkpolicy "$n" p2 "$n" "$n-p2" 1 >/dev/null
  wait_for 180 "both teams' clusters registered" c17_settled "$n" || return
  local u1 u2 before; u1=$(claim_uid "$n" p1); u2=$(claim_uid "$n" p2); before="$(live "$n-p1") $(live "$n-p2")"
  hub delete $CC --all --wait=false >/dev/null
  # Until the old clusters are gone, they satisfy a plain count: wait for them and for new claims.
  wait_for 300 "the clusters of the deleted claims were cleaned up" mc_gone $before
  wait_for 240 "team 1 has a fresh claim and one cluster" fresh_and_one "$n" p1 "$u1" "$n-p1"
  wait_for 240 "team 2 has a fresh claim and one cluster" fresh_and_one "$n" p2 "$u2" "$n-p2"
  hold_for 150 "stays at one cluster per team" c17_settled "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
