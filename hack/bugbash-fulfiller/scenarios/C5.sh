#!/usr/bin/env bash
source ./adv.sh
# C5: two teams want the same kind of cluster, one after the other. Team A's policy provisions a
# cluster; team B then asks for the same selector from another namespace. Correct: B is served by
# the cluster that already exists; no second cluster is bought.
run() {
  local n; n=$(id); ns_setup "$n"; ns_setup "$n-b"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 300 "team A: cluster provisioned and bound" bindings_count_is "$n" pp 1 || return
  local m; m=$(bound_clusters "$n" pp | head -1)
  mkpolicy "$n-b" pp "$n" "$n" 1 >/dev/null
  wait_for 120 "team B: bound" bindings_count_is "$n-b" pp 1
  is_bound_to "$n-b" pp "$m" >/dev/null && pass "team B uses team A's cluster" || fail "team B uses team A's cluster" "$(is_bound_to "$n-b" pp "$m")"
  hold_for 45 "no second cluster is provisioned" clusters_count_is "$n" 1
  total_claims_is "$n-b" 0 >/dev/null && pass "team B issued no claim" || fail "team B issued no claim" "$(total_claims_is "$n-b" 0)"
}
cleanup() { ful_cleanup "$(id)-b"; adv_cleanup "$(id)" "$(id)"; }
