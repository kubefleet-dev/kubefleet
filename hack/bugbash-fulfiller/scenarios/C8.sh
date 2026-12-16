#!/usr/bin/env bash
source ./adv.sh
# C8: a GitOps tool (or kubectl replace --force) deletes the policy and re-creates it under the
# same name a moment later, while its claim is being served. Correct: one cluster, bound, no
# leftovers from the first incarnation.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  local i; for i in 1 2 3; do
    mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
    sleep $((i * 2))
    hub delete $PP pp -n "$n" --wait=false >/dev/null 2>&1
  done
  local s=$SECONDS; until mkpolicy "$n" pp "$n" "$n" 1 >/dev/null 2>&1 && [[ -z "$(hub get $PP pp -n "$n" -o jsonpath='{.metadata.deletionTimestamp}')" ]] || (( SECONDS - s > 240 )); do sleep 3; done
  note "the name was free again after" "$((SECONDS - s))s"
  wait_for 420 "the re-created policy is bound to one cluster" bindings_count_is "$n" pp 1
  wait_for 90 "no claim left" claim_count_is "$n" pp 0
  sleep 60
  local c; c=$(clusters_sel "region=$n" | grep -c .)
  (( c == 1 )) && pass "one cluster in total" || fail "one cluster in total" "$c clusters exist for one policy asking for 1: $(clusters_sel "region=$n" | tr '\n' ' ')"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
