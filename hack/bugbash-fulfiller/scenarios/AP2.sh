#!/usr/bin/env bash
source ./edge.sh
# AP2: how long the cleanup of a never-joined cluster takes, and how it is reported. This hub runs
# with forceDeleteWaitTime 1m (chart default: 15m). Correct: the cluster is gone within minutes, the
# claim is retried, and the repeated cleanup warnings are folded into a few events.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 20s\n  failurePolicy: {action: Retry, retryAfter: 20s}' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim fulfilled, cluster registered" claim_cond_is "$n" pp Completed True Fulfilled || return
  local m; m=$(claims "$n" pp | jq -r '.[0].status.provisionedClusterName // empty')
  [[ -n "$m" ]] || { fail "setup" "the claim names no cluster"; return; }
  wait_for 120 "claim expires as JoinTimeout" claim_cond_is "$n" pp Expired True JoinTimeout || return
  local uid s=$SECONDS; uid=$(claim_uid "$n" pp)
  wait_for 300 "the never-joined cluster is removed" mc_gone "$m"
  until clusters_count_is "$n" 0 >/dev/null || [[ "$(claim_uid "$n" pp)" != "$uid" ]] || (( SECONDS - s > 600 )); do sleep 3; done
  note "time from JoinTimeout to the never-joined cluster being gone (forceDeleteWaitTime 1m here)" "$((SECONDS - s))s"
  wait_for 300 "failurePolicy.action: Retry re-issues the claim after cleanup" claim_uid_differs "$n" pp "$uid"
  note "time from JoinTimeout to the retry (retryAfter is 20s)" "$((SECONDS - s))s"
  local w; w=$(hub get events -A -o json | jq --arg ns "$n" '[.items[] | select(.type=="Warning" and ((.reason // "")|test("Cleanup|Deprovision"))) | (.count // .series.count // 1)] | add // 0')
  note "cleanup warnings, repeats included" "$w"
  w=$(hub get events -A -o json | jq --arg m "$m" '[.items[] | select(.type=="Warning" and ((.reason // "")|test("Cleanup|Deprovision")) and ((.message // "")|contains($m)))] | length')
  (( w <= 5 )) && pass "the cleanup warnings are folded, at most 5 event objects" "$w" || fail "the cleanup warnings are folded, at most 5 event objects" "$w"
  evidence "warning events" bash -c "kubectl --kubeconfig '$KC/$HUB' get events -A -o json | jq -r '.items[] | select(.type==\"Warning\") | \"\(.involvedObject.kind)/\(.involvedObject.name) \(.reason) x\(.count // 1): \(.message)\"' | tail -30"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
