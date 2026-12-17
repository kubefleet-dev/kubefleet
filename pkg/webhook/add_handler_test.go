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
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	admv1 "k8s.io/api/admissionregistration/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/cmd/hubagent/options"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/authorization"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/clusterresourceoverride"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/clusterresourceplacement"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/resourceoverride"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/resourceplacement"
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

func TestAddToManagerRequiresAuthorizers(t *testing.T) {
	tests := []struct {
		name                string
		placementAuthorizer bool
		overrideAuthorizer  bool
		wantErr             string
	}{
		{name: "missing placement authorizer", overrideAuthorizer: true, wantErr: "placement authorizer"},
		{name: "missing override authorizer", placementAuthorizer: true, wantErr: "override authorizer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var placementAuthorizer *authorization.PlacementAuthorizer
			if tt.placementAuthorizer {
				placementAuthorizer = &authorization.PlacementAuthorizer{}
			}
			var overrideAuthorizer *authorization.OverrideAuthorizer
			if tt.overrideAuthorizer {
				overrideAuthorizer = &authorization.OverrideAuthorizer{}
			}
			err := AddToManager(nil, nil, placementAuthorizer, overrideAuthorizer)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("AddToManager() error = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}
