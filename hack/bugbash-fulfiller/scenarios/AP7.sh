#!/usr/bin/env bash
source ./adv.sh
# AP7: the provisioned-cluster-name annotation on a claim. (a) set to an existing member before
# approval; (b) overwritten with a bogus name after the cluster exists. Correct: the provider uses
# and cleans up the cluster it derived, whatever the annotation says.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pa "$n" "$n-a" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "(a) unapproved claim outstanding" claim_count_is "$n" pa 1 || return
  local c; c=$(claim_name "$n" pa)
  if hub annotate $CC "$c" cluster.kubefleet.dev/provisioned-cluster-name=ful-east-1 --overwrite >/dev/null 2>/tmp/$n.err; then note "(a) annotation set to an existing member" "accepted"; else pass "(a) the annotation cannot be set by hand" "$(tail -c 200 /tmp/$n.err)"; fi
  approve claim-approver "$c" >/dev/null
  wait_for 300 "(a) the approved claim is still fulfilled with a cluster of its own" bindings_count_is "$n" pa 1
  note "(a) claim" "$(claims_brief "$n" pa)"
  hub get $MC ful-east-1 -o json | jq -e '.metadata.labels.region=="east" and (.metadata.deletionTimestamp==null)' >/dev/null && pass "(a) the existing member is untouched" || fail "(a) the existing member is untouched" "$(hub get $MC ful-east-1 -o json | jq -c '{labels:.metadata.labels, del:.metadata.deletionTimestamp}')"
  mkclass "$n-nj" $NEVERJOIN $'  joinTimeout: 30s' >/dev/null
  mkpolicy "$n" pb "$n-nj" "$n-b" 1 >/dev/null
  wait_for 120 "(b) claim fulfilled, cluster registered" claim_cond_is "$n" pb Completed True Fulfilled || return
  c=$(claim_name "$n" pb)
  hub annotate $CC "$c" cluster.kubefleet.dev/provisioned-cluster-name=bogus-name --overwrite >/dev/null 2>/tmp/$n.err && note "(b) annotation overwritten" "accepted" || { pass "(b) the annotation cannot be overwritten" "$(tail -c 200 /tmp/$n.err)"; return; }
  wait_for 120 "(b) claim expires as JoinTimeout" claim_cond_is "$n" pb Expired True JoinTimeout
  wait_for 300 "(b) the never-joined cluster is still cleaned up" clusters_count_is "$n-b" 0
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-nj"; }
