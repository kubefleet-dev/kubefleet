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
	// the name of the cluster it will provision for the claim. The provider writes it in the same update
	// that adds FulfillerFinalizer; a value on a claim without that finalizer is not the provider's and is
	// overwritten. It is a record for people and tools: anyone who can update the claim can edit it, so a
	// provider derives the name from the claim's name and UID rather than reading it back, and finds the
	// clusters to clean up by FulfilledClaimUIDLabel.
	ProvisionedClusterNameAnnotation = "cluster.kubefleet.dev/provisioned-cluster-name"

	// ClusterProviderClassInUseFinalizer is placed by KubeFleet on a ClusterProviderClass before it
	// issues the first claim of it. It keeps a deleted class readable until no claim of the class
	// carries FulfillerFinalizer, since a provider needs the class to clean up a claim it holds.
	ClusterProviderClassInUseFinalizer = "cluster.kubefleet.dev/class-in-use"
)

// The finalizer and labels that a provider sets as part of the claim fulfillment contract.
const (
	// FulfillerFinalizer is the finalizer every provider must place on a cluster claim when it
	// accepts it, so that a withdrawn claim is not removed before the provider has cancelled or
	// cleaned up the provisioning it started. KubeFleet's policy controllers read it as the sign that
	// a provider has taken the claim and never remove it; the provider does, once it has cleaned up.
	// A provider may add finalizers of its own, but not in place of this one.
	//
	// A provider must not accept a claim whose class is being deleted (has a deletionTimestamp): the
	// class is kept only for the claims already accepted, which the provider cleans up as usual.
	FulfillerFinalizer = "kubefleet.dev/fulfiller"

	// FulfilledClaimNameLabel and FulfilledClaimUIDLabel are set by a provider on the member cluster it
	// provisions for a cluster claim, so that the provider can find the clusters it owns for a claim
	// (by name, which KubeFleet keeps stable across re-issues of the same claim) and tell apart the
	// one it provisioned for this very claim (by UID). The name label is shortened when the claim
	// name does not fit in a label value; the UID always fits. The labels outlive the claim: they
	// stay on the cluster as the record of the claim it was provisioned for.
	FulfilledClaimNameLabel = "kubefleet.dev/fulfilled-claim-name"
	FulfilledClaimUIDLabel  = "kubefleet.dev/fulfilled-claim-uid"
)
