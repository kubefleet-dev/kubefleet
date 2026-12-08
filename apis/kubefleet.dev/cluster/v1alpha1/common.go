/*
Copyright 2026 The KubeFleet Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

const (
	// The Kinds of API resource types in this package.
	ClusterClaimKind         = "ClusterClaim"
	ClusterProviderClassKind = "ClusterProviderClass"
)

const (
	// IsDefaultClusterProviderClassAnnotation marks the ClusterProviderClass that placement policies
	// use when they name none, in the way the storage.kubernetes.io/is-default-class annotation marks
	// a StorageClass. Its value must be "true". When more than one class carries it, no class is the
	// default and a policy that names none issues no cluster claims.
	IsDefaultClusterProviderClassAnnotation = "cluster.kubefleet.dev/is-default-class"

	// ProvisionedClusterNameAnnotation records on a cluster claim, before the provider creates anything,
	// the name of the cluster it will provision for the claim, so that a provider restarted mid-flight
	// resumes with the same cluster instead of creating a second one.
	ProvisionedClusterNameAnnotation = "cluster.kubefleet.dev/provisioned-cluster-name"
)
