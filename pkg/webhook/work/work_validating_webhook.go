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
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/validation"
)

const ValidationPath = "/validate-work"

// Validator protects Work writes independently of the optional guardrail.
type Validator struct {
	WhiteListedUsers []string
	MemberClusters   client.Reader
}

func (v *Validator) Handle(ctx context.Context, req admission.Request) admission.Response {
	if req.SubResource != "" || (req.Operation != admissionv1.Create && req.Operation != admissionv1.Update) {
		return admission.Denied("unexpected request to the Work write validator")
	}
	if validation.IsAdminGroupUserOrWhiteListedUser(v.WhiteListedUsers, req.UserInfo) {
		return admission.Allowed("admin or whitelisted Work writer")
	}
	clusterName, found := strings.CutPrefix(req.Namespace, utils.FleetMemberNamespacePrefix)
	if req.Operation != admissionv1.Update || !found || clusterName == "" {
		return admission.Denied("only admins or whitelisted users may create or update Work")
	}

	var oldWork, newWork unstructured.Unstructured
	if err := oldWork.UnmarshalJSON(req.OldObject.Raw); err != nil {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode existing Work: %w", err))
	}
	if err := newWork.UnmarshalJSON(req.Object.Raw); err != nil {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode updated Work: %w", err))
	}
	if !onlyCleanupFinalizerChanged(&oldWork, &newWork) {
		return admission.Denied("only admins or whitelisted users may update Work fields other than the cleanup finalizer")
	}

	var cluster clusterv1beta1.MemberCluster
	if err := v.MemberClusters.Get(ctx, client.ObjectKey{Name: clusterName}, &cluster); err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("verify member identity for Work finalizer update: %w", err))
	}
	if !isMemberIdentity(req, cluster.Spec.Identity) {
		return admission.Denied("only the assigned member may update its Work cleanup finalizer")
	}
	return admission.Allowed("member cleanup finalizer update")
}

func onlyCleanupFinalizerChanged(oldWork, newWork *unstructured.Unstructured) bool {
	oldFinalizers, newFinalizers := oldWork.GetFinalizers(), newWork.GetFinalizers()
	if slices.Contains(oldFinalizers, placementv1beta1.WorkFinalizer) == slices.Contains(newFinalizers, placementv1beta1.WorkFinalizer) {
		return false
	}
	isCleanup := func(finalizer string) bool { return finalizer == placementv1beta1.WorkFinalizer }
	if !slices.Equal(slices.DeleteFunc(oldFinalizers, isCleanup), slices.DeleteFunc(newFinalizers, isCleanup)) {
		return false
	}

	// Compare all remaining fields, including future spec and metadata fields. The API server
	// can update managedFields as part of processing a request; they are not used for authorization.
	for _, w := range []*unstructured.Unstructured{oldWork, newWork} {
		unstructured.RemoveNestedField(w.Object, "metadata", "finalizers")
		unstructured.RemoveNestedField(w.Object, "metadata", "managedFields")
	}
	return reflect.DeepEqual(oldWork.Object, newWork.Object)
}

func isMemberIdentity(req admission.Request, subject rbacv1.Subject) bool {
	if subject.Name == "" {
		return false
	}
	switch subject.Kind {
	case rbacv1.UserKind:
		return req.UserInfo.Username == subject.Name
	case rbacv1.ServiceAccountKind:
		namespace := subject.Namespace
		if namespace == "" {
			namespace = req.Namespace
		}
		return req.UserInfo.Username == fmt.Sprintf("system:serviceaccount:%s:%s", namespace, subject.Name)
	case rbacv1.GroupKind:
		return slices.Contains(req.UserInfo.Groups, subject.Name)
	default:
		return false
	}
}
