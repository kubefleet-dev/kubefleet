#!/usr/bin/env bash
# E8: drift on a placed ConfigMap, default sync strategy. Contract from the API (placementpolicy_types.go):
#   SyncStrategy.WhenDrifted (line 391) default ApplyAnyway: "KubeFleet applies the desired state, which might overwrite the drift"
#   SyncStrategy.ComparisonOption (line ~450) default PartialComparison: only fields specified on the hub are compared, so a
#   key that exists only on the member is not part of the desired state; ApplyMethod default ClientSideApply (3-way merge) leaves it.
#   Drift reporting: PerManifestStatus.DiffDetails / binding failed-resource DiffDetails are populated "when drift detection is
#   enabled and the resource is of a drifted state" (work_types.go:158) -- with ApplyAnyway the drift is overwritten, so it is
#   likely never reported; whatever is seen is a NOTE.
# PASS/FAIL: (1) the tampered v is overwritten back to 1 (ApplyAnyway promise), (2) a ConfigMap deleted on the member is re-created.
# Timing caveat: the v1 work applier watches only Work objects (workapplier/controller.go:393), not the placed objects; it
# re-checks on its requeue backoff (backoff.go:62-110: 5s, ~90s slow, then 15s*1.5^n up to 15m once all manifests are available),
# so the overwrite can take minutes. v is observed for 180s (NOTE), then PASS/FAIL waits up to 300s more.

e8_cm() { mem ful-east-1 get configmap cm -n "$1" -o "jsonpath={.data.$2}" 2>&1; }
e8_alias() { [[ "$(hub get membercluster ful-east-1 -o jsonpath='{.metadata.labels.kubefleet\.dev/cluster-alias}')" == ful-east-1 ]]; }
e8_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$1" Synchronized True; }
e8_v1() { cm_data_is ful-east-1 "$1" cm v 1; }
e8_owned() { mem ful-east-1 get configmap cm -n "$1" -o json | jq -e '[.metadata.ownerReferences[]? | select(.kind=="AppliedWork")] | length>0' >/dev/null; }
e8_diff_seen() { # any diffDetails in the Works for ful-east-1 or in the bindings of this policy
  { hub -n fleet-member-ful-east-1 get works.placement.kubefleet.dev -o json; hub -n "$1" get placementbindings.placement.kubefleet.dev -o json; } 2>/dev/null |
    jq -s -e 'any(.[]; any(..; type=="object" and has("diffDetails")))' >/dev/null
}
e8_works() { hub -n fleet-member-ful-east-1 get works.placement.kubefleet.dev -o json |
  jq '[.items[] | {name: .metadata.name, conditions: .status.conditions, manifests: [.status.manifests[]? | {id: .identifier.name, conditions: [.conditions[]? | {type,status,reason,message}], diffDetails}]}]'; }
e8_logs() { mem ful-east-1 -n fleet-system logs deploy/member-agent --since=10m 2>&1 | grep work-applier-v1 | tail -30; }

run() {
  local n; n=$(id)
  ensure_hub_ns "$n"
  wait_for 120 "ful-east-1 carries the cluster-alias label" e8_alias || return
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: v1
kind: ConfigMap
metadata: {name: cm, namespace: $n}
data: {v: "1"}
---
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata: {name: $n, namespace: $n}
spec:
  clusterSelectors:
  - terms:
    - matchLabels: {kubefleet.dev/cluster-alias: ful-east-1}
    count: 1
  resourceSelectors:
  - {apiVersion: v1, kind: ConfigMap, name: cm}
EOF
  wait_for 240 "ConfigMap v=1 placed on ful-east-1" e8_v1 "$n" || return
  wait_for 120 "policy Synchronized" e8_synced "$n"
  wait_for 60 "ConfigMap owned by KubeFleet" e8_owned "$n"
  absent_on ful-east-2 configmap "$n" cm && pass "not placed on ful-east-2" "" || fail "not placed on ful-east-2" "present"
  evidence "syncStrategy as defaulted on the policy" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o jsonpath='{.spec.syncStrategy}'
  evidence "works before tamper" e8_works
  # tamper directly on the member
  mem ful-east-1 -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"tampered","extra":"added-on-member"}}' >/dev/null \
    || { fail "tamper ConfigMap on ful-east-1" "patch failed"; return; }
  note "tampered" "v=tampered, extra=added-on-member on ful-east-1"
  local start=$SECONDS restored=no diff=no
  while (( SECONDS - start < 180 )); do
    [[ $diff == no ]] && e8_diff_seen "$n" && { diff=$((SECONDS - start)); note "drift/diff details seen on hub" "after ${diff}s"; evidence "works with diffDetails" e8_works; }
    if [[ $restored == no && "$(e8_cm "$n" v)" == 1 ]]; then restored=$((SECONDS - start)); note "member v overwritten back to 1" "after ${restored}s"; fi
    [[ $restored != no && $diff != no ]] && break
    sleep 5
  done
  [[ $restored == no ]] && note "member v after 180s" "still '$(e8_cm "$n" v)' (not overwritten yet)"
  [[ $diff == no ]] && note "drift/diff details on hub within 180s" "none (no diffDetails in Works or bindings)"
  note "extra key on member after 180s" "extra='$(e8_cm "$n" extra)'"
  note "policy conditions" "$(hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o jsonpath='{range .status.conditions[*]}{.type}={.status}/{.reason} {end}' 2>&1)"
  evidence "ConfigMap on ful-east-1 after tamper" mem ful-east-1 get configmap cm -n "$n" -o yaml
  evidence "works after tamper" e8_works
  evidence "policy after tamper" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "bindings after tamper" hub -n "$n" get placementbindings.placement.kubefleet.dev -o yaml
  evidence "member-agent work-applier-v1 log after tamper" e8_logs
  # PASS/FAIL: ApplyAnyway default overwrites the drift
  if [[ $restored != no ]]; then pass "drift overwritten: v back to 1 (WhenDrifted default ApplyAnyway)" "after ${restored}s"
  else wait_for 300 "drift overwritten: v back to 1 (WhenDrifted default ApplyAnyway)" e8_v1 "$n"; fi
  # delete on member -> re-created
  mem ful-east-1 -n "$n" delete configmap cm >/dev/null || { fail "delete ConfigMap on ful-east-1" "failed"; return; }
  wait_for 300 "ConfigMap deleted on ful-east-1 is re-created with v=1" e8_v1 "$n"
  evidence "ConfigMap after re-create" mem ful-east-1 get configmap cm -n "$n" -o yaml
  evidence "member-agent work-applier-v1 log final" e8_logs
  evidence "policy final" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
}

cleanup() {
  local n; n=$(id)
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
