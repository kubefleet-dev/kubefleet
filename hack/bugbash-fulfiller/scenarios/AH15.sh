#!/usr/bin/env bash
source ./adv.sh
# AH15: an admin deletes a fulfilled-but-not-joined claim by hand, three times in a row.
# Correct: each deletion cleans up its cluster; at the end at most one cluster exists.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $NEVERJOIN $'  joinTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  local i uid
  for i in 1 2 3; do
    wait_for 120 "claim fulfilled, cluster registered (three times)" claim_cond_is "$n" pp Completed True Fulfilled || return
    uid=$(claim_uid "$n" pp)
    hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null
    wait_for 180 "deleted claim is replaced (three times)" claim_uid_differs "$n" pp "$uid" || return
  done
  wait_for 120 "the replacement is fulfilled" claim_cond_is "$n" pp Completed True Fulfilled
  wait_for 240 "only the current claim's cluster exists" clusters_count_is "$n" 1
  hub delete $PP pp -n "$n" --wait=false >/dev/null
  wait_for 300 "policy deleted: no cluster is left behind" clusters_count_is "$n" 0
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
