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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/controller"
)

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

func TestValidateUnmatchedClusters(t *testing.T) {
	const member1, member2, member3 = "member-1", "member-2", "member-3"
	tests := []struct {
		name     string
		existing []string
		latest   []string
		wantErr  bool
	}{
		{
			name: "no unmatched clusters before and now",
		},
		{
			name:     "the unmatched clusters are the same",
			existing: []string{member1, member2},
			latest:   []string{member1, member2},
		},
		{
			name:    "a cluster no longer matches any stage",
			latest:  []string{member1},
			wantErr: true,
		},
		{
			name:     "an unmatched cluster now matches a stage or is no longer selected",
			existing: []string{member1, member2},
			latest:   []string{member1},
			wantErr:  true,
		},
		{
			name:     "the unmatched clusters are different with the same count",
			existing: []string{member1, member2},
			latest:   []string{member1, member3},
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateRun := &placementv1beta1.ClusterStagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: "unmatched-clusters-run"},
				Status:     placementv1beta1.UpdateRunStatus{UnmatchedClusters: tt.latest},
			}
			err := validateUnmatchedClusters(tt.existing, updateRun)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateUnmatchedClusters() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil {
				return
			}
			if !errors.Is(err, errStagedUpdatedAborted) {
				t.Errorf("validateUnmatchedClusters() error = %v, want an error that wraps %v", err, errStagedUpdatedAborted)
			}
			if !errors.Is(err, controller.ErrUserError) {
				t.Errorf("validateUnmatchedClusters() error = %v, want an error that wraps %v", err, controller.ErrUserError)
			}
		})
	}
}

// TestValidateStagesStatus_UnmatchedClusters makes sure that validateStagesStatus compares the clusters that match no
// stage, recorded at the initialization, with the latest ones.
func TestValidateStagesStatus_UnmatchedClusters(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clusterv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add the cluster v1beta1 API to the scheme: %v", err)
	}
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add the placement v1beta1 API to the scheme: %v", err)
	}
	const (
		stageName = "stage-a"
		labelKey  = "ring"
		matched   = "member-matched"
		skipped   = "member-skipped"
		newcomer  = "member-newcomer"
	)
	stageLabels := map[string]string{labelKey: stageName}
	// The matched cluster is the only one that carries the stage labels.
	r := &Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: matched, Labels: stageLabels}},
		&clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: skipped}},
		&clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: newcomer}},
	).Build()}

	tests := []struct {
		name             string
		selectedClusters []string
		wantErr          bool
		wantErrMsg       string
	}{
		{
			name:             "the unmatched clusters are the same as the ones recorded",
			selectedClusters: []string{matched, skipped},
		},
		{
			name:             "a newly selected cluster matches no stage",
			selectedClusters: []string{matched, skipped, newcomer},
			wantErr:          true,
			wantErrMsg:       "new: total 2, showing up to 10: [member-newcomer, member-skipped], existing: total 1, showing up to 10: [member-skipped]",
		},
		{
			name:             "the unmatched cluster is no longer selected",
			selectedClusters: []string{matched},
			wantErr:          true,
			wantErrMsg:       "new: total 0, showing up to 10: [], existing: total 1, showing up to 10: [member-skipped]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The updateRun as it was initialized: one stage with the matched cluster, one skipped cluster.
			updateRun := &placementv1beta1.ClusterStagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: "unmatched-clusters-run", Generation: 1},
				Spec: placementv1beta1.UpdateRunSpec{
					StagedUpdateStrategyName: "unmatched-clusters-strategy",
					UnmatchedClusterPolicy:   placementv1beta1.UnmatchedClusterPolicySkip,
				},
				Status: placementv1beta1.UpdateRunStatus{
					UpdateStrategySnapshot: &placementv1beta1.UpdateStrategySpec{
						Stages: []placementv1beta1.StageConfig{{
							Name:           stageName,
							LabelSelector:  &metav1.LabelSelector{MatchLabels: stageLabels},
							MaxConcurrency: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
						}},
					},
					StagesStatus: []placementv1beta1.StageUpdatingStatus{
						{StageName: stageName, Clusters: []placementv1beta1.ClusterUpdatingStatus{{ClusterName: matched}}},
					},
					DeletionStageStatus: &placementv1beta1.StageUpdatingStatus{StageName: placementv1beta1.UpdateRunDeleteStageName},
					UnmatchedClusters:   []string{skipped},
				},
			}
			scheduledBindings := make([]placementv1beta1.BindingObj, 0, len(tt.selectedClusters))
			for _, cluster := range tt.selectedClusters {
				scheduledBindings = append(scheduledBindings, &placementv1beta1.ClusterResourceBinding{
					ObjectMeta: metav1.ObjectMeta{Name: "binding-" + cluster},
					Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: cluster},
				})
			}

			gotIndex, err := r.validateStagesStatus(context.Background(), scheduledBindings, nil, updateRun, updateRun.DeepCopy())
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateStagesStatus() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if gotIndex != 0 {
					t.Errorf("validateStagesStatus() = %d, want 0", gotIndex)
				}
				return
			}
			if !errors.Is(err, errStagedUpdatedAborted) {
				t.Errorf("validateStagesStatus() error = %v, want an error that wraps %v", err, errStagedUpdatedAborted)
			}
			if !strings.Contains(err.Error(), tt.wantErrMsg) {
				t.Errorf("validateStagesStatus() error = %v, want an error that contains %q", err, tt.wantErrMsg)
			}
		})
	}
}
