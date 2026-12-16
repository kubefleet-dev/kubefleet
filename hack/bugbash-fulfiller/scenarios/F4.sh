#!/usr/bin/env bash
# F4: real members first, claims only for the shortfall. region=east count 3 with two real east members:
# both are bound (and really receive the ConfigMap), exactly one claim provisions the third cluster.
f4_sim() { hub get $MC -l region=east,kubefleet.dev/simulated-join=true -o json | jq -r '.items[].metadata.name'; }
f4_done() {
  bindings_count_is "$1" pp 3 || return 1
  local b; b=$(bound_clusters "$1" pp | sort | tr '\n' ' ')
  [[ "$b" == *ful-east-1* && "$b" == *ful-east-2* ]] || { echo "bound: $b"; return 1; }
  [[ "$(f4_sim | wc -l | tr -d ' ')" == 1 ]] || { echo "simulated east clusters: $(f4_sim | tr '\n' ' ')"; return 1; }
}
f4_real() { cm_data_is ful-east-1 "$1" app v 1 && cm_data_is ful-east-2 "$1" app v 1; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" east 3 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "both real east members bound plus exactly one provisioned cluster" f4_done "$n"
  wait_for 180 "ConfigMap really placed on the two real members" f4_real "$n"
  hold_for 30 "no further claim or cluster once satisfied" f4_done "$n"
  wait_for 30 "no claim left" claim_count_is "$n" pp 0
  absent_on ful-west-1 configmap "$n" app && pass "nothing placed on the west member" || fail "nothing placed on the west member" "found"
  show "$n" pp
}
cleanup() {
  local n; n=$(id)
  hub delete $PP --all -n "$n" --ignore-not-found --wait=true --timeout=120s >/dev/null 2>&1
  local m; for m in $(f4_sim); do hub delete $MC "$m" --ignore-not-found --wait=false >/dev/null 2>&1; done
  local s=$SECONDS; while [[ -n "$(f4_sim)" ]] && (( SECONDS - s < 240 )); do sleep 5; done
  ful_cleanup "$n" "$n"
  local c; for c in "${MEMBERS[@]}"; do mem "$c" delete ns "$n" --ignore-not-found --wait=false >/dev/null 2>&1; done
}
