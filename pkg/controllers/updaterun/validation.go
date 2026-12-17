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
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/annotations"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/condition"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/controller"
)

// validate validates the updateRun status and ensures the update can be continued.
// The function returns the index of the stage that is updating, and the list of clusters that are scheduled to be deleted.
// If the updating stage index is -1, it means all stages are finished, and the updateRun should be marked as finished.
// If the updating stage index is 0, the next stage to be updated is the first stage.
// If the updating stage index is len(updateRun.GetUpdateRunStatus().StagesStatus), the next stage to be updated will be the delete stage.
func (r *Reconciler) validate(
	ctx context.Context,
	updateRun placementv1beta1.UpdateRunObj,
) (int, []placementv1beta1.BindingObj, []placementv1beta1.BindingObj, error) {
	updateRunRef := klog.KObj(updateRun)
	updateRunStatus := updateRun.GetUpdateRunStatus()
	klog.V(2).InfoS("Start to validate the updateRun", "updateRun", updateRunRef)

	// Validate the Placement object referenced by the UpdateRun.
	placement, placementNamespacedName, err := validatePlacement(ctx, r.UncachedReader, updateRun)
	if err != nil {
		return -1, nil, nil, err
	}
	// Validate the applyStrategy.
	applyStrategy := placement.GetPlacementSpec().Strategy.ApplyStrategy
	if !reflect.DeepEqual(updateRunStatus.ApplyStrategy, applyStrategy) {
		mismatchErr := controller.NewUserError(fmt.Errorf("the applyStrategy in the updateRun is outdated, latest: %v, recorded: %v", applyStrategy, updateRunStatus.ApplyStrategy))
		klog.ErrorS(mismatchErr, "the applyStrategy in the placement has changed", "placement", placementNamespacedName, "updateRun", updateRunRef)
		return -1, nil, nil, fmt.Errorf("%w: %w", errStagedUpdatedAborted, mismatchErr)
	}

	// Retrieve the latest policy snapshot.
	latestPolicySnapshot, err := r.validatePolicySnapshot(ctx, placementNamespacedName, placement.GetGeneration(), updateRun)
	if err != nil {
		return -1, nil, nil, err
	}

	updatingStageIndex, lastFinishedStageIndex, err := validateUpdateStagesStatus(updateRun)
	if err != nil {
		return -1, nil, nil, err
	}

	scheduledBindings, toBeDeletedBindings, err := r.collectRunBindings(ctx, placementNamespacedName, latestPolicySnapshot.GetName(), updateRun)
	if err != nil {
		return -1, nil, nil, err
	}
	updatingStageIndex, err = validateDeleteStageStatus(updatingStageIndex, lastFinishedStageIndex, len(updateRunStatus.StagesStatus), toBeDeletedBindings, updateRun)
	if err != nil {
		return -1, nil, nil, err
	}

	return updatingStageIndex, scheduledBindings, toBeDeletedBindings, nil
}

// validatePolicySnapshot checks policy identity and requested count without requiring full scheduling.
func (r *Reconciler) validatePolicySnapshot(
	ctx context.Context,
	placementNamespacedName types.NamespacedName,
	placementGeneration int64,
	updateRun placementv1beta1.UpdateRunObj,
) (placementv1beta1.PolicySnapshotObj, error) {
	latestPolicySnapshot, policyIndex, clusterCount, err := readPolicySnapshot(ctx, r.UncachedReader, placementNamespacedName, updateRun)
	if err != nil {
		return nil, err
	}
	updateRunStatus := updateRun.GetUpdateRunStatus()
	updateRunRef := klog.KObj(updateRun)
	// Make sure the latestPolicySnapshot has not changed.
	if updateRunStatus.PolicySnapshotIndexUsed != policyIndex {
		mismatchErr := fmt.Errorf("the policy snapshot index used in the updateRun is outdated, latest: %s, recorded: %s", policyIndex, updateRunStatus.PolicySnapshotIndexUsed)
		klog.ErrorS(mismatchErr, "there's a new latest policy snapshot", "placement", placementNamespacedName, "updateRun", updateRunRef)
		return nil, fmt.Errorf("%w: %s", errStagedUpdatedAborted, mismatchErr.Error())
	}
	// PickAll has no requested count to compare.
	if clusterCount != -1 && updateRunStatus.PolicyObservedClusterCount != clusterCount {
		mismatchErr := fmt.Errorf("the cluster count initialized in the updateRun is outdated, latest: %d, recorded: %d", clusterCount, updateRunStatus.PolicyObservedClusterCount)
		klog.ErrorS(mismatchErr, "the cluster count in the policy snapshot has changed", "placement", placementNamespacedName, "updateRun", updateRunRef)
		return nil, fmt.Errorf("%w: %s", errStagedUpdatedAborted, mismatchErr.Error())
	}
	observedGeneration, err := annotations.ExtractObservedPlacementGenerationFromPolicySnapshot(latestPolicySnapshot)
	if err != nil {
		return nil, controller.NewUnexpectedBehaviorError(err)
	}
	// Do not dispatch using an old policy while the placement controller is processing a spec change.
	if observedGeneration != placementGeneration {
		return nil, controller.NewExpectedBehaviorError(fmt.Errorf("policy snapshot %q observes placement generation %d, want %d", latestPolicySnapshot.GetName(), observedGeneration, placementGeneration))
	}
	return latestPolicySnapshot, nil
}

// collectRunBindings resolves bindings without expanding the captured update or delete stages.
func (r *Reconciler) collectRunBindings(
	ctx context.Context,
	placementKey types.NamespacedName,
	policySnapshotName string,
	updateRun placementv1beta1.UpdateRunObj,
) ([]placementv1beta1.BindingObj, []placementv1beta1.BindingObj, error) {
	status := updateRun.GetUpdateRunStatus()
	updateTargets := make(map[string]*placementv1beta1.ClusterUpdatingStatus)
	for i := range status.StagesStatus {
		for j := range status.StagesStatus[i].Clusters {
			cluster := &status.StagesStatus[i].Clusters[j]
			updateTargets[cluster.ClusterName] = cluster
		}
	}
	deleteTargets := make(map[string]struct{})
	if status.DeletionStageStatus != nil {
		for _, cluster := range status.DeletionStageStatus.Clusters {
			deleteTargets[cluster.ClusterName] = struct{}{}
		}
	}
	bindings, err := controller.ListBindingsFromKey(ctx, r.UncachedReader, placementKey, false)
	if err != nil {
		return nil, nil, err
	}
	var selected, deleting []placementv1beta1.BindingObj
	seen := make(map[string]struct{})
	generation := updateRun.GetGeneration()
	for _, binding := range bindings {
		spec := binding.GetBindingSpec()
		target := spec.TargetCluster
		updateTarget, inUpdatePlan := updateTargets[target]
		_, inDeletePlan := deleteTargets[target]
		if spec.State == placementv1beta1.BindingStateUnscheduled {
			if !inDeletePlan && !isClusterUpdating(updateTarget, generation) {
				// A departure can leave an unscheduled binding before scheduler cleanup.
				// Do not give this run ownership of deleting it.
				if inUpdatePlan {
					skipped := meta.FindStatusCondition(updateTarget.Conditions, string(placementv1beta1.ClusterUpdatingConditionSkipped))
					if condition.IsConditionStatusTrue(skipped, generation) && skipped.Reason == condition.MemberClusterDepartedReason {
						continue
					}
				}
				member, err := r.getLiveMemberCluster(ctx, target)
				if err != nil {
					return nil, nil, err
				}
				if member == nil {
					continue
				}
			}
		} else if !inUpdatePlan && !inDeletePlan {
			continue
		}
		if _, exists := seen[target]; exists {
			return nil, nil, fmt.Errorf("%w: multiple bindings target cluster %q in the update run", errStagedUpdatedAborted, target)
		}
		seen[target] = struct{}{}

		if spec.State == placementv1beta1.BindingStateUnscheduled {
			deleting = append(deleting, binding)
			continue
		}
		if spec.SchedulingPolicySnapshotName != policySnapshotName {
			return nil, nil, fmt.Errorf("binding `%s/%s` with old policy snapshot `%s/%s` has state %s, we might observe a transient state, need retry",
				binding.GetNamespace(), binding.GetName(), binding.GetNamespace(), spec.SchedulingPolicySnapshotName, spec.State)
		}
		if inDeletePlan {
			return nil, nil, fmt.Errorf("%w: the cluster %q in the delete stage has a selected binding", errStagedUpdatedAborted, target)
		}
		selected = append(selected, binding)
	}
	return selected, deleting, nil
}

// validateUpdateStagesStatus checks captured stage identity and execution progress in order.
func validateUpdateStagesStatus(updateRun placementv1beta1.UpdateRunObj) (int, int, error) {
	updatingStageIndex := -1
	lastFinishedStageIndex := -1
	updateRunStatus := updateRun.GetUpdateRunStatus()
	if updateRunStatus.UpdateStrategySnapshot == nil {
		return -1, -1, fmt.Errorf("%w: the updateRun has nil updateStrategySnapshot", errStagedUpdatedAborted)
	}
	existingStageStatus := updateRunStatus.StagesStatus
	if existingStageStatus == nil {
		return -1, -1, fmt.Errorf("%w: the updateRun has nil stagesStatus", errStagedUpdatedAborted)
	}
	strategyStages := updateRunStatus.UpdateStrategySnapshot.Stages
	if len(existingStageStatus) != len(strategyStages) {
		mismatchErr := fmt.Errorf("the number of stages in the updateRun has changed, new: %d, existing: %d", len(strategyStages), len(existingStageStatus))
		klog.ErrorS(mismatchErr, "The number of stages in the updateRun has changed", "updateRun", klog.KObj(updateRun))
		return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, mismatchErr.Error())
	}
	seen := make(map[string]struct{})
	for curStage := range existingStageStatus {
		existingStage := &existingStageStatus[curStage]
		if existingStage.StageName != strategyStages[curStage].Name {
			return -1, -1, fmt.Errorf("%w: index `%d` stage name in the updateRun has changed, new: %s, existing: %s",
				errStagedUpdatedAborted, curStage, strategyStages[curStage].Name, existingStage.StageName)
		}
		for _, cluster := range existingStage.Clusters {
			if _, exists := seen[cluster.ClusterName]; exists {
				return -1, -1, fmt.Errorf("%w: cluster %q is recorded more than once in the update stages", errStagedUpdatedAborted, cluster.ClusterName)
			}
			seen[cluster.ClusterName] = struct{}{}
		}
		// Calculate maxConcurrency for the current stage.
		maxConcurrency, err := calculateMaxConcurrencyValue(updateRunStatus, curStage)
		if err != nil {
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, err.Error())
		}
		updatingStageIndex, lastFinishedStageIndex, err = validateClusterUpdatingStatus(curStage, updatingStageIndex, lastFinishedStageIndex, &existingStageStatus[curStage], maxConcurrency, updateRun)
		if err != nil {
			return -1, -1, err
		}
	}
	return updatingStageIndex, lastFinishedStageIndex, nil
}

// validateClusterUpdatingStatus validates clusters updating status inside a single stage.
// It checks the cluster updating status according to the stage status and returns error if there's mismatch.
// It accepts current `updatingStageIndex` and `lastFinishedStageIndex` for cross-stage validation.
// It returns `curStage` as updatingStageIndex if the stage is updating or advances `lastFinishedStageIndex` if the stage has finished.
func validateClusterUpdatingStatus(
	curStage, updatingStageIndex, lastFinishedStageIndex int,
	stageStatus *placementv1beta1.StageUpdatingStatus,
	maxConcurrency int,
	updateRun placementv1beta1.UpdateRunObj,
) (int, int, error) {
	stageSucceedCond := meta.FindStatusCondition(stageStatus.Conditions, string(placementv1beta1.StageUpdatingConditionSucceeded))
	stageStartedCond := meta.FindStatusCondition(stageStatus.Conditions, string(placementv1beta1.StageUpdatingConditionProgressing))
	if condition.IsConditionStatusTrue(stageSucceedCond, updateRun.GetGeneration()) {
		// The stage has finished.
		if updatingStageIndex != -1 && curStage > updatingStageIndex {
			// The finished stage is after the updating stage.
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the finished stage `%d` is after the updating stage `%d`", curStage, updatingStageIndex))
			klog.ErrorS(unexpectedErr, "The finished stage is after the updating stage", "updateRun", klog.KObj(updateRun))
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
		// Make sure that all the clusters are updated.
		for curCluster := range stageStatus.Clusters {
			cluster := &stageStatus.Clusters[curCluster]
			if !isClusterUpdateFinished(cluster, updateRun.GetGeneration()) {
				// The clusters in the finished stage should all have finished too.
				unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("cluster `%s` in the finished stage `%s` has not succeeded", stageStatus.Clusters[curCluster].ClusterName, stageStatus.StageName))
				klog.ErrorS(unexpectedErr, "The cluster in a finished stage is still updating", "updateRun", klog.KObj(updateRun))
				return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
			}
		}
		if curStage != lastFinishedStageIndex+1 {
			// The current finished stage is not right after the last finished stage.
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the finished stage `%s` is not right after the last finished stage with index `%d`", stageStatus.StageName, lastFinishedStageIndex))
			klog.ErrorS(unexpectedErr, "There's not yet started stage before the finished stage", "updateRun", klog.KObj(updateRun))
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
		// Record the last finished stage so we can continue from the next stage if no stage is updating.
		lastFinishedStageIndex = curStage
	} else if condition.IsConditionStatusFalse(stageSucceedCond, updateRun.GetGeneration()) {
		// The stage has failed.
		failedErr := fmt.Errorf("the stage `%s` has failed, err: %s", stageStatus.StageName, stageSucceedCond.Message)
		klog.ErrorS(failedErr, "The stage has failed", "stageCond", stageSucceedCond, "updateRun", klog.KObj(updateRun))
		return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, failedErr.Error())
	} else if stageStartedCond != nil {
		// The stage is still updating.
		if updatingStageIndex != -1 {
			// There should be only one stage updating at a time.
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the stage `%s` is updating, but there is already a stage with index `%d` updating", stageStatus.StageName, updatingStageIndex))
			klog.ErrorS(unexpectedErr, "Detected more than one updating stages", "updateRun", klog.KObj(updateRun))
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
		if curStage != lastFinishedStageIndex+1 {
			// The current updating stage is not right after the last finished stage.
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the updating stage `%s` is not right after the last finished stage with index `%d`", stageStatus.StageName, lastFinishedStageIndex))
			klog.ErrorS(unexpectedErr, "There's not yet started stage before the updating stage", "updateRun", klog.KObj(updateRun))
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
		updatingStageIndex = curStage
		// Collect the updating clusters.
		updatingClusterCount := 0
		for j := range stageStatus.Clusters {
			// cluster is updating if it has started but not yet finished, we also consider failed clusters as updating clusters in execution.
			if isClusterUpdating(&stageStatus.Clusters[j], updateRun.GetGeneration()) {
				updatingClusterCount++
			}
		}
		if updatingClusterCount > maxConcurrency {
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the number of updating clusters `%d` in the updating stage `%s` exceeds maxConcurrency `%d`", updatingClusterCount, stageStatus.StageName, maxConcurrency))
			klog.ErrorS(unexpectedErr, "The number of updating clusters in the updating stage exceeds maxConcurrency", "updateRun", klog.KObj(updateRun))
			return -1, -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
	}
	return updatingStageIndex, lastFinishedStageIndex, nil
}

// validateDeleteStageStatus validates the delete stage in the updateRun.
// It returns the updating stage index, or any error encountered.
func validateDeleteStageStatus(
	updatingStageIndex, lastFinishedStageIndex, totalStages int,
	toBeDeletedBindings []placementv1beta1.BindingObj,
	updateRun placementv1beta1.UpdateRunObj,
) (int, error) {
	updateRunRef := klog.KObj(updateRun)
	existingDeleteStageStatus := updateRun.GetUpdateRunStatus().DeletionStageStatus
	if existingDeleteStageStatus == nil {
		unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the updateRun has nil deletionStageStatus"))
		klog.ErrorS(unexpectedErr, "Failed to find the deletionStageStatus in the updateRun", "updateRun", updateRunRef)
		return -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
	}

	// Validate whether toBeDeletedBindings are a subset of the clusters in the delete stage status.
	// We only validate if it's a subset because we will delete the bindings during the deleteStage execution so they can disappear.
	// We only need to check the existence, not the order, because clusters are always sorted by name in the delete stage.
	deletingClusterMap := make(map[string]struct{}, len(existingDeleteStageStatus.Clusters))
	for _, cluster := range existingDeleteStageStatus.Clusters {
		deletingClusterMap[cluster.ClusterName] = struct{}{}
	}
	for _, binding := range toBeDeletedBindings {
		bindingSpec := binding.GetBindingSpec()
		if _, ok := deletingClusterMap[bindingSpec.TargetCluster]; !ok {
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the cluster `%s` to be deleted is not in the delete stage", bindingSpec.TargetCluster))
			klog.ErrorS(unexpectedErr, "Detect new cluster to be unscheduled", "binding", klog.KObj(binding), "updateRun", updateRunRef)
			return -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}
	}

	deleteStageFinishedCond := meta.FindStatusCondition(existingDeleteStageStatus.Conditions, string(placementv1beta1.StageUpdatingConditionSucceeded))
	deleteStageProgressingCond := meta.FindStatusCondition(existingDeleteStageStatus.Conditions, string(placementv1beta1.StageUpdatingConditionProgressing))
	// Check if there is any active updating stage
	if updatingStageIndex != -1 || lastFinishedStageIndex < totalStages-1 {
		// There are still stages updating before the delete stage, make sure the delete stage is not active/finished.
		if condition.IsConditionStatusTrue(deleteStageFinishedCond, updateRun.GetGeneration()) ||
			condition.IsConditionStatusFalse(deleteStageFinishedCond, updateRun.GetGeneration()) ||
			condition.IsConditionStatusTrue(deleteStageProgressingCond, updateRun.GetGeneration()) {
			unexpectedErr := controller.NewUnexpectedBehaviorError(fmt.Errorf("the delete stage is active, but there are still stages updating, updatingStageIndex: %d, lastFinishedStageIndex: %d", updatingStageIndex, lastFinishedStageIndex))
			klog.ErrorS(unexpectedErr, "the delete stage is active, but there are still stages updating", "updateRun", updateRunRef)
			return -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, unexpectedErr.Error())
		}

		// If no stage is updating, continue from the last finished stage.
		// We initialized lastFinishedStageIndex to -1, so that from the very beginning, we start from 0, the first stage.
		if updatingStageIndex == -1 {
			updatingStageIndex = lastFinishedStageIndex + 1
		}
		return updatingStageIndex, nil
	}

	klog.InfoS("All stages are finished, continue from the delete stage", "updateRun", updateRunRef)
	// Check if the delete stage has finished successfully.
	if condition.IsConditionStatusTrue(deleteStageFinishedCond, updateRun.GetGeneration()) {
		klog.InfoS("The delete stage has finished successfully, no more stages to update", "updateRun", updateRunRef)
		return -1, nil
	}
	// Check if the delete stage has failed.
	if condition.IsConditionStatusFalse(deleteStageFinishedCond, updateRun.GetGeneration()) {
		failedErr := fmt.Errorf("the delete stage has failed, err: %s", deleteStageFinishedCond.Message)
		klog.ErrorS(failedErr, "The delete stage has failed", "stageCond", deleteStageFinishedCond, "updateRun", updateRunRef)
		return -1, fmt.Errorf("%w: %s", errStagedUpdatedAborted, failedErr.Error())
	}
	// The delete stage is still updating or just to start.
	return totalStages, nil
}
