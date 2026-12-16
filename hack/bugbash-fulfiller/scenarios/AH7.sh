#!/usr/bin/env bash
source ./adv.sh
# AH7: a user reorders the selectors of a policy while both claims are being provisioned.
# A claim belongs to the policy and the
# position of its selector. Correct: the claims may be replaced, but the policy settles on one claim
# per selector with the right terms, never more than two at once, and no cluster is left over.
ah7_right() { claims "$1" pp | jq -e --arg x "$1-x" --arg y "$1-y" 'length==2 and ([.[]|select(.metadata.name|startswith("pp-0-"))|.spec.clusterSelectorTerms[0].matchLabels.region]==[$y]) and ([.[]|select(.metadata.name|startswith("pp-1-"))|.spec.clusterSelectorTerms[0].matchLabels.region]==[$x])' >/dev/null || { echo "claims: $(claims_brief "$1" pp)"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  local a="  - terms: [{matchLabels: {region: $n-x}}]
    count: 1" b="  - terms: [{matchLabels: {region: $n-y}}]
    count: 1"
  mkpolicy_sel "$n" pp "$n" "$a
$b" "  maxConcurrentClusterClaims: 2" >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "two claims in flight" claim_count_is "$n" pp 2 || return
  sleep 15
  must "swap the selectors" mkpolicy_sel "$n" pp "$n" "$b
$a" "  maxConcurrentClusterClaims: 2" || return
  wait_for 120 "selectors swapped: one claim per selector, with the right terms" ah7_right "$n"
  hold_for 45 "it stays that way, with never more than two claims" ah7_right "$n"
  hold_for 10 "no cluster is left over" clusters_count_is "$n-x" 0
  evidence "claims after the swap" claims_brief "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
