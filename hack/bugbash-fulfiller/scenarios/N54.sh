#!/usr/bin/env bash
source ./edge.sh
# N54: a new cluster is tainted before it is bound, so the claim expires; then the taint is removed.
# Correct: it expires as NotMatching and the message names the taints; afterwards the cluster is bound and
# the record is withdrawn.
run() {
  local n; n=$(id)
  registered "$n" $'  joinTimeout: 90s' || return
  taint "$M" || return
  must "the cluster joins" hub label $MC "$M" kubefleet.dev/simulated-join=true || return
  wait_for 180 "the claim expires as NotMatching" claim_cond_is "$n" pp Expired True NotMatching || return
  n54_why() { claims "$1" pp | jq -e 'any(.[0].status.conditions[]?; .type=="Expired" and (.message|test("taint")))' >/dev/null || { echo "claims: $(claims_brief "$1" pp)"; return 1; }; }
  wait_for 10 "the message names the taints" n54_why "$n"
  untaint "$M" || return
  wait_for 120 "untainted: the cluster is bound" is_bound_to "$n" pp "$M"
  wait_for 60 "the record is withdrawn" no_claims "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
