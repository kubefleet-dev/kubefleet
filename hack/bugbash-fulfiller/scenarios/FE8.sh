#!/usr/bin/env bash
# FE8: teardown and reuse. (a) deleting a policy with an unapproved claim withdraws the claim; (b) deleting
# a policy after its cluster was provisioned: what happens to the cluster is recorded; (c) the provisioned
# cluster a policy is bound to is deleted by an admin: the policy claims a replacement.
fe8_sched1() { bindings_count_is "$1" pp 1; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-m" "$REF" "  approvalMode: Manual" >/dev/null; mkclass "$n" "$REF" >/dev/null
  mkpolicy "$n" ppm "$n-m" "$n-m" 1 >/dev/null
  wait_for 90 "(a) unapproved claim outstanding" claim_count_is "$n" ppm 1 || return
  hub delete $PP ppm -n "$n" --wait=false >/dev/null
  wait_for 120 "(a) policy deleted: its claim is withdrawn" claim_count_is "$n" ppm 0
  wait_for 120 "(a) policy object gone" gone "$HUB" $PP "ppm" "$n"
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 300 "(b) cluster provisioned and bound" fe8_sched1 "$n" || return
  local first; first=$(bound_clusters "$n" pp)
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 120 "(b) policy object gone" gone "$HUB" $PP "pp" "$n"
  sleep 30
  if hub get $MC "$first" >/dev/null 2>&1; then note "(b) provisioned cluster after its policy is deleted" "still a member 30s later ($first)"; else note "(b) provisioned cluster after its policy is deleted" "removed ($first)"; fi
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 300 "(b) policy re-created: bound again" fe8_sched1 "$n" || return
  note "(b) cluster bound after re-create" "$(bound_clusters "$n" pp) (first was $first); region=$n clusters: $(hub get $MC -l region=$n -o name | wc -l | tr -d ' ')"
  local cur; cur=$(bound_clusters "$n" pp)
  hub delete $MC "$cur" --wait=false >/dev/null
  wait_for 420 "(c) bound cluster deleted by an admin: a replacement is claimed and bound" bash -c "b=\$(kubectl --kubeconfig $KC/$HUB get $PB -n $n -o json | jq -r '.items[].spec.clusterName'); [[ -n \"\$b\" && \"\$b\" != \"$cur\" ]]"
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)" "$(id)-m"; }
