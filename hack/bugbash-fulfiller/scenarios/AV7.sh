#!/usr/bin/env bash
source ./adv.sh
# AV7: a tenant marks a claim nobody approved as accepted and fulfilled by an existing cluster.
# Correct: refused; a tenant cannot complete a claim.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $GHOST $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "an unapproved claim is outstanding" claim_count_is "$n" pp 1 || return
  local c now; c=$(claim_name "$n" pp); now=$(date -u +%FT%TZ)
  if expect_fail "tenant cannot complete an unapproved claim" "requires the update verb" hub --as claim-tenant patch $CC "$c" --subresource=status --type=merge \
      -p "{\"status\":{\"provisionedClusterName\":\"ful-east-1\",\"conditions\":[{\"type\":\"Accepted\",\"status\":\"True\",\"reason\":\"Accepted\",\"message\":\"forged\",\"lastTransitionTime\":\"$now\"},{\"type\":\"Completed\",\"status\":\"True\",\"reason\":\"Fulfilled\",\"message\":\"forged\",\"lastTransitionTime\":\"$now\"}]}}"; then return; fi
  sleep 30
  note "what the hub made of it" "claims: $(claims_brief "$n" pp) | Scheduled: $(sched_msg "$n" pp) | bound: $(bound_clusters "$n" pp | tr '\n' ' ')"
  bindings_count_is "$n" pp 0 >/dev/null && pass "nothing is bound on the strength of the forged claim" || fail "nothing is bound on the strength of the forged claim" "$(bound_clusters "$n" pp | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
