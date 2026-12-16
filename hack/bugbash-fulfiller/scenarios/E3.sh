#!/usr/bin/env bash
# E3: admission safeguards. id() is "e3-rN", which already matches the restricted-user's e3-* namespaces, so the
# namespace is $(id) rather than e3-$(id). Role+RoleBinding for restricted-user are created by admin in the namespace.
# Annotation uses alias=ful-east-1 (the "region" shorthand maps to topology.kubernetes.io/region, not region=).
# Part 3 only records what happens (NOTE + evidence). VAP block: annotationplacement/denylist.go; event reason
# AnnotationPlacementBlocked (controller.go:70), recorded in the "default" ns for cluster-scoped objects, hence events -A.

e3_as() { hub --as=system:serviceaccount:fleet-e2e-runner:restricted-user "$@"; }
e3_can() { [[ "$(e3_as auth can-i create configmaps -n "$1" 2>/dev/null)" == yes ]]; }
e3_pols() { hub -n "$1" get placementpolicies.placement.kubefleet.dev -o name -l "placement.kubefleet.dev/parent-kind=$2,placement.kubefleet.dev/parent-name=$3"; }
e3_has_pol() { [[ -n "$(e3_pols "$@")" ]]; }
e3_no_pol() { [[ -z "$(e3_pols "$@")" ]]; }
e3_event() { hub get events -A -o json | jq -e --arg n "$1" --arg r "$2" '.items[] | select(.reason==$r and ((.regarding.name // .involvedObject.name)==$n))' >/dev/null; }

run() {
  local n; n=$(id)
  local img=${NGINX_IMAGE:-mcr.microsoft.com/oss/nginx/nginx:1.15.5-alpine}
  ensure_hub_ns "$n"
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: e3-restricted, namespace: $n}
rules:
- {apiGroups: [""], resources: [configmaps], verbs: ["*"]}
- {apiGroups: [apps], resources: [deployments], verbs: ["*"]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: e3-restricted, namespace: $n}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: e3-restricted}
subjects:
- {kind: ServiceAccount, name: restricted-user, namespace: $RUNNER_NS}
EOF
  wait_for 60 "restricted-user can create ConfigMaps in the namespace" e3_can "$n" || return
  cat >/tmp/$n-annotated.yaml <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
  namespace: $n
  annotations:
    kubefleet.dev/cluster-selectors: "alias=ful-east-1"
data: {v: "1"}
EOF
  # (1)
  expect_fail "1: restricted-user cannot create a ConfigMap with the cluster-selectors annotation" "requires the permissions to create and update placementpolicies" e3_as create -f /tmp/$n-annotated.yaml
  if e3_as -n "$n" create configmap cm --from-literal=v=1 >/dev/null 2>&1; then pass "1: restricted-user can create the same ConfigMap without the annotation"
  else fail "1: restricted-user can create the same ConfigMap without the annotation" "create failed"; fi
  expect_fail "1: restricted-user cannot add the annotation by update" "requires the permissions to create and update placementpolicies" e3_as -n "$n" annotate configmap cm kubefleet.dev/cluster-selectors=alias=ful-east-1
  hold_for 15 "1: no policy generated for the unannotated ConfigMap" e3_no_pol "$n" ConfigMap cm
  hub -n "$n" annotate configmap cm kubefleet.dev/cluster-selectors=alias=ful-east-1 >/dev/null && pass "1: admin can add the annotation" || fail "1: admin can add the annotation" "failed"
  wait_for 90 "1: policy generated for the annotated ConfigMap" e3_has_pol "$n" ConfigMap cm
  wait_for 180 "1: ConfigMap placed on ful-east-1" cm_data_is ful-east-1 "$n" cm v 1
  evidence "1: generated policy" hub -n "$n" get placementpolicies.placement.kubefleet.dev -o yaml
  # (2)
  hub apply -f - <<EOF >/dev/null || fail "2: create annotated ValidatingAdmissionPolicy" "failed"
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: $n-vap
  annotations:
    kubefleet.dev/cluster-selectors: "alias=ful-east-1"
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
    - {apiGroups: ["nonexistent.e3.example.com"], apiVersions: ["*"], operations: [CREATE], resources: [foos]}
  validations:
  - expression: "true"
EOF
  wait_for 90 "2: Warning event AnnotationPlacementBlocked on the admission policy" e3_event "$n-vap" AnnotationPlacementBlocked
  hold_for 20 "2: no ClusterPlacementPolicy generated for the admission policy" bash -c "[ -z \"\$(kubectl --kubeconfig $KC/$HUB get clusterplacementpolicies.placement.kubefleet.dev -o name -l placement.kubefleet.dev/parent-name=$n-vap)\" ]"
  local c
  for c in "${MEMBERS[@]}"; do
    hold_for 5 "2: the admission policy is on none of the members" absent_on "$c" validatingadmissionpolicy "" "$n-vap"
  done
  evidence "2: events" hub get events -A --field-selector reason=AnnotationPlacementBlocked
  # (3)
  hub apply -f - <<EOF >/dev/null || fail "3: create annotated Deployment" "failed"
apiVersion: apps/v1
kind: Deployment
metadata:
  name: dep
  namespace: $n
  annotations:
    kubefleet.dev/cluster-selectors: "alias=ful-east-1"
spec:
  replicas: 1
  selector: {matchLabels: {app: dep}}
  template:
    metadata: {labels: {app: dep}}
    spec:
      containers:
      - name: nginx
        image: $img
EOF
  local i placed=no
  for i in $(seq 36); do
    [[ "$(mem ful-east-1 get deploy dep -n "$n" -o jsonpath='{.status.availableReplicas}' 2>/dev/null)" == 1 ]] && { placed=available; break; }
    mem ful-east-1 get deploy dep -n "$n" >/dev/null 2>&1 && placed=present
    sleep 5
  done
  note "3: hub ReplicaSets for the Deployment" "count=$(hub -n "$n" get replicasets --no-headers 2>/dev/null | wc -l) (expected 0: denied by pods/ReplicaSets policy)"
  note "3: Deployment on ful-east-1" "$placed"
  note "3: hub Deployment status" "$(hub -n "$n" get deploy dep -o jsonpath='{range .status.conditions[*]}{.type}={.status}/{.reason} {end}' 2>&1)"
  evidence "3: hub deployment" hub -n "$n" get deploy dep -o yaml
  evidence "3: hub events" hub -n "$n" get events --sort-by=.lastTimestamp
  evidence "3: generated policies" hub -n "$n" get placementpolicies.placement.kubefleet.dev -o yaml
}

cleanup() {
  local n; n=$(id)
  hub delete validatingadmissionpolicy "$n-vap" --ignore-not-found >/dev/null 2>&1
  hub -n "$n" annotate configmap cm kubefleet.dev/cluster-selectors- >/dev/null 2>&1
  hub -n "$n" annotate deployment dep kubefleet.dev/cluster-selectors- >/dev/null 2>&1
  local i; for i in $(seq 24); do [[ -z "$(hub -n "$n" get placementpolicies.placement.kubefleet.dev -o name 2>/dev/null)" ]] && break; sleep 5; done
  hub -n "$n" delete placementpolicies.placement.kubefleet.dev --all --wait=false >/dev/null 2>&1
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  rm -f /tmp/$n-annotated.yaml
  return 0
}
