#!/usr/bin/env bash
source ./adv.sh
# AP8: two provider Deployments serve the same provisionerName and disagree (one fulfils, one fails
# for good): a bad rollout, or two teams installing "the" provider. Correct: every claim ends either
# fulfilled with one cluster or failed with none.
ap8_dup() { # replicas
  if [[ "$1" == 0 ]]; then hub -n $FUL_NS delete deploy ref-dup --ignore-not-found >/dev/null 2>&1; return; fi
  hub -n $FUL_NS get deploy ref -o json | jq '.metadata={name:"ref-dup",namespace:.metadata.namespace} | del(.status)
    | .spec.selector.matchLabels.app="ref-dup" | .spec.template.metadata.labels.app="ref-dup"
    | .spec.template.spec.containers[0].args |= map(if startswith("--behaviour=") then "--behaviour=FailPermanent" else . end)' | hub apply -f - >/dev/null
  hub -n $FUL_NS rollout status deploy/ref-dup --timeout=180s >/dev/null 2>&1
}
ap8_settled() { claims "$1" pp | jq -e 'length==1 and (.[0].status.conditions // [] | any(.type=="Completed"))' >/dev/null; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  ap8_dup 1 || { fail "setup: the second provider runs" "ref-dup is not ready"; return; }
  local i bad=0 ful=0 failed=0
  for i in 1 2 3 4 5 6 7 8; do
    mkpolicy "$n" pp "$n" "$n-$i" 1 >/dev/null
    local s=$SECONDS; until ap8_settled "$n" || (( SECONDS - s > 90 )); do sleep 2; done
    sleep 20
    local st cl; st=$(claims "$n" pp | jq -r '.[0].status.conditions[]? | select(.type=="Completed") | .status'); cl=$(hub get $MC -l "region=$n-$i" -o name | wc -l | tr -d ' ')
    case "$st/$cl" in True/1|/1) ful=$((ful+1));; False/0) failed=$((failed+1));; *) bad=$((bad+1)); note "iteration $i inconsistent" "Completed=$st with $cl cluster(s): $(claims_brief "$n" pp)";; esac
    hub delete $PP pp -n "$n" --wait=true --timeout=180s >/dev/null 2>&1
    ful_delete_clusters "$n-$i"
  done
  note "outcomes over 8 claims" "fulfilled=$ful failed=$failed inconsistent=$bad"
  (( bad == 0 )) && pass "every claim ended fulfilled with one cluster or failed with none" || fail "every claim ended fulfilled with one cluster or failed with none" "$bad of 8 inconsistent"
}
cleanup() { ap8_dup 0; adv_cleanup "$(id)" "$(id)"; }
