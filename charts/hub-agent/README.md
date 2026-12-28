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

_See [parameters](#parameters) below._

_See [helm install](https://helm.sh/docs/helm/helm_install/) for command documentation._

The hub agent reconciles each member's Role to allow only Work operations in the Fleet placement API
group. Review any additional Roles or RoleBindings managed outside the hub agent separately.
The ResourcePlacement pipeline does not process placements or bindings in Fleet- or Kubernetes-reserved
namespaces. The upgrade does not remove Work objects previously generated from those bindings or clear their
cleanup finalizers; administrators must verify and clean up any such objects separately.

### Placement write protection

The admission policy manager (`enableAdmissionPolicyManager=true` in Helm, or
`--enable-admission-policy-manager=true` otherwise) includes the fail-closed placement write
policy in its built-in defaults. The policy protects creates, updates, and deletes of Work,
ResourceBinding, ClusterResourceBinding, ResourceSnapshot, and ClusterResourceSnapshot in
`placement.kubernetes-fleet.io` across served versions. It also protects binding and snapshot status.
By default, no usernames are allowlisted: ordinary writes require membership in `system:masters`
or `kubeadm:cluster-admins`. The Kubernetes garbage collector and namespace controller retain the
ability to delete objects.

**Before enabling the manager**, provide the exact hub-agent username in the policy manager config
if the agent is not in one of those admin groups. Otherwise the policy denies the agent's writes.
For example, add this entry for the `hub-agent` Helm release in `fleet-system`:

```yaml
protectPlacementInternals:
  WhitelistedUsernames:
    - system:serviceaccount:fleet-system:hub-agent-sa
```

For Helm, place the file contents in `additionalConfigData` and set
`admissionPolicyManagerConfigName` to the corresponding key. For other deployments, pass the file
via `--admission-policy-manager-config`. A custom file replaces the defaults: include every
generator you want enabled. If the file omits `protectPlacementInternals`, the running manager
does not install the protection and removes any policy and binding it previously managed for it.
The guardrail webhook's `--whitelisted-users` flag does not configure this policy.

Member agents can still report Work status via `works/status` and add or remove the Work cleanup
finalizer in `fleet-member-*` namespaces, provided no other field changes. The policy does not check
which member made the change; it relies on each member agent's RBAC being limited to its own namespace.
Any other caller with update access to Work in a member namespace can also toggle the cleanup
finalizer. Removing it can leave applied resources orphaned on the member cluster; adding it can
stall deletion of the Work. These checks do not validate existing objects or cover experimental APIs.

Use a different credential for each member agent's hub connection; admission cannot distinguish
clients that share the hub agent's identity or an admin group. This feature
requires the `admissionregistration.k8s.io/v1` policy and binding APIs and an enabled
`ValidatingAdmissionPolicy` admission plugin. Restrict who can modify these admission configurations:
`failurePolicy: Fail` does not protect requests if the policy or its binding is removed.
Before turning off the admission policy manager, remove the
`fleet-builtin-protect-placement-internals-binding` binding and
`fleet-builtin-protect-placement-internals` policy as a cluster administrator. Turning off the flag
does not remove existing policies.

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
| `enableAdmissionPolicyManager` | Enable VAP-based policies on the hub cluster, including placement write protection | `false` |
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
