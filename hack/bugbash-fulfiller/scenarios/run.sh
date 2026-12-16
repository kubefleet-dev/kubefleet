#!/usr/bin/env bash
# Runs every scenario ROUNDS times on one fleet, cleaning up before and after each.
#
# Env: SCENARIOS (space-separated, default all), ROUND_START and ROUNDS (first and last round, default 1 and 2), SCENARIO_TIMEOUT (default 1500s).
# no set -u: macOS bash 3.2 treats an empty array expansion as unbound
cd "$(dirname "$0")"
source ./lib.sh

SCENARIOS=${SCENARIOS:-$(ls | sed -n 's/^\([A-Z][A-Z]*[0-9][0-9]*\)\.sh$/\1/p')}
ROUNDS=${ROUNDS:-2}
ROUND_START=${ROUND_START:-1}
SCENARIO_TIMEOUT=${SCENARIO_TIMEOUT:-1500}
(( ROUND_START <= ROUNDS )) || { echo "ROUND_START $ROUND_START is after ROUNDS $ROUNDS"; exit 1; }
touch "$RESULTS" "$EVIDENCE"; [[ -n "${APPEND:-}" ]] || { : >"$RESULTS"; : >"$EVIDENCE"; }

echo "fleet state at start:" >>"$EVIDENCE"
hub get membercluster -o wide >>"$EVIDENCE" 2>&1

for ROUND in $(seq "$ROUND_START" "$ROUNDS"); do
  for SCN in $SCENARIOS; do
    export SCN ROUND
    echo "=== $SCN round $ROUND $(date -u +%FT%TZ)"
    before=$(wc -l <"$RESULTS")
    # A scenario that needs longer says so: "# Time limit: 2700s".
    limit=$(sed -n 's/^# Time limit: \([0-9]*\)s.*/\1/p' "./$SCN.sh" 2>/dev/null); limit=${limit:-$SCENARIO_TIMEOUT}
    (
      FAILED=0
      unset -f run cleanup
      source "./$SCN.sh" && declare -F run cleanup >/dev/null || { fail "setup: load the scenario" "no such script, or it does not parse"; exit 1; }
      cleanup >/dev/null 2>&1; FAILED=0   # whether the fleet is fit for use is checked next
      wait_quiet 180 fleet_clean || { note "fleet not clean, resetting it" "$(fleet_clean)"; fleet_reset >/dev/null 2>&1; }
      wait_quiet 180 fleet_clean || fail "setup: the fleet is clean before the scenario" "$(fleet_clean)"
      (( FAILED )) || run
      cleanup >/dev/null 2>&1
      exit "$FAILED"
    ) &
    pid=$!
    ( sleep "$limit"; kill -TERM "$pid" 2>/dev/null ) >/dev/null 2>&1 &
    watchdog=$!
    if wait "$pid"; then rc=0; else rc=$?; fi
    kill "$watchdog" 2>/dev/null; wait "$watchdog" 2>/dev/null
    tail -n "+$((before + 1))" "$RESULTS" | grep -Eq " (PASS|FAIL) " || { _record FAIL "scenario" "no check ran"; rc=1; }
    case $rc in
      0) _record DONE "scenario" "ok" ;;
      143) _record FAIL "scenario" "killed after ${limit}s"; _record DONE "scenario" "killed"; ( source "./$SCN.sh"; cleanup >/dev/null 2>&1 ) ;;
      *) _record DONE "scenario" "with failures" ;;
    esac
  done
done

echo "=== finished $(date -u +%FT%TZ)" | tee -a "$RESULTS"
