#!/usr/bin/env bash
source ./adv.sh
# C1: "traffic doubled, give me more clusters". A policy serving one provisioned cluster is scaled
# from 1 to 3. Correct: the cluster already in use stays in use, two more arrive, nothing extra.
c1_done() { bindings_count_is "$1" pp 3 && joined_clusters_is "$1" 3; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 300 "first cluster provisioned and bound" bindings_count_is "$n" pp 1 || return
  local first; first=$(bound_clusters "$n" pp | head -1)
  mkpolicy "$n" pp "$n" "$n" 3 >/dev/null
  wait_for 420 "scaled to 3: three clusters bound" c1_done "$n"
  is_bound_to "$n" pp "$first" >/dev/null && pass "the first cluster is still in use" || fail "the first cluster is still in use" "$(is_bound_to "$n" pp "$first")"
  wait_for 90 "no claim left" claim_count_is "$n" pp 0
  hold_for 45 "exactly three clusters, no more" clusters_count_is "$n" 3
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
