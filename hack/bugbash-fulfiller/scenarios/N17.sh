#!/usr/bin/env bash
source ./edge.sh
# N17: count All: the only cluster is bound and tainted. Correct: no claim.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; seed "$n-m1" "$n"; wait_for 120 "existing member joined" joined_clusters_is "$n" 1 || return
  mkpolicy "$n" pp "$n" "$n" All >/dev/null; wait_for 90 "bound" is_bound_to "$n" pp "$n-m1" || return
  taint "$n-m1"; hold_for 75 "no claim is issued" no_claims "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
