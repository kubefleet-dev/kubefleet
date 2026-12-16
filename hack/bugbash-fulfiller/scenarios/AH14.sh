#!/usr/bin/env bash
source ./adv.sh
# AH14: two policies ask for the same kind of cluster at the same time. Correct: both end up bound,
# no claim stays in flight, and no provisioned cluster is left without a use.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" p1 "$n" "$n" 1 >/dev/null; mkpolicy "$n" p2 "$n" "$n" 1 >/dev/null
  wait_for 300 "first policy bound" bindings_count_is "$n" p1 1
  wait_for 300 "second policy bound" bindings_count_is "$n" p2 1
  wait_for 60 "no claim stays in flight" total_claims_is "$n" 0
  sleep 45
  local total; total=$(hub get $MC -l "region=$n" -o name | wc -l | tr -d ' ')
  local used; used=$( (bound_clusters "$n" p1; bound_clusters "$n" p2) | sort -u | wc -l | tr -d ' ')
  note "clusters provisioned / clusters in use" "$total / $used"
  [[ "$total" == "$used" ]] && pass "every provisioned cluster is in use" || fail "every provisioned cluster is in use" "$total provisioned, $used bound"
  note "claims left" "$(ns_claims "$n" | jq -c '[.[] | {name:.metadata.name, conds:[.status.conditions[]?|{type,status,reason}]}]')"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
