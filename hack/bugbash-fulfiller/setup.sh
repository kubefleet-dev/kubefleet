#!/usr/bin/env bash
# Idempotent setup for the FEP-0001 claim fulfillment bug bash: hub agent (placement policy APIs,
# admission policy manager with restrictClusterClaimApproval, fleet-wide claim limit 2), three real
# members, four reference-provider Deployments (one per behaviour), and the RBAC for an approver, a
# tenant and a claim editor. Safe to rerun.
set -euo pipefail
source "$(dirname "$0")/env.sh"
: "${TAG:?set TAG to the image tag you built}"
az account set -s "$SUB"
REG="$ACR.azurecr.io"
log() { echo "[$(date +%H:%M:%S)] $*"; }

log "waiting for clusters"
for c in "$HUB" "${MEMBERS[@]}"; do
  az aks wait -g "$RG" -n "$c" --created --interval 30 --timeout 2400 -o none
  az aks get-credentials -g "$RG" -n "$c" --admin --file "$KC/$c" --overwrite-existing -o none
done
k() { local c=$1; shift; kubectl --kubeconfig "$KC/$c" "$@"; }

log "granting AcrPull to the kubelet identities (by object ID, so no Microsoft Graph access is needed)"
ACR_ID=$(az acr show -n "$ACR" --query id -o tsv)
for c in "$HUB" "${MEMBERS[@]}"; do
  oid=$(az aks show -g "$RG" -n "$c" --query identityProfile.kubeletidentity.objectId -o tsv)
  az role assignment create --assignee-object-id "$oid" --assignee-principal-type ServicePrincipal \
    --role AcrPull --scope "$ACR_ID" -o none 2>/dev/null || true
done

log "installing the hub agent"
cat >"$BB/out/hub-values-$SHARD.yaml" <<EOF
image: {repository: $REG/hub-agent, tag: $TAG, pullPolicy: Always}
namespace: fleet-system
replicaCount: 1
logVerbosity: 5
logFileMaxSize: "100000"
enablePlacementPolicyAPIs: true
enableAnnotationBasedPlacement: true
maxConcurrentClusterClaims: 2
enableAdmissionPolicyManager: true
admissionPolicyManagerConfigName: apm.yaml
additionalConfigData:
  apm.yaml: |
    denyPodsAndReplicaSetsOutsideReservedNamespaces:
      ReservedNamespacePrefixes: [fleet-, kube-]
    denyServiceAccountsAndTokenRequestsInReservedNamespaces:
      ReservedNamespacePrefixes: [fleet-, kube-]
    denyPlacementAnnotationIfNoPlacementPolicyAPIAccess:
      ReservedNamespacePrefixes: [fleet-, kube-]
    restrictClusterClaimApproval: {}
forceDeleteWaitTime: 1m0s
clusterUnhealthyThreshold: 3m0s
EOF
helm upgrade --install hub-agent "$SRC/charts/hub-agent" --kubeconfig "$KC/$HUB" \
  --namespace fleet-system --create-namespace -f "$BB/out/hub-values-$SHARD.yaml" --wait --timeout 15m

HUB_URL=$(k "$HUB" config view --raw --minify -o jsonpath='{.clusters[0].cluster.server}')
HUB_CA=$(k "$HUB" config view --raw --minify -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')

for i in "${!MEMBERS[@]}"; do
  m=${MEMBERS[$i]}; region=${REGIONS[$i]}
  log "joining $m (region=$region)"
  k "$HUB" -n fleet-system create serviceaccount "fleet-member-agent-$m" --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
  cat <<EOF | k "$HUB" apply -f - >/dev/null
apiVersion: v1
kind: Secret
metadata:
  name: fleet-member-agent-$m-sa
  namespace: fleet-system
  annotations: {kubernetes.io/service-account.name: fleet-member-agent-$m}
type: kubernetes.io/service-account-token
EOF
  until TOKEN=$(k "$HUB" -n fleet-system get secret "fleet-member-agent-$m-sa" -o jsonpath='{.data.token}' | base64 -d) && [[ -n "$TOKEN" ]]; do sleep 3; done
  cat <<EOF | k "$HUB" apply -f - >/dev/null
apiVersion: cluster.kubernetes-fleet.io/v1beta1
kind: MemberCluster
metadata:
  name: $m
  labels: {region: $region}
spec:
  identity: {kind: ServiceAccount, name: fleet-member-agent-$m, namespace: fleet-system}
  heartbeatPeriodSeconds: 15
EOF
  k "$m" create namespace fleet-system --dry-run=client -o yaml | k "$m" apply -f - >/dev/null
  cat >"$KC/hub-for-$m" <<EOF
apiVersion: v1
kind: Config
clusters:
- name: hub
  cluster: {server: "$HUB_URL", certificate-authority-data: "$HUB_CA"}
users:
- name: member
  user: {token: "$TOKEN"}
contexts:
- name: hub
  context: {cluster: hub, user: member}
current-context: hub
EOF
  k "$m" -n fleet-system create secret generic hub-kubeconfig --from-file=kubeconfig="$KC/hub-for-$m" \
    --dry-run=client -o yaml | k "$m" apply -f - >/dev/null
  helm upgrade --install member-agent "$SRC/charts/member-agent" --kubeconfig "$KC/$m" \
    --namespace fleet-system \
    --set image.repository="$REG/member-agent" --set image.tag="$TAG" --set image.pullPolicy=Always \
    --set namespace=fleet-system --set logVerbosity=5 --set-string logFileMaxSize=100000 \
    --set config.hubURL="$HUB_URL" --set config.hubCA="$HUB_CA" --set config.memberClusterName="$m" \
    --set useKubeconfig=true --set config.hubKubeconfigSecretName=hub-kubeconfig \
    --set enablePlacementPolicyAPIs=true --wait --timeout 15m
done

log "the identity the reference provider gives the clusters it registers"
k "$HUB" -n fleet-system create serviceaccount ful-claimed-member --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
cat <<EOF | k "$HUB" apply -f - >/dev/null
apiVersion: v1
kind: Secret
metadata:
  name: ful-claimed-member-sa
  namespace: fleet-system
  annotations: {kubernetes.io/service-account.name: ful-claimed-member}
type: kubernetes.io/service-account-token
EOF

log "reference providers: RBAC from examples/fulfiller, one Deployment per behaviour"
k "$HUB" apply -f "$SRC/examples/fulfiller/framework-clusterrole.yaml" -f "$SRC/examples/fulfiller/provider-clusterrole.yaml" \
  -f "$SRC/examples/fulfiller/reference-clusterrole.yaml" >/dev/null
k "$HUB" create namespace fleet-fulfiller --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
k "$HUB" -n fleet-fulfiller create serviceaccount fulfiller --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
for role in framework provider reference; do
  k "$HUB" create clusterrolebinding "bugbash-fulfiller-$role" --clusterrole="kubefleet-fulfiller-$role" \
    --serviceaccount=fleet-fulfiller:fulfiller --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
done
deploy_fulfiller() { # name provisionerName behaviour
  cat <<EOF | k "$HUB" apply -f - >/dev/null
apiVersion: apps/v1
kind: Deployment
metadata: {name: $1, namespace: fleet-fulfiller}
spec:
  replicas: 1
  selector: {matchLabels: {app: $1}}
  template:
    metadata: {labels: {app: $1}}
    spec:
      serviceAccountName: fulfiller
      containers:
      - name: fulfiller
        image: $REG/bugbash-fulfiller:$TAG
        imagePullPolicy: Always
        args: ["--provisioner-name=$2", "--behaviour=$3", "--v=2"]
EOF
}
deploy_fulfiller ref            reference.fulfiller.kubefleet.dev      Fulfill
deploy_fulfiller ref-failperm   failperm.fulfiller.kubefleet.dev       FailPermanent
deploy_fulfiller ref-transient  transient.fulfiller.kubefleet.dev      FailTransient
deploy_fulfiller ref-neverjoin  neverjoin.fulfiller.kubefleet.dev      NeverJoin

log "approver and tenant: both may write claim status, only the approver holds the approve verb"
cat <<'EOF' | k "$HUB" apply -f - >/dev/null
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: bugbash-claim-status-writer}
rules:
- apiGroups: [cluster.kubefleet.dev]
  resources: [clusterclaims]
  verbs: [get, list]
- apiGroups: [cluster.kubefleet.dev]
  resources: [clusterclaims/status]
  verbs: [get, update, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: bugbash-claim-approver}
rules:
- apiGroups: [cluster.kubefleet.dev]
  resources: [clusterclaims]
  verbs: [approve]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: bugbash-claim-status-writer}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: bugbash-claim-status-writer}
subjects:
- {apiGroup: rbac.authorization.k8s.io, kind: User, name: claim-approver}
- {apiGroup: rbac.authorization.k8s.io, kind: User, name: claim-tenant}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: bugbash-claim-approver}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: bugbash-claim-approver}
subjects:
- {apiGroup: rbac.authorization.k8s.io, kind: User, name: claim-approver}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: bugbash-claim-editor}
rules:
- apiGroups: [cluster.kubefleet.dev]
  resources: [clusterclaims]
  verbs: [get, list, update, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: bugbash-claim-editor}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: bugbash-claim-editor}
subjects:
- {apiGroup: rbac.authorization.k8s.io, kind: User, name: claim-editor}
EOF

log "runner namespace and the restricted user of the admission scenario"
k "$HUB" create namespace fleet-e2e-runner --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null
k "$HUB" -n fleet-e2e-runner create serviceaccount restricted-user --dry-run=client -o yaml | k "$HUB" apply -f - >/dev/null

log "waiting for the members to join and the providers to run"
for m in "${MEMBERS[@]}"; do
  until k "$HUB" get membercluster "$m" -o json | jq -e '[.status.conditions[]? | select(.type=="Joined" and .status=="True")] | length > 0' >/dev/null 2>&1; do sleep 10; done
  log "$m joined"
done
for d in ref ref-failperm ref-transient ref-neverjoin; do k "$HUB" -n fleet-fulfiller rollout status "deploy/$d" --timeout=10m; done
log "the images that are running (kept with the results)"
{ date -u +%FT%TZ; git -C "$SRC" log -1 --format='commit %H' 2>/dev/null || true; git -C "$SRC" status --short 2>/dev/null || true
  for c in "$HUB" "${MEMBERS[@]}"; do k "$c" get pods -A -o json | jq -r --arg c "$c" --arg reg "$REG" '.items[]|select(.metadata.deletionTimestamp==null)|.status.containerStatuses[]?|select(.image|startswith($reg))|"\($c) \(.image|sub(".*/";"")) \(.imageID|sub(".*@";""))"'; done; } | tee "$BB/out/images-$SHARD.txt"
[[ "$(grep -c ":$TAG " "$BB/out/images-$SHARD.txt")" == 8 ]] || { log "not every pod runs $TAG"; exit 1; }
log "setup done"
k "$HUB" get membercluster
