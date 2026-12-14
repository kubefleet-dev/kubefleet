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

package apis_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"

	clusterv1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1"
	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	rolloutv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/rollout/v1alpha1"
	placementv1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1"
	legacyplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1alpha1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	testv1alpha1 "github.com/kubefleet-dev/kubefleet/test/apis/v1alpha1"
)

func TestAddToScheme(t *testing.T) {
	tests := []struct {
		groupVersion schema.GroupVersion
		addToScheme  func(*runtime.Scheme) error
		kinds        string
	}{
		{
			groupVersion: clusterv1.GroupVersion,
			addToScheme:  clusterv1.AddToScheme,
			kinds: `MemberCluster MemberClusterList
				InternalMemberCluster InternalMemberClusterList`,
		},
		{
			groupVersion: clusterv1beta1.GroupVersion,
			addToScheme:  clusterv1beta1.AddToScheme,
			kinds: `MemberCluster MemberClusterList
				InternalMemberCluster InternalMemberClusterList`,
		},
		{
			groupVersion: placementv1.GroupVersion,
			addToScheme:  placementv1.AddToScheme,
			kinds: `AppliedWork AppliedWorkList
				ClusterResourceBinding ClusterResourceBindingList
				ClusterResourcePlacement ClusterResourcePlacementList
				ResourcePlacement ResourcePlacementList
				ClusterResourcePlacementStatus ClusterResourcePlacementStatusList
				ClusterResourcePlacementDisruptionBudget ClusterResourcePlacementDisruptionBudgetList
				ClusterResourcePlacementEviction ClusterResourcePlacementEvictionList
				ClusterResourceOverride ClusterResourceOverrideList
				ResourceOverride ResourceOverrideList
				ClusterResourceOverrideSnapshot ClusterResourceOverrideSnapshotList
				ResourceOverrideSnapshot ResourceOverrideSnapshotList
				ClusterSchedulingPolicySnapshot ClusterSchedulingPolicySnapshotList
				ClusterResourceSnapshot ClusterResourceSnapshotList
				ClusterStagedUpdateRun ClusterStagedUpdateRunList
				ClusterStagedUpdateStrategy ClusterStagedUpdateStrategyList
				ClusterApprovalRequest ClusterApprovalRequestList
				StagedUpdateRun StagedUpdateRunList
				StagedUpdateStrategy StagedUpdateStrategyList
				ApprovalRequest ApprovalRequestList
				Work WorkList`,
		},
		{
			groupVersion: legacyplacementv1alpha1.GroupVersion,
			addToScheme:  legacyplacementv1alpha1.AddToScheme,
			kinds: `ClusterResourcePlacementDisruptionBudget ClusterResourcePlacementDisruptionBudgetList
				ClusterResourcePlacementEviction ClusterResourcePlacementEvictionList
				ClusterResourceOverride ClusterResourceOverrideList
				ResourceOverride ResourceOverrideList
				ClusterResourceOverrideSnapshot ClusterResourceOverrideSnapshotList
				ResourceOverrideSnapshot ResourceOverrideSnapshotList
				ClusterStagedUpdateRun ClusterStagedUpdateRunList
				ClusterStagedUpdateStrategy ClusterStagedUpdateStrategyList
				ClusterApprovalRequest ClusterApprovalRequestList`,
		},
		{
			groupVersion: placementv1beta1.GroupVersion,
			addToScheme:  placementv1beta1.AddToScheme,
			kinds: `AppliedWork AppliedWorkList
				ClusterResourceBinding ClusterResourceBindingList
				ResourceBinding ResourceBindingList
				ClusterResourcePlacement ClusterResourcePlacementList
				ResourcePlacement ResourcePlacementList
				ClusterResourcePlacementStatus ClusterResourcePlacementStatusList
				ClusterResourcePlacementDisruptionBudget ClusterResourcePlacementDisruptionBudgetList
				ClusterResourceEnvelope ClusterResourceEnvelopeList
				ResourceEnvelope ResourceEnvelopeList
				ClusterResourcePlacementEviction ClusterResourcePlacementEvictionList
				ClusterResourceOverride ClusterResourceOverrideList
				ResourceOverride ResourceOverrideList
				ClusterResourceOverrideSnapshot ClusterResourceOverrideSnapshotList
				ResourceOverrideSnapshot ResourceOverrideSnapshotList
				ClusterSchedulingPolicySnapshot ClusterSchedulingPolicySnapshotList
				SchedulingPolicySnapshot SchedulingPolicySnapshotList
				ClusterResourceSnapshot ClusterResourceSnapshotList
				ResourceSnapshot ResourceSnapshotList
				ClusterStagedUpdateRun ClusterStagedUpdateRunList
				ClusterStagedUpdateStrategy ClusterStagedUpdateStrategyList
				ClusterApprovalRequest ClusterApprovalRequestList
				StagedUpdateRun StagedUpdateRunList
				StagedUpdateStrategy StagedUpdateStrategyList
				ApprovalRequest ApprovalRequestList
				Work WorkList`,
		},
		{
			groupVersion: placementv1alpha1.GroupVersion,
			addToScheme:  placementv1alpha1.AddToScheme,
			kinds: `ClusterClaim ClusterClaimList
				PlacementBinding PlacementBindingList
				ClusterPlacementBinding ClusterPlacementBindingList
				PlacementPolicy PlacementPolicyList
				ClusterPlacementPolicy ClusterPlacementPolicyList
				PlacementResourceSnapshot PlacementResourceSnapshotList
				ClusterPlacementResourceSnapshot ClusterPlacementResourceSnapshotList
				Work WorkList AppliedWork AppliedWorkList`,
		},
		{
			groupVersion: rolloutv1alpha1.GroupVersion,
			addToScheme:  rolloutv1alpha1.AddToScheme,
			kinds: `ApprovalRequest ApprovalRequestList
				ClusterApprovalRequest ClusterApprovalRequestList
				StagedUpdateRun StagedUpdateRunList
				ClusterStagedUpdateRun ClusterStagedUpdateRunList
				StagedUpdateStrategy StagedUpdateStrategyList
				ClusterStagedUpdateStrategy ClusterStagedUpdateStrategyList`,
		},
		{
			groupVersion: testv1alpha1.GroupVersion,
			addToScheme:  testv1alpha1.AddToScheme,
			kinds:        "TestResource TestResourceList",
		},
	}

	for _, tt := range tests {
		t.Run(tt.groupVersion.String(), func(t *testing.T) {
			scheme := runtime.NewScheme()
			for range 2 {
				if err := tt.addToScheme(scheme); err != nil {
					t.Fatalf("AddToScheme() = %v, want nil", err)
				}
			}

			wantTypes := make(map[string]string)
			for _, kind := range strings.Fields(tt.kinds + `
				WatchEvent ListOptions GetOptions DeleteOptions CreateOptions UpdateOptions PatchOptions`) {
				wantTypes[kind] = kind
			}
			gotTypes := make(map[string]string)
			for kind, typ := range scheme.KnownTypes(tt.groupVersion) {
				gotTypes[kind] = typ.Name()
			}
			if diff := cmp.Diff(wantTypes, gotTypes); diff != "" {
				t.Fatalf("AddToScheme() types mismatch (-want +got):\n%s", diff)
			}

			decoder := serializer.NewCodecFactory(scheme).UniversalDeserializer()
			for _, kind := range strings.Fields(tt.kinds) {
				gvk := tt.groupVersion.WithKind(kind)
				data := []byte(fmt.Sprintf(`{"apiVersion":%q,"kind":%q}`, tt.groupVersion.String(), kind))
				obj, gotGVK, err := decoder.Decode(data, nil, nil)
				if err != nil {
					t.Fatalf("Decode(%s) = %v, want nil", gvk, err)
				}
				if diff := cmp.Diff(&gvk, gotGVK); diff != "" {
					t.Errorf("Decode(%s) GVK mismatch (-want +got):\n%s", gvk, diff)
				}
				gotKinds, unversioned, err := scheme.ObjectKinds(obj)
				if err != nil || unversioned {
					t.Fatalf("ObjectKinds(%T) = %v, %v, %v, want [%s], false, nil", obj, gotKinds, unversioned, err, gvk)
				}
				if diff := cmp.Diff([]schema.GroupVersionKind{gvk}, gotKinds); diff != "" {
					t.Errorf("ObjectKinds(%T) mismatch (-want +got):\n%s", obj, diff)
				}
			}

			status, err := scheme.New(metav1.Unversioned.WithKind("Status"))
			if err != nil || reflect.TypeOf(status) != reflect.TypeOf(&metav1.Status{}) {
				t.Errorf("New(Status) = %T, %v, want *v1.Status, nil", status, err)
			}
			watchGVK := schema.GroupVersion{Group: tt.groupVersion.Group, Version: runtime.APIVersionInternal}.WithKind("WatchEvent")
			event, err := scheme.New(watchGVK)
			if err != nil || reflect.TypeOf(event) != reflect.TypeOf(&metav1.InternalEvent{}) {
				t.Errorf("New(%s) = %T, %v, want *v1.InternalEvent, nil", watchGVK, event, err)
			}
		})
	}
}
