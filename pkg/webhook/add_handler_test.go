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
	"strings"
	"testing"

	"github.com/kubefleet-dev/kubefleet/pkg/utils/authorization"
)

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
