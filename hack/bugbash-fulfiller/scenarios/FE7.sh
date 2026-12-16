#!/usr/bin/env bash
# FE7: the provider fails the claim for good. Under Hold (default) the failed claim stays as the record and
# nothing is retried; editing the policy's selector replaces it with a fresh claim. An admin deleting the
# held claim by hand also gets a fresh one.
fe7_terms_region() { claims "$1" pp | jq -e --arg r "$2" 'length==1 and .[0].spec.clusterSelectorTerms[0].matchLabels.region==$r' >/dev/null || { echo "claims: $(claims_brief "$1" pp)"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" failperm.fulfiller.kubefleet.dev >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fails: Completed=False/Failed" claim_cond_is "$n" pp Completed False Failed || return
  local uid; uid=$(claim_uid "$n" pp)
  hold_for 30 "failed claim is held, not retried" claim_uid_is "$n" pp "$uid"
  note "Scheduled message" "$(sched_msg "$n" pp)"
  evidence "failed claim" claims_brief "$n" pp
  hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null
  wait_for 120 "admin deletes the held claim: a fresh claim is issued" claim_uid_differs "$n" pp "$uid" || return
  uid=$(claim_uid "$n" pp)
  mkpolicy "$n" pp "$n" "$n-b" 1 >/dev/null
  wait_for 120 "selector edited: the old claim is replaced by one for the new terms" fe7_terms_region "$n" "$n-b"
  claim_uid_differs "$n" pp "$uid" >/dev/null && pass "the replacement is a new claim object" || fail "the replacement is a new claim object" "same uid"
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
