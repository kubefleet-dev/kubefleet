#!/usr/bin/env bash
source ./adv.sh
# C19: the simple path. A developer only annotates a Deployment with a region no cluster has; the
# platform has a default class. Correct: a cluster for that region is provisioned and the
# Deployment's generated policy is bound to it, without the developer writing a policy.
TOPO=topology.kubernetes.io/region
c19_policy() { hub -n "$1" get $PP -o json | jq -r '.items[0].metadata.name // empty'; }
c19_bound() { local p; p=$(c19_policy "$1"); [[ -n "$p" ]] || { echo "no generated policy"; return 1; }; bindings_count_is "$1" "$p" 1; }
run() {
  local n; n=$(id); ensure_hub_ns "$n"
  mkclass "$n" "$REF" "" >/dev/null || { fail "setup" "class"; return; }
  hub annotate $CPC "$n" cluster.kubefleet.dev/is-default-class=true --overwrite >/dev/null
  hub apply -f - >/dev/null <<EOF2 || { fail "setup" "deployment"; return; }
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: $n
  annotations: {kubefleet.dev/cluster-selectors: "region=$n,count=1"}
spec:
  replicas: 1
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers: [{name: nginx, image: mcr.microsoft.com/oss/nginx/nginx:1.15.5-alpine}]
EOF2
  wait_for 90 "a policy is generated for the Deployment" bash -c "[[ -n \"\$(kubectl --kubeconfig $KC/$HUB -n $n get $PP -o name)\" ]]" || return
  local p; p=$(c19_policy "$n")
  note "generated policy selectors" "$(hub -n "$n" get $PP "$p" -o json | jq -c '{sel:.spec.clusterSelectors, class:.spec.clusterProviderClassName}')"
  wait_for 300 "a cluster for the region is provisioned" clusters_sel_count_is "$TOPO=$n" 1
  wait_for 300 "the generated policy is bound to it" c19_bound "$n"
  note "Scheduled message" "$(sched_msg "$n" "$p")"
  note "claims" "$(claims_brief "$n" "$p")"
}
cleanup() {
  local n; n=$(id)
  hub -n "$n" delete deploy web --ignore-not-found --wait=false >/dev/null 2>&1
  adv_cleanup "$n" "$n"
  rm_clusters_sel "$TOPO=$n"
}
