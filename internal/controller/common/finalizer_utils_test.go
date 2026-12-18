/*
Copyright (c) 2026, 2026 Red Hat, IBM Corporation and others.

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

package common

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const testFinalizer = "kruize.io/finalizer"

func objWithFinalizer() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "kruize-test",
			Namespace:  "default",
			Finalizers: []string{testFinalizer},
		},
	}
}

func clientFailingPatchWith(err error) client.Client {
	return fake.NewClientBuilder().
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
				return err
			},
		}).Build()
}

// The object going away is the outcome RemoveFinalizer exists to allow, so a CR
// deleted between the read and the patch must not fail the reconcile.
func TestRemoveFinalizerTreatsNotFoundAsSuccess(t *testing.T) {
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "kruize-test")

	if err := RemoveFinalizer(context.Background(), clientFailingPatchWith(notFound), objWithFinalizer(), testFinalizer); err != nil {
		t.Fatalf("expected a 404 to be treated as success, got %v", err)
	}
}

// Every other failure still has to surface, or a finalizer silently survives.
func TestRemoveFinalizerReturnsOtherErrors(t *testing.T) {
	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "kruize-test", nil)

	if err := RemoveFinalizer(context.Background(), clientFailingPatchWith(conflict), objWithFinalizer(), testFinalizer); err == nil {
		t.Fatal("expected a conflict to be returned, got nil")
	}
}
