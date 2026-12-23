#!/usr/bin/env bash
# E5: auto-rollout vs staged update run contention, then a hub-agent restart mid-rollout.
# Mirrors the "coexist" e2e (placement_policy_auto_rollout_test.go:349-440): a run created when nothing has changed
# rolls out the current snapshot and waits at its after-stage approval, holding the binding manager role
# (controllerName "staged-update-run"). Then the CM changes; auto-rollout must not claim the role. After approval the run
# completes and auto-rollout retries on a backoff (up to ~4m). Restart (per coordinator): the hub agent has ONE replica,
# so the single pod selected by the Deployment's selector is deleted right after the next change (while auto-rollout is
# due) and the Deployment must become ready again; no leader-failover is assumed.

e5_all_v() { local c; for c in "${MEMBERS[@]}"; do cm_data_is "$c" "$1" cm v "$2" || return 1; done; }
e5_ar() { hub get stagedupdateruns.rollout.kubefleet.dev "$2" -n "$1" -o json |
  jq -er '.status.stages[0].afterStageTasks[]? | select(.type=="Approval") | .approvalRequestName // empty'; }
e5_ar_exists() { local a; a=$(e5_ar "$1" "$2") && hub get approvalrequests.rollout.kubefleet.dev "$a" -n "$1" >/dev/null; }
e5_approve() {
  local ns=$1 a obj gen conds
  a=$(e5_ar "$ns" "$2") || return 1
  obj=$(hub get approvalrequests.rollout.kubefleet.dev "$a" -n "$ns" -o json) || return 1
  gen=$(echo "$obj" | jq .metadata.generation)
  conds=$(echo "$obj" | jq -c --argjson g "$gen" --arg t "$(date -u +%FT%TZ)" \
    '[(.status.conditions // [])[] | select(.type!="Approved")] + [{type:"Approved",status:"True",reason:"ApprovedByBugBash",message:"approved",lastTransitionTime:$t,observedGeneration:$g}]')
  hub patch approvalrequests.rollout.kubefleet.dev "$a" -n "$ns" --subresource=status --type=merge -p "{\"status\":{\"conditions\":$conds}}"
}
e5_pol() { hub -n "$1" get placementpolicies.placement.kubefleet.dev "$1" -o json; }
e5_bm_is_run() { e5_pol "$1" | jq -e '.status.bindingManager.controllerName=="staged-update-run"' >/dev/null; }
e5_bm_none() { e5_pol "$1" | jq -e '.status.bindingManager == null' >/dev/null; }
e5_no_attempt() { e5_pol "$1" | jq -e '.metadata.annotations["kubefleet.dev/auto-rollout-last-rollout-attempt-timestamp"] == null' >/dev/null; }
e5_held() { e5_all_v "$1" 1 && e5_no_attempt "$1" && e5_bm_is_run "$1"; }
e5_synced() { cond_is placementpolicies.placement.kubefleet.dev "$1" "$1" Synchronized True; }
e5_retry() { local i; for i in $(seq 20); do "$@" && return 0; sleep 5; done; return 1; }
e5_hub_sel() { hub -n fleet-system get deploy hub-agent -o json | jq -r '.spec.selector.matchLabels | to_entries | map("\(.key)=\(.value)") | join(",")'; }
e5_hub_ready() { # none of the old pods, deployment fully available
  local old=$1 cur
  cur=$(hub -n fleet-system get pods -l "$(e5_hub_sel)" -o name 2>/dev/null) || return 1
  [[ -n "$cur" ]] || return 1
  [[ -z "$old" ]] || ! grep -qxF -f <(echo "$old") <(echo "$cur") || { echo "old pod still present"; return 1; }
  hub -n fleet-system get deploy hub-agent -o json | jq -e '.status.readyReplicas == .spec.replicas and .status.updatedReplicas == .spec.replicas and (.spec.replicas>0)' >/dev/null
}
e5_bindings_ok() { hub -n "$1" get placementbindings.placement.kubefleet.dev -o json | jq -e --arg p "$1" '
  [.items[] | select(.spec.placementPolicyName==$p) | .spec.clusterName] as $c | ($c|length)==3 and ($c|unique|length)==3' >/dev/null; }

run() {
  local n; n=$(id); local PP=placementpolicies.placement.kubefleet.dev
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
---
apiVersion: rollout.kubefleet.dev/v1alpha1
kind: StagedUpdateStrategy
metadata: {name: $n, namespace: $n}
spec:
  stages:
  - name: all
    labelSelector:
      matchExpressions:
      - {key: kubefleet.dev/cluster-alias, operator: Exists}
    afterStageTasks:
    - type: Approval
EOF
  wait_for 240 "initial v=1 on all clusters" e5_all_v "$n" 1 || return
  wait_for 120 "policy Synchronized" e5_synced "$n"
  hub apply -f - <<EOF >/dev/null || { fail "create run" failed; return; }
apiVersion: rollout.kubefleet.dev/v1alpha1
kind: StagedUpdateRun
metadata: {name: $n, namespace: $n}
spec: {placementPolicyName: $n, stagedUpdateStrategyName: $n}
EOF
  wait_for 300 "run waits for approval (ApprovalRequest created)" e5_ar_exists "$n" "$n" || return
  wait_for 60 "policy shows staged-update-run in charge of the rollout" e5_bm_is_run "$n"
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"2"}}' >/dev/null || { fail "update to v=2" failed; return; }
  wait_for 60 "change reported ResourcesChangedPendingRollout" bash -c "kubectl --kubeconfig $KC/$HUB -n $n get $PP $n -o json | jq -e '.status.conditions[]? | select(.type==\"Synchronized\" and .reason==\"ResourcesChangedPendingRollout\")' >/dev/null"
  hold_for 45 "while the run waits: auto-rollout does not roll out (members v=1, no attempt recorded, the run stays in charge)" e5_held "$n"
  evidence "policy while run waits" hub -n "$n" get $PP "$n" -o yaml
  wait_for 60 "approve the stage" e5_approve "$n" "$n"
  wait_for 300 "run Completed=True" cond_is stagedupdateruns.rollout.kubefleet.dev "$n" "$n" Completed True
  wait_for 300 "auto-rollout then rolls v=2 out to all members (it retries for up to 4 minutes)" e5_all_v "$n" 2
  wait_for 120 "policy Synchronized" e5_synced "$n"
  wait_for 60 "nothing is in charge of the rollout any more" e5_bm_none "$n"
  evidence "run" hub -n "$n" get stagedupdateruns.rollout.kubefleet.dev "$n" -o yaml
  # hub restart mid-rollout of another change
  local old; old=$(hub -n fleet-system get pods -l "$(e5_hub_sel)" -o name)
  evidence "hub-agent pods + leases before restart" hub -n fleet-system get pods,leases
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"3"}}' >/dev/null || { fail "update to v=3" failed; return; }
  # The hub agent serves the fleet pod webhook (failurePolicy Fail), so with one replica its replacement pod is
  # rejected while it is down (reported separately). Remove the webhook config with the pod, as a second replica would
  # keep the webhook up; the hub agent re-creates the config on start.
  hub delete validatingwebhookconfiguration fleet-validating-webhook-configuration --ignore-not-found >/dev/null
  hub -n fleet-system delete pod -l "$(e5_hub_sel)" --wait=false >/dev/null && pass "deleted hub-agent pod(s)" "$(echo $old)" || fail "delete hub-agent pod" failed
  wait_for 300 "hub-agent Deployment ready again with new pod(s)" e5_hub_ready "$old"
  wait_for 300 "v=3 reaches all members after the restart" e5_all_v "$n" 3
  wait_for 180 "policy Synchronized after restart" e5_synced "$n"
  wait_for 120 "nothing is left in charge after the restart" e5_bm_none "$n"
  wait_for 60 "exactly one binding per cluster (no duplicates)" e5_bindings_ok "$n"
  evidence "policy final" hub -n "$n" get $PP "$n" -o yaml
  evidence "hub-agent pods after restart" hub -n fleet-system get pods
}

cleanup() {
  local n; n=$(id)
  e5_retry e5_hub_ready "" || note "cleanup" "hub-agent not ready"
  delete_and_wait stagedupdateruns.rollout.kubefleet.dev "$n" "$n" 240
  delete_and_wait stagedupdatestrategies.rollout.kubefleet.dev "$n" "$n" 120
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
