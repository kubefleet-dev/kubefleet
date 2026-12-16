#!/usr/bin/env bash
# F1: Automatic class, one selector asking for 2 clusters nobody has. Expect two claims served one at a
# time, two MemberClusters registered with the selector's label and joined, two bindings, no claim left.
f1_done() { bindings_count_is "$1" pp 2 && joined_clusters_is "$1" 2; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 2 >/dev/null || { fail "setup" "policy"; return; }
  max_claims_until 300 "$n" pp f1_done "$n"
  f1_done "$n" >/dev/null && pass "two clusters provisioned, joined and bound" || { fail "two clusters provisioned, joined and bound" "$(f1_done "$n")"; return; }
  [[ "$MAX" == 1 ]] && pass "one claim at a time" || fail "one claim at a time" "max $MAX"
  wait_for 90 "no claim left once the selector is satisfied" claim_count_is "$n" pp 0
  wait_for 90 "policy Scheduled=True" cond_is $PP "$n" pp Scheduled True
  show "$n" pp
  evidence "clusters" hub get $MC -l "region=$n" --show-labels
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
