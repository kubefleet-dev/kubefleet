#!/usr/bin/env bash
source ./edge.sh
# N26: a cluster a claim just provisioned is tainted as soon as it is bound. Correct: no second cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 240 "bound to the provisioned cluster" bindings_count_is "$n" pp 1 || return
  taint "$(bound_clusters "$n" pp)"; hold_for 90 "no second cluster" clusters_count_is "$n" 1; no_claims "$n" >/dev/null && pass "no claim" || fail "no claim" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
