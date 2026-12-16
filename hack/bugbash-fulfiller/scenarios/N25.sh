#!/usr/bin/env bash
source ./edge.sh
# N25: a policy tolerated the taint and the user removes the toleration.
# Correct: it stays bound and no claim is issued.
run() {
  local n; n=$(id)
  one_seeded "$n" "$TOL" || return; taint "$n-m1"; hold_for 20 "Scheduled=True while tolerated" scheduled "$n" pp
  hub patch $PP pp -n "$n" --type=merge -p '{"spec":{"tolerations":null}}' >/dev/null
  hold_for 75 "no claim is issued" no_claims "$n"; is_bound_to "$n" pp "$n-m1" >/dev/null && pass "still bound" || fail "still bound" ""
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
