#!/usr/bin/env bash
source ./adv.sh
# C13: a mixed policy: two existing east members plus one cluster of a region nobody has. Later
# the user drops the new region from the policy. Correct: the app reaches all three, and after the
# edit it stays on the two east members and leaves only the dropped one.
c13_policy() { local sel="  - terms: [{matchLabels: {region: east}}]
    count: 2
    whenUnfulfilled: AddClusterClaim"
  [[ "$2" == both ]] && sel="$sel
  - terms: [{matchLabels: {region: $1}}]
    count: 1
    whenUnfulfilled: AddClusterClaim"
  mkpolicy_sel "$1" pp "$1" "$sel" >/dev/null; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  c13_policy "$n" both
  wait_for 300 "bound to the two east members and one provisioned cluster" bindings_count_is "$n" pp 3 || return
  wait_for 180 "the ConfigMap is on ful-east-1" has_cm ful-east-1 "$n"
  wait_for 60 "the ConfigMap is on ful-east-2" has_cm ful-east-2 "$n"
  local prov; prov=$(clusters_sel "region=$n" | head -1)
  c13_policy "$n" east
  wait_for 180 "new region dropped: two bindings left" bindings_count_is "$n" pp 2
  is_bound_to "$n" pp ful-east-1 >/dev/null && is_bound_to "$n" pp ful-east-2 >/dev/null && pass "both east members are still bound" || fail "both east members are still bound" "$(bound_clusters "$n" pp | tr '\n' ' ')"
  hold_for 30 "the ConfigMap stays on ful-east-1" has_cm ful-east-1 "$n"
  hold_for 30 "no claim is issued by dropping a selector" claim_count_is "$n" pp 0
  note "the provisioned cluster after it is no longer wanted" "$(hub get $MC "$prov" -o json 2>/dev/null | jq -c '{name:.metadata.name, deleting:(.metadata.deletionTimestamp!=null)}' || echo gone)"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; local c; for c in ful-east-1 ful-east-2; do mem "$c" delete ns "$(id)" --ignore-not-found --wait=false >/dev/null 2>&1; done; }
