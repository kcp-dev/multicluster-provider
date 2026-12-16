/*
Copyright 2026 The kcp Authors.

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

// Package templates holds the kubebuilder machinery templates of the plugin.
// Paths and names follow go/v4 so the files replace the ones it generated.
package templates

import (
	"path/filepath"

	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
)

var (
	_ machinery.Template = &Controller{}
	_ machinery.Template = &ControllerTest{}
)

// Controller scaffolds a multicluster-runtime controller for a resource.
type Controller struct {
	machinery.TemplateMixin
	machinery.MultiGroupMixin
	machinery.BoilerplateMixin
	machinery.ResourceMixin

	// ControllerName is the --controller-name passed to create api, if any.
	ControllerName string
}

// SetTemplateDefaults implements machinery.Template.
func (f *Controller) SetTemplateDefaults() error {
	if f.Path == "" {
		f.Path = controllerPath(f.MultiGroup, f.Resource, f.ControllerName, "_controller.go")
	}
	f.Path = f.Resource.Replacer().Replace(f.Path)
	f.TemplateBody = controllerTemplate
	f.IfExistsAction = machinery.OverwriteFile

	return nil
}

// ReconcilerName is the reconciler type name, as chosen by go/v4.
func (f *Controller) ReconcilerName() string {
	return resource.NormalizeReconcilerName(f.ControllerName, f.Resource.Kind)
}

// ControllerRuntimeName is the controller name passed to Named(), as chosen by go/v4.
func (f *Controller) ControllerRuntimeName() string {
	return resource.GetControllerName(f.ControllerName, f.Resource.Kind, f.Resource.Group, f.MultiGroup)
}

// ControllerTest scaffolds the envtest-based test of the controller.
type ControllerTest struct {
	machinery.TemplateMixin
	machinery.MultiGroupMixin
	machinery.BoilerplateMixin
	machinery.ResourceMixin

	// ControllerName is the --controller-name passed to create api, if any.
	ControllerName string

	// DoAPI is true when the resource has a CRD of this project, which envtest
	// installs. Tests for core or external types only get a placeholder.
	DoAPI bool
}

// SetTemplateDefaults implements machinery.Template.
func (f *ControllerTest) SetTemplateDefaults() error {
	if f.Path == "" {
		// go/v4 names the test after the kind even with --controller-name, so
		// use the same path to replace its test (which would reference a
		// reconciler type that does not exist).
		f.Path = controllerPath(f.MultiGroup, f.Resource, "", "_controller_test.go")
	}
	f.Path = f.Resource.Replacer().Replace(f.Path)
	f.TemplateBody = controllerTestTemplate
	f.IfExistsAction = machinery.OverwriteFile

	return nil
}

// ReconcilerName is the reconciler type name, as chosen by go/v4.
func (f *ControllerTest) ReconcilerName() string {
	return resource.NormalizeReconcilerName(f.ControllerName, f.Resource.Kind)
}

func controllerPath(multiGroup bool, res *resource.Resource, controllerName, suffix string) string {
	fileName := "%[kind]" + suffix
	if controllerName != "" {
		fileName = resource.NormalizeFileName(controllerName) + suffix
	}

	if multiGroup && res.Group != "" {
		return filepath.Join("internal", "controller", "%[group]", fileName)
	}

	return filepath.Join("internal", "controller", fileName)
}

//nolint:lll
const controllerTemplate = `{{ .Boilerplate }}

package {{ if and .MultiGroup .Resource.Group }}{{ .Resource.PackageName }}{{ else }}controller{{ end }}

import (
	"context"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	mcbuilder "sigs.k8s.io/multicluster-runtime/pkg/builder"
	mcmanager "sigs.k8s.io/multicluster-runtime/pkg/manager"
	mcreconcile "sigs.k8s.io/multicluster-runtime/pkg/reconcile"
	{{- if not (isEmptyStr .Resource.Path) }}

	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
)

// {{ .ReconcilerName }} reconciles {{ .Resource.Kind }} objects in every kcp
// workspace that binds the APIExport this controller serves.
type {{ .ReconcilerName }} struct {
	// Manager is the multicluster manager. Every request names the workspace
	// (cluster) it comes from; use Manager.GetCluster to get a client for it.
	Manager mcmanager.Manager
}

// These RBAC rules apply to the cluster the controller runs in. Access to the
// workspaces that bind the APIExport is granted by kcp through the APIExport
// (and its permissionClaims), not by these rules.
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }},verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }}/status,verbs=get;update;patch
// +kubebuilder:rbac:groups={{ .Resource.QualifiedGroup }},resources={{ .Resource.Plural }}/finalizers,verbs=update

// Reconcile moves the state of a {{ .Resource.Kind }} in one workspace towards
// its desired state. req.ClusterName identifies the workspace: objects with
// the same namespace and name in different workspaces are different objects.
//
// TODO(user): Modify the Reconcile function to compare the state specified by
// the {{ .Resource.Kind }} object against the actual state, and then perform
// operations to make the actual state reflect the specified one.
//
// For more details, check:
// - https://pkg.go.dev/sigs.k8s.io/multicluster-runtime/pkg/reconcile
// - https://github.com/kcp-dev/multicluster-provider
func (r *{{ .ReconcilerName }}) Reconcile(ctx context.Context, req mcreconcile.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	cl, err := r.Manager.GetCluster(ctx, req.ClusterName)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to get cluster %q: %w", req.ClusterName, err)
	}
	c := cl.GetClient()
	{{- if not (isEmptyStr .Resource.Path) }}

	obj := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
	if err := c.Get(ctx, req.NamespacedName, obj); err != nil {
		// The object was deleted; nothing to do.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	log.V(1).Info("Reconciling {{ .Resource.Kind }}", "name", obj.GetName())
	{{- else }}
	_ = c
	_ = client.IgnoreNotFound

	log.V(1).Info("Reconciling", "request", req)
	{{- end }}

	// TODO(user): your logic here

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the multicluster Manager.
func (r *{{ .ReconcilerName }}) SetupWithManager(mgr mcmanager.Manager) error {
	return mcbuilder.ControllerManagedBy(mgr).
		{{ if not (isEmptyStr .Resource.Path) -}}
		For(&{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}).
		{{- else -}}
		// Uncomment the following line adding a pointer to an instance of the controlled resource as an argument
		// For().
		{{- end }}
		Named("{{ .ControllerRuntimeName }}").
		Complete(r)
}
`

const controllerTestTemplate = `{{ .Boilerplate }}

package {{ if and .MultiGroup .Resource.Group }}{{ .Resource.PackageName }}{{ else }}controller{{ end }}

import (
	{{- if .DoAPI }}
	"context"
	{{- end }}

	. "github.com/onsi/ginkgo/v2"
	{{- if .DoAPI }}
	. "github.com/onsi/gomega"

	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mcmanager "sigs.k8s.io/multicluster-runtime/pkg/manager"
	mcreconcile "sigs.k8s.io/multicluster-runtime/pkg/reconcile"

	{{ .Resource.ImportAlias }} "{{ .Resource.Path }}"
	{{- end }}
)

var _ = Describe("{{ .Resource.Kind }} Controller", func() {
	Context("When reconciling a resource", func() {
		{{- if .DoAPI }}
		const (
			resourceName      = "test-resource"
			resourceNamespace = "default"
		)

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: resourceNamespace,
		}
		{{ lower .Resource.Kind }} := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind {{ .Resource.Kind }}")
			err := k8sClient.Get(ctx, typeNamespacedName, {{ lower .Resource.Kind }})
			if err != nil && errors.IsNotFound(err) {
				resource := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{
					ObjectMeta: metav1.ObjectMeta{
						Name:      resourceName,
						Namespace: resourceNamespace,
					},
					// TODO(user): Specify other spec details if needed.
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			By("Checking if the resource instance {{ .Resource.Kind }} exists")
			resource := &{{ .Resource.ImportAlias }}.{{ .Resource.Kind }}{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).To(Or(Succeed(), Satisfy(errors.IsNotFound)))
			if err == nil {
				By("Cleanup the specific resource instance {{ .Resource.Kind }}")
				Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			}
		})
		{{- end }}

		It("should successfully reconcile the resource", func() {
			{{- if .DoAPI }}
			By("Creating a multicluster manager without a provider")
			// Without a provider the manager only knows the local cluster (the
			// envtest API server), addressed by mcmanager.LocalCluster. Reads
			// bypass the cache, so the manager does not have to be started.
			mgr, err := mcmanager.New(cfg, nil, ctrl.Options{
				Scheme:  k8sClient.Scheme(),
				Metrics: metricsserver.Options{BindAddress: "0"},
				NewClient: func(config *rest.Config, options client.Options) (client.Client, error) {
					options.Cache = nil
					return client.New(config, options)
				},
			})
			Expect(err).NotTo(HaveOccurred())

			By("Reconciling the created resource")
			controllerReconciler := &{{ .ReconcilerName }}{
				Manager: mgr,
			}

			_, err = controllerReconciler.Reconcile(ctx, mcreconcile.Request{
				Request:     reconcile.Request{NamespacedName: typeNamespacedName},
				ClusterName: mcmanager.LocalCluster,
			})
			Expect(err).NotTo(HaveOccurred())
			{{- end }}
			// TODO(user): Add more specific assertions depending on your controller's reconciliation logic.
			// Example: If you expect a certain status condition after reconciliation, verify it here.
		})
	})
})
`
