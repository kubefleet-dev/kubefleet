#!/usr/bin/env bash
source ./adv.sh
# C12: the hub agent is upgraded (rolling restart) while three teams' clusters are being
# provisioned. Correct: every team ends with exactly one cluster, bound; nothing is duplicated.
c12_done() { local p; for p in p1 p2 p3; do bindings_count_is "$1" "$p" 1 || return 1; done; }
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  local p; for p in p1 p2 p3; do mkpolicy "$n" "$p" "$n" "$n-$p" 1 >/dev/null; done
  hub -n fleet-system rollout restart deploy/hub-agent >/dev/null
  sleep 20
  hub -n fleet-system rollout restart deploy/hub-agent >/dev/null
  hub -n fleet-system rollout status deploy/hub-agent --timeout=300s >/dev/null 2>&1
  wait_for 600 "all three policies bound after the upgrade" c12_done "$n"
  wait_for 120 "no claim left" total_claims_is "$n" 0
  sleep 45
  local bad=""; for p in p1 p2 p3; do [[ "$(clusters_sel "region=$n-$p" | grep -c .)" == 1 ]] || bad="$bad $p=$(clusters_sel "region=$n-$p" | grep -c .)"; done
  [[ -z "$bad" ]] && pass "exactly one cluster per team" || fail "exactly one cluster per team" "$bad"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
