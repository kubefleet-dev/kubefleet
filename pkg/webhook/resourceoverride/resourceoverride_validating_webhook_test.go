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

package resourceoverride

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/authorization"
)

type stubOverrideAuthorizer struct {
	result  authorization.Result
	calls   int
	gotUser authenticationv1.UserInfo
	gotObj  client.Object
}

func (a *stubOverrideAuthorizer) Authorize(_ context.Context, user authenticationv1.UserInfo, obj client.Object) authorization.Result {
	a.calls++
	a.gotUser = user
	a.gotObj = obj
	return a.result
}

func TestHandleAuthorization(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := placementv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want nil", err)
	}

	user := authenticationv1.UserInfo{
		Username: "bob",
		Groups:   []string{"app-team"},
	}

	validRO := func() *placementv1beta1.ResourceOverride {
		return &placementv1beta1.ResourceOverride{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-ro",
				Namespace:  "app",
				Finalizers: []string{placementv1beta1.OverrideFinalizer},
			},
			Spec: placementv1beta1.ResourceOverrideSpec{
				ResourceSelectors: []placementv1beta1.ResourceSelector{
					{
						Group:   "",
						Version: "v1",
						Kind:    "ConfigMap",
						Name:    "test-cm",
					},
				},
				Policy: &placementv1beta1.OverridePolicy{
					OverrideRules: []placementv1beta1.OverrideRule{
						{
							OverrideType: placementv1beta1.JSONPatchOverrideType,
							JSONPatchOverrides: []placementv1beta1.JSONPatchOverride{
								{
									Operator: placementv1beta1.JSONPatchOverrideOpReplace,
									Path:     "/data/key",
									Value:    apiextensionsv1.JSON{Raw: []byte(`"val"`)},
								},
							},
						},
					},
				},
			},
		}
	}

	mustMarshal := func(t *testing.T, obj any) []byte {
		t.Helper()
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatalf("json.Marshal() = %v, want nil", err)
		}
		return raw
	}

	deletingFinalizerRemovedRO := validRO()
	deletingFinalizerRemovedRO.DeletionTimestamp = new(metav1.NewTime(time.Now()))
	deletingFinalizerRemovedRO.Finalizers = nil

	updatedSpecRO := validRO()
	updatedSpecRO.Spec.Policy.OverrideRules[0].JSONPatchOverrides[0].Value = apiextensionsv1.JSON{Raw: []byte(`"val2"`)}

	invalidDuplicateSelectorRO := validRO()
	invalidDuplicateSelectorRO.Spec.ResourceSelectors = append(invalidDuplicateSelectorRO.Spec.ResourceSelectors, invalidDuplicateSelectorRO.Spec.ResourceSelectors[0])

	reviewErr := errors.New("SAR API unavailable")
	invalidErr := errors.New("unserved resource")

	type outcome struct {
		Allowed bool
		Code    int32
		Message string
	}

	tests := []struct {
		name       string
		op         admissionv1.Operation
		obj        []byte
		oldObj     []byte
		authorizer *stubOverrideAuthorizer
		want       outcome
		wantCalls  int
	}{
		{
			name:       "create allowed",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionAllowed}},
			want:       outcome{Allowed: true, Code: http.StatusOK, Message: "resourceOverride has valid fields"},
			wantCalls:  1,
		},
		{
			name:       "create denied",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionDenied, DenialReason: "cannot patch configmap"}},
			want:       outcome{Allowed: false, Code: http.StatusForbidden, Message: "cannot patch configmap"},
			wantCalls:  1,
		},
		{
			name:       "create indeterminate fails closed",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionIndeterminate, Err: reviewErr}},
			want:       outcome{Allowed: false, Code: http.StatusInternalServerError, Message: reviewErr.Error()},
			wantCalls:  1,
		},
		{
			name:       "create invalid decision returns bad request",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionInvalid, Err: invalidErr}},
			want:       outcome{Allowed: false, Code: http.StatusBadRequest, Message: invalidErr.Error()},
			wantCalls:  1,
		},
		{
			name:       "create unknown decision fails closed",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{}},
			want:       outcome{Allowed: false, Code: http.StatusInternalServerError, Message: `selected-resource authorization returned an unknown decision ""`},
			wantCalls:  1,
		},
		{
			name:      "create with nil authorizer skips authorization",
			op:        admissionv1.Create,
			obj:       mustMarshal(t, validRO()),
			want:      outcome{Allowed: true, Code: http.StatusOK, Message: "resourceOverride has valid fields"},
			wantCalls: 0,
		},
		{
			name:       "create invalid spec skips authorization",
			op:         admissionv1.Create,
			obj:        mustMarshal(t, invalidDuplicateSelectorRO),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionAllowed}},
			want:       outcome{Allowed: false, Code: http.StatusForbidden},
			wantCalls:  0,
		},
		{
			name:       "update changed spec denied",
			op:         admissionv1.Update,
			obj:        mustMarshal(t, updatedSpecRO),
			oldObj:     mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionDenied, DenialReason: "cannot patch configmap"}},
			want:       outcome{Allowed: false, Code: http.StatusForbidden, Message: "cannot patch configmap"},
			wantCalls:  1,
		},
		{
			name:       "update removing finalizer during deletion skips authorization",
			op:         admissionv1.Update,
			obj:        mustMarshal(t, deletingFinalizerRemovedRO),
			oldObj:     mustMarshal(t, validRO()),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionDenied, DenialReason: "must not be called"}},
			want:       outcome{Allowed: true, Code: http.StatusOK, Message: "resourceOverride has valid fields"},
			wantCalls:  0,
		},
		{
			name:       "update with invalid old object fails closed",
			op:         admissionv1.Update,
			obj:        mustMarshal(t, validRO()),
			oldObj:     []byte(`{invalid`),
			authorizer: &stubOverrideAuthorizer{result: authorization.Result{Decision: authorization.DecisionAllowed}},
			want:       outcome{Allowed: false, Code: http.StatusBadRequest},
			wantCalls:  0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &resourceOverrideValidator{
				client:  fake.NewClientBuilder().WithScheme(scheme).Build(),
				decoder: admission.NewDecoder(scheme),
			}
			if tt.authorizer != nil {
				v.authorizer = tt.authorizer
			}

			resp := v.Handle(context.Background(), admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{
					Operation: tt.op,
					Namespace: "app",
					UserInfo:  user,
					Object:    runtime.RawExtension{Raw: tt.obj},
					OldObject: runtime.RawExtension{Raw: tt.oldObj},
				},
			})

			got := outcome{Allowed: resp.Allowed, Code: resp.Result.Code}
			if tt.want.Message != "" {
				got.Message = resp.Result.Message
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Handle() mismatch (-want +got):\n%s", diff)
			}

			gotCalls := 0
			if tt.authorizer != nil {
				gotCalls = tt.authorizer.calls
			}
			if gotCalls != tt.wantCalls {
				t.Errorf("authorizer calls = %d, want %d", gotCalls, tt.wantCalls)
			}
			if tt.wantCalls > 0 {
				if diff := cmp.Diff(user, tt.authorizer.gotUser); diff != "" {
					t.Errorf("authorizer user mismatch (-want +got):\n%s", diff)
				}
				if tt.authorizer.gotObj.GetName() != "test-ro" || tt.authorizer.gotObj.GetNamespace() != "app" {
					t.Errorf("authorizer object = %s/%s, want app/test-ro", tt.authorizer.gotObj.GetNamespace(), tt.authorizer.gotObj.GetName())
				}
			}
		})
	}
}
