#!/usr/bin/env bash
# E2: v0 (ClusterResourcePlacement, placement.kubernetes-fleet.io/v1beta1) vs v1 (PlacementPolicy) interop on ful-east-1.
# Mirrors placement_policy_interop_test.go:75-200. Order A: CRP first, policy refused with binding failedResources reason
# OwnedByOtherKubeFleetAPIObjects (workapplier/process.go:226). Order B (not in e2e): policy first, then CRP; the CRP side
# refusal (pkg/controllers/workapplier/process.go:258) is detected by searching the CRP JSON for the same reason string,
# since its exact status path is not asserted by any e2e test. Policy uses the most permissive sync strategy on purpose.

e2_crp_applied() { hub get clusterresourceplacements.placement.kubernetes-fleet.io "$1" -o json | jq -e '
  .metadata.generation as $g
  | ([.status.conditions[]? | select(.type|test("Applied$")) | select(.status=="True")] | length) >= 1
  and ([.status.conditions[]? | select(.type|test("Available$")) | select(.status=="True")] | length) >= 1' >/dev/null; }
e2_owner() { # ns -> apiVersion of AppliedWork owner on east-1
  mem ful-east-1 get configmap cm -n "$1" -o json | jq -r '[.metadata.ownerReferences[]? | select(.kind=="AppliedWork") | .apiVersion] | join(",")'; }
e2_owner_is() { local got; got=$(e2_owner "$1") || return 1; [[ "$got" == "$2"* ]] || { echo "owner=$got want $2*"; return 1; }; }
e2_policy_refused() { hub -n "$1" get placementbindings.placement.kubefleet.dev -o json | jq -e --arg p "$2" '
  [.items[] | select(.spec.placementPolicyName==$p) | .status.failedResources[]? | .conditions[]? | select(.reason=="OwnedByOtherKubeFleetAPIObjects")] | length >= 1' >/dev/null; }
e2_crp_refused() { hub get clusterresourceplacements.placement.kubernetes-fleet.io "$1" -o json | grep -q OwnedByOtherKubeFleetAPIObjects; }
e2_stable_a() { e2_crp_applied "$1" && e2_owner_is "$2" placement.kubernetes-fleet.io && cm_data_is ful-east-1 "$2" cm v 1; }
e2_stable_b() { e2_owner_is "$1" placement.kubefleet.dev && e2_synced "$1" "$1" True; }
e2_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$2" Synchronized "$3"; }
e2_crp_yaml() { cat <<EOF
apiVersion: placement.kubernetes-fleet.io/v1beta1
kind: ClusterResourcePlacement
metadata: {name: $1}
spec:
  resourceSelectors:
  - {group: "", version: v1, kind: Namespace, name: $2}
  policy: {placementType: PickFixed, clusterNames: [ful-east-1]}
  strategy:
    type: RollingUpdate
    rollingUpdate: {unavailablePeriodSeconds: 2}
EOF
}
e2_policy_yaml() { cat <<EOF
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata: {name: $1, namespace: $1}
spec:
  clusterSelectors:
  - terms:
    - matchLabels: {kubefleet.dev/cluster-alias: ful-east-1}
    count: 1
  resourceSelectors:
  - {apiVersion: v1, kind: ConfigMap, name: cm, namespace: $1}
  syncStrategy: {whenAlreadyExists: AlwaysTakeOver, whenOwnedByOthers: ShareOwnership}
EOF
}

run() {
  local n; n=$(id); local nb="${n}-b" CRP=clusterresourceplacements.placement.kubernetes-fleet.io PP=placementpolicies.placement.kubefleet.dev
  local ns
  for ns in "$n" "$nb"; do
    ensure_hub_ns "$ns"
    hub -n "$ns" create configmap cm --from-literal=v=1 >/dev/null 2>&1 || true
  done
  # ---- Order A: CRP first, then policy
  e2_crp_yaml "$n" "$n" | hub apply -f - >/dev/null || { fail "A: create CRP" failed; return; }
  wait_for 240 "A: ClusterResourcePlacement applied and available, and it owns the ConfigMap on ful-east-1" e2_stable_a "$n" "$n"
  e2_policy_yaml "$n" | hub apply -f - >/dev/null || { fail "A: create policy" failed; return; }
  wait_for 180 "A: policy binding reports OwnedByOtherKubeFleetAPIObjects" e2_policy_refused "$n" "$n"
  wait_for 60 "A: policy Synchronized=False" e2_synced "$n" "$n" False
  hold_for 30 "A: ClusterResourcePlacement stays applied and still owns the ConfigMap" e2_stable_a "$n" "$n"
  evidence "A: policy" hub -n "$n" get $PP "$n" -o yaml
  evidence "A: bindings" hub -n "$n" get placementbindings.placement.kubefleet.dev -o yaml
  evidence "A: CRP" hub get $CRP "$n" -o yaml
  hub -n "$n" delete $PP "$n" --wait=false >/dev/null
  wait_for 180 "A: policy deleted" gone "$HUB" $PP "$n" "$n"
  hold_for 30 "A: after policy delete, its objects stay on the member and the ClusterResourcePlacement stays applied" e2_stable_a "$n" "$n"
  # ---- Order B: policy first, then CRP
  e2_policy_yaml "$nb" | hub apply -f - >/dev/null || { fail "B: create policy" failed; return; }
  wait_for 240 "B: the policy owns the ConfigMap on ful-east-1" e2_owner_is "$nb" placement.kubefleet.dev
  wait_for 120 "B: policy Synchronized=True" e2_synced "$nb" "$nb" True
  e2_crp_yaml "$nb" "$nb" | hub apply -f - >/dev/null || { fail "B: create CRP" failed; return; }
  wait_for 240 "B: ClusterResourcePlacement reports OwnedByOtherKubeFleetAPIObjects" e2_crp_refused "$nb"
  hold_for 30 "B: the policy keeps the ConfigMap and stays Synchronized" e2_stable_b "$nb"
  evidence "B: CRP" hub get $CRP "$nb" -o yaml
  evidence "B: policy" hub -n "$nb" get $PP "$nb" -o yaml
}

cleanup() {
  local n; n=$(id); local nb="${n}-b" CRP=clusterresourceplacements.placement.kubernetes-fleet.io PP=placementpolicies.placement.kubefleet.dev
  delete_and_wait $CRP "" "$n" 300
  delete_and_wait $CRP "" "$nb" 300
  delete_and_wait $PP "$n" "$n" 240
  delete_and_wait $PP "$nb" "$nb" 240
  local ns c
  for ns in "$n" "$nb"; do
    delete_and_wait namespace "" "$ns" 180
    for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$ns" --ignore-not-found --wait=false >/dev/null 2>&1; done
  done
  return 0
}
