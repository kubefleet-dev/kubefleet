#!/usr/bin/env bash
source ./adv.sh
# AH11: two held (failed) claims on one policy. Correct: once settled, the policy status
# stops changing, and no new warning events are created: repeats are folded into the existing ones.
ah11_rv() { hub get $PP pp -n "$1" -o jsonpath='{.metadata.resourceVersion}'; }
ah11_events() { hub get events -n "$1" -o json | jq '[.items[] | select(.reason=="ClusterClaimHeld")] | length'; }
ah11_status() { hub get $PP pp -n "$1" -o json | jq -cS '.status'; }
ah11_failed() { claims "$1" pp | jq -e 'length==2 and all(.[]; any(.status.conditions[]?; .type=="Completed" and .reason=="Failed"))' >/dev/null || { echo "claims: $(claims_brief "$1" pp)"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $FAILPERM >/dev/null || { fail "setup" "class"; return; }
  mkpolicy_sel "$n" pp "$n" "  - terms: [{matchLabels: {region: $n-x}}]
    count: 1
  - terms: [{matchLabels: {region: $n-y}}]
    count: 1
" "  maxConcurrentClusterClaims: 2" >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "two claims issued (fleet limit 2 caps the policy)" claim_count_is "$n" pp 2 || return
  wait_for 120 "both claims failed and are held" ah11_failed "$n" || return
  sleep 45
  local rv0 st0 ev0 changed="" s=$SECONDS; rv0=$(ah11_rv "$n"); st0=$(ah11_status "$n"); ev0=$(ah11_events "$n")
  while (( SECONDS - s < 180 )); do [[ "$(ah11_status "$n")" == "$st0" ]] || { changed="after $((SECONDS - s))s: $(ah11_status "$n")"; break; }; sleep 3; done
  [[ -z "$changed" ]] && pass "the policy status does not change for 3 minutes" || fail "the policy status does not change for 3 minutes" "$changed"
  note "resourceVersion before and after" "$rv0 $(ah11_rv "$n")"
  evidence "status at the start" echo "$st0"
  local ev1; ev1=$(ah11_events "$n")
  note "ClusterClaimHeld event objects from when the claims failed" "$ev0"
  [[ "$ev1" == "$ev0" ]] && pass "no new ClusterClaimHeld event objects in 3 minutes (repeats are folded)" "$ev0" || fail "no new ClusterClaimHeld event objects in 3 minutes (repeats are folded)" "$ev0 then $ev1"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
