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

package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	admv1 "k8s.io/api/admissionregistration/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/google/go-cmp/cmp"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/cmd/hubagent/options"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/authorization"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/resourceeligibility"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/validator"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/clusterresourceoverride"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/clusterresourceplacement"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/resourceoverride"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/resourceplacement"
	testinformer "github.com/kubefleet-dev/kubefleet/test/utils/informer"
	testmanager "github.com/kubefleet-dev/kubefleet/test/utils/manager"
)

type webhookManager struct {
	testmanager.FakeManager
	server webhook.Server
}

func (m *webhookManager) GetWebhookServer() webhook.Server { return m.server }
func (m *webhookManager) GetScheme() *runtime.Scheme       { return m.Client.Scheme() }
func (m *webhookManager) GetAPIReader() client.Reader      { return m.Client }

func TestSelectedResourceRoutes(t *testing.T) {
	mgr := &webhookManager{
		FakeManager: testmanager.FakeManager{Client: fake.NewClientBuilder().Build()},
		server:      webhook.NewServer(webhook.Options{}),
	}
	config := &Config{clientConnectionType: new(options.Service)}
	if err := AddToManager(mgr, config, &authorization.PlacementAuthorizer{}, &authorization.OverrideAuthorizer{}); err != nil {
		t.Fatal(err)
	}
	hooks := config.buildFleetValidatingWebhooks()
	for _, tc := range []struct {
		resource string
		scope    admv1.ScopeType
		path     string
	}{
		{placementv1beta1.ClusterResourcePlacementResource, admv1.ClusterScope, clusterresourceplacement.ValidationPath},
		{placementv1beta1.ResourcePlacementResource, admv1.NamespacedScope, resourceplacement.ValidationPath},
		{clusterResourceOverrideName, admv1.ClusterScope, clusterresourceoverride.ValidationPath},
		{resourceOverrideName, admv1.NamespacedScope, resourceoverride.ValidationPath},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			if _, pattern := mgr.server.WebhookMux().Handler(req); pattern != tc.path {
				t.Fatalf("registered path = %q, want %q", pattern, tc.path)
			}
			for _, hook := range hooks {
				if *hook.ClientConfig.Service.Path != tc.path {
					continue
				}
				for _, rule := range hook.Rules {
					if *rule.Scope == tc.scope && slices.Contains(rule.Resources, tc.resource) &&
						slices.Contains(rule.APIGroups, placementv1beta1.GroupVersion.Group) &&
						slices.Contains(rule.APIVersions, placementv1beta1.GroupVersion.Version) &&
						slices.Contains(rule.Operations, admv1.Create) && slices.Contains(rule.Operations, admv1.Update) {
						return
					}
				}
			}
			t.Errorf("no create/update rule routes %s to %s", tc.resource, tc.path)
		})
	}
}

type toggleSARClient struct {
	allowed            bool
	reviews            int
	resourceAttributes []authorizationv1.ResourceAttributes
}

func (c *toggleSARClient) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	review, ok := obj.(*authorizationv1.SubjectAccessReview)
	if !ok {
		return fmt.Errorf("object type = %T, want *authorizationv1.SubjectAccessReview", obj)
	}
	if review.Spec.ResourceAttributes == nil {
		return fmt.Errorf("SubjectAccessReview has no resource attributes")
	}
	c.reviews++
	c.resourceAttributes = append(c.resourceAttributes, *review.Spec.ResourceAttributes)
	review.Status = authorizationv1.SubjectAccessReviewStatus{Allowed: c.allowed, Denied: !c.allowed}
	return nil
}

type staticInventory []schema.GroupVersionResource

func (i staticInventory) GetNameSpaceScopedResources() []schema.GroupVersionResource { return i }

func TestSelectedResourceAuthorizationThroughRoutes(t *testing.T) {
	const roleGroup, roleVersion, roleKind = "rbac.authorization.k8s.io", "v1", "ClusterRole"
	const namespace = "app"
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(rbacv1.SchemeGroupVersion.WithKind(roleKind), meta.RESTScopeRoot)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)
	oldMapper, oldInformer := validator.RestMapper, validator.ResourceInformer
	validator.RestMapper = mapper
	validator.ResourceInformer = &testinformer.FakeManager{
		APIResources:            map[schema.GroupVersionKind]bool{rbacv1.SchemeGroupVersion.WithKind(roleKind): true},
		IsClusterScopedResource: true,
	}
	t.Cleanup(func() { validator.RestMapper, validator.ResourceInformer = oldMapper, oldInformer })

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).Build()
	sar := &toggleSARClient{}
	reviewer, err := authorization.NewReviewer(sar, mapper, 1)
	if err != nil {
		t.Fatal(err)
	}
	placementAuthorizer, err := authorization.NewPlacementAuthorizer(mapper, reviewer, resourceeligibility.AllowAll(mapper), reader, staticInventory{})
	if err != nil {
		t.Fatal(err)
	}
	overrideAuthorizer, err := authorization.NewOverrideAuthorizer(mapper, reviewer, staticInventory{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := &webhookManager{
		FakeManager: testmanager.FakeManager{Client: reader},
		server:      webhook.NewServer(webhook.Options{}),
	}
	if err := AddToManager(mgr, &Config{clientConnectionType: new(options.Service)}, placementAuthorizer, overrideAuthorizer); err != nil {
		t.Fatal(err)
	}

	crp := func(role string, finalizers ...string) *placementv1beta1.ClusterResourcePlacement {
		return &placementv1beta1.ClusterResourcePlacement{
			TypeMeta:   metav1.TypeMeta{APIVersion: placementv1beta1.GroupVersion.String(), Kind: placementv1beta1.ClusterResourcePlacementKind},
			ObjectMeta: metav1.ObjectMeta{Name: "crp", Finalizers: finalizers},
			Spec: placementv1beta1.PlacementSpec{ResourceSelectors: []placementv1beta1.ResourceSelectorTerm{
				{Group: roleGroup, Version: roleVersion, Kind: roleKind, Name: role},
			}},
		}
	}
	rp := func(configMap string) *placementv1beta1.ResourcePlacement {
		return &placementv1beta1.ResourcePlacement{
			TypeMeta:   metav1.TypeMeta{APIVersion: placementv1beta1.GroupVersion.String(), Kind: placementv1beta1.ResourcePlacementKind},
			ObjectMeta: metav1.ObjectMeta{Name: "rp", Namespace: namespace},
			Spec: placementv1beta1.PlacementSpec{ResourceSelectors: []placementv1beta1.ResourceSelectorTerm{
				{Version: corev1.SchemeGroupVersion.Version, Kind: "ConfigMap", Name: configMap},
			}},
		}
	}
	cro := func(role, value string) *placementv1beta1.ClusterResourceOverride {
		return &placementv1beta1.ClusterResourceOverride{
			TypeMeta:   metav1.TypeMeta{APIVersion: placementv1beta1.GroupVersion.String(), Kind: placementv1beta1.ClusterResourceOverrideKind},
			ObjectMeta: metav1.ObjectMeta{Name: "cro"},
			Spec: placementv1beta1.ClusterResourceOverrideSpec{
				ClusterResourceSelectors: []placementv1beta1.ResourceSelectorTerm{{Group: roleGroup, Version: roleVersion, Kind: roleKind, Name: role}},
				Policy: &placementv1beta1.OverridePolicy{OverrideRules: []placementv1beta1.OverrideRule{{
					ClusterSelector: &placementv1beta1.ClusterSelector{},
					OverrideType:    placementv1beta1.JSONPatchOverrideType,
					JSONPatchOverrides: []placementv1beta1.JSONPatchOverride{{
						Operator: placementv1beta1.JSONPatchOverrideOpAdd,
						Path:     "/metadata/labels/env",
						Value:    apiextensionsv1.JSON{Raw: []byte(strconv.Quote(value))},
					}},
				}}},
			},
		}
	}

	tests := []struct {
		name                   string
		path                   string
		operation              admissionv1.Operation
		object                 runtime.Object
		oldObject              runtime.Object
		wantResourceAttributes []authorizationv1.ResourceAttributes
	}{
		{name: "CRP create", path: clusterresourceplacement.ValidationPath, operation: admissionv1.Create, object: crp("reader")},
		{name: "CRP spec-changing update", path: clusterresourceplacement.ValidationPath, operation: admissionv1.Update, object: crp("writer"), oldObject: crp("reader")},
		{
			name:      "RP switches ConfigMaps",
			path:      resourceplacement.ValidationPath,
			operation: admissionv1.Update,
			object:    rp("new-config"),
			oldObject: rp("old-config"),
			wantResourceAttributes: []authorizationv1.ResourceAttributes{{
				Namespace: namespace,
				Verb:      "get",
				Version:   corev1.SchemeGroupVersion.Version,
				Resource:  "configmaps",
				Name:      "new-config",
			}},
		},
		{name: "CRO create", path: clusterresourceoverride.ValidationPath, operation: admissionv1.Create, object: cro("reader", "prod")},
		{name: "CRO spec-changing update", path: clusterresourceoverride.ValidationPath, operation: admissionv1.Update, object: cro("reader", "test"), oldObject: cro("reader", "prod")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, allowed := range []bool{false, true} {
				sar.allowed, sar.reviews, sar.resourceAttributes = allowed, 0, nil
				if got := admit(t, mgr, tt.path, tt.operation, tt.object, tt.oldObject); got != allowed {
					t.Errorf("admission with selected-resource access %t: allowed = %t, want %t", allowed, got, allowed)
				}
				if sar.reviews == 0 {
					t.Errorf("admission with selected-resource access %t made no SubjectAccessReviews, want at least one", allowed)
				}
				if tt.wantResourceAttributes != nil {
					if diff := cmp.Diff(tt.wantResourceAttributes, sar.resourceAttributes); diff != "" {
						t.Errorf("SubjectAccessReview resource attributes mismatch (-want +got):\n%s", diff)
					}
				}
			}
		})
	}

	t.Run("selected-resource authorization disabled", func(t *testing.T) {
		mgr := &webhookManager{
			FakeManager: testmanager.FakeManager{Client: reader},
			server:      webhook.NewServer(webhook.Options{}),
		}
		if err := AddToManager(mgr, &Config{clientConnectionType: new(options.Service)}, nil, nil); err != nil {
			t.Fatal(err)
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if !admit(t, mgr, tt.path, tt.operation, tt.object, tt.oldObject) {
					t.Error("request denied with selected-resource authorization disabled, want allowed")
				}
			})
		}
	})

	t.Run("CRP finalizer removal with unchanged spec", func(t *testing.T) {
		sar.allowed, sar.reviews = false, 0
		if !admit(t, mgr, clusterresourceplacement.ValidationPath, admissionv1.Update, crp("reader"), crp("reader", "cleanup")) {
			t.Error("finalizer removal without selected-resource access was denied, want allowed")
		}
		if sar.reviews != 0 {
			t.Errorf("finalizer removal made %d SubjectAccessReviews, want 0", sar.reviews)
		}
	})
}

// admit sends an AdmissionReview through the webhook server mux and reports whether it was allowed.
func admit(t *testing.T, mgr *webhookManager, path string, operation admissionv1.Operation, object, oldObject runtime.Object) bool {
	t.Helper()
	raw := func(obj runtime.Object) runtime.RawExtension {
		if obj == nil {
			return runtime.RawExtension{}
		}
		data, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return runtime.RawExtension{Raw: data}
	}
	body, err := json.Marshal(admissionv1.AdmissionReview{
		TypeMeta: metav1.TypeMeta{APIVersion: admissionv1.SchemeGroupVersion.String(), Kind: "AdmissionReview"},
		Request: &admissionv1.AdmissionRequest{
			UID:       "uid",
			Operation: operation,
			UserInfo:  authenticationv1.UserInfo{Username: "restricted"},
			Object:    raw(object),
			OldObject: raw(oldObject),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mgr.server.WebhookMux().ServeHTTP(rec, req)
	var review admissionv1.AdmissionReview
	if err := json.Unmarshal(rec.Body.Bytes(), &review); err != nil || review.Response == nil {
		t.Fatalf("decoding admission response %q: %v", rec.Body.String(), err)
	}
	return review.Response.Allowed
}
