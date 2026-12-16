#!/usr/bin/env bash
# H5: auto-rollout. Annotations on the POLICY (not the ConfigMap): kubefleet.dev/auto-rollout-enabled="true" and
# kubefleet.dev/auto-rollout-minimum-wait-period="1m" (1m is the lower bound, controller.go:47).
# Timestamp annotation kubefleet.dev/auto-rollout-last-rollout-attempt-timestamp is RFC3339Nano (rollout.go:140).
# The hold window is measured from the first attempt timestamp: held until ts1+45s; if that is already past
# (slow first rollout) the hold step is recorded as a NOTE instead of a failure.

h5_all_v() { local c; for c in "${MEMBERS[@]}"; do cm_data_is "$c" "$1" cm v "$2" || return 1; done; }
h5_ts() { hub -n "$1" get placementpolicies.placement.kubefleet.dev "$1" -o jsonpath='{.metadata.annotations.kubefleet\.dev/auto-rollout-last-rollout-attempt-timestamp}'; }
h5_ts_set() { [[ -n "$(h5_ts "$1")" ]]; }
h5_epoch() { jq -rn --arg t "$1" '$t | sub("\\.[0-9]+Z$";"Z") | fromdateiso8601'; }
h5_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$1" Synchronized True; }
h5_pending() { hub -n "$1" get placementpolicies.placement.kubefleet.dev "$1" -o json |
  jq -e '.status.conditions[]? | select(.type=="Synchronized" and .status=="False" and .reason=="ResourcesChangedPendingRollout")' >/dev/null; }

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
  wait_for 240 "initial v=1 on all clusters" h5_all_v "$n" 1
  wait_for 120 "policy Synchronized" h5_synced "$n"
  [[ -z "$(h5_ts "$n")" ]] && pass "no auto-rollout attempt for initial placement" || note "initial placement" "timestamp already set: $(h5_ts "$n")"
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"2"}}' >/dev/null || { fail "update to v=2" failed; return; }
  wait_for 300 "v=2 reaches all members without a staged update run" h5_all_v "$n" 2
  wait_for 60 "last-rollout-attempt timestamp annotation appears" h5_ts_set "$n"
  local ts1; ts1=$(h5_ts "$n")
  wait_for 120 "policy Synchronized after first auto-rollout" h5_synced "$n"
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"3"}}' >/dev/null || { fail "update to v=3" failed; return; }
  wait_for 60 "second change reported ResourcesChangedPendingRollout" h5_pending "$n"
  local hold=$(( $(h5_epoch "$ts1") + 45 - $(date +%s) ))
  if (( hold >= 5 )); then
    hold_for "$hold" "members keep v=2 until 45s after the first attempt" h5_all_v "$n" 2
  else
    note "hold window" "only ${hold}s of the 45s hold left; first rollout settled too slowly to observe"
  fi
  wait_for 180 "v=3 reaches all members after the minimum wait" h5_all_v "$n" 3
  local ts2; ts2=$(h5_ts "$n")
  local delta=$(( $(h5_epoch "$ts2") - $(h5_epoch "$ts1") ))
  (( delta >= 60 )) && pass "second attempt >= 60s after first" "delta=${delta}s" || fail "second attempt >= 60s after first" "delta=${delta}s ts1=$ts1 ts2=$ts2"
  wait_for 120 "policy Synchronized at end" h5_synced "$n"
  evidence "policy" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "bindings" hub -n "$n" get placementbindings.placement.kubefleet.dev -o yaml
}

cleanup() {
  local n; n=$(id)
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
