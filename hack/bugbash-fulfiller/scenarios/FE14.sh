#!/usr/bin/env bash
# FE14: concurrency limits. Per policy (default 1): a policy with two unfulfilled selectors has one claim
# at a time until its limit is raised. Fleet-wide (--max-concurrent-cluster-claims=2 on this hub): three
# policies whose claims are in flight get two claims between them; the third waits, says so, and gets its
# claim when a slot frees.
fe14_waiting() { local p; for p in p1 p2 p3; do [[ "$(claims "$1" "$p" | jq length)" == 0 ]] && { echo "$p"; return 0; }; done; return 1; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n-m" "$REF" "  approvalMode: Manual" >/dev/null
  mkclass "$n" transient.fulfiller.kubefleet.dev "  provisioningTimeout: 20m" >/dev/null
  local two="  - terms: [{matchLabels: {region: $n-x}}]
    count: 1
  - terms: [{matchLabels: {region: $n-y}}]
    count: 1"
  mkpolicy_sel "$n" pm "$n-m" "$two" >/dev/null || { fail "setup" "policy"; return; }
  wait_for 90 "per-policy: first claim issued" claim_count_is "$n" pm 1 || return
  hold_for 30 "per-policy: default limit 1 keeps the second selector waiting" claim_count_is "$n" pm 1
  note "per-policy Scheduled message at the limit" "$(sched_msg "$n" pm)"
  mkpolicy_sel "$n" pm "$n-m" "$two" "  maxConcurrentClusterClaims: 2" >/dev/null
  wait_for 90 "per-policy: limit raised to 2, second claim issued" claim_count_is "$n" pm 2
  hub delete $PP pm -n "$n" --wait=true --timeout=120s >/dev/null 2>&1
  local p; for p in p1 p2 p3; do mkpolicy "$n" "$p" "$n" "$n-$p" 1 >/dev/null; done
  wait_for 120 "fleet-wide: two claims in flight" total_claims_is "$n" 2 || return
  hold_for 40 "fleet-wide: never more than 2 claims across the three policies" total_claims_is "$n" 2
  local w; w=$(fe14_waiting "$n") || { fail "fleet-wide: one policy is waiting" "none"; return; }
  note "fleet-wide: Scheduled message of the waiting policy ($w)" "$(sched_msg "$n" "$w")"
  sched_msg_has "$n" "$w" "limit" >/dev/null && pass "the waiting policy says it is held at the limit" || fail "the waiting policy says it is held at the limit" "$(sched_msg "$n" "$w")"
  local d; for d in p1 p2 p3; do [[ "$d" != "$w" ]] && break; done
  hub delete $PP "$d" -n "$n" --wait=false >/dev/null
  wait_for 180 "a slot frees: the waiting policy gets its claim" claim_count_is "$n" "$w" 1
  total_claims_is "$n" 2 >/dev/null && pass "still 2 claims in flight" || note "claims in flight after the slot freed" "$(hub get $CC -o name | wc -l | tr -d ' ')"
}
cleanup() { ful_cleanup "$(id)" "$(id)" "$(id)-m"; }
