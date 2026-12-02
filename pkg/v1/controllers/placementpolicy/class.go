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

package placementpolicy

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
)

// resolveClass returns the ClusterProviderClass the policy's cluster claims go to: the class the
// policy names, else the fleet's single default class. When there is none, the second value says
// why, in the words the Scheduled condition reports; a policy without a class issues no claims
// but is otherwise scheduled as usual (the FEP's "no cluster requests if proper support is
// unavailable").
func (r *Reconciler) resolveClass(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) (*kfclusterv1alpha1.ClusterProviderClass, string, error) {
	if name := policy.GetSpec().ClusterProviderClassName; name != nil {
		class := &kfclusterv1alpha1.ClusterProviderClass{}
		if err := r.Get(ctx, client.ObjectKey{Name: *name}, class); err != nil {
			if errors.IsNotFound(err) {
				return nil, fmt.Sprintf("no new cluster claims are issued: the cluster provider class %q does not exist", *name), nil
			}
			return nil, "", err
		}
		return class, "", nil
	}

	classes := &kfclusterv1alpha1.ClusterProviderClassList{}
	if err := r.List(ctx, classes); err != nil {
		return nil, "", err
	}
	var defaults []*kfclusterv1alpha1.ClusterProviderClass
	for i := range classes.Items {
		if classes.Items[i].Annotations[kfclusterv1alpha1.IsDefaultClusterProviderClassAnnotation] == "true" {
			defaults = append(defaults, &classes.Items[i])
		}
	}
	switch len(defaults) {
	case 1:
		return defaults[0], "", nil
	case 0:
		return nil, "no new cluster claims are issued: the policy names no cluster provider class and the fleet has no default class", nil
	default:
		names := make([]string, 0, len(defaults))
		for _, class := range defaults {
			names = append(names, class.Name)
		}
		slices.Sort(names)
		return nil, fmt.Sprintf("no new cluster claims are issued: the policy names no cluster provider class and more than one class is marked as the default (%v)", names), nil
	}
}
