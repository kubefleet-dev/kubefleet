#!/usr/bin/env bash
source ./adv.sh
# C2: "peak is over, scale back". A policy on three provisioned clusters is scaled to 1.
# Correct: one binding remains, and it is the oldest cluster; what happens to the other two
# clusters (and their cost) is recorded.
c2_done() { bindings_count_is "$1" pp 3 && joined_clusters_is "$1" 3; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 300 "first cluster bound" bindings_count_is "$n" pp 1 || return
  local first; first=$(bound_clusters "$n" pp | head -1)
  mkpolicy "$n" pp "$n" "$n" 3 >/dev/null
  wait_for 420 "three clusters bound" c2_done "$n" || return
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 180 "scaled to 1: one binding left" bindings_count_is "$n" pp 1
  is_bound_to "$n" pp "$first" >/dev/null && pass "the oldest cluster is the one kept" || fail "the oldest cluster is the one kept" "$(is_bound_to "$n" pp "$first")"
  hold_for 30 "no claim is issued by a scale-down" claim_count_is "$n" pp 0
  sleep 60
  note "provisioned clusters still registered 1 minute after the scale-down" "$(clusters_sel "region=$n" | grep -c .) of 3"
  note "Scheduled message" "$(sched_msg "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
