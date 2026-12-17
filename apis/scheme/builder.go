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
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Builder registers runtime objects with a scheme for a group version.
type Builder struct {
	groupVersion schema.GroupVersion
	builder      runtime.SchemeBuilder
}

// NewBuilder creates a builder for the given group version.
func NewBuilder(groupVersion schema.GroupVersion) *Builder {
	return &Builder{groupVersion: groupVersion}
}

// Register adds objects to the scheme builder.
func (b *Builder) Register(objects ...runtime.Object) *Builder {
	b.builder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(b.groupVersion, objects...)
		return nil
	})
	return b
}

// AddToScheme registers the builder's objects with the given scheme.
func (b *Builder) AddToScheme(s *runtime.Scheme) error {
	return b.builder.AddToScheme(s)
}
