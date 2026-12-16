#!/usr/bin/env bash
# E1: MemberCluster ful-west-1 deleted while a policy places a ConfigMap on all clusters; then re-created.
# Observations (binding timing, leftover ConfigMap/AppliedWork on the member, MC final state) are NOTEs.
# Re-creation is PASS/FAIL. The MC is saved (whitelisted: labels, annotations, spec) in ConfigMap
# fleet-e2e-runner/e1-mc-backup so cleanup() can restore it even if run() died. The member agent is never touched.
# Last resort in cleanup: if the MC is stuck Terminating >300s its finalizers are removed so it can be re-created.

e1_mc() { echo ful-west-1; }
e1_save() {
  hub -n "$RUNNER_NS" get configmap e1-mc-backup >/dev/null 2>&1 && return 0
  local j; j=$(hub get membercluster ful-west-1 -o json) || return 1
  [[ -z "$(echo "$j" | jq -r '.metadata.deletionTimestamp // empty')" ]] || return 1
  echo "$j" | jq '{apiVersion, kind, metadata: {name: .metadata.name, labels: (.metadata.labels // {}),
    annotations: ((.metadata.annotations // {}) | del(."kubectl.kubernetes.io/last-applied-configuration"))}, spec}' >/tmp/e1-mc.json || return 1
  hub -n "$RUNNER_NS" create configmap e1-mc-backup --from-file=mc.json=/tmp/e1-mc.json >/dev/null
}
e1_joined() {
  hub get membercluster ful-west-1 -o json | jq -e '
    ([.status.agentStatus[]? | select(.type=="MemberAgent") | .conditions[]? | select((.type=="Joined" or .type=="Healthy") and .status=="True")] | length) >= 2
    and ([.status.conditions[]? | select(.type=="Joined" and .status=="True")] | length) >= 1' >/dev/null
}
e1_recreate() {
  local start=$SECONDS
  while hub get membercluster ful-west-1 >/dev/null 2>&1; do   # exists (maybe Terminating)
    if [[ -z "$(hub get membercluster ful-west-1 -o jsonpath='{.metadata.deletionTimestamp}' 2>/dev/null)" ]]; then return 0; fi
    if (( SECONDS - start > 300 )); then
      note "e1_recreate" "MC stuck Terminating >300s; removing finalizers as last resort"
      hub patch membercluster ful-west-1 --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1
    fi
    (( SECONDS - start > 420 )) && return 1
    sleep 5
  done
  local src=/tmp/e1-restore.json
  if hub -n "$RUNNER_NS" get configmap e1-mc-backup -o jsonpath='{.data.mc\.json}' >$src 2>/dev/null && [[ -s $src ]]; then :
  elif [[ -s /tmp/e1-mc.json ]]; then src=/tmp/e1-mc.json
  else echo "no backup of the MemberCluster"; return 1; fi
  hub create -f $src
}
e1_ensure() { # used by run (as a step) and cleanup
  e1_recreate || return 1
  local i; for i in $(seq 120); do e1_joined 2>/dev/null && return 0; sleep 5; done
  return 1
}
e1_all_cm() { local c; for c in "${MEMBERS[@]}"; do cm_data_is "$c" "$1" cm v 1 || return 1; done; }
e1_bind_uid() { hub -n "$1" get placementbindings.placement.kubefleet.dev -o json |
  jq -r '.items[] | select(.spec.clusterName=="ful-west-1") | .metadata.uid' | head -1; }
e1_bind_absent() { [[ -z "$(e1_bind_uid "$1")" ]]; }
e1_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$1" Synchronized True; }
e1_new_binding() { local u; u=$(e1_bind_uid "$1"); [[ -n "$u" && "$u" != "$2" ]]; }

run() {
  local n; n=$(id)
  ensure_hub_ns "$n"
  e1_save || { fail "save MemberCluster YAML" "could not back up ful-west-1"; return; }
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
  resourceSelectors:
  - {apiVersion: v1, kind: ConfigMap, name: cm}
EOF
  wait_for 240 "ConfigMap placed on all 3 clusters" e1_all_cm "$n" || return
  wait_for 120 "policy Synchronized" e1_synced "$n"
  local olduid; olduid=$(e1_bind_uid "$n")
  note "ful-west-1 binding before delete" "uid=$olduid"
  evidence "MemberCluster before delete" hub get membercluster ful-west-1 -o yaml
  local t0=$SECONDS
  hub delete membercluster ful-west-1 --wait=false >/dev/null || { fail "delete MemberCluster" "failed"; return; }
  # observations
  local i bind_gone=no mc_gone=no
  for i in $(seq 60); do
    [[ $bind_gone == no ]] && e1_bind_absent "$n" && { bind_gone=$((SECONDS - t0)); note "binding disappeared" "after ${bind_gone}s"; }
    [[ $mc_gone == no ]] && ! hub get membercluster ful-west-1 >/dev/null 2>&1 && { mc_gone=$((SECONDS - t0)); note "MemberCluster object gone" "after ${mc_gone}s"; }
    [[ $bind_gone != no && $mc_gone != no ]] && break
    sleep 5
  done
  [[ $bind_gone == no ]] && note "binding disappeared" "NOT within 300s (KNOWN ISSUE candidate)"
  [[ $mc_gone == no ]] && note "MemberCluster object gone" "NOT within 300s: $(hub get membercluster ful-west-1 -o jsonpath='deletionTimestamp={.metadata.deletionTimestamp} finalizers={.metadata.finalizers}' 2>&1)"
  if mem ful-west-1 get configmap cm -n "$n" >/dev/null 2>&1; then note "ConfigMap on ful-west-1" "REMAINS after leave"; else note "ConfigMap on ful-west-1" "removed"; fi
  note "AppliedWorks on ful-west-1" "$(mem ful-west-1 get appliedworks.placement.kubefleet.dev --no-headers 2>&1 | tr '\n' ';')"
  note "policy status" "$(hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o jsonpath='{range .status.conditions[*]}{.type}={.status}/{.reason} {end}' 2>&1)"
  evidence "MemberCluster after delete" hub get membercluster ful-west-1 -o yaml
  evidence "policy after leave" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
  evidence "bindings after leave" hub -n "$n" get placementbindings.placement.kubefleet.dev -o yaml
  evidence "works on west reserved ns" hub -n fleet-member-ful-west-1 get works.placement.kubefleet.dev
  # re-create and rejoin
  wait_for 600 "MemberCluster ful-west-1 re-created and Joined+Healthy" e1_ensure
  evidence "MemberCluster after rejoin" hub get membercluster ful-west-1 -o yaml
  wait_for 300 "new binding for ful-west-1 (different UID than before)" e1_new_binding "$n" "$olduid"
  wait_for 300 "ConfigMap present on ful-west-1 again" cm_data_is ful-west-1 "$n" cm v 1
  wait_for 180 "policy Synchronized after rejoin" e1_synced "$n"
  evidence "policy final" hub -n "$n" get placementpolicies.placement.kubefleet.dev "$n" -o yaml
}

cleanup() {
  local n; n=$(id)
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  # guarantee ful-west-1 exists and is joined
  if e1_ensure; then
    hub -n "$RUNNER_NS" delete configmap e1-mc-backup --ignore-not-found >/dev/null 2>&1
  else
    note "cleanup" "FLEET BROKEN: ful-west-1 is not joined after cleanup (backup ConfigMap kept)"
    return 1
  fi
  return 0
}
