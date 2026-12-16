#!/usr/bin/env bash
# Helpers of the adversarial scenarios (AH* hub, AV* validation/admission, AP* provider). Every
# assertion states the CORRECT behaviour: a FAIL is a candidate defect, to be reconfirmed.
GHOST=ghost.fulfiller.kubefleet.dev          # no provider runs under this name
TRANSIENT=transient.fulfiller.kubefleet.dev  # accepts, then never finishes provisioning
FAILPERM=failperm.fulfiller.kubefleet.dev
NEVERJOIN=neverjoin.fulfiller.kubefleet.dev
FUL_NS=fleet-fulfiller
FIN=kubefleet.dev/fulfiller

# claim_cond <ns> <policy> <type> <status>: the condition, whatever its reason.
claim_cond() {
  claims "$1" "$2" | jq -e --arg t "$3" --arg s "$4" 'length>=1 and (.[0].status.conditions // [] | any(.type==$t and .status==$s))' >/dev/null \
    || { echo "claims: $(claims_brief "$1" "$2")"; return 1; }
}
# claim_ended <ns> <policy>: the claim is gone, expired or failed.
claim_ended() {
  claims "$1" "$2" | jq -e 'length==0 or (.[0].status.conditions // [] | any((.type=="Expired" and .status=="True") or (.type=="Completed" and .status=="False" and .reason=="Failed")))' >/dev/null \
    || { echo "claims: $(claims_brief "$1" "$2")"; return 1; }
}
claim_uids() { claims "$1" "$2" | jq -r '[.[].metadata.uid] | sort | join(",")'; }
claim_uids_are() { local u; u=$(claim_uids "$1" "$2"); [[ "$u" == "$3" ]] || { echo "uids=$u, want $3"; return 1; }; }
claim_has_finalizer() { hub get $CC "$1" -o json | jq -e --arg f "$FIN" '.metadata.finalizers // [] | index($f)' >/dev/null; }
# ns_claims <ns>: every claim whose policy reference points into the namespace.
ns_claims() { hub get $CC -o json | jq -c --arg ns "$1" '[.items[] | select((.spec.placementPolicyRef.namespace // "")==$ns)]'; }
approved_in_ns() { ns_claims "$1" | jq '[.[] | select(any(.status.conditions[]?; .type=="Approved" and .status=="True"))] | length'; }

# add_cond <user or ""> <claim> <type> <status> <reason> [lastTransitionTime]: append one condition
# with a JSON patch, leaving every existing entry (Approved included) byte-identical.
add_cond() {
  local as=(); [[ -n "$1" ]] && as=(--as "$1")
  local t=${6:-$(date -u +%FT%TZ)}
  hub ${as[@]+"${as[@]}"} patch $CC "$2" --subresource=status --type=json \
    -p "[{\"op\":\"add\",\"path\":\"/status/conditions/-\",\"value\":{\"type\":\"$3\",\"status\":\"$4\",\"reason\":\"$5\",\"message\":\"forged by the bug bash\",\"lastTransitionTime\":\"$t\"}}]"
}
# forge_completed <user> <claim> <clusterName> [time]: Completed=True/Fulfilled plus the cluster name.
forge_completed() {
  local as=(); [[ -n "$1" ]] && as=(--as "$1")
  local t=${4:-$(date -u +%FT%TZ)}
  hub ${as[@]+"${as[@]}"} patch $CC "$2" --subresource=status --type=json \
    -p "[{\"op\":\"add\",\"path\":\"/status/conditions/-\",\"value\":{\"type\":\"Completed\",\"status\":\"True\",\"reason\":\"Fulfilled\",\"message\":\"forged by the bug bash\",\"lastTransitionTime\":\"$t\"}},{\"op\":\"add\",\"path\":\"/status/provisionedClusterName\",\"value\":\"$3\"}]"
}

# prov_scale <deployment> <replicas>: a provider goes away / comes back.
prov_scale() {
  hub -n $FUL_NS scale deploy "$1" --replicas="$2" >/dev/null || { fail "setup: scale $1 to $2" "refused"; return 1; }
  if [[ "$2" == 0 ]]; then wait_no_pods 90 $FUL_NS "app=$1"
  else hub -n $FUL_NS rollout status "deploy/$1" --timeout=180s >/dev/null 2>&1; fi || { fail "setup: scale $1 to $2" "not done in time"; return 1; }
}
hub_scale() {
  hub -n fleet-system scale deploy hub-agent --replicas="$1" >/dev/null || { fail "setup: scale the hub agent to $1" "refused"; return 1; }
  if [[ "$1" == 0 ]]; then wait_no_pods 120 fleet-system "app.kubernetes.io/name=hub-agent"
  else hub -n fleet-system rollout status deploy/hub-agent --timeout=300s >/dev/null 2>&1; fi || { fail "setup: scale the hub agent to $1" "not done in time"; return 1; }
}
# wait_no_pods <timeout> <ns> <selector>: the API server answered, and no pod matches any more.
wait_no_pods() {
  local s=$SECONDS out
  until out=$(hub -n "$2" get pods -l "$3" -o name 2>/dev/null) && [[ -z "$out" ]]; do (( SECONDS - s > $1 )) && return 1; sleep 2; done
}
hub_log() { hub -n fleet-system logs deploy/hub-agent --since="${1:-10m}" 2>/dev/null; }

# adv_cleanup <ns> [class...]: everything back to normal first (hub agent, providers), then the
# finalizers the scenario may have stranded, then the usual cleanup.
adv_cleanup() {
  local ns=$1
  hub_scale 1
  local d; for d in ref ref-failperm ref-transient ref-neverjoin; do
    [[ "$(hub -n $FUL_NS get deploy "$d" -o jsonpath='{.spec.replicas}')" == 1 ]] || prov_scale "$d" 1
  done
  hub delete $PP --all -n "$ns" --ignore-not-found --wait=false >/dev/null 2>&1
  sleep 20   # a running provider gets its chance to clean up before the finalizers are forced
  ns_claims "$ns" | jq -r '.[].metadata.name' | while read -r c; do
    hub delete $CC "$c" --ignore-not-found --wait=false >/dev/null 2>&1
    hub patch $CC "$c" --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1
  done
  ful_cleanup "$@"
  local s=$SECONDS; while hub get ns "$ns" >/dev/null 2>&1 && (( SECONDS - s < 120 )); do sleep 3; done
}

# --- customer scenarios (C*) ---
# clusters_sel <label selector>: names of the member clusters matching it.
clusters_sel() { hub get $MC -l "$1" -o json | jq -r '.items[].metadata.name'; }
clusters_sel_count_is() { local n; n=$(hub get $MC -l "$1" -o json | jq '.items|length'); [[ -n "$n" ]] || return 1; [[ "$n" == "$2" ]] || { echo "clusters with $1 = $n, want $2: $(clusters_sel "$1" | tr '\n' ' ')"; return 1; }; }
# rm_clusters_sel <label selector> [keep]: delete the matching clusters except <keep>, and wait.
rm_clusters_sel() {
  local m; for m in $(clusters_sel "$1"); do [[ "$m" == "${2:-}" ]] || hub delete $MC "$m" --ignore-not-found --wait=false >/dev/null 2>&1; done
  local s=$SECONDS; while [[ -n "$(clusters_sel "$1" | grep -v -x "${2:-none}")" ]] && (( SECONDS - s < 240 )); do sleep 5; done
}
is_bound_to() { bound_clusters "$1" "$2" | grep -q -x "$3" || { echo "bound: $(bound_clusters "$1" "$2" | tr '\n' ' '), want $3 among them"; return 1; }; }
has_cm() { mem "$1" get configmap app -n "$2" >/dev/null 2>&1 || { echo "ConfigMap app not on $1"; return 1; }; }
