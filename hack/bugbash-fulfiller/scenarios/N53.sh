#!/usr/bin/env bash
source ./edge.sh
# N53: the claim expires as JoinTimeout while its provider is down, and the cluster joins before the
# provider is back. Correct: the late cluster is bound and kept, and the expired record is withdrawn.
n53_kept() { mc_there "$2" && is_bound_to "$1" pp "$2"; }
run() {
  local n; n=$(id)
  registered "$n" $'  joinTimeout: 120s' || return
  prov_scale ref-neverjoin 0 || return
  wait_for 180 "the claim expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout || return
  must "the cluster joins late" hub label $MC "$M" kubefleet.dev/simulated-join=true || return
  wait_for 120 "the late cluster is bound" is_bound_to "$n" pp "$M"
  prov_scale ref-neverjoin 1 || return
  wait_for 120 "the record is withdrawn" no_claims "$n"
  hold_for 60 "the cluster is kept and stays bound" n53_kept "$n" "$M"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
