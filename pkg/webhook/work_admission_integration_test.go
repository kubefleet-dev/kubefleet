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
	"context"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	admv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/cmd/hubagent/options"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/work"
	testmanager "github.com/kubefleet-dev/kubefleet/test/utils/manager"
)

func TestWorkWriteAdmission(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS is required to run envtest")
	}
	ctx := t.Context()
	const (
		clusterName    = "test-cluster"
		namespace      = utils.FleetMemberNamespacePrefix + clusterName
		hubUsername    = "system:serviceaccount:fleet-system:hub"
		memberUsername = "system:serviceaccount:fleet-system:member"
		writersGroup   = "fleet-test:work-writers"
	)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	base := filepath.Join("..", "..", "config", "crd", "bases")
	env := &envtest.Environment{ErrorIfCRDPathMissing: true, CRDDirectoryPaths: []string{
		filepath.Join(base, "cluster.kubernetes-fleet.io_memberclusters.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_works.yaml"),
	}}
	cfg, err := env.Start()
	must(err)
	t.Cleanup(func() { must(env.Stop()) })
	scheme := runtime.NewScheme()
	must(clientgoscheme.AddToScheme(scheme))
	must(clusterv1beta1.AddToScheme(scheme))
	must(placementv1.AddToScheme(scheme))
	must(placementv1beta1.AddToScheme(scheme))

	admin, err := client.New(cfg, client.Options{Scheme: scheme})
	must(err)
	// Grant RBAC access through an ordinary group so a denial has to come from admission.
	must(admin.Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "work-writers"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: writersGroup}},
	}))
	as := func(username string, groups ...string) client.Client {
		t.Helper()
		config := rest.CopyConfig(cfg)
		config.Impersonate = rest.ImpersonationConfig{UserName: username, Groups: append(groups, writersGroup)}
		c, err := client.New(config, client.Options{Scheme: scheme})
		must(err)
		return c
	}
	hub, member := as(hubUsername), as(memberUsername)
	for _, ns := range []string{utils.FleetSystemNamespace, namespace} {
		must(admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	cluster := &clusterv1beta1.MemberCluster{
		ObjectMeta: metav1.ObjectMeta{Name: clusterName},
		Spec: clusterv1beta1.MemberClusterSpec{
			Identity: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "member", Namespace: utils.FleetSystemNamespace},
		},
	}
	must(admin.Create(ctx, cluster))

	server := httptest.NewTLSServer(&admission.Webhook{Handler: &work.Validator{WhiteListedUsers: []string{hubUsername}, MemberClusters: admin}})
	defer server.Close()
	config := Config{
		mgr:                  &testmanager.FakeManager{Client: admin},
		clientConnectionType: new(options.URL),
		serviceNamespace:     utils.FleetSystemNamespace,
		serviceURL:           server.URL,
		useCertManager:       true,
		webhookCertName:      "test-certificate",
	}
	webhooks := config.buildFleetValidatingWebhooks()
	i := slices.IndexFunc(webhooks, func(w admv1.ValidatingWebhook) bool { return w.Name == "fleet.work.validating" })
	if i < 0 {
		t.Fatal("Work webhook missing with guardrail disabled")
	}
	must(config.createValidatingWebhookConfiguration(ctx, webhooks[i:i+1], fleetValidatingWebhookCfgName))
	webhookConfigKey := client.ObjectKey{Name: fleetValidatingWebhookCfgName}
	var originalConfig, reconciledConfig admv1.ValidatingWebhookConfiguration
	must(admin.Get(ctx, webhookConfigKey, &originalConfig))
	// Simulate cert-manager injecting the CA before the next hub startup.
	originalConfig.Webhooks[0].ClientConfig.CABundle = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	must(admin.Update(ctx, &originalConfig))
	must(config.createValidatingWebhookConfiguration(ctx, webhooks[i:i+1], fleetValidatingWebhookCfgName))
	must(admin.Get(ctx, webhookConfigKey, &reconciledConfig))
	if reconciledConfig.UID != originalConfig.UID {
		t.Fatalf("reconciled webhook configuration UID = %s, want %s", reconciledConfig.UID, originalConfig.UID)
	}

	beta := &placementv1beta1.Work{ObjectMeta: metav1.ObjectMeta{Name: "work-beta", Namespace: namespace}}
	stable := &placementv1.Work{ObjectMeta: metav1.ObjectMeta{Name: "work-v1", Namespace: namespace}}
	denied := func(err error) bool {
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "admission webhook \"fleet.work.validating\" denied the request")
	}
	// Wait for the API server's admission configuration cache before asserting denial.
	must(wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		err := member.Create(ctx, beta.DeepCopy(), client.DryRunAll)
		if denied(err) {
			return true, nil
		}
		return false, err
	}))
	if err := member.Create(ctx, stable.DeepCopy(), client.DryRunAll); !denied(err) {
		t.Fatalf("member Work v1 create = %v, want admission denial", err)
	}
	must(hub.Create(ctx, beta))
	must(hub.Create(ctx, stable))

	stable.Spec.ApplyStrategy = &placementv1.ApplyStrategy{Type: placementv1.ApplyStrategyTypeReportDiff}
	if err := member.Update(ctx, stable); !denied(err) {
		t.Fatalf("member Work v1 strategy update = %v, want admission denial", err)
	}
	must(hub.Update(ctx, stable))
	stable.Spec.ApplyStrategy = nil
	must(as("oncall", "system:masters").Update(ctx, stable))

	beta.Finalizers = []string{placementv1beta1.WorkFinalizer}
	must(member.Update(ctx, beta))
	beta.Finalizers = []string{"example.com/other"}
	if err := member.Update(ctx, beta); !denied(err) {
		t.Fatalf("member replacing another finalizer = %v, want admission denial", err)
	}
	beta.Finalizers = nil
	beta.Spec.ApplyStrategy = &placementv1beta1.ApplyStrategy{Type: placementv1beta1.ApplyStrategyTypeReportDiff}
	if err := member.Update(ctx, beta); !denied(err) {
		t.Fatalf("member finalizer and spec update = %v, want admission denial", err)
	}
	beta.Spec.ApplyStrategy = nil
	if err := as("system:serviceaccount:another-namespace:member").Update(ctx, beta); !denied(err) {
		t.Fatalf("unassigned service account finalizer update = %v, want admission denial", err)
	}
	must(member.Update(ctx, beta))

	must(admin.Delete(ctx, cluster))
	beta.Finalizers = []string{placementv1beta1.WorkFinalizer}
	if err := member.Update(ctx, beta); err == nil || !strings.Contains(err.Error(), "verify member identity for Work finalizer update") {
		t.Fatalf("member Work update without MemberCluster = %v, want member identity lookup failure", err)
	}

	server.Close()
	beta.Labels = map[string]string{"example.com/test": "updated"}
	if err := hub.Update(ctx, beta); !apierrors.IsInternalError(err) || !strings.Contains(err.Error(), "failed calling webhook") {
		t.Fatalf("hub Work update with webhook down = %v, want webhook call failure", err)
	}
	unsaved := &placementv1.Work{ObjectMeta: metav1.ObjectMeta{Name: "webhook-offline", Namespace: namespace}}
	if err := hub.Create(ctx, unsaved); !apierrors.IsInternalError(err) || !strings.Contains(err.Error(), "failed calling webhook") {
		t.Fatalf("hub Work create with webhook down = %v, want webhook call failure", err)
	}
	beta.Spec.ApplyStrategy = &placementv1beta1.ApplyStrategy{Type: placementv1beta1.ApplyStrategyTypeReportDiff}
	meta.SetStatusCondition(&beta.Status.Conditions, metav1.Condition{Type: "Applied", Status: metav1.ConditionTrue, Reason: "Test"})
	must(member.Status().Update(ctx, beta))
	if beta.Spec.ApplyStrategy != nil || len(beta.Labels) != 0 || len(beta.Finalizers) != 0 {
		t.Fatalf("Work after status update has spec %+v, labels %v and finalizers %v, want unchanged spec, labels and finalizers", beta.Spec, beta.Labels, beta.Finalizers)
	}
}
