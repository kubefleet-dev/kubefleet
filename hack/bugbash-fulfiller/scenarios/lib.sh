#!/usr/bin/env bash
# Shared helpers for the FEP-0001 claim fulfillment bug bash. Runs from the laptop against the hub.
# Every scenario script defines run() and cleanup(); run.sh sources lib.sh and the scenario.
source "$(dirname "${BASH_SOURCE[0]}")/../env.sh"
RESULTS=${RESULTS:-$BB/out/results.txt}
EVIDENCE=${EVIDENCE:-$BB/out/evidence.txt}
POLL=3
EAST=(ful-east-1 ful-east-2)
WEST=(ful-west-1)
RUNNER_NS=fleet-e2e-runner

hub() { kubectl --kubeconfig "$KC/$HUB" "$@"; }
mem() { local c=$1; shift; kubectl --kubeconfig "$KC/$c" "$@"; }

# Unique, lowercase names per scenario and round, e.g. "h1-r1".
id() { echo "$(echo "$SCN" | tr "A-Z" "a-z")-r${ROUND}"; }

_record() { # status step detail
  printf '%s r%s %-4s %s | %s\n' "$SCN" "$ROUND" "$1" "$2" "$3" | tee -a "$RESULTS"
}
pass() { _record PASS "$1" "${2:-}"; }
fail() { _record FAIL "$1" "${2:-}"; FAILED=1; }
note() { _record NOTE "$1" "${2:-}"; }

# evidence <title> <cmd...>: run cmd, keep its output (stdout+stderr) in the evidence log.
evidence() {
  local title=$1; shift
  { echo "----- [$SCN r$ROUND] $title: $*"; "$@" 2>&1; echo; } >>"$EVIDENCE"
}

# wait_for <timeout_s> <step> <cmd...>: poll cmd until it succeeds; PASS or FAIL the step.
# The last output of cmd is kept in the evidence log either way.
wait_for() {
  local timeout=$1 step=$2; shift 2
  local start=$SECONDS out
  while true; do
    if out=$("$@" 2>&1); then
      pass "$step" "after $((SECONDS - start))s"
      return 0
    fi
    if (( SECONDS - start >= timeout )); then
      fail "$step" "timed out after ${timeout}s: $(echo "$out" | tail -c 300 | tr '\n' ' ')"
      { echo "----- [$SCN r$ROUND] TIMEOUT $step: $*"; echo "$out"; echo; } >>"$EVIDENCE"
      return 1
    fi
    sleep "$POLL"
  done
}

# wait_quiet <timeout_s> <cmd...>: wait_for without recording anything.
wait_quiet() { local t=$1 s=$SECONDS; shift; until "$@" >/dev/null 2>&1; do (( SECONDS - s > t )) && return 1; sleep "$POLL"; done; }

# hold_for <seconds> <step> <cmd...>: cmd must keep succeeding for the whole window.
hold_for() {
  local secs=$1 step=$2; shift 2
  local start=$SECONDS out
  while (( SECONDS - start < secs )); do
    if ! out=$("$@" 2>&1); then
      fail "$step" "broke after $((SECONDS - start))s: $(echo "$out" | tail -c 300 | tr '\n' ' ')"
      return 1
    fi
    sleep "$POLL"
  done
  pass "$step" "held for ${secs}s"
}

# expect_fail <step> <pattern> <cmd...>: cmd must be refused, and for the expected reason: any other
# error (not found, timeout, a missing permission that is not the point) fails the step.
expect_fail() {
  local step=$1 want=$2; shift 2
  local out
  if out=$("$@" 2>&1); then
    fail "$step" "unexpectedly succeeded: $(echo "$out" | tail -c 200 | tr '\n' ' ')"
    return 1
  fi
  echo "$out" | grep -Eqi -- "$want" || { fail "$step" "refused for another reason, want '$want': $(echo "$out" | tail -c 250 | tr '\n' ' ')"; return 1; }
  pass "$step" "denied: $(echo "$out" | tail -c 250 | tr '\n' ' ')"
}

# --- common checks --------------------------------------------------------------------------

# cm_data_is <cluster> <ns> <name> <key> <value>
cm_data_is() {
  local got
  got=$(mem "$1" get configmap "$3" -n "$2" -o "jsonpath={.data.$4}") || return 1
  [[ "$got" == "$5" ]] || { echo "got '$got', want '$5'"; return 1; }
}
# gone <kubeconfig name> <kind> <name> [ns]: the API server answered and the object is not there. An
# API error, or an empty name, is not "gone".
gone() {
  local out; [[ -n "$3" ]] || { echo "no name given for $2"; return 1; }
  out=$(kubectl --kubeconfig "$KC/$1" get "$2" "$3" ${4:+-n "$4"} --ignore-not-found -o name 2>&1) || { echo "$out"; return 1; }
  [[ -z "$out" ]] || { echo "$out still on $1"; return 1; }
}
# absent_on <cluster> <kind> <ns-or-empty> <name>
absent_on() { gone "$1" "$2" "$4" "$3"; }
present_on() { kubectl --kubeconfig "$KC/$1" get "$2" "$4" ${3:+-n "$3"} >/dev/null 2>&1; }

# cond_is <kind> <ns-or-empty> <name> <condType> <status>: condition at the current generation.
cond_is() {
  local kind=$1 ns=$2 name=$3 type=$4 want=$5 obj
  if [[ -n "$ns" ]]; then obj=$(hub get "$kind" "$name" -n "$ns" -o json) || return 1
  else obj=$(hub get "$kind" "$name" -o json) || return 1; fi
  echo "$obj" | jq -e --arg t "$type" --arg s "$want" '
    .metadata.generation as $g
    | .status.conditions[]? | select(.type == $t and .status == $s and (.observedGeneration // $g) == $g)' >/dev/null \
    || { echo "$kind $name: $type != $want; conditions: $(echo "$obj" | jq -c '[.status.conditions[]? | {type,status,reason}]')"; return 1; }
}

# delete_and_wait <kind> <ns-or-empty> <name> [timeout]
delete_and_wait() {
  local kind=$1 ns=$2 name=$3 t=${4:-180}
  local nsarg=(); [[ -n "$ns" ]] && nsarg=(-n "$ns")
  hub delete "$kind" "$name" "${nsarg[@]}" --ignore-not-found --wait=false >/dev/null 2>&1
  local start=$SECONDS
  while hub get "$kind" "$name" "${nsarg[@]}" >/dev/null 2>&1; do
    (( SECONDS - start > t )) && { note "cleanup" "$kind $name still present after ${t}s"; return 1; }
    sleep "$POLL"
  done
}

# ensure_ns_everywhere <ns>: hub only (members get it through placement).
ensure_hub_ns() { hub create namespace "$1" --dry-run=client -o yaml | hub apply -f - >/dev/null; }

source "$(dirname "${BASH_SOURCE[0]}")/ful.sh"
