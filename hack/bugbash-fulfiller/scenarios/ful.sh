#!/usr/bin/env bash
# Claim fulfillment helpers, sourced by lib.sh.
PP=placementpolicies.placement.kubefleet.dev
CPP=clusterplacementpolicies.placement.kubefleet.dev
CC=clusterclaims.cluster.kubefleet.dev
CPC=clusterproviderclasses.cluster.kubefleet.dev
PB=placementbindings.placement.kubefleet.dev
MC=memberclusters.cluster.kubernetes-fleet.io
REF=reference.fulfiller.kubefleet.dev
NODECOUNT=kubernetes-fleet.io/node-count

# ns_setup <ns>: the namespace and the ConfigMap "app" every policy selects.
ns_setup() {
  hub apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata: {name: $1}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: app, namespace: $1}
data: {v: "1"}
EOF
}

# mkclass <name> <provisionerName> [extra spec lines, already indented by two spaces]
# Automatic approval unless the extra lines say otherwise.
mkclass() {
  local approval="  approvalMode: Automatic"
  [[ "${3:-}" == *"approvalMode:"* ]] && approval=""
  local extra="${3:-}"
  hub apply -f - <<EOF
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterProviderClass
metadata: {name: $1}
spec:
  provisionerName: $2
  parameters: {identity: ful-claimed-member}
$approval
$extra
EOF
}

# mkpolicy <ns> <name> <class or ""> <region> <count> [extra spec lines, indented by two spaces]
mkpolicy() {
  local classline=""; [[ -n "$3" ]] && classline="  clusterProviderClassName: $3"
  hub apply -f - <<EOF
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata: {name: $2, namespace: $1}
spec:
  resourceSelectors: [{apiVersion: v1, kind: ConfigMap, name: app}]
  clusterSelectors:
  - terms: [{matchLabels: {region: $4}}]
    count: $5
    whenUnfulfilled: AddClusterClaim
$classline
${6:-}
EOF
}

# claims <ns> <policy>: JSON array of the policy's cluster claims (ns "" for a cluster policy).
claims() {
  hub get $CC -o json | jq -c --arg ns "$1" --arg p "$2" \
    '[.items[] | select(.spec.placementPolicyRef.name==$p and ((.spec.placementPolicyRef.namespace // "")==$ns))]'
}
claims_brief() { claims "$1" "$2" | jq -c '[.[]|{name:.metadata.name,terms:.spec.clusterSelectorTerms,conds:[.status.conditions[]?|{type,status,reason,message}]}]'; }
claim_count_is() {
  local n; n=$(claims "$1" "$2" | jq length) || return 1
  [[ "$n" == "$3" ]] || { echo "claims=$n, want $3: $(claims_brief "$1" "$2")"; return 1; }
}
claim_name() { claims "$1" "$2" | jq -r '.[0].metadata.name // empty'; }
claim_uid() { claims "$1" "$2" | jq -r '.[0].metadata.uid // empty'; }
# claim_cond_is <ns> <policy> <type> <status> <reason>
claim_cond_is() {
  local c; c=$(claims "$1" "$2") || return 1
  echo "$c" | jq -e --arg t "$3" --arg s "$4" --arg r "$5" \
    'length>=1 and (.[0].status.conditions // [] | any(.type==$t and .status==$s and .reason==$r))' >/dev/null \
    || { echo "claims: $(claims_brief "$1" "$2")"; return 1; }
}
# claim_has_no_cond <ns> <policy> <type>
claim_has_no_cond() {
  local c; c=$(claims "$1" "$2") || return 1
  echo "$c" | jq -e --arg t "$3" 'length>=1 and (.[0].status.conditions // [] | all(.type!=$t))' >/dev/null \
    || { echo "claims: $(claims_brief "$1" "$2")"; return 1; }
}
claim_uid_is() { local u; u=$(claim_uid "$1" "$2"); [[ "$u" == "$3" ]] || { echo "uid=$u, want $3"; return 1; }; }
claim_uid_differs() { local u; u=$(claim_uid "$1" "$2"); [[ -n "$u" && "$u" != "$3" ]] || { echo "uid=$u (old $3)"; return 1; }; }

# bindings_count_is <ns> <policy> <n>
bindings_count_is() {
  local n; n=$(hub get $PB -n "$1" -o json | jq --arg p "$2" '[.items[] | select(any(.metadata.ownerReferences[]?; .name==$p))] | length') || return 1
  [[ "$n" == "$3" ]] || { echo "bindings=$n, want $3"; return 1; }
}
bound_clusters() { hub get $PB -n "$1" -o json | jq -r --arg p "$2" '.items[] | select(any(.metadata.ownerReferences[]?; .name==$p)) | .spec.clusterName'; }
# joined_clusters_is <region> <n>: MemberClusters carrying region=<region> with Joined=True.
joined_clusters_is() {
  local n; n=$(hub get $MC -l "region=$1" -o json | jq '[.items[] | select(any(.status.conditions[]?; .type=="Joined" and .status=="True"))] | length') || return 1
  [[ "$n" == "$2" ]] || { echo "joined region=$1 clusters=$n, want $2"; return 1; }
}
clusters_count_is() {
  local n; n=$(hub get $MC -l "region=$1" -o json | jq '.items | length') || return 1
  [[ "$n" == "$2" ]] || { echo "region=$1 clusters=$n, want $2"; return 1; }
}
sched_msg() { hub get $PP "$2" -n "$1" -o json | jq -r '.status.conditions[]? | select(.type=="Scheduled") | "\(.status)/\(.reason): \(.message)"'; }
# sched_msg_has <ns> <policy> <regex>
sched_msg_has() {
  local m; m=$(sched_msg "$1" "$2") || return 1
  echo "$m" | grep -Eqi "$3" || { echo "Scheduled = $m"; return 1; }
}
# event_seen <ns> <reason>
event_seen() { hub get events -n "$1" -o json | jq -e --arg r "$2" 'any(.items[]; .reason==$r)' >/dev/null || { echo "no $2 event in $1"; return 1; }; }

# set_claim_cond <user or ""> <claim> <type> <status> <reason>: rewrite the conditions as read, with
# that one replaced. The resourceVersion read goes along, so a concurrent write is not undone.
set_claim_cond() {
  local as=(); [[ -n "$1" ]] && as=(--as "$1")
  local i now patch out
  for i in 1 2 3 4 5; do
    now=$(date -u +%FT%TZ)
    patch=$(hub get $CC "$2" -o json | jq -c --arg t "$3" --arg s "$4" --arg r "$5" --arg now "$now" \
      '{metadata:{resourceVersion:.metadata.resourceVersion},status:{conditions:((.status.conditions // [] | map(select(.type!=$t))) + [{type:$t,status:$s,reason:$r,message:"set by the bug bash",lastTransitionTime:$now}])}}') || return 1
    [[ -n "$patch" ]] || { echo "claim $2 not found"; return 1; }
    out=$(hub ${as[@]+"${as[@]}"} patch $CC "$2" --subresource=status --type=merge -p "$patch" 2>&1) && { echo "$out"; return 0; }
    echo "$out" | grep -q "the object has been modified" || break
  done
  echo "$out" >&2; return 1
}

# show <ns> <policy>: policy status, claims, clusters and events into the evidence log.
show() {
  evidence "policy status" bash -c "kubectl --kubeconfig '$KC/$HUB' get $PP '$2' -n '$1' -o json | jq -c '.status'"
  evidence "claims" claims_brief "$1" "$2"
  evidence "events" bash -c "kubectl --kubeconfig '$KC/$HUB' get events -n '$1' -o json | jq -r '.items[] | select(.reason|test(\"Claim\")) | \"\(.type) \(.reason): \(.message)\"' | sort | uniq -c"
}

# ful_cleanup <ns> [class...]: policies first (so claims are withdrawn), then the clusters the
# scenario's claims provisioned (their region label starts with the scenario id), the classes,
# the namespace.
ful_cleanup() {
  local ns=$1; shift
  hub delete $PP --all -n "$ns" --ignore-not-found --wait=false >/dev/null 2>&1
  local start=$SECONDS
  while [[ -n "$(hub get $PP -n "$ns" -o name 2>/dev/null)" ]] && (( SECONDS - start < 120 )); do sleep 3; done
  hub get $CC -o json 2>/dev/null | jq -r --arg ns "$ns" '.items[] | select((.spec.placementPolicyRef.namespace // "")==$ns) | .metadata.name' | while read -r c; do
    hub delete $CC "$c" --ignore-not-found --wait=false >/dev/null 2>&1
  done
  ful_delete_clusters "$ns"
  rm_provisioned
  local c; for c in "$@"; do hub delete $CPC "$c" --ignore-not-found --wait=false >/dev/null 2>&1; done
  hub delete namespace "$ns" --ignore-not-found --wait=false >/dev/null 2>&1
}
ful_clusters() { hub get $MC -o json 2>/dev/null | jq -r --arg p "$1" '.items[] | select((.metadata.labels.region // "") | startswith($p)) | .metadata.name'; }
# rm_provisioned: every cluster a provider registered, whatever its labels (a fleet runs one scenario).
provisioned() { hub get $MC -l kubefleet.dev/fulfilled-claim-name -o name; }
rm_provisioned() {
  hub delete $MC -l kubefleet.dev/fulfilled-claim-name --wait=false >/dev/null 2>&1
  local s=$SECONDS; while [[ -n "$(provisioned 2>/dev/null)" ]] && (( SECONDS - s < 240 )); do sleep 5; done
}
# fleet_clean: nothing is left of earlier scenarios and everything a scenario relies on is running.
fleet_clean() {
  local out
  out=$(hub get $CC -o name 2>&1) && [[ -z "$out" ]] || { echo "claims: $out"; return 1; }
  out=$(hub get $CPC -o name 2>&1) && [[ -z "$out" ]] || { echo "classes: $out"; return 1; }
  hub get $MC -o json | jq -e '([.items[].metadata.name]|sort)==["ful-east-1","ful-east-2","ful-west-1"] and all(.items[]; (.spec.taints // [])==[] and any(.status.conditions[]?; .type=="Joined" and .status=="True"))' >/dev/null || { echo "members: $(hub get $MC --no-headers 2>&1 | tr '\n' ';')"; return 1; }
  hub get deploy -A -o json | jq -e '[.items[]|select(.metadata.namespace=="fleet-fulfiller" or .metadata.name=="hub-agent")]|length==5 and all(.[]; .status.readyReplicas==1)' >/dev/null || { echo "hub agent or a provider is not ready"; return 1; }
}
# fleet_reset: remove whatever an earlier scenario left, finalizers included.
fleet_reset() {
  local k o
  hub delete $PP,$CPP --all -A --wait=false; hub delete $CC --all --wait=false; sleep 30
  for k in $CC $CPC; do hub delete $k --all --wait=false; for o in $(hub get $k -o name); do hub patch "$o" --type=merge -p '{"metadata":{"finalizers":null}}'; done; done
  rm_provisioned; for o in "${MEMBERS[@]}"; do hub patch $MC "$o" --type=merge -p '{"spec":{"taints":null}}'; done
}
ful_delete_clusters() {
  local m; for m in $(ful_clusters "$1"); do hub delete $MC "$m" --ignore-not-found --wait=false >/dev/null 2>&1; done
  local start=$SECONDS
  while [[ -n "$(ful_clusters "$1")" ]] && (( SECONDS - start < 240 )); do sleep 5; done
}

# mkpolicy_sel <ns> <name> <class or ""> <clusterSelectors yaml, list items indented by two spaces> [extra spec lines]
mkpolicy_sel() {
  local classline=""; [[ -n "$3" ]] && classline="  clusterProviderClassName: $3"
  hub apply -f - <<EOF2
apiVersion: placement.kubefleet.dev/v1alpha1
kind: PlacementPolicy
metadata: {name: $2, namespace: $1}
spec:
  resourceSelectors: [{apiVersion: v1, kind: ConfigMap, name: app}]
  clusterSelectors:
$4
$classline
${5:-}
EOF2
}
# total_claims_is <ns> <n>: claims of every policy in the namespace.
total_claims_is() {
  local n; n=$(hub get $CC -o json | jq --arg ns "$1" '[.items[] | select((.spec.placementPolicyRef.namespace // "")==$ns)] | length') || return 1
  [[ "$n" == "$2" ]] || { echo "claims in $1 = $n, want $2"; return 1; }
}
approve() { set_claim_cond "$1" "$2" Approved True Approved; }
deny() { set_claim_cond "$1" "$2" Approved False Denied; }
# must <step> <cmd...>: a setup action that has to work, or the scenario tests nothing.
must() { local step=$1 out; shift; out=$("$@" 2>&1) || { fail "setup: $step" "$(echo "$out" | tail -c 250 | tr '\n' ' ')"; return 1; }; }
# max_claims_until <timeout> <ns> <policy> <cmd...>: sample the policy's live claims until cmd
# succeeds; sets MAX to the most seen at once.
max_claims_until() {
  local t=$1 ns=$2 p=$3 s=$SECONDS k; shift 3; MAX=0
  until "$@" >/dev/null 2>&1 || (( SECONDS - s > t )); do
    k=$(claims "$ns" "$p" | jq '[.[]|select(.metadata.deletionTimestamp==null)]|length'); (( ${k:-0} > MAX )) && MAX=$k; sleep 1
  done
}
