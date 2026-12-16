#!/usr/bin/env bash
source ./adv.sh
# AH3: a second class is marked default while a fulfilled claim waits for its cluster to join.
# Correct: the join timeout still fires and the never-joined cluster is deprovisioned.
ah3_defaults() { hub get $CPC -o json | jq -r '[.items[] | select(.metadata.annotations["cluster.kubefleet.dev/is-default-class"]=="true") | .metadata.name] | join(",")'; }
run() {
  local n; n=$(id); ns_setup "$n"
  [[ -z "$(ah3_defaults)" ]] || { fail "setup" "a default class already exists: $(ah3_defaults)"; return; }
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 30s' >/dev/null || { fail "setup" "class"; return; }
  hub annotate $CPC "$n" cluster.kubefleet.dev/is-default-class=true --overwrite >/dev/null
  mkpolicy "$n" pp "" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fulfilled, cluster registered but not joined" claim_cond_is "$n" pp Completed True Fulfilled || return
  mkclass "$n-b" "$REF" >/dev/null
  hub annotate $CPC "$n-b" cluster.kubefleet.dev/is-default-class=true --overwrite >/dev/null
  [[ "$(ah3_defaults)" == *,* ]] || { fail "setup" "there are not two default classes"; return; }
  wait_for 180 "two defaults: the claim still expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout
  wait_for 240 "the never-joined cluster is deprovisioned" clusters_count_is "$n" 0
  note "Scheduled message" "$(sched_msg "$n" pp)"
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-b"; }
