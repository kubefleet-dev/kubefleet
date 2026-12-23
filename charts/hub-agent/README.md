# Hub agent controller Helm Chart

## Chart Versioning

Chart versions match the KubeFleet release versions. For example, to install KubeFleet v0.3.2, use chart version `0.3.2`.

## Install Chart

### Using Published Chart (Recommended)

The hub-agent chart is published to both GitHub Container Registry (OCI) and GitHub Pages.

#### Option 1: OCI Registry (Recommended)

```console
# Install directly from OCI registry (replace VERSION with the desired release)
helm install hub-agent oci://ghcr.io/kubefleet-dev/kubefleet/charts/hub-agent \
  --version VERSION \
  --namespace fleet-system \
  --create-namespace
```

#### Option 2: Traditional Helm Repository

```console
# Add the KubeFleet Helm repository
helm repo add kubefleet https://kubefleet-dev.github.io/kubefleet/charts
helm repo update

# Install hub-agent (specify --version to pin to a specific release)
helm install hub-agent kubefleet/hub-agent --namespace fleet-system --create-namespace
```

### Local Installation from Source

```console
helm install hub-agent ./charts/hub-agent/ --namespace fleet-system --create-namespace
```

### Installation with cert-manager

When using cert-manager for certificate management, install cert-manager as a prerequisite first:

```console
# Install cert-manager (omit --version to get latest, or specify a version like --version v1.16.2)
# Note: See CERT_MANAGER_VERSION in .github/workflows/ci.yml for the version tested in CI
helm repo add jetstack https://charts.jetstack.io
helm repo update
helm install cert-manager jetstack/cert-manager \
  --namespace cert-manager \
  --create-namespace \
  --set crds.enabled=true

# Then install hub-agent with cert-manager enabled (OCI, specify VERSION)
helm install hub-agent oci://ghcr.io/kubefleet-dev/kubefleet/charts/hub-agent \
  --version VERSION \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set enableWebhook=true

# Or using traditional repository
helm install hub-agent kubefleet/hub-agent \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set enableWebhook=true
```

This configures cert-manager to manage webhook certificates.

## Upgrade Chart

```console
# Using OCI registry (specify VERSION)
helm upgrade hub-agent oci://ghcr.io/kubefleet-dev/kubefleet/charts/hub-agent \
  --version VERSION \
  --namespace fleet-system

# Using traditional repository
helm upgrade hub-agent kubefleet/hub-agent --namespace fleet-system
```

Selected-resource authorization is disabled by default. To enable it, set both
`enableWebhook=true` and `enableSelectedResourceAuthorization=true`. The chart then
grants the hub-agent permission to create SubjectAccessReviews.

When enabled, requesters need:

- For placement selectors with a resource name, `get` on that resource. For selectors
  without a name (including label selectors), `list` on the selected resource type in
  the selected namespace. Namespace selectors themselves require `get` for a named
  namespace or `list` when selecting namespaces by labels. A cluster placement that
  selects whole namespaces also requires `list` on each eligible namespaced resource
  type in every selected namespace.
- For overrides, `patch` or `delete` on each selected resource, according to the active
  override rule. RBAC overrides can require additional privilege-protection permissions:
  `escalate` when a Role or ClusterRole patch changes permissions, and `bind` when a
  RoleBinding or ClusterRoleBinding is patched. RoleBinding checks conservatively
  require `bind` on both Roles and ClusterRoles; ClusterRoleBinding checks require it
  on ClusterRoles.

_See [parameters](#parameters) below._

_See [helm install](https://helm.sh/docs/helm/helm_install/) for command documentation._

The hub agent reconciles each member's Role to allow only Work operations in the Fleet placement API
group. Review any additional Roles or RoleBindings managed outside the hub agent separately.
The ResourcePlacement pipeline does not process placements or bindings in Fleet- or Kubernetes-reserved
namespaces. The upgrade does not remove Work objects previously generated from those bindings or clear their
cleanup finalizers; administrators must verify and clean up any such objects separately.

## Parameters

| Parameter | Description | Default |
|:----------|:------------|:--------|
| `replicaCount` | Number of hub-agent replicas to deploy | `1` |
| `image.repository` | Image repository | `ghcr.io/kubefleet-dev/kubefleet/hub-agent` |
| `image.pullPolicy` | Image pull policy | `Always` |
| `image.tag` | Image release tag (empty uses chart `appVersion`) | `""` |
| `namespace` | Namespace where this chart is installed | `fleet-system` |
| `resources` | Resource requests/limits for the container | limits: 500m CPU, 1Gi; requests: 100m CPU, 128Mi |
| `affinity` | Node affinity for hub-agent pods | `{}` |
| `tolerations` | Tolerations for hub-agent pods | `[]` |
| `logVerbosity` | Log level (klog V logs) | `5` |
| `enableWebhook` | Enable webhook server | `true` |
| `enableSelectedResourceAuthorization` | Check requester access to resources selected by placements and overrides (`--enable-selected-resource-authorization`). Requires `enableWebhook=true`. | `false` |
| `webhookServiceName` | Webhook service name | `fleetwebhook` |
| `enableGuardRail` | Enable guard rail webhook configurations | `true` |
| `webhookClientConnectionType` | Connection type for webhook client (service or url) | `service` |
| `useCertManager` | Use cert-manager for webhook certificate management (requires `enableWorkload=true`) | `false` |
| `webhookCertSecretName` | Name of the Secret where cert-manager stores the certificate (required when enabled) | `unset` |
| `enableClusterInventoryAPI` | Enable cluster inventory APIs | `true` |
| `enableStagedUpdateRunAPIs` | Enable staged update run APIs | `true` |
| `enablePlacementPolicyAPIs` | Enable the experimental FEP-0001 placement policy APIs (`placement.kubefleet.dev/v1alpha1`). Their controllers use fixed concurrency; `MaxConcurrentClusterPlacement` and `MaxFleetSizeSupported` don't apply to them | `false` |
| `enableAnnotationBasedPlacement` | Enable the experimental annotation-based placement experience (the `kubefleet.dev/cluster-selectors` annotation); requires `enablePlacementPolicyAPIs` to be `true`. Only enable it if KubeFleet runs in a fully trusted environment, or if the hub cluster has the workload controllers of kube-controller-manager (e.g., the Deployment, StatefulSet, DaemonSet, and CronJob controllers) disabled and the protection validating admission policy (`DenyPlacementAnnotationIfNoPlacementPolicyAPIAccess`) installed; setting `enableWorkload` to `false` does not disable these controllers | `false` |
| `enableEvictionAPIs` | Enable eviction APIs | `true` |
| `enablePprof` | Enable the pprof endpoint (listens on loopback only; use `kubectl port-forward`) | `false` |
| `pprofPort` | pprof server port | `6065` |
| `hubAPIQPS` | QPS for fleet-apiserver (not including events/node heartbeat) | `250` |
| `hubAPIBurst` | Burst for fleet-apiserver (not including events/node heartbeat) | `1000` |
| `MaxConcurrentClusterPlacement` | Max concurrent ClusterResourcePlacement operations | `100` |
| `ConcurrentResourceChangeSyncs` | Max concurrent resourceChange reconcilers | `20` |
| `logFileMaxSize` | Max log file size before rotation (optional) | `unset` |
| `MaxFleetSizeSupported` | Max number of member clusters supported | `100` |
| `forceDeleteWaitTime` | Grace period before force-deleting resources | `15m0s` |
| `clusterUnhealthyThreshold` | Threshold duration for marking a cluster unhealthy | `3m0s` |
| `resourceSnapshotCreationMinimumInterval` | The minimum interval at which resource snapshots could be created | `30s` |
| `resourceChangesCollectionDuration` | The duration for collecting resource changes into one snapshot | `15s` |
| `updateRunStuckThreshold` | The time a staged update run waits on the update of a single cluster before it is marked as stuck. Must be in the range `[1m, 24h]` | `5m` |
| `enableWorkload` | Enable kubernetes builtin workload to run in hub cluster | `false` |
| `additionalConfigData` | Additional key-value data to include in the hub agent config map | `{}` |
| `additionalConfigDataMountPath` | Mount path for the additional config data volume | `/etc/kubefleet/additional-config` |
| `enableAdmissionPolicyManager` | Enable the admission policy manager to enforce VAP-based policies on the hub cluster | `false` |
| `admissionPolicyManagerConfigName` | Name of the key that contains the admission policy manager configuration in the hub agent config map | `""` |

## Certificate Management

The hub-agent supports two modes for webhook certificate management:

### Automatic Certificate Generation (Default)

By default, the hub-agent generates certificates automatically at startup. This mode:
- Requires no external dependencies
- Works out of the box
- Certificates are valid for 10 years
- **Limitation: Only supports single replica deployment** (replicaCount must be 1)

### cert-manager (Optional)

When `useCertManager=true`, certificates are managed by cert-manager. This mode:
- Requires cert-manager to be installed as a prerequisite
- Requires `enableWorkload=true` to allow cert-manager pods to run in the hub cluster (without this, pod creation would be blocked by the webhook)
- Requires `enableWebhook=true` because cert-manager is only used for webhook certificate management
- Handles certificate rotation automatically (90-day certificates)
- Follows industry-standard certificate management practices
- **Supports high availability with multiple replicas** (replicaCount > 1)
- Suitable for production environments

To switch to cert-manager mode:
```console
# Install cert-manager first (omit --version to get latest, or specify a version like --version v1.16.2)
# Note: See CERT_MANAGER_VERSION in .github/workflows/ci.yml for the version tested in CI
helm repo add jetstack https://charts.jetstack.io
helm repo update
helm install cert-manager jetstack/cert-manager \
  --namespace cert-manager \
  --create-namespace \
  --set crds.enabled=true

# Then install hub-agent with cert-manager enabled (OCI, specify VERSION)
helm install hub-agent oci://ghcr.io/kubefleet-dev/kubefleet/charts/hub-agent \
  --version VERSION \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set enableWebhook=true \
  --set webhookCertSecretName=fleet-webhook-server-cert

# Or using traditional repository
helm install hub-agent kubefleet/hub-agent \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set enableWebhook=true \
  --set webhookCertSecretName=fleet-webhook-server-cert
```

The `webhookCertSecretName` parameter specifies the Secret name for the certificate:
- Default: `unset`; there is no default in `values.yaml`
- When using cert-manager, set this to the Secret where cert-manager stores the certificate
- Must match the secret name referenced in the deployment volume mount

Example with custom secret name:
```console
# Using OCI registry (specify VERSION)
helm install hub-agent oci://ghcr.io/kubefleet-dev/kubefleet/charts/hub-agent \
  --version VERSION \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set webhookCertSecretName=my-webhook-secret

# Using traditional repository
helm install hub-agent kubefleet/hub-agent \
  --namespace fleet-system \
  --create-namespace \
  --set useCertManager=true \
  --set enableWorkload=true \
  --set webhookCertSecretName=my-webhook-secret
```
