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

package scheme

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestBuilderRegister(t *testing.T) {
	groupVersion := schema.GroupVersion{Group: "test.kubernetes-fleet.io", Version: "v1"}
	s := runtime.NewScheme()
	builder := NewBuilder(groupVersion).Register(&runtime.Unknown{})

	if err := builder.AddToScheme(s); err != nil {
		t.Fatalf("AddToScheme() error = %v", err)
	}

	if !s.Recognizes(groupVersion.WithKind("Unknown")) {
		t.Fatal("AddToScheme() did not register the object")
	}
}
