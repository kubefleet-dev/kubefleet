#!/usr/bin/env bash
source ./edge.sh
# N27: every claim is deleted while waiting for approval. Correct: one fresh claim per policy, no cluster.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" $'  approvalMode: Manual' >/dev/null; mkpolicy "$n" p1 "$n" "$n-1" 1 >/dev/null; mkpolicy "$n" p2 "$n" "$n-2" 1 >/dev/null
  wait_for 90 "two claims" total_claims_is "$n" 2 || return
  local u1 u2; u1=$(claim_uid "$n" p1); u2=$(claim_uid "$n" p2); hub delete $CC --all --wait=false >/dev/null
  wait_for 90 "fresh claim for the first" claim_uid_differs "$n" p1 "$u1"; wait_for 90 "fresh claim for the second" claim_uid_differs "$n" p2 "$u2"
  hold_for 30 "two claims" total_claims_is "$n" 2; clusters_count_is "$n-1" 0 >/dev/null && pass "no cluster" || fail "no cluster" ""
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
