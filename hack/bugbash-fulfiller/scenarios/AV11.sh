#!/usr/bin/env bash
source ./adv.sh
# AV11: a tenant who can write claim status rewrites the one field the admission policy does not cover,
# lastObservedMostRecentClusterCreationTimestamp, to a date in 2099. Correct: the claim is still served,
# with exactly one cluster.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "claim issued" claim_count_is "$n" pp 1 || return
  local c; c=$(claim_name "$n" pp)
  if hub --as claim-tenant patch $CC "$c" --subresource=status --type=merge -p '{"status":{"lastObservedMostRecentClusterCreationTimestamp":"2099-01-01T00:00:00Z"}}' >/dev/null 2>/tmp/$n.err; then note "tenant rewrites the field" "accepted"; else note "tenant rewrites the field" "refused: $(tail -c 200 /tmp/$n.err)"; fi
  sleep 10
  note "the field 10s later" "$(hub get $CC "$c" -o jsonpath='{.status.lastObservedMostRecentClusterCreationTimestamp}' 2>&1)"
  must "approve" approve claim-approver "$c" || return
  wait_for 300 "the claim is still served: the policy is bound" bindings_count_is "$n" pp 1
  hold_for 45 "exactly one cluster" clusters_count_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
