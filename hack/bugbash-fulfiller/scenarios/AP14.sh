#!/usr/bin/env bash
source ./adv.sh
# AP14: long names. The same 200-character dotted policy name in two namespaces. Correct: both are
# served, with two distinct clusters whose names and labels are valid.
run() {
  local n; n=$(id); ns_setup "$n"; ns_setup "$n-two"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  local long; long="p.$(printf 'abcdefghi.%.0s' $(seq 19))end"
  note "policy name length" "${#long}"
  must "create the long-named policy" mkpolicy "$n" "$long" "$n" "$n-1" 1 || return
  must "create the second one" mkpolicy "$n-two" "$long" "$n" "$n-2" 1 || return
  wait_for 300 "long-named policy in the first namespace bound" bindings_count_is "$n" "$long" 1
  wait_for 300 "same name in the second namespace bound" bindings_count_is "$n-two" "$long" 1
  local a b; a=$(bound_clusters "$n" "$long"); b=$(bound_clusters "$n-two" "$long")
  [[ -n "$a" && -n "$b" && "$a" != "$b" && ${#a} -le 63 && ${#b} -le 63 ]] && pass "two different clusters, names within 63 characters" "$a $b" || fail "two different clusters, names within 63 characters" "'$a' '$b'"
  note "claims" "$(hub get $CC -o json | jq -c '[.items[] | {name:.metadata.name, ns:.spec.placementPolicyRef.namespace, cluster:.status.provisionedClusterName}]')"
}
cleanup() {
  local n; n=$(id)
  hub delete $PP --all -n "$n-two" --ignore-not-found --wait=false >/dev/null 2>&1
  adv_cleanup "$n" "$n"
  ns_claims "$n-two" | jq -r '.[].metadata.name' | while read -r c; do hub delete $CC "$c" --ignore-not-found --wait=false >/dev/null 2>&1; done
  hub delete ns "$n-two" --ignore-not-found --wait=false >/dev/null 2>&1
  ful_delete_clusters "$n"
}
