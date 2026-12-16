#!/usr/bin/env bash
source ./adv.sh
# AP12: a selector that needs three new clusters, with the default limit of one claim at a time.
# Correct: exactly three clusters, one after the other, all bound; the provider is killed once
# mid-way and nothing is duplicated.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 3 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "first cluster bound" bindings_count_is "$n" pp 1 || return
  hub -n $FUL_NS delete pod -l app=ref --wait=false >/dev/null 2>&1
  max_claims_until 600 "$n" pp bindings_count_is "$n" pp 3
  bindings_count_is "$n" pp 3 >/dev/null && pass "all three clusters bound" || { fail "all three clusters bound" "$(bindings_count_is "$n" pp 3)"; return; }
  [[ "$MAX" == 1 ]] && pass "one claim at a time" || fail "one claim at a time" "max $MAX"
  hold_for 45 "exactly three clusters exist" clusters_count_is "$n" 3
  claim_count_is "$n" pp 0 >/dev/null && pass "no claim is left once the selector is satisfied" || note "claims left once satisfied" "$(claims_brief "$n" pp)"
  cond_is $PP "$n" pp Scheduled True >/dev/null && pass "policy reports Scheduled=True" || fail "policy reports Scheduled=True" "$(sched_msg "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
