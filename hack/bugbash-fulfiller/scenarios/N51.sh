#!/usr/bin/env bash
source ./edge.sh
# N51: every provider is down until the provisioned cluster a policy is bound to has been silent for so
# long that KubeFleet asks for another one. Correct: the cluster keeps its binding, and once the providers
# are back it is repaired and stays the only one.
n51_settled() { no_claims "$1" && scheduled "$1" pp; }
n51_same() { live_is "$1" 1 && bindings_count_is "$1" pp 1 && is_bound_to "$1" pp "$2"; }
run() {
  local n; n=$(id)
  ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "bound to the provisioned cluster" bindings_count_is "$n" pp 1 || return
  local m d; m=$(bound_clusters "$n" pp)
  for d in ref ref-failperm ref-transient ref-neverjoin; do prov_scale "$d" 0 || return; done
  wait_for 540 "providers down: the silent cluster leads to a claim" claim_count_is "$n" pp 1 || return
  is_bound_to "$n" pp "$m" >/dev/null && pass "the silent cluster keeps its binding" || fail "the silent cluster keeps its binding" "$(is_bound_to "$n" pp "$m")"
  for d in ref ref-failperm ref-transient ref-neverjoin; do prov_scale "$d" 1 || return; done
  wait_for 240 "providers back: no claim left, Scheduled=True" n51_settled "$n"
  hold_for 60 "one cluster, the same one, bound" n51_same "$n" "$m"
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
