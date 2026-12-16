#!/usr/bin/env bash
source ./adv.sh
# C16: an approver double-clicks: approve, deny, approve, deny ... five times in a row, ending on
# approve. Correct: the policy ends bound to exactly one cluster.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "claim waiting for approval" claim_count_is "$n" pp 1 || return
  local c i errs=0; c=$(claim_name "$n" pp)
  for i in 1 2 3 4 5; do
    approve claim-approver "$c" >/dev/null 2>&1 || errs=$((errs+1))
    deny claim-approver "$c" >/dev/null 2>&1 || errs=$((errs+1))
  done
  approve claim-approver "$c" >/dev/null 2>/tmp/$n.err || note "final approve" "refused: $(tail -c 250 /tmp/$n.err)"
  note "approve/deny writes refused along the way" "$errs of 10"
  wait_for 300 "ends bound to one cluster" bindings_count_is "$n" pp 1
  sleep 45
  local k; k=$(clusters_sel "region=$n" | grep -c .)
  (( k == 1 )) && pass "exactly one cluster" || fail "exactly one cluster" "$k clusters: $(clusters_sel "region=$n" | tr '\n' ' ')"
  note "claims at the end" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
