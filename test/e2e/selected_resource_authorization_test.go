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

package e2e

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	admissionerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
)

var _ = Describe("selected-resource authorization", Label("resourceplacement"), func() {
	namespace := fmt.Sprintf("selected-resource-auth-%d", GinkgoParallelProcess())
	configMapName := "selected-resource"
	resourcePlacementName := "selected-resource-rp"
	resourceOverrideName := "selected-resource-ro"

	BeforeEach(func() {
		Expect(hubClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())
		Expect(hubClient.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: configMapName, Namespace: namespace},
			Data:       map[string]string{"key": "value"},
		})).To(Succeed())
		Expect(hubClient.Create(ctx, &rbacv1.Role{
			ObjectMeta: metav1.ObjectMeta{Name: "selected-resource-writer", Namespace: namespace},
			Rules: []rbacv1.PolicyRule{{
				APIGroups: []string{placementv1beta1.GroupVersion.Group},
				Resources: []string{"resourceplacements", "resourceoverrides"},
				Verbs:     []string{"create"},
			}},
		})).To(Succeed())
		Expect(hubClient.Create(ctx, &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "selected-resource-writer", Namespace: namespace},
			RoleRef: rbacv1.RoleRef{
				APIGroup: rbacv1.GroupName,
				Kind:     "Role",
				Name:     "selected-resource-writer",
			},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: testUser}},
		})).To(Succeed())
	})

	AfterEach(func() {
		cleanupResourceOverride(resourceOverrideName, namespace)
		resourcePlacement := &placementv1beta1.ResourcePlacement{
			ObjectMeta: metav1.ObjectMeta{Name: resourcePlacementName, Namespace: namespace},
		}
		Expect(client.IgnoreNotFound(hubClient.Delete(ctx, resourcePlacement))).To(Succeed())
		Eventually(func() bool {
			return admissionerrors.IsNotFound(hubClient.Get(ctx, types.NamespacedName{Name: resourcePlacementName, Namespace: namespace}, &placementv1beta1.ResourcePlacement{}))
		}, workloadEventuallyDuration, eventuallyInterval).Should(BeTrue())
		Expect(client.IgnoreNotFound(hubClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}))).To(Succeed())
		Eventually(func() bool {
			return admissionerrors.IsNotFound(hubClient.Get(ctx, types.NamespacedName{Name: namespace}, &corev1.Namespace{}))
		}, workloadEventuallyDuration, eventuallyInterval).Should(BeTrue())
	})

	It("denies requests without selected-resource access and allows them after RBAC is granted", func() {
		rp := &placementv1beta1.ResourcePlacement{
			ObjectMeta: metav1.ObjectMeta{Name: resourcePlacementName, Namespace: namespace},
			Spec: placementv1beta1.PlacementSpec{
				ResourceSelectors: []placementv1beta1.ResourceSelectorTerm{{
					Group: "", Version: "v1", Kind: "ConfigMap", Name: configMapName,
				}},
			},
		}
		err := impersonateHubClient.Create(ctx, rp)
		Expect(admissionerrors.IsForbidden(err)).To(BeTrue(), "expected RP create to be denied, got %v", err)
		Expect(err.Error()).To(ContainSubstring("get configmaps"))

		ro := &placementv1beta1.ResourceOverride{
			ObjectMeta: metav1.ObjectMeta{Name: resourceOverrideName, Namespace: namespace},
			Spec: placementv1beta1.ResourceOverrideSpec{
				ResourceSelectors: []placementv1beta1.ResourceSelector{{
					Group: "", Version: "v1", Kind: "ConfigMap", Name: configMapName,
				}},
				Policy: &placementv1beta1.OverridePolicy{
					OverrideRules: []placementv1beta1.OverrideRule{{
						ClusterSelector: &placementv1beta1.ClusterSelector{},
						JSONPatchOverrides: []placementv1beta1.JSONPatchOverride{{
							Operator: placementv1beta1.JSONPatchOverrideOpAdd,
							Path:     "/metadata/annotations",
							Value:    apiextensionsv1.JSON{Raw: []byte(`{"selected-resource-auth":"true"}`)},
						}},
					}},
				},
			},
		}
		err = impersonateHubClient.Create(ctx, ro)
		Expect(admissionerrors.IsForbidden(err)).To(BeTrue(), "expected RO create to be denied, got %v", err)
		Expect(err.Error()).To(ContainSubstring("patch configmaps"))

		role := &rbacv1.Role{}
		Expect(hubClient.Get(ctx, types.NamespacedName{Name: "selected-resource-writer", Namespace: namespace}, role)).To(Succeed())
		role.Rules = append(role.Rules, rbacv1.PolicyRule{
			APIGroups: []string{""},
			Resources: []string{"configmaps"},
			Verbs:     []string{"get", "patch"},
		})
		Expect(hubClient.Update(ctx, role)).To(Succeed())

		Expect(impersonateHubClient.Create(ctx, rp)).To(Succeed())
		Expect(impersonateHubClient.Create(ctx, ro)).To(Succeed())
	})
})
