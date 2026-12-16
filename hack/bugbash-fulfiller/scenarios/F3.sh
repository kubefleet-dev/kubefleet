#!/usr/bin/env bash
# F3: the fleet's default class (cluster.kubefleet.dev/is-default-class: "true") serves a policy that names no class.
run() {
  local n; n=$(id); ns_setup "$n"
  mkclass "$n" "$REF" >/dev/null || { fail "setup" "class"; return; }
  hub annotate $CPC "$n" cluster.kubefleet.dev/is-default-class=true --overwrite >/dev/null
  evidence "default classes in the fleet" bash -c "kubectl --kubeconfig $KC/$HUB get $CPC -o json | jq -c '[.items[] | select(.metadata.annotations[\"cluster.kubefleet.dev/is-default-class\"]==\"true\") | .metadata.name]'"
  mkpolicy "$n" pp "" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 300 "policy without a class gets a cluster through the default class" bindings_count_is "$n" pp 1
  wait_for 60 "cluster joined" joined_clusters_is "$n" 1
  show "$n" pp
}
cleanup() { ful_cleanup "$(id)" "$(id)"; }
