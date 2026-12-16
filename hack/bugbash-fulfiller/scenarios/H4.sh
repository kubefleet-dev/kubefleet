#!/usr/bin/env bash
# H4: staged update run with a canary stage + approval, namespaced PlacementPolicy to all clusters.
# No policy setting is needed: the initial placement binds directly, later resource changes wait for a run
# (staged_update_run_test.go:104-215). Clusters are not relabelled: stages select on the seeded alias label
# kubefleet.dev/cluster-alias (canary = ful-east-1, prod = NotIn ful-east-1). Approval = status condition Approved=True
# with observedGeneration (placement_policy_utils_test.go:968).

h4_alias_ready() { local c; for c in "${MEMBERS[@]}"; do [[ "$(hub get membercluster "$c" -o jsonpath='{.metadata.labels.kubefleet\.dev/cluster-alias}')" == "$c" ]] || return 1; done; }
h4_all_v() { local c; for c in "${MEMBERS[@]}"; do cm_data_is "$c" "$1" cm v "$2" || return 1; done; }
h4_ar() { hub get stagedupdateruns.rollout.kubefleet.dev "$2" -n "$1" -o json |
  jq -er '.status.stages[0].afterStageTasks[]? | select(.type=="Approval") | .approvalRequestName // empty'; }
h4_ar_exists() { local a; a=$(h4_ar "$1" "$2") && hub get approvalrequests.rollout.kubefleet.dev "$a" -n "$1" >/dev/null; }
h4_approve() { # ns run
  local ns=$1 a gen conds
  a=$(h4_ar "$ns" "$2") || return 1
  local obj; obj=$(hub get approvalrequests.rollout.kubefleet.dev "$a" -n "$ns" -o json) || return 1
  gen=$(echo "$obj" | jq .metadata.generation)
  conds=$(echo "$obj" | jq -c --argjson g "$gen" --arg t "$(date -u +%FT%TZ)" \
    '[(.status.conditions // [])[] | select(.type!="Approved")] + [{type:"Approved",status:"True",reason:"ApprovedByBugBash",message:"approved",lastTransitionTime:$t,observedGeneration:$g}]')
  hub patch approvalrequests.rollout.kubefleet.dev "$a" -n "$ns" --subresource=status --type=merge -p "{\"status\":{\"conditions\":$conds}}"
}
h4_canary_only() { # ns : east-1 v2, others v1
  cm_data_is ful-east-1 "$1" cm v 2 && cm_data_is ful-east-2 "$1" cm v 1 && cm_data_is ful-west-1 "$1" cm v 1
}
h4_bm_released() { hub -n "$1" get placementpolicies.placement.kubefleet.dev "$1" -o json | jq -e '.status.bindingManager == null' >/dev/null; }

run() {
  local n; n=$(id)
  local PP=placementpolicies.placement.kubefleet.dev
  wait_for 120 "member clusters carry the cluster-alias label" h4_alias_ready || return
  ensure_hub_ns "$n"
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
---
apiVersion: rollout.kubefleet.dev/v1alpha1
kind: StagedUpdateStrategy
metadata: {name: $n, namespace: $n}
spec:
  stages:
  - name: canary
    labelSelector:
      matchLabels:
        kubefleet.dev/cluster-alias: ful-east-1
    afterStageTasks:
    - type: Approval
  - name: prod
    labelSelector:
      matchExpressions:
      - key: kubefleet.dev/cluster-alias
        operator: NotIn
        values: [ful-east-1]
EOF
  wait_for 240 "initial v=1 on all 3 clusters (no run needed)" h4_all_v "$n" 1
  hub -n "$n" patch configmap cm --type=merge -p '{"data":{"v":"2"}}' >/dev/null || { fail "update CM" "failed"; return; }
  hub apply -f - <<EOF || { fail "create run" "failed"; return; }
apiVersion: rollout.kubefleet.dev/v1alpha1
kind: StagedUpdateRun
metadata: {name: $n, namespace: $n}
spec: {placementPolicyName: $n, stagedUpdateStrategyName: $n}
EOF
  wait_for 120 "run Initialized" cond_is stagedupdateruns.rollout.kubefleet.dev "$n" "$n" Initialized True
  wait_for 300 "canary ful-east-1 has v=2, others still v=1" h4_canary_only "$n"
  wait_for 300 "ApprovalRequest for canary stage created" h4_ar_exists "$n" "$n"
  hold_for 30 "while waiting for approvalMode: others hold v=1, canary v=2" h4_canary_only "$n"
  evidence "run before approval" hub -n "$n" get stagedupdateruns.rollout.kubefleet.dev "$n" -o yaml
  evidence "policy before approval" hub -n "$n" get $PP "$n" -o yaml
  wait_for 60 "approve the ApprovalRequest" h4_approve "$n" "$n"
  wait_for 300 "all clusters v=2" h4_all_v "$n" 2
  wait_for 300 "run Completed=True" cond_is stagedupdateruns.rollout.kubefleet.dev "$n" "$n" Completed True
  wait_for 120 "the run hands the rollout back" h4_bm_released "$n"
  evidence "run final" hub -n "$n" get stagedupdateruns.rollout.kubefleet.dev "$n" -o yaml
  evidence "approval requests" hub -n "$n" get approvalrequests.rollout.kubefleet.dev -o yaml
}

cleanup() {
  local n; n=$(id)
  delete_and_wait stagedupdateruns.rollout.kubefleet.dev "$n" "$n" 240
  delete_and_wait stagedupdatestrategies.rollout.kubefleet.dev "$n" "$n" 120
  delete_and_wait placementpolicies.placement.kubefleet.dev "$n" "$n" 240
  delete_and_wait namespace "" "$n" 180
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
  return 0
}
