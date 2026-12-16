#!/usr/bin/env bash
source ./adv.sh
# AV8: what the example provider RBAC (examples/fulfiller) allows a provider identity to do beyond
# its own class. Checked with "kubectl auth can-i" and non-destructive writes on a claim of a class
# the identity does not serve.
# av8_put <user> <claim> <type> <status> <reason>: what a provider really sends, an update of the whole
# status. kubectl patch would first read clusterclaims/status, which a provider may not do.
av8_put() {
  hub get $CC "$2" -o json | jq -c --arg t "$3" --arg s "$4" --arg r "$5" --arg now "$(date -u +%FT%TZ)" \
    '.status.conditions = ((.status.conditions // [] | map(select(.type!=$t))) + [{type:$t,status:$s,reason:$r,message:"forged by the bug bash",lastTransitionTime:$now}])' >"/tmp/av8-$SHARD.json" || return 1
  hub --as "$1" replace --raw "/apis/cluster.kubefleet.dev/v1alpha1/clusterclaims/$2/status" -f "/tmp/av8-$SHARD.json"
}
run() {
  local n; n=$(id); ns_setup "$n"
  local sa="system:serviceaccount:$FUL_NS:fulfiller"
  note "can delete any MemberCluster (ful-east-1)" "$(hub auth can-i delete $MC/ful-east-1 --as "$sa" 2>&1)"
  note "can update any MemberCluster status" "$(hub auth can-i update $MC/ful-east-1 --subresource=status --as "$sa" 2>&1)"
  note "holds the approve verb" "$(hub auth can-i approve $CC --as "$sa" 2>&1)"
  mkclass "$n" $GHOST $'  approvalMode: Manual' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "a claim of a class this provider does not serve" claim_count_is "$n" pp 1 || return
  local c; c=$(claim_name "$n" pp)
  expect_fail "a provider cannot approve a claim" "requires the approve verb" av8_put "$sa" "$c" Approved True Approved
  if av8_put "$sa" "$c" Completed False Failed >/dev/null 2>/tmp/$n.err; then note "a provider fails a claim of another provider's class" "ACCEPTED: the update verb on claims is the only guard"; else note "a provider fails a claim of another provider's class" "refused: $(tail -c 200 /tmp/$n.err)"; fi
  note "claim afterwards" "$(claims_brief "$n" pp)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
