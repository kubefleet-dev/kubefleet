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

package updaterun

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/condition"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/controller"
)

// getLiveMemberCluster returns nil only for an authoritative NotFound or a deleting member.
func (r *Reconciler) getLiveMemberCluster(ctx context.Context, name string) (*clusterv1beta1.MemberCluster, error) {
	var member clusterv1beta1.MemberCluster
	if err := r.UncachedReader.Get(ctx, types.NamespacedName{Name: name}, &member); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, controller.NewAPIServerError(false, fmt.Errorf("reading member cluster %q: %w", name, err))
	}
	if !member.DeletionTimestamp.IsZero() {
		return nil, nil
	}
	return &member, nil
}

// skipBeforeDispatch checks only unstarted targets. A successful skip is persisted with the rest of stage status.
func (r *Reconciler) skipBeforeDispatch(ctx context.Context, cluster *placementv1beta1.ClusterUpdatingStatus, selector labels.Selector, started bool, updateRun placementv1beta1.UpdateRunObj) (bool, error) {
	if started {
		return false, nil
	}
	member, err := r.getLiveMemberCluster(ctx, cluster.ClusterName)
	if err != nil {
		return false, err
	}
	var reason, message string
	if member == nil {
		reason, message = condition.MemberClusterDepartedReason, "The member cluster is absent or being deleted"
	} else if !selector.Matches(labels.Set(member.Labels)) {
		reason, message = condition.StageSelectorMismatchReason, "The member cluster no longer matches its captured stage selector"
	} else {
		return false, nil
	}
	meta.SetStatusCondition(&cluster.Conditions, metav1.Condition{
		Type:               string(placementv1beta1.ClusterUpdatingConditionSkipped),
		Status:             metav1.ConditionTrue,
		ObservedGeneration: updateRun.GetGeneration(),
		Reason:             reason,
		Message:            message,
	})
	klog.V(2).InfoS("Skipping an unstarted cluster", "cluster", cluster.ClusterName, "reason", reason, "updateRun", klog.KObj(updateRun))
	return true, nil
}

func isClusterUpdateFinished(cluster *placementv1beta1.ClusterUpdatingStatus, generation int64) bool {
	succeeded := meta.FindStatusCondition(cluster.Conditions, string(placementv1beta1.ClusterUpdatingConditionSucceeded))
	return condition.IsConditionStatusTrue(succeeded, generation) || isClusterUpdateSkipped(cluster, generation)
}

func isClusterUpdateSkipped(cluster *placementv1beta1.ClusterUpdatingStatus, generation int64) bool {
	return condition.IsConditionStatusTrue(meta.FindStatusCondition(cluster.Conditions, string(placementv1beta1.ClusterUpdatingConditionSkipped)), generation)
}

func isClusterUpdating(cluster *placementv1beta1.ClusterUpdatingStatus, generation int64) bool {
	return cluster != nil &&
		condition.IsConditionStatusTrue(meta.FindStatusCondition(cluster.Conditions, string(placementv1beta1.ClusterUpdatingConditionStarted)), generation) &&
		!isClusterUpdateFinished(cluster, generation)
}
