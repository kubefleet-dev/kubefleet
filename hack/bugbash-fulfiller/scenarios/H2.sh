#!/usr/bin/env bash
# H2: ClusterPlacementPolicy with a fulfillable (region=west,count 1) and an selector nobody matches.
# Adaptation: a cluster policy selecting a Namespace places only the namespace shell, so the ConfigMap is
# selected explicitly (resources_test.go:289-400). Default whenUnfulfilled=AddClusterClaim creates the ClusterClaim.
# Scheduled=False is expected for the unfulfilled selector; recorded as a note, not asserted.

h2_claims() { # prints claim names for this policy
  hub get clusterclaims.cluster.kubefleet.dev -o json |
    jq -r --arg p "$1" '.items[] | select(.spec.placementPolicyRef.name==$p and .spec.placementPolicyRef.kind=="ClusterPlacementPolicy") | .metadata.name'
}
h2_claim_exists() { [[ -n "$(h2_claims "$1")" ]]; }
h2_no_claim() { local out; out=$(hub get $CC -o name 2>&1) || { echo "$out"; return 1; }; [[ -z "$(h2_claims "$1")" ]]; }
h2_west() { # n
  cm_data_is ful-west-1 "$1" "$1" v 1 || return 1
  present_on ful-west-1 clusterrole "" "$1" || { echo "no clusterrole on west"; return 1; }
  present_on ful-west-1 namespace "" "$1" || { echo "no ns on west"; return 1; }
}
h2_not_east() {
  local c
  for c in "${EAST[@]}"; do
    absent_on "$c" configmap "$1" "$1" && absent_on "$c" clusterrole "" "$1" && absent_on "$c" namespace "" "$1" || return 1
  done
}
h2_west_gone() { absent_on ful-west-1 configmap "$1" "$1" && absent_on ful-west-1 clusterrole "" "$1" && absent_on ful-west-1 namespace "" "$1"; }
h2_active_claims() { hub get clusterplacementpolicies.placement.kubefleet.dev "$1" -o json | jq -e '.status.activeClusterClaims==1' >/dev/null; }

run() {
  local n; n=$(id)
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: v1
kind: Namespace
metadata: {name: $n}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: $n, namespace: $n}
data: {v: "1"}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: $n}
rules:
- {apiGroups: [""], resources: [configmaps], verbs: [get, list]}
---
apiVersion: placement.kubefleet.dev/v1alpha1
kind: ClusterPlacementPolicy
metadata: {name: $n}
spec:
  clusterSelectors:
  - terms:
    - matchLabels: {region: west}
    count: 1
  - terms:
    - matchLabels: {fleet-e2e/no-such-cluster: "true"}
    count: 1
  resourceSelectors:
  - {apiVersion: v1, kind: Namespace, name: $n}
  - {apiGroup: rbac.authorization.k8s.io, apiVersion: v1, kind: ClusterRole, name: $n}
  - {apiVersion: v1, kind: ConfigMap, name: $n, namespace: $n}
EOF
  wait_for 180 "namespace, ClusterRole, ConfigMap placed on ful-west-1" h2_west "$n"
  hold_for 20 "nothing placed on east clusters" h2_not_east "$n"
  # With the fulfillment stack a claim needs a class: on main this selector got a claim right away.
  hold_for 20 "no class in the fleet: no claim for the selector nobody matches" h2_no_claim "$n"
  note "Scheduled message without a class" "$(hub get $CPP "$n" -o json | jq -r '.status.conditions[]? | select(.type=="Scheduled") | "\(.status)/\(.reason): \(.message)"')"
  hub apply -f - >/dev/null <<EOF
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterProviderClass
metadata:
  name: $n
  annotations: {cluster.kubefleet.dev/is-default-class: "true"}
spec:
  provisionerName: nobody.fulfiller.kubefleet.dev
  approvalMode: Manual
EOF
  wait_for 120 "default class created: ClusterClaim exists for the selector nobody matches" h2_claim_exists "$n"
  wait_for 60 "policy status.activeClusterClaims == 1" h2_active_claims "$n"
  note "scheduled-condition" "$(cond_is clusterplacementpolicies.placement.kubefleet.dev '' "$n" Scheduled False 2>&1 && echo 'Scheduled=False (expected)')"
  evidence "policy" hub get clusterplacementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "claims" hub get clusterclaims.cluster.kubefleet.dev -o yaml
  evidence "bindings" hub get clusterplacementbindings.placement.kubefleet.dev -o yaml
  hub delete clusterplacementpolicies.placement.kubefleet.dev "$n" --wait=false >/dev/null
  wait_for 180 "ClusterClaim removed after policy delete" h2_no_claim "$n"
  wait_for 180 "placed objects removed from ful-west-1" h2_west_gone "$n"
}

cleanup() {
  local n; n=$(id)
  delete_and_wait clusterplacementpolicies.placement.kubefleet.dev "" "$n" 240
  hub delete clusterclaims.cluster.kubefleet.dev $(h2_claims "$n") --ignore-not-found >/dev/null 2>&1
  hub delete clusterrole "$n" --ignore-not-found >/dev/null 2>&1
  hub delete $CPC "$n" --ignore-not-found >/dev/null 2>&1
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do
    mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1
    mem "$c" delete clusterrole "$n" --ignore-not-found >/dev/null 2>&1
  done
  return 0
}
