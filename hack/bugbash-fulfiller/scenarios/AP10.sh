#!/usr/bin/env bash
source ./adv.sh
# AP10: the provider lost the permission to create MemberClusters (an RBAC change). Correct: the
# create is retried until provisioningTimeout (90s here), then the claim fails with the reason, and a class
# that retries gets the cluster once the permission is back.
ap10_forbidden() { claims "$1" pp | jq -e 'any(.[0].status.conditions[]?; .type=="Completed" and .status=="False" and (.message|test("forbidden";"i")))' >/dev/null || { echo "claims: $(claims_brief "$1" pp)"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" $'  provisioningTimeout: 90s\n  failurePolicy: {action: Retry, retryAfter: 60s}' >/dev/null || { fail "setup" "class"; return; }
  hub get clusterrolebinding bugbash-fulfiller-provider -o json | jq 'del(.metadata.resourceVersion,.metadata.uid,.metadata.creationTimestamp,.metadata.managedFields)' >/tmp/ap10-crb-$SHARD.json
  hub delete clusterrolebinding bugbash-fulfiller-provider >/dev/null
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted" claim_cond "$n" pp Accepted True || return
  wait_for 180 "the claim fails at provisioningTimeout and says forbidden" ap10_forbidden "$n"
  note "claim" "$(claims_brief "$n" pp)"
  note "events about it" "$(hub get events -A -o json | jq -c '[.items[] | select((.message // "")|test("forbidden")) | {reason, n:(.count // .series.count // 1)}] | group_by(.reason) | map({reason:.[0].reason, n:(map(.n)|add)})')"
  hub apply -f /tmp/ap10-crb-$SHARD.json >/dev/null
  wait_for 300 "permission restored: the policy gets its cluster" bindings_count_is "$n" pp 1
}
cleanup() {
  [[ -s /tmp/ap10-crb-$SHARD.json ]] && hub apply -f /tmp/ap10-crb-$SHARD.json >/dev/null 2>&1
  hub get clusterrolebinding bugbash-fulfiller-provider >/dev/null 2>&1 || hub create clusterrolebinding bugbash-fulfiller-provider --clusterrole=kubefleet-fulfiller-provider --serviceaccount=$FUL_NS:fulfiller >/dev/null 2>&1
  adv_cleanup "$(id)" "$(id)"
}
