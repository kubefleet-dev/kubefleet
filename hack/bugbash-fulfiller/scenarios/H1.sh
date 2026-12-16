#!/usr/bin/env bash
# H1: explicit namespaced PlacementPolicy (ConfigMap + Deployment, region=east, count 2).
# Notes: PlacementPolicy cluster selector uses the literal cluster label region=east (policy objects match
# labels literally; only the annotation shorthand expands). Nginx image is overridable via NGINX_IMAGE.
# Condition types: ResourceCollected/Scheduled/Synchronized/Available (placementpolicy_types.go:25-30).

h1_conds() {
  local t
  for t in ResourceCollected Scheduled Synchronized Available; do
    cond_is placementpolicies.placement.kubefleet.dev "$1" "$2" "$t" True || return 1
  done
}
h1_placed() { # ns
  local c
  for c in "${EAST[@]}"; do
    cm_data_is "$c" "$1" "$1" v 1 || return 1
    [[ "$(mem "$c" get deploy "$1" -n "$1" -o jsonpath='{.status.availableReplicas}' 2>&1)" == 1 ]] || { echo "deploy not available on $c"; return 1; }
  done
}
h1_gone() { # ns
  local c
  for c in "${EAST[@]}"; do absent_on "$c" configmap "$1" "$1" && absent_on "$c" deployment "$1" "$1" || return 1; done
}
h1_counts() {
  hub -n "$1" get placementpolicies.placement.kubefleet.dev "$1" -o json |
    jq -e '.status.desiredClusters==2 and .status.scheduledClusters==2 and .status.synchronizedClusters==2 and .status.resourcesAvailableClusters==2' >/dev/null
}
h1_absent_west() { absent_on ful-west-1 configmap "$1" "$1" && absent_on ful-west-1 deployment "$1" "$1"; }

run() {
  local n; n=$(id)
  local img=${NGINX_IMAGE:-mcr.microsoft.com/oss/nginx/nginx:1.15.5-alpine}
  ensure_hub_ns "$n"
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: v1
kind: ConfigMap
metadata: {name: $n, namespace: $n}
data: {v: "1"}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: $n, namespace: $n}
spec:
  replicas: 1
  selector: {matchLabels: {app: $n}}
  template:
    metadata: {labels: {app: $n}}
    spec:
      containers:
      - name: nginx
        image: $img
        ports: [{containerPort: 80}]
---
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata: {name: $n, namespace: $n}
spec:
  clusterSelectors:
  - terms:
    - matchLabels: {region: east}
    count: 2
  resourceSelectors:
  - {apiVersion: v1, kind: ConfigMap, name: $n}
  - {apiGroup: apps, apiVersion: v1, kind: Deployment, name: $n}
EOF
  wait_for 240 "ConfigMap v=1 and Deployment available on both east clusters" h1_placed "$n"
  hold_for 20 "objects absent on ful-west-1" h1_absent_west "$n"
  wait_for 180 "policy ResourceCollected/Scheduled/Synchronized/Available all True" h1_conds "$n" "$n"
  wait_for 60 "policy status counts desired/scheduled/synchronized/available == 2" h1_counts "$n"
  evidence "policy" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "bindings" hub -n "$n" get placementbindings.placement.kubefleet.dev -o yaml
  hub -n "$n" delete placementpolicies.placement.kubefleet.dev "$n" --wait=false >/dev/null
  wait_for 180 "after policy delete: objects removed from east members" h1_gone "$n"
  wait_for 120 "policy object gone" gone "$HUB" placementpolicies.placement.kubefleet.dev "$n" "$n"
}

cleanup() {
  local n; n=$(id)
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
