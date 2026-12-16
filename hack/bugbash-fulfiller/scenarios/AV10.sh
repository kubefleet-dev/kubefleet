#!/usr/bin/env bash
source ./adv.sh
# AV10: values that validate but should not, and small permission gaps.
av10_class() { hub apply -f - 2>&1 <<EOF
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterProviderClass
metadata: {name: $1}
spec:
  provisionerName: $GHOST
$2
EOF
}
run() {
  local n; n=$(id); ns_setup "$n"
  local i=0 spec out
  for spec in "  acceptanceTimeout: 1ns" "  joinTimeout: 9999999h" "  acceptanceTimeout: 1d" "  acceptanceTimeout: -5m" $'  failurePolicy: {action: Hold, retryAfter: 30s}' \
      $'  parameters: {identity: ""}'; do
    i=$((i+1)); out=$(av10_class "$n-v$i" "$spec" | tail -c 220 | tr '\n' ' ')
    note "class with$(echo "$spec" | tr '\n' ';' | tr -s ' ')" "$out"
  done
  mkclass "$n" "$REF" >/dev/null
  hub annotate $CPC "$n" cluster.kubefleet.dev/is-default-class=True --overwrite >/dev/null
  mkpolicy "$n" pp "" "$n" 1 >/dev/null
  hold_for 20 "default-class annotation \"True\" (capital T) is not a default: no claim" claim_count_is "$n" pp 0
  note "Scheduled message with is-default-class=True" "$(sched_msg "$n" pp)"
  hub delete $PP pp -n "$n" --wait=true --timeout=60s >/dev/null 2>&1
  hub annotate $CPC "$n" cluster.kubefleet.dev/is-default-class- >/dev/null
  mkclass "$n-t" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null
  mkpolicy "$n" pt "$n-t" "$n-t" 1 >/dev/null
  wait_for 120 "claim accepted by the provider" claim_cond "$n" pt Accepted True || return
  local c; c=$(claim_name "$n" pt)
  expect_fail "tenant cannot remove the provider's finalizer from a claim in flight" "cannot patch resource .clusterclaims." hub --as claim-tenant patch $CC "$c" --type=merge -p '{"metadata":{"finalizers":null}}'
  expect_fail "tenant cannot choose the cluster name through the claim annotation" "cannot patch resource .clusterclaims." hub --as claim-tenant annotate $CC "$c" cluster.kubefleet.dev/provisioned-cluster-name=ful-east-1 --overwrite
  if set_claim_cond claim-approver "$c" Approved Unknown Thinking >/dev/null 2>/tmp/$n.err; then note "approver sets Approved=Unknown on an accepted claim" "accepted: $(claims_brief "$n" pt)"; else note "approver sets Approved=Unknown" "refused: $(tail -c 200 /tmp/$n.err)"; fi
}
cleanup() { local n; n=$(id); adv_cleanup "$n" "$n" "$n-t" "$n-v1" "$n-v2" "$n-v3" "$n-v4" "$n-v5" "$n-v6" "$n-v7"; }
