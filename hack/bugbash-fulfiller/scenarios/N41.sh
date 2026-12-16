#!/usr/bin/env bash
source ./edge.sh
# N41: the policy names a class that does not exist yet. Correct: no claim and a status that says so;
# creating the class is enough to be served.
run() {
  local n; n=$(id)
  ns_setup "$n"; mkpolicy "$n" pp "$n" "$n" 1 >/dev/null; wait_for 60 "the status names the class" sched_msg_has "$n" pp "$n"
  hold_for 30 "no claim" no_claims "$n"; mkclass "$n" "$REF" >/dev/null; wait_for 300 "class created: bound" bindings_count_is "$n" pp 1
}
cleanup() { adv_cleanup "$(id)" "$(id)" "$(id)-2"; }
