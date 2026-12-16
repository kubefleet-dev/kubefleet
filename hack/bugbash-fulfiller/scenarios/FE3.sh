#!/usr/bin/env bash
source ./adv.sh
# FE3: selectors a provider may not be able to act on. KubeFleet does not judge a selector against
# the class: a label key the provider never heard of, a label expression, and a property comparison
# each get a claim, and the provider decides. The class approves manually, so nothing is provisioned.
fe3_untouched() { ns_claims "$1" | jq -e 'length==3 and all(.[]; all(.status.conditions[]?; .type!="Approved" and .type!="Accepted"))' >/dev/null && [[ -z "$(provisioned)" ]]; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" "  approvalMode: Manual" >/dev/null || { fail "setup" "class"; return; }
  must "policy with an unknown key" mkpolicy_sel "$n" pp-key "$n" "  - terms: [{matchLabels: {zone: $n}}]
    count: 1" || return
  must "expression policy" mkpolicy_sel "$n" pp-expr "$n" "  - terms: [{matchLabelExpressions: [{key: region, operator: In, values: [$n-expr]}]}]
    count: 1" || return
  must "property policy" mkpolicy_sel "$n" pp-prop "$n" "  - terms:
    - matchLabels: {region: $n}
      matchClusterPropertyExpressions: [{key: $NODECOUNT, operator: Gt, values: [\"100\"]}]
    count: 1" || return
  wait_for 90 "unknown label key: a claim is issued" claim_count_is "$n" pp-key 1
  wait_for 90 "label expression: a claim is issued" claim_count_is "$n" pp-expr 1
  wait_for 90 "property: a claim is issued" claim_count_is "$n" pp-prop 1
  hold_for 20 "nothing is approved, accepted or provisioned without an approver" fe3_untouched "$n"
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
