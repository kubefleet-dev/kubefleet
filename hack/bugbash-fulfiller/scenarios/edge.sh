#!/usr/bin/env bash
# Helpers of the N* edge cases (2026-12-15). Every assertion states the correct behaviour.
source ./adv.sh

# live_is <region> <n>: member clusters of the region that are not being deleted.
live() { hub get $MC -l "region=$1" -o json | jq -r '.items[] | select(.metadata.deletionTimestamp==null) | .metadata.name'; }
live_is() { local n; n=$(hub get $MC -l "region=$1" -o json | jq '[.items[]|select(.metadata.deletionTimestamp==null)]|length'); [[ -n "$n" ]] || return 1; [[ "$n" == "$2" ]] || { echo "live region=$1 clusters=$n, want $2: $(live "$1" | tr '\n' ' ')"; return 1; }; }
# mc_gone <name>...: none of the clusters exists any more.
mc_gone() { (( $# )) || { echo "no cluster given"; return 1; }; local m; for m in "$@"; do gone "$HUB" $MC "$m" || return 1; done; }
mc_there() { hub get $MC "$1" -o json | jq -e '.metadata.deletionTimestamp==null' >/dev/null || { echo "$1 is gone or going"; return 1; }; }
# seed <name> <region> [label: value]: an existing member; the reference provider plays its agent.
seed() {
  hub apply -f - >/dev/null <<EOF2
apiVersion: cluster.kubernetes-fleet.io/v1beta1
kind: MemberCluster
metadata: {name: $1, labels: {region: "$2", kubefleet.dev/simulated-join: "true"${3:+, $3}}}
spec:
  identity: {kind: ServiceAccount, name: ful-claimed-member, namespace: fleet-system}
EOF2
}
taint() { hub patch $MC "$1" --type=merge -p '{"spec":{"taints":[{"key":"maintenance","value":"true","effect":"NoSchedule"}]}}' >/dev/null || { fail "setup: taint $1" "refused"; return 1; }; }
untaint() { hub patch $MC "$1" --type=merge -p '{"spec":{"taints":null}}' >/dev/null || { fail "setup: untaint $1" "refused"; return 1; }; }
TOL=$'  tolerations: [{key: maintenance, operator: Exists}]'
no_claims() { total_claims_is "$1" 0; }
policy_gone() { gone "$HUB" $PP "$2" "$1"; }
all_gone() { policy_gone "$1" "$2" && no_claims "$1" && live_is "$3" 0; }
scheduled() { cond_is $PP "$1" "$2" Scheduled True; }
# one_seeded <n> [extra policy spec]: one existing cluster $n-m1 with the policy pp bound to it.
one_seeded() {
  ns_setup "$1"; mkclass "$1" "$REF" >/dev/null || { fail "setup" "class"; return 1; }
  seed "$1-m1" "$1" || { fail "setup" "member"; return 1; }
  wait_for 120 "existing member joined" joined_clusters_is "$1" 1 || return 1
  mkpolicy "$1" pp "$1" "$1" 1 "${2:-}" >/dev/null || { fail "setup" "policy"; return 1; }
  wait_for 90 "policy bound to the existing member" is_bound_to "$1" pp "$1-m1"
}
# registered <n> [extra class spec]: a Manual claim approved and fulfilled by a cluster that never
# joins. Sets C (the claim) and M (its cluster).
registered() {
  ns_setup "$1"; mkclass "$1" "$NEVERJOIN" $'  approvalMode: Manual\n'"${2:-  joinTimeout: 20m}" >/dev/null || { fail "setup" "class"; return 1; }
  mkpolicy "$1" pp "$1" "$1" 1 >/dev/null || { fail "setup" "policy"; return 1; }
  wait_for 90 "claim issued" claim_count_is "$1" pp 1 || return 1
  C=$(claim_name "$1" pp); approve claim-approver "$C" >/dev/null || { fail "setup" "approve"; return 1; }
  wait_for 120 "claim fulfilled: cluster registered, not joined" claim_cond_is "$1" pp Completed True Fulfilled || return 1
  M=$(live "$1" | head -1)
}
# one_new_each <old uids file-safe string> <ns> <policy> <region>: a fresh claim, one live cluster.
fresh_and_one() { claim_uid_differs "$1" "$2" "$3" && claim_count_is "$1" "$2" 1 && live_is "$4" 1; }
