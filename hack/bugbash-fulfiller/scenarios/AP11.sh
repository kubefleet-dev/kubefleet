#!/usr/bin/env bash
source ./adv.sh
# AP11: the provider is down for 7 minutes while a policy is bound to a cluster it provisioned.
# Correct: no second cluster is claimed, and nothing extra is left once the provider is back.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "policy bound to the provisioned cluster" bindings_count_is "$n" pp 1 || return
  sleep 30
  local before; before=$(claims_brief "$n" pp)
  prov_scale ref 0
  local s=$SECONDS new=""
  while (( SECONDS - s < 420 )); do
    [[ "$(claims_brief "$n" pp)" != "$before" && -z "$new" ]] && { new="after $((SECONDS - s))s: $(claims_brief "$n" pp)"; }
    sleep 5
  done
  note "claims before the outage" "$before"
  [[ -z "$new" ]] && pass "provider down 7 minutes: the policy's claims do not change" || fail "provider down 7 minutes: the policy's claims do not change" "$new"
  note "cluster state at the end of the outage" "$(hub get $MC -l "region=$n" -o json | jq -c '[.items[] | {name:.metadata.name, joined:([.status.conditions[]?|select(.type=="Joined")|.status][0])}]')"
  note "Scheduled message at the end of the outage" "$(sched_msg "$n" pp)"
  prov_scale ref 1
  sleep 90
  wait_for 120 "provider back: one cluster, bound" bindings_count_is "$n" pp 1
  clusters_count_is "$n" 1 >/dev/null && pass "exactly one cluster exists for the policy" || fail "exactly one cluster exists for the policy" "$(hub get $MC -l "region=$n" -o name | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
