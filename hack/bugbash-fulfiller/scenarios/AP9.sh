#!/usr/bin/env bash
source ./adv.sh
# AP9: a class whose identity parameter cannot be a ServiceAccount name (a typo). The identity has to
# exist before the class is used. Correct: the claim ends, as failed or as JoinTimeout, the policy says
# so, and no cluster is left.
ap9_ended() { claim_cond_is "$1" pp Completed False Failed >/dev/null || claim_cond "$1" pp Expired True; }
run() {
  local n; n=$(id); ns_setup "$n"
  hub apply -f - >/dev/null <<EOF || { fail "setup" "class refused"; return; }
apiVersion: cluster.kubefleet.dev/v1alpha1
kind: ClusterProviderClass
metadata: {name: $n}
spec:
  provisionerName: $REF
  parameters: {identity: "Not_A_Valid/SA"}
  approvalMode: Automatic
  joinTimeout: 40s
EOF
  mkpolicy "$n" pp "$n" "$n" 1 >/dev/null || { fail "setup" "policy"; return; }
  wait_for 240 "the claim ends, failed or expired" ap9_ended "$n"
  wait_for 240 "no cluster is left" clusters_count_is "$n" 0
  wait_for 30 "the policy says the claim is held" sched_msg_has "$n" pp "is held as"
  note "claim (does anything name the identity?)" "$(claims_brief "$n" pp)"
  evidence "hub agent log: role binding" bash -c "kubectl --kubeconfig '$KC/$HUB' -n fleet-system logs deploy/hub-agent --since=5m | grep -i 'role binding\|rolebinding' | tail -5 | cut -c1-500"
}
cleanup() { adv_cleanup "$(id)" "$(id)"; }
