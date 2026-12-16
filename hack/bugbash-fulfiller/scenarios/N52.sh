#!/usr/bin/env bash
source ./edge.sh
# N52: a class that retries has no provider running, so the claim expires; then the provider comes
# back. Correct: a fresh claim is served with exactly one cluster.
run() {
  local n; n=$(id)
  prov_scale ref 0 || return; ns_setup "$n"
  mkclass "$n" "$REF" $'  acceptanceTimeout: 20s\n  failurePolicy: {action: Retry, retryAfter: 30s}' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "the claim expires as PendingTimeout" claim_cond_is "$n" pp Expired True PendingTimeout || return
  local u; u=$(claim_uid "$n" pp)
  wait_for 120 "a fresh claim replaces it" claim_uid_differs "$n" pp "$u"
  prov_scale ref 1 || return
  wait_for 300 "provider back: the policy is bound" bindings_count_is "$n" pp 1
  hold_for 45 "exactly one cluster" live_is "$n" 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
