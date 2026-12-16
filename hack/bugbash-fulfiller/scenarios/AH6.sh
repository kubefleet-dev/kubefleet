#!/usr/bin/env bash
source ./adv.sh
# AH6: the hub agent is down across a pending deadline, and is killed in the middle of a healthy
# fulfillment. Correct: the overdue claim expires once the hub is back, the policy created while the
# hub was down is served, and the kill produces exactly one cluster.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-g" $GHOST $'  acceptanceTimeout: 60s' >/dev/null
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pa "$n-g" "$n-a" 1 >/dev/null
  wait_for 90 "claim issued and approved (no provider will take it)" claim_cond "$n" pa Approved True || return
  hub_scale 0
  mkpolicy "$n" pb "$n" "$n-b" 1 >/dev/null
  sleep 90
  hub_scale 1
  wait_for 180 "hub back after the deadline: the overdue claim expires as PendingTimeout" claim_cond_is "$n" pa Expired True PendingTimeout
  wait_for 300 "policy created while the hub was down gets its cluster" bindings_count_is "$n" pb 1
  mkpolicy "$n" pc "$n" "$n-c" 1 >/dev/null
  local s=$SECONDS; until [[ "$(claims "$n" pc | jq length)" == 1 ]] || (( SECONDS - s > 60 )); do sleep 1; done
  hub -n fleet-system delete pod -l app.kubernetes.io/name=hub-agent --wait=false >/dev/null 2>&1 || hub -n fleet-system get pods -o name | grep hub-agent | xargs -I{} kubectl --kubeconfig "$KC/$HUB" -n fleet-system delete {} --wait=false >/dev/null 2>&1
  hub -n fleet-system rollout status deploy/hub-agent --timeout=300s >/dev/null 2>&1
  wait_for 300 "hub killed mid-fulfillment: the policy still gets its cluster" bindings_count_is "$n" pc 1
  hold_for 30 "exactly one cluster was provisioned for it" clusters_count_is "$n-c" 1
  show "$n" pa; show "$n" pc
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-g"; }
