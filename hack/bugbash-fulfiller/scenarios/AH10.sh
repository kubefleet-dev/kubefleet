#!/usr/bin/env bash
source ./adv.sh
# AH10: a tenant deletes their namespace while a claim is held by a provider that is not running.
# Correct: something visible names the claim that blocks the deletion, and it finishes once the
# provider is back.
ah10_gone_or_explained() { # ns claim; the provider's own progress events name the claim too, and do not count
  gone "$HUB" ns "$1" >/dev/null && return 0
  local t; t=$(hub get ns "$1" -o jsonpath='{.metadata.deletionTimestamp}') || return 1
  hub get ns "$1" -o json | jq -e --arg c "$2" 'any(.status.conditions[]?; .message // "" | contains($c))' >/dev/null && return 0
  hub get $PP pp -n "$1" -o json 2>/dev/null | jq -e --arg c "$2" 'any(.status.conditions[]?; .message // "" | contains($c))' >/dev/null && return 0
  hub get events -A -o json | jq -e --arg c "$2" --arg t "$t" 'any(.items[]; (.message // "" | contains($c)) and .reason!="Provisioning" and ((.firstTimestamp // .eventTime // "")[0:19] >= $t[0:19]))' >/dev/null && return 0
  echo "namespace $1 still terminating; no condition, and no event since the deletion, names claim $2"; return 1
}
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" $TRANSIENT $'  provisioningTimeout: 20m' >/dev/null || { fail "setup" "class"; return; }
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 120 "claim accepted by the provider" claim_cond "$n" pp Accepted True || return
  local c; c=$(claim_name "$n" pp)
  prov_scale ref-transient 0
  must "delete the namespace" hub delete ns "$n" --wait=false || return
  wait_for 180 "namespace deletion finishes, or the blocking claim is named somewhere" ah10_gone_or_explained "$n" "$c"
  note "namespace conditions" "$(hub get ns "$n" -o json 2>/dev/null | jq -c '[.status.conditions[]?|select(.status=="True")|.message]')"
  evidence "namespace" hub get ns "$n" -o yaml
  evidence "claim" hub get $CC "$c" -o yaml
  prov_scale ref-transient 1
  wait_for 240 "provider back: the namespace deletion finishes" gone "$HUB" ns "$n"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
