#!/usr/bin/env bash
# FE12: invalid input and tampering are refused by the API server. Class: immutable provisionerName, zero
# durations, unknown enum, min > max. Policy: maxConcurrentClusterClaims out of range. Claim: a failed
# claim cannot be flipped to fulfilled, and its spec cannot be re-pointed.
fe12_class() { # name, extra
  hub apply -f - <<EOF2
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterProviderClass
metadata: {name: $1}
spec:
  provisionerName: failperm.fulfiller.kubefleet.dev
$2
EOF2
}
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" failperm.fulfiller.kubefleet.dev >/dev/null || { fail "setup" "class"; return; }
  expect_fail "class: provisionerName is immutable" "provisionerName field is immutable" hub patch $CPC "$n" --type=merge -p '{"spec":{"provisionerName":"other.example.com"}}'
  expect_fail "class: acceptanceTimeout 0s refused" "must be a positive duration" fe12_class "$n-bad1" "  acceptanceTimeout: 0s"
  expect_fail "class: unknown approval mode refused" "Unsupported value" fe12_class "$n-bad2" "  approvalMode: Sometimes"
  expect_fail "class: unknown failurePolicy.action refused" "Unsupported value" fe12_class "$n-bad3" "  failurePolicy: {action: Explode}"
  expect_fail "policy: maxConcurrentClusterClaims 0 refused" "greater than or equal to 1" mkpolicy "$n" pp-bad "$n" "$n" 1 "  maxConcurrentClusterClaims: 0"
  expect_fail "policy: maxConcurrentClusterClaims 11 refused" "less than or equal to 10" mkpolicy "$n" pp-bad "$n" "$n" 1 "  maxConcurrentClusterClaims: 11"
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "a claim fails (the record to tamper with)" claim_cond_is "$n" pp Completed False Failed || return
  local c; c=$(claim_name "$n" pp)
  expect_fail "claim: a failed claim cannot be marked fulfilled (admin)" "cannot be marked as anything else" bash -c "source $BB/scenarios/lib.sh; kubectl --kubeconfig $KC/$HUB patch $CC $c --subresource=status --type=merge -p '{\"status\":{\"provisionedClusterName\":\"fake\",\"conditions\":[{\"type\":\"Completed\",\"status\":\"True\",\"reason\":\"Fulfilled\",\"message\":\"tamper\",\"lastTransitionTime\":\"2026-12-01T00:00:00Z\"}]}}'"
  expect_fail "claim: spec.clusterProviderClassName is immutable" "immutable" hub patch $CC "$c" --type=merge -p '{"spec":{"clusterProviderClassName":"another"}}'
  expect_fail "claim: spec.clusterSelectorTerms are immutable" "immutable" hub patch $CC "$c" --type=merge -p '{"spec":{"clusterSelectorTerms":[{"matchLabels":{"region":"elsewhere"}}]}}'
  claim_cond_is "$n" pp Completed False Failed >/dev/null && pass "the failed record is unchanged" || fail "the failed record is unchanged" "$(claims_brief "$n" pp)"
}
cleanup() { local n; n=$(id); ful_cleanup "$n" "$n" "$n-bad1" "$n-bad2" "$n-bad3" "$n-bad4" "$n-bad5"; }
