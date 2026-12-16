#!/usr/bin/env bash
source ./edge.sh
# N40: the class lacks a parameter the provider needs. Correct: the claim fails at once, names the
# parameter, the policy repeats it, and fixing the class plus deleting the claim recovers.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkclass "$n" "$REF" >/dev/null; hub patch $CPC "$n" --type=merge -p '{"spec":{"parameters":null}}' >/dev/null; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null
  wait_for 90 "failed" claim_cond_is "$n" pp Completed False Failed || return; wait_for 60 "the policy names the parameter" sched_msg_has "$n" pp identity
  mkclass "$n" "$REF" >/dev/null; hub delete $CC "$(claim_name "$n" pp)" --wait=false >/dev/null; wait_for 240 "fixed: bound" bindings_count_is "$n" pp 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
