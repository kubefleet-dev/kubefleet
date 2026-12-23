#!/usr/bin/env bash
source ./adv.sh
# AH4: the member agent of the only matching cluster is down for 8 minutes (a node pool upgrade, a
# network blip). Correct: nothing is claimed while the
# cluster still counts as healthy (5 minutes without a heartbeat). After that one claim fills the gap,
# the silent cluster keeps its binding, and once it is back the policy ends on that cluster alone.
ah4_extra() { hub get $MC -o json | jq -r '.items[] | select(.metadata.labels.region=="west" and .metadata.name!="ful-west-1") | .metadata.name'; }
ah4_bounded() { is_bound_to "$1" pp ful-west-1 || return 1; local k; k=$(ah4_extra | grep -c .); (( k <= 1 )) || { echo "extra clusters: $k"; return 1; }; }
ah4_back() { bindings_count_is "$1" pp 1 && is_bound_to "$1" pp ful-west-1; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" west 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 180 "policy bound to the existing west cluster" bindings_count_is "$n" pp 1 || return
  claim_count_is "$n" pp 0 >/dev/null && pass "no claim while the selector is satisfied" || fail "no claim while the selector is satisfied" "$(claims_brief "$n" pp)"
  must "stop the member agent" mem ful-west-1 -n fleet-system scale deploy member-agent --replicas=0 || return
  hold_for 240 "first 4 minutes of the outage: no claim is issued" claim_count_is "$n" pp 0
  hold_for 240 "up to 8 minutes: at most one extra cluster, and ful-west-1 keeps its binding" ah4_bounded "$n"
  note "clusters with region=west besides ful-west-1" "$(ah4_extra | tr '\n' ' ')"
  note "Scheduled message while the agent is down" "$(sched_msg "$n" pp)"
  mem ful-west-1 -n fleet-system scale deploy member-agent --replicas=1 >/dev/null
  mem ful-west-1 -n fleet-system rollout status deploy/member-agent --timeout=300s >/dev/null 2>&1
  wait_for 300 "agent back: policy Synchronized again" cond_is $PP "$n" pp Synchronized True
  wait_for 240 "agent back: only ful-west-1 stays bound" ah4_back "$n"
  note "extra cluster left as a member (KubeFleet never removes a joined cluster)" "$(ah4_extra | tr '\n' ' ')"
  show "$n" pp
}
cleanup() {
  mem ful-west-1 -n fleet-system scale deploy member-agent --replicas=1 >/dev/null 2>&1
  adv_cleanup "$(id)" "$(id)"
  local m; for m in $(ah4_extra); do hub delete $MC "$m" --ignore-not-found --wait=false >/dev/null 2>&1; done
  local s=$SECONDS; while [[ -n "$(ah4_extra)" ]] && (( SECONDS - s < 240 )); do sleep 5; done
  until hub get $MC ful-west-1 -o json | jq -e 'any(.status.conditions[]?; .type=="Joined" and .status=="True")' >/dev/null 2>&1; do sleep 5; (( SECONDS - s > 600 )) && break; done
}
