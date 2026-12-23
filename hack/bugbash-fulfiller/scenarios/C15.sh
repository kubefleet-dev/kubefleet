#!/usr/bin/env bash
source ./adv.sh
# C15: one tenant asks for five clusters in five regions and sets its own limit to 10; the platform's fleet-wide
# limit is 2. Correct: never more than two claims at once, and all five clusters arrive.
c15_five() { local k; k=$(hub get $MC -l kubefleet.dev/fulfilled-claim-name -o json | jq '.items|length'); [[ "$k" == 5 ]] || { echo "provisioned clusters=$k, want 5"; return 1; }; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  local i sel=""; for i in 1 2 3 4 5; do sel="$sel  - {terms: [{matchLabels: {region: $n-$i}}], count: 1, whenUnfulfilled: AddClusterClaim}
"; done
  must "create the policy" mkpolicy_sel "$n" pp "$n" "$sel" "  maxConcurrentClusterClaims: 10" || return
  local s=$SECONDS max=0 c
  until bindings_count_is "$n" pp 5 >/dev/null 2>&1 || (( SECONDS - s > 900 )); do
    c=$(hub get $CC -o json | jq '[.items[] | select(.metadata.deletionTimestamp==null)] | length'); (( c > max )) && max=$c
    sleep 2
  done
  bindings_count_is "$n" pp 5 >/dev/null && pass "five clusters bound" "after $((SECONDS - s))s" || fail "five clusters bound" "$(bindings_count_is "$n" pp 5) after $((SECONDS - s))s"
  (( max >= 1 && max <= 2 )) && pass "never more than two claims at once" "max seen $max" || fail "never more than two claims at once" "saw $max"
  hold_for 45 "exactly five clusters" c15_five
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
