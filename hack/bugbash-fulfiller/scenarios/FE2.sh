#!/usr/bin/env bash
# FE2: default-class mistakes. (a) no class named and no default class; (b) two classes marked default
# (an admin moving the annotation). Neither issues a claim; one default left -> the claim is issued.
fe2_defaults() { hub get $CPC -o json | jq -r '[.items[] | select(.metadata.annotations["cluster.kubefleet.dev/is-default-class"]=="true") | .metadata.name] | join(",")'; }
run() {
  local n; n=$(id); ns_setup "$n"
  [[ -z "$(fe2_defaults)" ]] || { fail "setup" "a default class already exists: $(fe2_defaults)"; return; }
  mkpolicy "$n" pp "" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 60 "(a) policy reports Scheduled=False" cond_is $PP "$n" pp Scheduled False
  hold_for 20 "(a) no default class: no claim" claim_count_is "$n" pp 0
  note "(a) Scheduled message" "$(sched_msg "$n" pp)"
  # The policy is re-created only after both defaults exist: annotating two classes is never atomic,
  # and the moment with exactly one default (correctly) issues a claim.
  hub delete $PP pp -n "$n" --wait=true >/dev/null
  mkclass "$n-a" "$REF" >/dev/null; mkclass "$n-b" "$REF" >/dev/null
  hub annotate $CPC "$n-a" "$n-b" cluster.kubefleet.dev/is-default-class=true --overwrite >/dev/null
  mkpolicy "$n" pp "" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  hold_for 30 "(b) two default classes: still no claim" claim_count_is "$n" pp 0
  note "(b) Scheduled message" "$(sched_msg "$n" pp)"
  wait_for 30 "(b) the message says more than one class is the default" sched_msg_has "$n" pp "more than one class is marked as the default"
  hub annotate $CPC "$n-b" cluster.kubefleet.dev/is-default-class- >/dev/null
  wait_for 300 "one default left: claim issued, cluster bound" bindings_count_is "$n" pp 1
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)-a" "$(id)-b"; }
