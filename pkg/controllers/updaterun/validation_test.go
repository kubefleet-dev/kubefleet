/*
Copyright 2025 The KubeFleet Authors.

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

package updaterun

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/condition"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/controller"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/defaulter"
)

func TestValidateResume(t *testing.T) {
	type inputs struct {
		run           placementv1beta1.UpdateRunObj
		placement     placementv1beta1.PlacementObj
		policy        placementv1beta1.PolicySnapshotObj
		binding       placementv1beta1.BindingObj
		extraBindings []placementv1beta1.BindingObj
		clusters      []*clusterv1beta1.MemberCluster
	}
	tests := []struct {
		name           string
		mutate         func(*inputs)
		wantStage      int
		wantDeleted    bool
		wantNoSelected bool
		wantErr        string
		wantAborted    bool
		wantUserErr    bool
	}{
		{name: "start first stage"},
		{
			name: "resume active stage",
			mutate: func(in *inputs) {
				in.run.GetUpdateRunStatus().StagesStatus[0].Conditions = []metav1.Condition{
					generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionProgressing),
				}
			},
		},
		{
			name: "advance to deletion",
			mutate: func(in *inputs) {
				stage := &in.run.GetUpdateRunStatus().StagesStatus[0]
				stage.Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionSucceeded)}
				stage.Clusters[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.ClusterUpdatingConditionSucceeded)}
			},
			wantStage: 1,
		},
		{
			name: "completed deletion",
			mutate: func(in *inputs) {
				status := in.run.GetUpdateRunStatus()
				status.StagesStatus[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionSucceeded)}
				status.StagesStatus[0].Clusters[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.ClusterUpdatingConditionSucceeded)}
				status.DeletionStageStatus.Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionSucceeded)}
			},
			wantStage: -1,
		},
		{
			name: "changed apply strategy",
			mutate: func(in *inputs) {
				in.placement.GetPlacementSpec().Strategy.ApplyStrategy.Type = placementv1beta1.ApplyStrategyTypeReportDiff
			},
			wantErr:     "the applyStrategy in the updateRun is outdated",
			wantAborted: true,
			wantUserErr: true,
		},
		{
			name: "changed policy index",
			mutate: func(in *inputs) {
				in.policy.GetLabels()[placementv1beta1.PolicyIndexLabel] = "2"
			},
			wantErr:     "the policy snapshot index used in the updateRun is outdated, latest: 2, recorded: 1",
			wantAborted: true,
		},
		{
			name: "changed PickN count",
			mutate: func(in *inputs) {
				in.policy.GetAnnotations()[placementv1beta1.NumberOfClustersAnnotation] = "2"
			},
			wantErr:     "the cluster count initialized in the updateRun is outdated, latest: 2, recorded: 1",
			wantAborted: true,
		},
		{
			name: "changed PickFixed count",
			mutate: func(in *inputs) {
				in.policy.GetPolicySnapshotSpec().Policy = &placementv1beta1.PlacementPolicy{
					PlacementType: placementv1beta1.PickFixedPlacementType,
					ClusterNames:  []string{"cluster-1", "cluster-2"},
				}
			},
			wantErr:     "the cluster count initialized in the updateRun is outdated, latest: 2, recorded: 1",
			wantAborted: true,
		},
		{
			name: "requested count unchanged when policy is not fully scheduled",
			mutate: func(in *inputs) {
				status := in.run.GetUpdateRunStatus()
				status.PolicyObservedClusterCount = 2
				status.StagesStatus[0].Clusters = append(status.StagesStatus[0].Clusters, placementv1beta1.ClusterUpdatingStatus{ClusterName: "cluster-2"})
				in.policy.GetAnnotations()[placementv1beta1.NumberOfClustersAnnotation] = "2"
				in.policy.SetConditions(generateFalseCondition(in.policy, placementv1beta1.PolicySnapshotScheduled))
			},
		},
		{
			name: "stale policy observation retries before dispatch",
			mutate: func(in *inputs) {
				in.placement.SetGeneration(2)
			},
			wantErr: "observes placement generation 1, want 2",
		},
		{
			name: "PickAll tolerates a late join and preserves captured targets",
			mutate: func(in *inputs) {
				in.policy.GetPolicySnapshotSpec().Policy.PlacementType = placementv1beta1.PickAllPlacementType
				newBinding := in.binding.DeepCopyObject().(placementv1beta1.BindingObj)
				newBinding.SetName("late-binding")
				newBinding.GetBindingSpec().TargetCluster = "late-join"
				in.extraBindings = append(in.extraBindings, newBinding)
				in.clusters = append(in.clusters, &clusterv1beta1.MemberCluster{
					ObjectMeta: metav1.ObjectMeta{Name: "late-join", Labels: map[string]string{"region": "test"}},
				})
			},
		},
		{
			name: "nil policy defaults to PickAll",
			mutate: func(in *inputs) {
				in.policy.GetPolicySnapshotSpec().Policy = nil
			},
		},
		{
			name: "current bound binding is selected",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateBound
			},
		},
		{
			name: "old scheduled binding retries",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().SchedulingPolicySnapshotName = "old-policy"
			},
			wantErr: "has state Scheduled, we might observe a transient state, need retry",
		},
		{
			name: "old bound binding retries",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().SchedulingPolicySnapshotName = "old-policy"
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateBound
			},
			wantErr: "has state Bound, we might observe a transient state, need retry",
		},
		{
			name: "current unscheduled binding is deleted",
			mutate: func(in *inputs) {
				in.policy.GetPolicySnapshotSpec().Policy.PlacementType = placementv1beta1.PickAllPlacementType
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
				status := in.run.GetUpdateRunStatus()
				status.StagesStatus[0].Clusters = nil
				status.DeletionStageStatus.Clusters = []placementv1beta1.ClusterUpdatingStatus{{ClusterName: "cluster-1"}}
				status.PolicyObservedClusterCount = 0
			},
			wantDeleted: true,
		},
		{
			name: "old unscheduled binding is deleted",
			mutate: func(in *inputs) {
				in.policy.GetPolicySnapshotSpec().Policy.PlacementType = placementv1beta1.PickAllPlacementType
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
				in.binding.GetBindingSpec().SchedulingPolicySnapshotName = "old-policy"
				status := in.run.GetUpdateRunStatus()
				status.StagesStatus[0].Clusters = nil
				status.DeletionStageStatus.Clusters = []placementv1beta1.ClusterUpdatingStatus{{ClusterName: "cluster-1"}}
				status.PolicyObservedClusterCount = 0
			},
			wantDeleted: true,
		},
		{
			name: "recorded stage name differs",
			mutate: func(in *inputs) {
				in.run.GetUpdateRunStatus().StagesStatus[0].StageName = "old-stage"
			},
			wantErr:     "index `0` stage name in the updateRun has changed, new: stage, existing: old-stage",
			wantAborted: true,
		},
		{
			name: "earlier stage progress error precedes later stage identity mismatch",
			mutate: func(in *inputs) {
				status := in.run.GetUpdateRunStatus()
				status.StagesStatus[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionSucceeded)}
				laterStage := status.UpdateStrategySnapshot.Stages[0]
				laterStage.Name = "later"
				status.UpdateStrategySnapshot.Stages = append(status.UpdateStrategySnapshot.Stages, laterStage)
				status.StagesStatus = append(status.StagesStatus, placementv1beta1.StageUpdatingStatus{StageName: "wrong-later-name"})
			},
			wantErr:     "cluster `cluster-1` in the finished stage `stage` has not succeeded",
			wantAborted: true,
		},
		{
			name: "unexplained new deletion target still aborts",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
			},
			wantErr:     "the cluster `cluster-1` to be deleted is not in the delete stage",
			wantAborted: true,
		},
		{
			name: "departure does not expand the captured delete stage",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
				in.clusters = nil
			},
			wantNoSelected: true,
		},
		{
			name: "an observed departure still explains an unscheduled binding after a same-name rejoin",
			mutate: func(in *inputs) {
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
				in.run.GetUpdateRunStatus().StagesStatus[0].Clusters[0].Conditions = []metav1.Condition{
					generateTrueConditionWithReason(in.run, placementv1beta1.ClusterUpdatingConditionSkipped, condition.MemberClusterDepartedReason),
				}
			},
			wantNoSelected: true,
		},
		{
			name: "departure of a started target still aborts for an unscheduled binding",
			mutate: func(in *inputs) {
				stage := &in.run.GetUpdateRunStatus().StagesStatus[0]
				stage.Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionProgressing)}
				stage.Clusters[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.ClusterUpdatingConditionStarted)}
				in.binding.GetBindingSpec().State = placementv1beta1.BindingStateUnscheduled
				in.clusters = nil
			},
			wantErr:     "the cluster `cluster-1` to be deleted is not in the delete stage",
			wantAborted: true,
		},
		{
			name: "duplicate selected bindings are ambiguous",
			mutate: func(in *inputs) {
				duplicate := in.binding.DeepCopyObject().(placementv1beta1.BindingObj)
				duplicate.SetName("duplicate")
				in.extraBindings = append(in.extraBindings, duplicate)
			},
			wantErr:     `multiple bindings target cluster "cluster-1"`,
			wantAborted: true,
		},
		{
			name: "live selector changes do not recapture the plan during validation",
			mutate: func(in *inputs) {
				in.clusters[0].Labels["region"] = "other"
			},
		},
		{
			name: "live sorting labels are not reread during validation",
			mutate: func(in *inputs) {
				key := "order"
				in.run.GetUpdateRunStatus().UpdateStrategySnapshot.Stages[0].SortingLabelKey = &key
				in.clusters[0].Labels[key] = "not-an-integer"
			},
		},
		{
			name: "a skipped cluster is terminal in a finished stage",
			mutate: func(in *inputs) {
				stage := &in.run.GetUpdateRunStatus().StagesStatus[0]
				stage.Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.StageUpdatingConditionSucceeded)}
				stage.Clusters[0].Conditions = []metav1.Condition{generateTrueCondition(in.run, placementv1beta1.ClusterUpdatingConditionSkipped)}
			},
			wantStage: 1,
		},
	}

	for _, namespace := range []string{"", "test-namespace"} {
		for _, tt := range tests {
			t.Run(namespace+"/"+tt.name, func(t *testing.T) {
				scheme := runtime.NewScheme()
				if err := placementv1beta1.AddToScheme(scheme); err != nil {
					t.Fatal(err)
				}
				if err := clusterv1beta1.AddToScheme(scheme); err != nil {
					t.Fatal(err)
				}
				var in inputs
				if namespace == "" {
					in.run = &placementv1beta1.ClusterStagedUpdateRun{}
					in.placement = &placementv1beta1.ClusterResourcePlacement{}
					in.policy = &placementv1beta1.ClusterSchedulingPolicySnapshot{}
					in.binding = &placementv1beta1.ClusterResourceBinding{}
				} else {
					in.run = &placementv1beta1.StagedUpdateRun{}
					in.placement = &placementv1beta1.ResourcePlacement{}
					in.policy = &placementv1beta1.SchedulingPolicySnapshot{}
					in.binding = &placementv1beta1.ResourceBinding{}
				}
				for _, obj := range []client.Object{in.run, in.placement, in.policy, in.binding} {
					obj.SetNamespace(namespace)
					obj.SetGeneration(1)
				}
				in.run.SetName("run")
				in.run.GetUpdateRunSpec().PlacementName = "placement"
				in.placement.SetName("placement")
				in.placement.GetPlacementSpec().Strategy.Type = placementv1beta1.ExternalRolloutStrategyType
				defaulter.SetPlacementDefaults(in.placement)
				in.policy.SetName("policy")
				in.policy.SetLabels(map[string]string{
					placementv1beta1.PlacementTrackingLabel: "placement",
					placementv1beta1.IsLatestSnapshotLabel:  "true",
					placementv1beta1.PolicyIndexLabel:       "1",
				})
				in.policy.SetAnnotations(map[string]string{
					placementv1beta1.NumberOfClustersAnnotation: "1",
					placementv1beta1.CRPGenerationAnnotation:    "1",
				})
				in.policy.GetPolicySnapshotSpec().Policy = &placementv1beta1.PlacementPolicy{PlacementType: placementv1beta1.PickNPlacementType}
				in.policy.SetConditions(metav1.Condition{
					Type: string(placementv1beta1.PolicySnapshotScheduled), Status: metav1.ConditionTrue, ObservedGeneration: 1,
				})
				in.binding.SetName("binding")
				in.binding.SetLabels(map[string]string{placementv1beta1.PlacementTrackingLabel: "placement"})
				*in.binding.GetBindingSpec() = placementv1beta1.ResourceBindingSpec{
					State: placementv1beta1.BindingStateScheduled, TargetCluster: "cluster-1", SchedulingPolicySnapshotName: "policy",
				}
				in.clusters = []*clusterv1beta1.MemberCluster{{
					ObjectMeta: metav1.ObjectMeta{Name: "cluster-1", Labels: map[string]string{"region": "test"}},
				}}
				concurrency := intstr.FromInt(1)
				*in.run.GetUpdateRunStatus() = placementv1beta1.UpdateRunStatus{
					ApplyStrategy:              in.placement.GetPlacementSpec().Strategy.ApplyStrategy.DeepCopy(),
					PolicySnapshotIndexUsed:    "1",
					PolicyObservedClusterCount: 1,
					UpdateStrategySnapshot: &placementv1beta1.UpdateStrategySpec{
						Stages: []placementv1beta1.StageConfig{{
							Name: "stage", MaxConcurrency: &concurrency,
							LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"region": "test"}},
						}},
					},
					StagesStatus: []placementv1beta1.StageUpdatingStatus{{
						StageName: "stage", Clusters: []placementv1beta1.ClusterUpdatingStatus{{ClusterName: "cluster-1"}},
					}},
					DeletionStageStatus: &placementv1beta1.StageUpdatingStatus{StageName: "delete"},
				}
				if tt.mutate != nil {
					tt.mutate(&in)
				}
				before := in.run.DeepCopyObject()
				objs := []client.Object{in.placement, in.policy, in.binding}
				for _, binding := range in.extraBindings {
					objs = append(objs, binding)
				}
				for _, cluster := range in.clusters {
					objs = append(objs, cluster)
				}
				r := &Reconciler{UncachedReader: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()}
				gotStage, gotSelected, gotDeleted, err := r.validate(context.Background(), in.run)
				if diff := cmp.Diff(before, in.run); diff != "" {
					t.Fatalf("validate() mutated run (-want +got):\n%s", diff)
				}
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
						t.Fatalf("validate() error = %v, want %q", err, tt.wantErr)
					}
					if errors.Is(err, errStagedUpdatedAborted) != tt.wantAborted {
						t.Errorf("validate() aborted = %v, want %v", errors.Is(err, errStagedUpdatedAborted), tt.wantAborted)
					}
					if tt.wantUserErr && !errors.Is(err, controller.ErrUserError) {
						t.Errorf("validate() error = %v, want wrapped user error", err)
					}
					if gotStage != -1 || gotSelected != nil || gotDeleted != nil {
						t.Errorf("validate() = (%d, %v, %v), want (-1, nil, nil)", gotStage, gotSelected, gotDeleted)
					}
					return
				}
				if err != nil || gotStage != tt.wantStage {
					t.Fatalf("validate() = (%d, %v), want (%d, nil)", gotStage, err, tt.wantStage)
				}
				wantSelected, wantDeleted := []string{"binding"}, []string(nil)
				if tt.wantDeleted {
					wantSelected, wantDeleted = nil, []string{"binding"}
				}
				if tt.wantNoSelected {
					wantSelected = nil
				}
				bindingNames := func(bindings []placementv1beta1.BindingObj) []string {
					var names []string
					for _, binding := range bindings {
						names = append(names, binding.GetName())
					}
					return names
				}
				if diff := cmp.Diff(wantSelected, bindingNames(gotSelected)); diff != "" {
					t.Errorf("validate() selected bindings mismatch (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(wantDeleted, bindingNames(gotDeleted)); diff != "" {
					t.Errorf("validate() deleted bindings mismatch (-want +got):\n%s", diff)
				}
			})
		}
	}
}

func TestValidateClusterUpdatingStatus(t *testing.T) {
	updateRun := &placementv1beta1.ClusterStagedUpdateRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-run",
			Generation: 1,
		},
	}

	tests := []struct {
		name                       string
		curStage                   int
		updatingStageIndex         int
		lastFinishedStageIndex     int
		stageStatus                *placementv1beta1.StageUpdatingStatus
		maxConcurrency             int
		wantErr                    error
		wantUpdatingStageIndex     int
		wantLastFinishedStageIndex int
	}{
		{
			name:                   "validateClusterUpdatingStatus should return error if some stage finished after the updating stage",
			curStage:               2,
			updatingStageIndex:     1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("the finished stage `2` is after the updating stage `1`")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if some cluster has not succeeded but the stage has succeeded",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{
						ClusterName: "cluster-1",
						Conditions:  []metav1.Condition{generateFalseCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
				},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("cluster `cluster-1` in the finished stage `test-stage` has not succeeded")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if some cluster has not finished but the stage has succeeded",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{ClusterName: "cluster-1"},
				},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("cluster `cluster-1` in the finished stage `test-stage` has not succeeded")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if the finished stage is not right after the last finished stage",
			curStage:               2,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 0,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("the finished stage `test-stage` is not right after the last finished stage with index `0`")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if some stage has failed",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateFalseCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                    wrapErr(false, fmt.Errorf("the stage `test-stage` has failed, err: ")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if there are multiple stages updating",
			curStage:               1,
			updatingStageIndex:     0,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("the stage `test-stage` is updating, but there is already a stage with index `0` updating")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "determineUpdatignStage should return error if the updating stage is not right after the last finished stage",
			curStage:               1,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
			},
			wantErr:                    wrapErr(true, fmt.Errorf("the updating stage `test-stage` is not right after the last finished stage with index `-1`")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "determineUpdatignStage should not return error if there are multiple clusters in an updating stage with no condition set (execution not started)",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{
						ClusterName: "cluster-1",
					},
					{
						ClusterName: "cluster-2",
					},
				},
			},
			maxConcurrency:             1,
			wantErr:                    nil,
			wantUpdatingStageIndex:     0,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "determineUpdatignStage should not return error if there are multiple clusters updating in an updating stage",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{
						ClusterName: "cluster-1",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted)},
					},
					{
						ClusterName: "cluster-2",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted), generateFalseCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
				},
			},
			maxConcurrency:             2,
			wantErr:                    nil,
			wantUpdatingStageIndex:     0,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "determineUpdatignStage should not return error if multiple clusters have succeeded in an updating stage",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{
						ClusterName: "cluster-1",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted), generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
					{
						ClusterName: "cluster-2",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted), generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
				},
			},
			maxConcurrency:             1,
			wantErr:                    nil,
			wantUpdatingStageIndex:     0,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return error if number of updating clusters exceeds maxConcurrency",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{
						ClusterName: "cluster-1",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted)},
					},
					{
						ClusterName: "cluster-2",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted), generateFalseCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
					{
						ClusterName: "cluster-3",
						Conditions:  []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.ClusterUpdatingConditionStarted), generateFalseCondition(updateRun, placementv1beta1.ClusterUpdatingConditionSucceeded)},
					},
				},
			},
			maxConcurrency:             1,
			wantErr:                    wrapErr(true, fmt.Errorf("the number of updating clusters `3` in the updating stage `test-stage` exceeds maxConcurrency `1`")),
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return -1 as the updatingStageIndex if no stage is updating",
			curStage:               0,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName: "test-stage",
			},
			wantErr:                    nil,
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: -1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return the index of the updating stage in updatingStageIndex",
			curStage:               2,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "test-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
			},
			maxConcurrency:             1,
			wantErr:                    nil,
			wantUpdatingStageIndex:     2,
			wantLastFinishedStageIndex: 1,
		},
		{
			name:                   "validateClusterUpdatingStatus should return the index of the succeeded stage in lastFinishedStageIndex",
			curStage:               2,
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 1,
			stageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName: "test-stage",
				Conditions: []metav1.Condition{
					generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing),
					generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded),
				},
			},
			wantErr:                    nil,
			wantUpdatingStageIndex:     -1,
			wantLastFinishedStageIndex: 2,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotUpdatingStageIndex, gotLastFinishedStageIndex, err :=
				validateClusterUpdatingStatus(test.curStage, test.updatingStageIndex, test.lastFinishedStageIndex, test.stageStatus, test.maxConcurrency, updateRun)
			if test.wantErr == nil {
				if err != nil {
					t.Fatalf("validateClusterUpdatingStatus() got error = %+v, want error = nil", err)
				}
			} else if err == nil || err.Error() != test.wantErr.Error() {
				t.Fatalf("validateClusterUpdatingStatus() got error = %+v, want error = %+v", err, test.wantErr)
			}
			if gotUpdatingStageIndex != test.wantUpdatingStageIndex {
				t.Fatalf("validateClusterUpdatingStatus() got updatingStageIndex = %d, want updatingStageIndex = %d", gotUpdatingStageIndex, test.wantUpdatingStageIndex)
			}
			if gotLastFinishedStageIndex != test.wantLastFinishedStageIndex {
				t.Fatalf("validateClusterUpdatingStatus() got lastFinishedStageIndex = %d, want lastFinishedStageIndex = %d", gotLastFinishedStageIndex, test.wantLastFinishedStageIndex)
			}
		})
	}
}

func TestValidateDeleteStageStatus(t *testing.T) {
	totalStages := 3
	updateRun := &placementv1beta1.ClusterStagedUpdateRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-run",
			Generation: 1,
		},
	}

	tests := []struct {
		name                   string
		updatingStageIndex     int
		lastFinishedStageIndex int
		toBeDeletedBindings    []placementv1beta1.BindingObj
		deleteStageStatus      *placementv1beta1.StageUpdatingStatus
		wantErr                error
		wantUpdatingStageIndex int
	}{
		{
			name:                   "validateDeleteStageStatus should return error if delete stage status is nil",
			deleteStageStatus:      nil,
			wantErr:                wrapErr(true, fmt.Errorf("the updateRun has nil deletionStageStatus")),
			wantUpdatingStageIndex: -1,
		},
		{
			name: "validateDeleteStageStatus should return error if there's new to-be-deleted bindings",
			toBeDeletedBindings: []placementv1beta1.BindingObj{
				&placementv1beta1.ClusterResourceBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "binding-1"},
					Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: "cluster-1"},
				},
				&placementv1beta1.ClusterResourceBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "binding-2"},
					Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: "cluster-2"},
				},
			},
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName: "delete-stage",
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{ClusterName: "cluster-1"},
				},
			},
			wantErr:                wrapErr(true, fmt.Errorf("the cluster `cluster-2` to be deleted is not in the delete stage")),
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should not return error if there's fewer to-be-deleted bindings",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			toBeDeletedBindings: []placementv1beta1.BindingObj{
				&placementv1beta1.ClusterResourceBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "binding-1"},
					Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: "cluster-1"},
				},
			},
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName: "delete-stage",
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{ClusterName: "cluster-1"},
					{ClusterName: "cluster-2"},
				},
			},
			wantErr:                nil,
			wantUpdatingStageIndex: 0,
		},
		{
			name:                   "validateDeleteStageStatus should not return error if there are equal to-be-deleted bindings",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			toBeDeletedBindings: []placementv1beta1.BindingObj{
				&placementv1beta1.ClusterResourceBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "binding-1"},
					Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: "cluster-1"},
				},
			},
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName: "delete-stage",
				Clusters: []placementv1beta1.ClusterUpdatingStatus{
					{ClusterName: "cluster-1"},
				},
			},
			wantErr:                nil,
			wantUpdatingStageIndex: 0,
		},
		{
			name:                   "validateDeleteStageStatus should return 0 when both updatingStageIndex and lastFinishedStageIndex are -1",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: -1,
			deleteStageStatus:      &placementv1beta1.StageUpdatingStatus{StageName: "delete-stage"},
			wantErr:                nil,
			wantUpdatingStageIndex: 0,
		},
		{
			name:                   "validateDeleteStageStatus should return error if there's stage updating but the delete stage has started",
			updatingStageIndex:     2,
			lastFinishedStageIndex: 1,
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
			},
			wantErr:                wrapErr(true, fmt.Errorf("the delete stage is active, but there are still stages updating, updatingStageIndex: 2, lastFinishedStageIndex: 1")),
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should return error if there's stage not started yet but the delete stage has finished",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 1, // < totalStages - 1
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                wrapErr(true, fmt.Errorf("the delete stage is active, but there are still stages updating, updatingStageIndex: -1, lastFinishedStageIndex: 1")),
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should return error if there's stage not started yet but the delete stage has failed",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 1, // < totalStages - 1
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateFalseCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                wrapErr(true, fmt.Errorf("the delete stage is active, but there are still stages updating, updatingStageIndex: -1, lastFinishedStageIndex: 1")),
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should return the updatingStageIndex if there's still stage updating",
			updatingStageIndex:     2,
			deleteStageStatus:      &placementv1beta1.StageUpdatingStatus{StageName: "delete-stage"},
			wantErr:                nil,
			wantUpdatingStageIndex: 2,
		},
		{
			name:                   "validateDeleteStageStatus should return the next stage after lastUpdatingStageIndex if there's no stage updating but stage not started yet",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: 0,
			deleteStageStatus:      &placementv1beta1.StageUpdatingStatus{StageName: "delete-stage"},
			wantErr:                nil,
			wantUpdatingStageIndex: 1,
		},
		{
			name:                   "validateDeleteStageStatus should return -1 if all stages have finished",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: totalStages - 1,
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                nil,
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should return error if the delete stage has failed",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: totalStages - 1,
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateFalseCondition(updateRun, placementv1beta1.StageUpdatingConditionSucceeded)},
			},
			wantErr:                wrapErr(false, fmt.Errorf("the delete stage has failed, err: ")),
			wantUpdatingStageIndex: -1,
		},
		{
			name:                   "validateDeleteStageStatus should return totalStages if the delete stage is still running",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: totalStages - 1,
			deleteStageStatus: &placementv1beta1.StageUpdatingStatus{
				StageName:  "delete-stage",
				Conditions: []metav1.Condition{generateTrueCondition(updateRun, placementv1beta1.StageUpdatingConditionProgressing)},
			},
			wantErr:                nil,
			wantUpdatingStageIndex: totalStages,
		},
		{
			name:                   "validateDeleteStageStatus should return totalStages if all updating stages have finished but the delete stage is not active or finished",
			updatingStageIndex:     -1,
			lastFinishedStageIndex: totalStages - 1,
			deleteStageStatus:      &placementv1beta1.StageUpdatingStatus{StageName: "delete-stage"},
			wantErr:                nil,
			wantUpdatingStageIndex: totalStages,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			updateRun.Status.DeletionStageStatus = test.deleteStageStatus
			gotUpdatingStageIndex, err := validateDeleteStageStatus(test.updatingStageIndex, test.lastFinishedStageIndex, totalStages, test.toBeDeletedBindings, updateRun)
			if test.wantErr == nil {
				if err != nil {
					t.Fatalf("validateDeleteStageStatus() got error = %+v, want error = nil", err)
				}
			} else if err == nil || err.Error() != test.wantErr.Error() {
				t.Fatalf("validateDeleteStageStatus() got error = %+v, want error = %+v", err, test.wantErr)
			}
			if gotUpdatingStageIndex != test.wantUpdatingStageIndex {
				t.Fatalf("validateDeleteStageStatus() got updatingStageIndex = %d, want updatingStageIndex = %d", gotUpdatingStageIndex, test.wantUpdatingStageIndex)
			}
		})
	}
}

func wrapErr(unexpected bool, err error) error {
	if unexpected {
		err = controller.NewUnexpectedBehaviorError(err)
	}
	return fmt.Errorf("%w: %s", errStagedUpdatedAborted, err.Error())
}
