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

package admissionpolicymanager

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestClusterClaimApprovalGeneratorPoliciesWithBindings(t *testing.T) {
	conds := func(obj, types string) string {
		return `(has(` + obj + `.status) && has(` + obj + `.status.conditions) ? ` + obj + `.status.conditions : []).filter(c, c.type in [` + types + `])`
	}
	name := func(obj string) string {
		return `(has(` + obj + `.status) && has(` + obj + `.status.provisionedClusterName) ? ` + obj + `.status.provisionedClusterName : "")`
	}
	may := func(verb string) string {
		return `(authorizer.group("cluster.kubefleet.dev").resource("clusterclaims").name(object.metadata.name).check("` + verb + `").allowed())`
	}
	unchanged := func(types string) string { return conds("object", types) + ` == ` + conds("oldObject", types) }
	wantExpressions := []string{
		`(` + unchanged(`"Approved"`) + `) || ` + may("approve"),
		`((` + unchanged(`"Accepted", "Completed"`) + `) && (` + name("object") + ` == ` + name("oldObject") + `)) || ` + may("update"),
		`(` + unchanged(`"Expired"`) + `) || ` + may("delete"),
	}

	gen := &ClusterClaimApprovalValidatingAdmissionPolicyGenerator{}
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	got, err := gen.PoliciesWithBindings()
	if err != nil {
		t.Fatalf("PoliciesWithBindings() = %v, want no error", err)
	}
	if len(got) != 1 {
		t.Fatalf("PoliciesWithBindings() returned %d policies, want 1", len(got))
	}
	policy := got[0].Policy
	gotExpressions := make([]string, 0, len(policy.Spec.Validations))
	for _, v := range policy.Spec.Validations {
		gotExpressions = append(gotExpressions, v.Expression)
	}
	if diff := cmp.Diff(gotExpressions, wantExpressions); diff != "" {
		t.Errorf("PoliciesWithBindings() expressions mismatch (-got, +want):\n%s", diff)
	}
	if rules := policy.Spec.MatchConstraints.ResourceRules; len(rules) != 1 || rules[0].Resources[0] != "clusterclaims/status" {
		t.Errorf("PoliciesWithBindings() resource rules = %v, want one rule on clusterclaims/status", rules)
	}
	if bindings := got[0].Bindings; len(bindings) != 1 || bindings[0].Spec.PolicyName != policy.Name {
		t.Errorf("PoliciesWithBindings() bindings = %v, want one binding to %s", bindings, policy.Name)
	}
}

// TestDefaultConfigsLeaveClaimApprovalOff pins that the default configuration deploys no claim
// approval policy: the hub agent's ClusterRole must carry the approve verb before it is enabled.
func TestDefaultConfigsLeaveClaimApprovalOff(t *testing.T) {
	for name, configs := range map[string]*PolicyGeneratorConfigs{
		"v0 APIs": DefaultPolicyGeneratorConfigsForV0APIs,
		"v1 APIs": DefaultPolicyGeneratorConfigsForV1APIs,
	} {
		if configs.ClusterClaimApprovalVAPGeneratorConfig != nil || configs.EnabledGenerators().Has(ClusterClaimApprovalVAPGeneratorName) {
			t.Errorf("the default configuration for the %s enables %s, want it off", name, ClusterClaimApprovalVAPGeneratorName)
		}
	}
}
