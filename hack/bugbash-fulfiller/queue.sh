#!/usr/bin/env bash
# queue.sh <run name> <last round> <scenario>...: the fleets in SHARDS (default "a b c") take
# scenarios off one queue. ROUND_START (default 1) is the first round. Exits 1 if anything did not run.
cd "$(dirname "$0")" || exit 1
run=$1 rounds=$2 first=${ROUND_START:-1}; shift 2
q=out/queue-$run; mkdir -p out; mkdir "$q" || { echo "run name $run was used before: pick another"; exit 1; }
printf '%s\n' "$@" >"$q/list"
worker() {
  local s; while read -r s; do
    mkdir "$q/$s" 2>/dev/null || continue     # another fleet has it
    SHARD=$1 APPEND=1 SCENARIOS=$s ROUND_START=$first ROUNDS=$rounds \
      RESULTS=$PWD/out/results-$run-$1.txt EVIDENCE=$PWD/out/evidence-$run-$1.txt bash scenarios/run.sh >>"out/run-$run-$1.log" 2>&1 </dev/null
  done <"$q/list"
}
for s in ${SHARDS:-a b c}; do worker "$s" & done; wait
rc=0
for s in "$@"; do for r in $(seq "$first" "$rounds"); do
  cat out/results-"$run"-*.txt | grep -q "^$s r$r DONE scenario" || { echo "DID NOT RUN: $s round $r"; rc=1; }
done; done
echo "queue $run finished"; exit $rc
