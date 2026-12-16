#!/usr/bin/env bash
source ./adv.sh
# AH13: the cluster a claim provisioned is deleted by an admin after the policy is bound to it, and
# (second policy) relabelled so it no longer matches. Correct: a deleted cluster is
# replaced. A relabelled one stays bound, and nothing is claimed, until the selector changes.
ah13_kept() { is_bound_to "$1" pp "$2" && claim_count_is "$1" pp 0; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "policy bound to the provisioned cluster" bindings_count_is "$n" pp 1 || return
  local m; m=$(bound_clusters "$n" pp | head -1)
  note "claims once bound" "$(claims_brief "$n" pp)"
  hub delete $MC "$m" --wait=false >/dev/null
  local s=$SECONDS; while hub get $MC "$m" >/dev/null 2>&1 && (( SECONDS - s < 240 )); do sleep 3; done
  hub get $MC "$m" >/dev/null 2>&1 && note "deleted cluster" "still present after 240s" || note "deleted cluster" "gone after $((SECONDS - s))s"
  wait_for 420 "provisioned cluster deleted: the policy gets a cluster again" bindings_count_is "$n" pp 1
  note "bound after recovery" "$(bound_clusters "$n" pp | tr '\n' ' ') (was $m)"
  local m2; m2=$(bound_clusters "$n" pp | head -1)
  if [[ -n "$m2" ]]; then
    must "relabel the cluster" hub label $MC "$m2" region=elsewhere --overwrite || return
    hold_for 120 "relabelled away: it stays bound and no claim is issued" ah13_kept "$n" "$m2"
    note "the relabelled cluster" "$(hub get $MC "$m2" -o json 2>/dev/null | jq -c '{name:.metadata.name, labels:.metadata.labels}' || echo gone)"
    hub delete $MC "$m2" --ignore-not-found --wait=false >/dev/null 2>&1
  fi
  show "$n" pp
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
