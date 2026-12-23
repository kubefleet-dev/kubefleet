#!/usr/bin/env bash
# FE4: who may approve. Tenant and approver can both write clusterclaims/status; only the approver holds
# the approve verb. The tenant is refused for approve and for deny; the approver succeeds.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "a claim is issued" claim_count_is "$n" pp 1 || return
  local c; c=$(claim_name "$n" pp)
  expect_fail "tenant cannot approve" "requires the approve verb" approve claim-tenant "$c"
  expect_fail "tenant cannot deny" "requires the approve verb" deny claim-tenant "$c"
  hold_for 15 "claim untouched after the refused writes" claim_has_no_cond "$n" pp Approved
  if hub --as claim-tenant annotate $CC "$c" bugbash/touched=1 >/dev/null 2>/tmp/$n.err; then note "tenant metadata write" "allowed"; else note "tenant metadata write" "refused: $(tail -c 200 /tmp/$n.err)"; fi
  approve claim-approver "$c" >/dev/null 2>/tmp/$n.err && pass "approver can approve" || { fail "approver can approve" "$(cat /tmp/$n.err)"; return; }
  wait_for 300 "cluster bound after approval" bindings_count_is "$n" pp 1
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
