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
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	testinformer "github.com/kubefleet-dev/kubefleet/test/utils/informer"
	"github.com/kubefleet-dev/kubefleet/test/utils/resource"
)

func TestValidateBeforeStageTask(t *testing.T) {
	tests := []struct {
		name       string
		task       []placementv1beta1.StageTask
		wantErr    bool
		wantErrMsg string
	}{
		{
			name: "valid BeforeTasks",
			task: []placementv1beta1.StageTask{
				{
					Type: placementv1beta1.StageTaskTypeApproval,
				},
			},
			wantErr: false,
		},
		{
			name: "invalid BeforeTasks, greater than 1 task",
			task: []placementv1beta1.StageTask{
				{
					Type: placementv1beta1.StageTaskTypeApproval,
				},
				{
					Type: placementv1beta1.StageTaskTypeApproval,
				},
			},
			wantErr:    true,
			wantErrMsg: "beforeStageTasks can have at most one task",
		},
		{
			name: "invalid BeforeTasks, with invalid task type",
			task: []placementv1beta1.StageTask{
				{
					Type:     placementv1beta1.StageTaskTypeTimedWait,
					WaitTime: new(metav1.Duration{Duration: 5 * time.Minute}),
				},
			},
			wantErr:    true,
			wantErrMsg: fmt.Sprintf("task %d of type %s is not allowed in beforeStageTasks, allowed type: Approval", 0, placementv1beta1.StageTaskTypeTimedWait),
		},
		{
			name: "invalid BeforeTasks, with duration for Approval",
			task: []placementv1beta1.StageTask{
				{
					Type:     placementv1beta1.StageTaskTypeApproval,
					WaitTime: new(metav1.Duration{Duration: 1 * time.Minute}),
				},
			},
			wantErr:    true,
			wantErrMsg: fmt.Sprintf("task %d of type Approval cannot have wait duration set", 0),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotErr := validateBeforeStageTask(tt.task)
			if tt.wantErr {
				if gotErr == nil || gotErr.Error() != tt.wantErrMsg {
					t.Fatalf("validateBeforeStageTask() error = %v, wantErr %v", gotErr, tt.wantErrMsg)
				}
			} else if gotErr != nil {
				t.Fatalf("validateBeforeStageTask() error = %v, wantErr %v", gotErr, tt.wantErr)
			}
		})
	}
}

func TestValidateAfterStageTask(t *testing.T) {
	tests := []struct {
		name    string
		task    []placementv1beta1.StageTask
		wantErr bool
		errMsg  string
	}{
		{
			name: "valid AfterTasks",
			task: []placementv1beta1.StageTask{
				{
					Type: placementv1beta1.StageTaskTypeApproval,
				},
				{
					Type:     placementv1beta1.StageTaskTypeTimedWait,
					WaitTime: new(metav1.Duration{Duration: 5 * time.Minute}),
				},
			},
			wantErr: false,
		},
		{
			name: "invalid AfterTasks, same type of tasks",
			task: []placementv1beta1.StageTask{
				{
					Type:     placementv1beta1.StageTaskTypeTimedWait,
					WaitTime: new(metav1.Duration{Duration: 1 * time.Minute}),
				},
				{
					Type:     placementv1beta1.StageTaskTypeTimedWait,
					WaitTime: new(metav1.Duration{Duration: 5 * time.Minute}),
				},
			},
			wantErr: true,
			errMsg:  "afterStageTasks cannot have two tasks of the same type: TimedWait",
		},
		{
			name: "invalid AfterTasks, with nil duration for TimedWait",
			task: []placementv1beta1.StageTask{
				{
					Type: placementv1beta1.StageTaskTypeTimedWait,
				},
			},
			wantErr: true,
			errMsg:  "task 0 of type TimedWait has wait duration set to nil",
		},
		{
			name: "invalid AfterTasks, with zero duration for TimedWait",
			task: []placementv1beta1.StageTask{
				{
					Type:     placementv1beta1.StageTaskTypeTimedWait,
					WaitTime: new(metav1.Duration{Duration: 0 * time.Minute}),
				},
			},
			wantErr: true,
			errMsg:  "task 0 of type TimedWait has wait duration <= 0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAfterStageTask(tt.task)
			if tt.wantErr {
				if err == nil {
					t.Errorf("validateAfterStageTask() error = nil, wantErr %v", tt.wantErr)
					return
				}
				if err.Error() != tt.errMsg {
					t.Errorf("validateAfterStageTask() error = %v, wantErr %v", err, tt.errMsg)
				}
			} else if err != nil {
				t.Errorf("validateAfterStageTask() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestGenerateStagesByStrategy_InvalidDeleteStageTasks tests that an update run whose strategy has invalid before
// stage tasks in its delete stage fails the validation.
func TestGenerateStagesByStrategy_InvalidDeleteStageTasks(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	strategy := &placementv1beta1.ClusterStagedUpdateStrategy{
		ObjectMeta: metav1.ObjectMeta{Name: "test-strategy"},
		Spec: placementv1beta1.UpdateStrategySpec{
			DeleteStage: &placementv1beta1.DeleteStageConfig{
				BeforeStageTasks: []placementv1beta1.StageTask{{Type: placementv1beta1.StageTaskTypeTimedWait}},
			},
		},
	}
	r := &Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(strategy).Build()}
	updateRun := &placementv1beta1.ClusterStagedUpdateRun{
		ObjectMeta: metav1.ObjectMeta{Name: "test-update-run", Generation: 1},
		Spec:       placementv1beta1.UpdateRunSpec{StagedUpdateStrategyName: strategy.Name},
	}

	err := r.generateStagesByStrategy(context.Background(), nil, nil, updateRun)
	if !errors.Is(err, errValidationFailed) {
		t.Fatalf("generateStagesByStrategy() error = %v, want %v", err, errValidationFailed)
	}
	wantErrMsg := fmt.Sprintf("the before stage tasks are invalid, updateStrategy: `/test-strategy`, stage: %s, err: task 0 of type TimedWait is not allowed in beforeStageTasks, allowed type: Approval", placementv1beta1.UpdateRunDeleteStageName)
	if !strings.Contains(err.Error(), wantErrMsg) {
		t.Errorf("generateStagesByStrategy() error = %v, want an error containing %q", err, wantErrMsg)
	}
}

func TestGenerateStagesByStrategy_NoStages(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	strategy := &placementv1beta1.ClusterStagedUpdateStrategy{
		ObjectMeta: metav1.ObjectMeta{Name: "no-stages-strategy"},
		Spec:       placementv1beta1.UpdateStrategySpec{Stages: []placementv1beta1.StageConfig{}},
	}
	for _, policy := range []placementv1beta1.UnmatchedClusterPolicy{placementv1beta1.UnmatchedClusterPolicyFail, placementv1beta1.UnmatchedClusterPolicySkip} {
		t.Run(string(policy), func(t *testing.T) {
			r := &Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(strategy).Build()}
			updateRun := &placementv1beta1.ClusterStagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: "no-stages-run", Generation: 1},
				Spec:       placementv1beta1.UpdateRunSpec{StagedUpdateStrategyName: strategy.Name, UnmatchedClusterPolicy: policy},
			}

			err := r.generateStagesByStrategy(context.Background(), nil, nil, updateRun)
			if !errors.Is(err, errValidationFailed) {
				t.Fatalf("generateStagesByStrategy() error = %v, want %v", err, errValidationFailed)
			}
			wantErrMsg := "the updateStrategy `/no-stages-strategy` has no stages"
			if !strings.Contains(err.Error(), wantErrMsg) {
				t.Errorf("generateStagesByStrategy() error = %v, want an error containing %q", err, wantErrMsg)
			}
		})
	}
}

func TestRecordOverrideSnapshots(t *testing.T) {
	const (
		placementName = "test-placement"
		namespace     = "deployment-namespace"
		clusterName   = "cluster-1"
		roName        = "test-ro-0"
	)
	scheme := runtime.NewScheme()
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := clusterv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	snapshotMeta := func(ns string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:      fmt.Sprintf(placementv1beta1.ResourceSnapshotNameFmt, placementName, 0),
			Namespace: ns,
			Labels: map[string]string{
				placementv1beta1.ResourceIndexLabel:     "0",
				placementv1beta1.PlacementTrackingLabel: placementName,
			},
			Annotations: map[string]string{
				placementv1beta1.ResourceGroupHashAnnotation:         "abc",
				placementv1beta1.NumberOfResourceSnapshotsAnnotation: "1",
			},
		}
	}
	snapshotSpec := placementv1beta1.ResourceSnapshotSpec{
		SelectedResources: []placementv1beta1.ResourceContent{*resource.DeploymentResourceContentForTest(t)},
	}
	roSnapshot := func(scope placementv1beta1.ResourceScope) *placementv1beta1.ResourceOverrideSnapshot {
		return &placementv1beta1.ResourceOverrideSnapshot{
			ObjectMeta: metav1.ObjectMeta{
				Name:      roName,
				Namespace: namespace,
				Labels:    map[string]string{placementv1beta1.IsLatestSnapshotLabel: "true"},
			},
			Spec: placementv1beta1.ResourceOverrideSnapshotSpec{
				OverrideSpec: placementv1beta1.ResourceOverrideSpec{
					Placement: &placementv1beta1.PlacementRef{Name: placementName, Scope: scope},
					ResourceSelectors: []placementv1beta1.ResourceSelector{
						{Group: "apps", Version: "v1", Kind: "Deployment", Name: "deployment-name"},
					},
					Policy: &placementv1beta1.OverridePolicy{
						OverrideRules: []placementv1beta1.OverrideRule{
							{ClusterSelector: &placementv1beta1.ClusterSelector{}},
						},
					},
				},
			},
		}
	}
	updateRunStatus := placementv1beta1.UpdateRunStatus{
		StagesStatus: []placementv1beta1.StageUpdatingStatus{
			{StageName: "stage-1", Clusters: []placementv1beta1.ClusterUpdatingStatus{{ClusterName: clusterName}}},
		},
	}
	updateRunSpec := placementv1beta1.UpdateRunSpec{PlacementName: placementName, ResourceSnapshotIndex: "0"}

	tests := []struct {
		name      string
		placement placementv1beta1.PlacementObj
		snapshot  client.Object
		ro        *placementv1beta1.ResourceOverrideSnapshot
		updateRun placementv1beta1.UpdateRunObj
	}{
		{
			name:      "cluster-scoped placement",
			placement: &placementv1beta1.ClusterResourcePlacement{ObjectMeta: metav1.ObjectMeta{Name: placementName}},
			snapshot:  &placementv1beta1.ClusterResourceSnapshot{ObjectMeta: snapshotMeta(""), Spec: snapshotSpec},
			ro:        roSnapshot(placementv1beta1.ClusterScoped),
			updateRun: &placementv1beta1.ClusterStagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: "test-update-run"},
				Spec:       updateRunSpec,
				Status:     *updateRunStatus.DeepCopy(),
			},
		},
		{
			name:      "namespaced placement",
			placement: &placementv1beta1.ResourcePlacement{ObjectMeta: metav1.ObjectMeta{Name: placementName, Namespace: namespace}},
			snapshot:  &placementv1beta1.ResourceSnapshot{ObjectMeta: snapshotMeta(namespace), Spec: snapshotSpec},
			ro:        roSnapshot(placementv1beta1.NamespaceScoped),
			updateRun: &placementv1beta1.StagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: "test-update-run", Namespace: namespace},
				Spec:       updateRunSpec,
				Status:     *updateRunStatus.DeepCopy(),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cluster := &clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: clusterName}}
			r := &Reconciler{
				Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(tc.snapshot, tc.ro, cluster).Build(),
				InformerManager: &testinformer.FakeManager{
					APIResources: map[schema.GroupVersionKind]bool{{Group: "apps", Version: "v1", Kind: "Deployment"}: true},
				},
			}
			if err := r.recordOverrideSnapshots(context.Background(), tc.placement, tc.updateRun); err != nil {
				t.Fatalf("recordOverrideSnapshots() = %v, want no error", err)
			}
			got := tc.updateRun.GetUpdateRunStatus().StagesStatus[0].Clusters[0].ResourceOverrideSnapshots
			want := []placementv1beta1.NamespacedName{{Name: roName, Namespace: namespace}}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("recordOverrideSnapshots() resourceOverrideSnapshots mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestComputeRunStageStatus_UnmatchedClusters(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clusterv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add the cluster v1beta1 API to the scheme: %v", err)
	}
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add the placement v1beta1 API to the scheme: %v", err)
	}

	const (
		stageName   = "stage-a"
		labelKey    = "ring"
		member1     = "member-1"
		member2     = "member-2"
		member3     = "member-3"
		testRunName = "unmatched-clusters-run"
	)
	matchedLabels := map[string]string{labelKey: stageName}
	otherLabels := map[string]string{labelKey: "stage-b"}
	stageSelector := &metav1.LabelSelector{MatchLabels: matchedLabels}
	memberCluster := func(name string, labels map[string]string) *clusterv1beta1.MemberCluster {
		return &clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
	}
	binding := func(cluster string) placementv1beta1.BindingObj {
		return &placementv1beta1.ClusterResourceBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "binding-" + cluster},
			Spec:       placementv1beta1.ResourceBindingSpec{TargetCluster: cluster},
		}
	}

	tests := []struct {
		name     string
		policy   placementv1beta1.UnmatchedClusterPolicy
		clusters []*clusterv1beta1.MemberCluster
		// existingUnmatchedClusters is the list recorded in the status by an earlier computation.
		existingUnmatchedClusters []string
		wantErr                   bool
		wantErrMsg                string
		wantStageClusters         []string
		wantUnmatchedClusters     []string
	}{
		{
			name:   "all clusters match a stage with the fail policy",
			policy: placementv1beta1.UnmatchedClusterPolicyFail,
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member1, matchedLabels),
				memberCluster(member2, matchedLabels),
			},
			wantStageClusters: []string{member1, member2},
		},
		{
			name:   "all clusters match a stage with the skip policy, a stale unmatched list is cleared",
			policy: placementv1beta1.UnmatchedClusterPolicySkip,
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member1, matchedLabels),
				memberCluster(member2, matchedLabels),
			},
			existingUnmatchedClusters: []string{member2},
			wantStageClusters:         []string{member1, member2},
		},
		{
			name: "some clusters match no stage and the policy is not set",
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member3, nil),
				memberCluster(member1, matchedLabels),
				memberCluster(member2, otherLabels),
			},
			wantErr:               true,
			wantErrMsg:            "some clusters are not placed in any stage, total 2, showing up to 10: member-2, member-3",
			wantUnmatchedClusters: []string{member2, member3},
		},
		{
			name:   "some clusters match no stage with the fail policy",
			policy: placementv1beta1.UnmatchedClusterPolicyFail,
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member1, matchedLabels),
				memberCluster(member2, nil),
			},
			wantErr:               true,
			wantErrMsg:            "some clusters are not placed in any stage, total 1, showing up to 10: member-2",
			wantUnmatchedClusters: []string{member2},
		},
		{
			name:   "some clusters match no stage with an unknown policy, treated as fail",
			policy: placementv1beta1.UnmatchedClusterPolicy("Unknown"),
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member1, matchedLabels),
				memberCluster(member2, nil),
			},
			wantErr:               true,
			wantErrMsg:            "some clusters are not placed in any stage, total 1, showing up to 10: member-2",
			wantUnmatchedClusters: []string{member2},
		},
		{
			name:   "some clusters match no stage with the skip policy",
			policy: placementv1beta1.UnmatchedClusterPolicySkip,
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member3, nil),
				memberCluster(member1, matchedLabels),
				memberCluster(member2, otherLabels),
			},
			wantStageClusters:     []string{member1},
			wantUnmatchedClusters: []string{member2, member3},
		},
		{
			name:   "no cluster matches a stage with the skip policy",
			policy: placementv1beta1.UnmatchedClusterPolicySkip,
			clusters: []*clusterv1beta1.MemberCluster{
				memberCluster(member1, nil),
				memberCluster(member2, nil),
			},
			wantStageClusters:     []string{},
			wantUnmatchedClusters: []string{member1, member2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objs := make([]client.Object, 0, len(tt.clusters))
			bindings := make([]placementv1beta1.BindingObj, 0, len(tt.clusters))
			for _, cluster := range tt.clusters {
				objs = append(objs, cluster)
				bindings = append(bindings, binding(cluster.Name))
			}
			r := &Reconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()}
			updateRun := &placementv1beta1.ClusterStagedUpdateRun{
				ObjectMeta: metav1.ObjectMeta{Name: testRunName},
				Spec: placementv1beta1.UpdateRunSpec{
					StagedUpdateStrategyName: "unmatched-clusters-strategy",
					UnmatchedClusterPolicy:   tt.policy,
				},
				Status: placementv1beta1.UpdateRunStatus{
					UpdateStrategySnapshot: &placementv1beta1.UpdateStrategySpec{
						Stages: []placementv1beta1.StageConfig{{Name: stageName, LabelSelector: stageSelector}},
					},
					UnmatchedClusters: tt.existingUnmatchedClusters,
				},
			}

			err := r.computeRunStageStatus(context.Background(), bindings, updateRun)
			if (err != nil) != tt.wantErr {
				t.Fatalf("computeRunStageStatus() error = %v, wantErr %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.wantUnmatchedClusters, updateRun.Status.UnmatchedClusters); diff != "" {
				t.Errorf("computeRunStageStatus() unmatched clusters mismatch (-want, +got):\n%s", diff)
			}
			if tt.wantErr {
				if !errors.Is(err, errValidationFailed) {
					t.Errorf("computeRunStageStatus() error = %v, want an error that wraps %v", err, errValidationFailed)
				}
				if !strings.Contains(err.Error(), tt.wantErrMsg) {
					t.Errorf("computeRunStageStatus() error = %v, want an error that contains %q", err, tt.wantErrMsg)
				}
				return
			}
			if len(updateRun.Status.StagesStatus) != 1 {
				t.Fatalf("computeRunStageStatus() computed %d stages, want 1", len(updateRun.Status.StagesStatus))
			}
			gotStageClusters := make([]string, 0, len(updateRun.Status.StagesStatus[0].Clusters))
			for _, cluster := range updateRun.Status.StagesStatus[0].Clusters {
				gotStageClusters = append(gotStageClusters, cluster.ClusterName)
			}
			if diff := cmp.Diff(tt.wantStageClusters, gotStageClusters); diff != "" {
				t.Errorf("computeRunStageStatus() stage clusters mismatch (-want, +got):\n%s", diff)
			}
		})
	}
}

func TestInitializationSucceededMessage(t *testing.T) {
	tests := []struct {
		name   string
		status *placementv1beta1.UpdateRunStatus
		want   string
	}{
		{
			name:   "no unmatched clusters",
			status: &placementv1beta1.UpdateRunStatus{},
			want:   "The UpdateRun initialized successfully",
		},
		{
			name:   "some unmatched clusters",
			status: &placementv1beta1.UpdateRunStatus{UnmatchedClusters: []string{"member-a", "member-b"}},
			want:   "The UpdateRun initialized successfully; skipped 2 cluster(s) that match no stage (see the unmatchedClusters field in the status)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := initializationSucceededMessage(tt.status); got != tt.want {
				t.Errorf("initializationSucceededMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUpdateRunSucceededMessage(t *testing.T) {
	tests := []struct {
		name   string
		status *placementv1beta1.UpdateRunStatus
		want   string
	}{
		{
			name:   "no unmatched clusters",
			status: &placementv1beta1.UpdateRunStatus{},
			want:   "All stages are completed successfully",
		},
		{
			name:   "some unmatched clusters",
			status: &placementv1beta1.UpdateRunStatus{UnmatchedClusters: []string{"member-a", "member-b", "member-c"}},
			want:   "All stages are completed successfully; 3 cluster(s) that match no stage were skipped and not updated (see the unmatchedClusters field in the status)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := updateRunSucceededMessage(tt.status); got != tt.want {
				t.Errorf("updateRunSucceededMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}
