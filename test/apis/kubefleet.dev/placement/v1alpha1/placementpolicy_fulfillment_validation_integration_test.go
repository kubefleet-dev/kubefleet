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

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	placementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
)

var _ = Describe("Test PlacementPolicy fulfillment API validation", func() {
	resourceSelectors := []any{map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "name": "demo"}}

	DescribeTable("the class name and the claim limit, on both policy kinds",
		func(kind string, namespaced bool) {
			create := func(name string, spec map[string]any) error {
				spec["resourceSelectors"] = resourceSelectors
				raw := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
				raw.SetGroupVersionKind(placementv1alpha1.GroupVersion.WithKind(kind))
				raw.SetName(name)
				if namespaced {
					raw.SetNamespace("default")
				}
				err := hubClient.Create(ctx, raw)
				if err == nil {
					DeferCleanup(func() {
						Expect(client.IgnoreNotFound(hubClient.Delete(ctx, raw))).Should(Succeed())
					})
				}
				return err
			}
			Expect(create("fulfillment-ok", map[string]any{"clusterProviderClassName": "standard", "maxConcurrentClusterClaims": 1})).Should(Succeed())
			Expect(create("fulfillment-max", map[string]any{"maxConcurrentClusterClaims": 10})).Should(Succeed())
			Expect(create("fulfillment-empty-class", map[string]any{"clusterProviderClassName": ""})).Should(MatchError(ContainSubstring("should be at least 1 chars")))
			Expect(create("fulfillment-zero", map[string]any{"maxConcurrentClusterClaims": 0})).Should(MatchError(ContainSubstring("should be greater than or equal to 1")))
			Expect(create("fulfillment-eleven", map[string]any{"maxConcurrentClusterClaims": 11})).Should(MatchError(ContainSubstring("should be less than or equal to 10")))
		},
		Entry("PlacementPolicy", placementv1alpha1.PlacementPolicyKind, true),
		Entry("ClusterPlacementPolicy", placementv1alpha1.ClusterPlacementPolicyKind, false),
	)
})
