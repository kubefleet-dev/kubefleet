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

package work

import (
	"net/http"
	"strings"
	"testing"

	admv1 "k8s.io/api/admission/v1"
	authv1 "k8s.io/api/authentication/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
)

func TestHandleRejectsInvalidFinalizerRequests(t *testing.T) {
	workWithMetadata := func(metadata string) runtime.RawExtension {
		return runtime.RawExtension{Raw: []byte(`{"kind":"Work","apiVersion":"` + placementv1beta1.GroupVersion.String() + `","metadata":` + metadata + `}`)}
	}
	oldWork := workWithMetadata(`{"name":"work"}`)
	newWork := workWithMetadata(`{"name":"work","finalizers":["` + placementv1beta1.WorkFinalizer + `"]}`)
	badJSON := runtime.RawExtension{Raw: []byte(`{`)}
	tests := []struct {
		name        string
		change      func(*admission.Request)
		wantCode    int32
		wantMessage string
	}{
		{"create", func(r *admission.Request) { r.Operation = admv1.Create }, http.StatusForbidden, "unexpected request"},
		{"status", func(r *admission.Request) { r.SubResource = "status" }, http.StatusForbidden, "unexpected request"},
		{"other namespace", func(r *admission.Request) { r.Namespace = "tenant" }, http.StatusForbidden, "only allowed in a member namespace"},
		{"malformed old Work", func(r *admission.Request) { r.OldObject = badJSON }, http.StatusBadRequest, "decode existing Work"},
		{"malformed new Work", func(r *admission.Request) { r.Object = badJSON }, http.StatusBadRequest, "decode updated Work"},
		{"metadata-only update", func(r *admission.Request) {
			r.Object = workWithMetadata(`{"name":"work","labels":{"example.com/scope":"changed"}}`)
		}, http.StatusForbidden, "fields other than the cleanup finalizer"},
	}
	// No reader is configured: invalid requests must not reach the MemberCluster lookup.
	validator := Validator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := admission.Request{AdmissionRequest: admv1.AdmissionRequest{
				Namespace: "fleet-member-cluster", Operation: admv1.Update, OldObject: oldWork, Object: newWork,
			}}
			tt.change(&req)
			got := validator.Handle(t.Context(), req)
			if got.Allowed || got.Result == nil || got.Result.Code != tt.wantCode || !strings.Contains(got.Result.Message, tt.wantMessage) {
				t.Errorf("Handle(%s) = %+v, want denial (%d) containing %q", tt.name, got.Result, tt.wantCode, tt.wantMessage)
			}
		})
	}
}

func TestIsMemberIdentity(t *testing.T) {
	tests := []struct {
		name    string
		subject rbacv1.Subject
		caller  authv1.UserInfo
		want    bool
	}{
		{"assigned user", rbacv1.Subject{Kind: rbacv1.UserKind, Name: "member"}, authv1.UserInfo{Username: "member"}, true},
		{"different user", rbacv1.Subject{Kind: rbacv1.UserKind, Name: "member"}, authv1.UserInfo{Username: "other", Groups: []string{"member"}}, false},
		{"assigned group", rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "members"}, authv1.UserInfo{Username: "member", Groups: []string{"system:authenticated", "members"}}, true},
		{"group name used as username", rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "members"}, authv1.UserInfo{Username: "members"}, false},
		{"default service account namespace", rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "member"}, authv1.UserInfo{Username: "system:serviceaccount:fleet-member-cluster:member"}, true},
		{"different service account namespace", rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "member"}, authv1.UserInfo{Username: "system:serviceaccount:tenant:member"}, false},
		{"empty subject name", rbacv1.Subject{Kind: rbacv1.UserKind}, authv1.UserInfo{}, false},
		{"unknown subject kind", rbacv1.Subject{Kind: "Unknown", Name: "member"}, authv1.UserInfo{Username: "member"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := admission.Request{AdmissionRequest: admv1.AdmissionRequest{Namespace: "fleet-member-cluster", UserInfo: tt.caller}}
			if got := isMemberIdentity(req, tt.subject); got != tt.want {
				t.Errorf("isMemberIdentity(%v, %v) = %v, want %v", tt.caller, tt.subject, got, tt.want)
			}
		})
	}
}
