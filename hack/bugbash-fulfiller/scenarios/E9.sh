#!/usr/bin/env bash
# E9: member agent restart (ful-east-2) right after a hub ConfigMap change, with auto-rollout enabled (min wait 1m).
# Annotations as in E5/H5. The member-agent pod is selected through the Deployment's selector; members have no webhook deadlock.
# PASS: member-agent Deployment Ready again (<=180s, old pod gone), v=2 on all 3 members (<=300s), policy Synchronized.

e9_all_v() { local c; for c in "${MEMBERS[@]}"; do cm_data_is "$c" "$1" cm v "$2" || return 1; done; }
e9_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$1" Synchronized True; }
e9_sel() { mem ful-east-2 -n fleet-system get deploy member-agent -o json | jq -r '.spec.selector.matchLabels | to_entries | map("\(.key)=\(.value)") | join(",")'; }
e9_ready() { # $1 = old pod names (may be empty): none of them present and Deployment fully ready
  local old=$1 cur
  cur=$(mem ful-east-2 -n fleet-system get pods -l "$(e9_sel)" -o name 2>/dev/null) || return 1
  [[ -n "$cur" ]] || return 1
  [[ -z "$old" ]] || ! grep -qxF -f <(echo "$old") <(echo "$cur") || { echo "old pod still present"; return 1; }
  mem ful-east-2 -n fleet-system get deploy member-agent -o json | jq -e '.spec.replicas>0 and .status.readyReplicas == .spec.replicas
    and .status.updatedReplicas == .spec.replicas and (.status.replicas // 0) == .spec.replicas' >/dev/null
}
e9_retry() { local i; for i in $(seq 36); do "$@" >/dev/null 2>&1 && return 0; sleep 5; done; return 1; }
e9_logs() { mem ful-east-2 -n fleet-system logs deploy/member-agent --since=10m 2>&1 | grep work-applier-v1 | tail -30; }
e9_works() { hub -n fleet-member-ful-east-2 get works.placement.kubefleet.dev -o yaml; }

run() {
  local n; n=$(id)
  ensure_hub_ns "$n"
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: v1
kind: ConfigMap
metadata: {name: cm, namespace: $n}
data: {v: "1"}
---
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata:
  name: $n
  namespace: $n
  annotations:
    kubefleet.dev/auto-rollout-enabled: "true"
    kubefleet.dev/auto-rollout-minimum-wait-period: "1m"
spec:
  resourceSelectors:
  - {apiVersion: v1, kind: ConfigMap, name: cm}
EOF
  wait_for 240 "initial v=1 on all 3 clusters" e9_all_v "$n" 1 || return
  wait_for 120 "policy Synchronized" e9_synced "$n"
  e9_ready "" || { fail "precondition" "member-agent on ful-east-2 not ready"; return; }
  local old; old=$(mem ful-east-2 -n fleet-system get pods -l "$(e9_sel)" -o name)
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"2"}}' >/dev/null || { fail "update to v=2" "failed"; return; }
  mem ful-east-2 -n fleet-system delete pod -l "$(e9_sel)" --wait=false >/dev/null \
    && pass "deleted member-agent pod(s) on ful-east-2" "$(echo $old)" || { fail "delete member-agent pod" "failed"; return; }
  wait_for 180 "member-agent Deployment on ful-east-2 ready again with a new pod" e9_ready "$old"
  wait_for 300 "v=2 on all 3 members" e9_all_v "$n" 2
  wait_for 180 "policy Synchronized" e9_synced "$n"
  evidence "policy final" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "works for ful-east-2" e9_works
  evidence "member-agent pods on ful-east-2" mem ful-east-2 -n fleet-system get pods
  evidence "member-agent work-applier-v1 log (ful-east-2)" e9_logs
}

cleanup() {
  local n; n=$(id)
  e9_retry e9_ready "" || note "cleanup" "FLEET BROKEN: member-agent on ful-east-2 not ready"
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
