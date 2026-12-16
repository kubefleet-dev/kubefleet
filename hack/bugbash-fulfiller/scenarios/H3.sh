#!/usr/bin/env bash
# H3: annotation-based placement on a Deployment (kubefleet.dev/cluster-selectors).
# Adaptation: in the annotation, "region" is a SHORTHAND for topology.kubernetes.io/region (parser.go shorthandLabelKeys),
# not the literal label region=east. If the members carry topology.kubernetes.io/region east/west the e2e format
# "region=east,count=2" is used; otherwise falls back to alias= (kubefleet.dev/cluster-alias, seeded with the cluster name):
# "alias=ful-east-1,count=1;alias=ful-east-2,count=1". Generated policy found by parent-* labels (annotation_placement_test.go:50).

h3_label() { hub get membercluster "$1" -o jsonpath='{.metadata.labels.topology\.kubernetes\.io/region}' 2>/dev/null; }
h3_sel() { # east|west
  if [[ "$(h3_label ful-east-1)" == east && "$(h3_label ful-east-2)" == east && "$(h3_label ful-west-1)" == west ]]; then
    [[ $1 == east ]] && echo "region=east,count=2" || echo "region=west,count=1"
  else
    [[ $1 == east ]] && echo "alias=ful-east-1,count=1;alias=ful-east-2,count=1" || echo "alias=ful-west-1,count=1"
  fi
}
h3_pols() { hub -n "$1" get placementpolicies.placement.kubefleet.dev -o name \
  -l "placement.kubefleet.dev/parent-api-group=apps,placement.kubefleet.dev/parent-kind=Deployment,placement.kubefleet.dev/parent-name=$1"; }
h3_one() { [[ "$(h3_pols "$1" | grep -c .)" == 1 ]]; }
h3_none() { hub get $PP -n "$1" -o name >/dev/null 2>&1 && [[ "$(h3_pols "$1" | grep -c .)" == 0 ]]; }
h3_owned() { local p; p=$(h3_pols "$1" | head -1); [[ -n "$p" ]] || return 1; hub -n "$1" get "$p" -o json | jq -e '.metadata.ownerReferences[]? | select(.kind=="Deployment")' >/dev/null; }
h3_on() { # ns cluster...
  local ns=$1 c; shift
  for c in "$@"; do [[ "$(mem "$c" get deploy "$ns" -n "$ns" -o jsonpath='{.status.availableReplicas}' 2>&1)" == 1 ]] || { echo "not available on $c"; return 1; }; done
}
h3_off() { local ns=$1 c; shift; for c in "$@"; do absent_on "$c" deployment "$ns" "$ns" || return 1; done; }
h3_alias_ready() { local c; for c in "${MEMBERS[@]}"; do [[ "$(hub get membercluster "$c" -o jsonpath='{.metadata.labels.kubefleet\.dev/cluster-alias}')" == "$c" ]] || return 1; done; }

run() {
  local n; n=$(id)
  local img=${NGINX_IMAGE:-mcr.microsoft.com/oss/nginx/nginx:1.15.5-alpine}
  wait_for 120 "member clusters carry the cluster-alias label" h3_alias_ready || return
  local east west; east=$(h3_sel east); west=$(h3_sel west)
  note "annotation values" "east='$east' west='$west'"
  ensure_hub_ns "$n"
  hub apply -f - <<EOF || { fail "setup" "apply failed"; return; }
apiVersion: apps/v1
kind: Deployment
metadata:
  name: $n
  namespace: $n
  annotations:
    kubefleet.dev/cluster-selectors: "$east"
spec:
  replicas: 1
  selector: {matchLabels: {app: $n}}
  template:
    metadata: {labels: {app: $n}}
    spec:
      containers:
      - name: nginx
        image: $img
EOF
  wait_for 60 "exactly one generated PlacementPolicy exists" h3_one "$n"
  wait_for 30 "generated policy is owned by the Deployment" h3_owned "$n"
  wait_for 240 "Deployment available on both east clusters" h3_on "$n" ful-east-1 ful-east-2
  hold_for 15 "Deployment absent on ful-west-1" h3_off "$n" ful-west-1
  evidence "generated policy (east)" hub -n "$n" get placementpolicies.placement.kubefleet.dev -o yaml
  hub -n "$n" annotate deployment "$n" --overwrite "kubefleet.dev/cluster-selectors=$west" >/dev/null || fail "annotate west" "failed"
  wait_for 240 "after change to west: Deployment available on ful-west-1" h3_on "$n" ful-west-1
  wait_for 180 "after change to west: Deployment left both east clusters" h3_off "$n" ful-east-1 ful-east-2
  wait_for 30 "still exactly one generated policy" h3_one "$n"
  evidence "generated policy (west)" hub -n "$n" get placementpolicies.placement.kubefleet.dev -o yaml
  hub -n "$n" annotate deployment "$n" kubefleet.dev/cluster-selectors- >/dev/null || fail "remove annotation" "failed"
  wait_for 90 "annotation removed: generated policy deleted" h3_none "$n"
  wait_for 180 "annotation removed: Deployment withdrawn from all members" h3_off "$n" "${MEMBERS[@]}"
  evidence "events" hub -n "$n" get events --sort-by=.lastTimestamp
}

cleanup() {
  local n; n=$(id)
  hub -n "$n" annotate deployment "$n" kubefleet.dev/cluster-selectors- >/dev/null 2>&1
  local i; for i in $(seq 24); do h3_none "$n" 2>/dev/null && break; sleep 5; done
  hub -n "$n" delete placementpolicies.placement.kubefleet.dev --all --wait=false >/dev/null 2>&1
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
