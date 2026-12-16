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

package scaffolds

import (
	"fmt"
	"strings"

	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"

	"github.com/kcp-dev/multicluster-provider/kubebuilder/internal/scaffolds/templates"
)

// APIMeta is shown by `kubebuilder create api --help`.
var APIMeta = plugin.SubcommandMetadata{
	Description: `Make the controller scaffolded by go/v4 multicluster-aware.

The controller is rewritten against multicluster-runtime: it receives an
mcreconcile.Request carrying the kcp workspace (cluster) name and reads and
writes objects through that workspace's client.`,
	Examples: `  kubebuilder create api --group widgets --version v1alpha1 --kind Widget`,
}

// gvkArgs are the go/v4 create api/webhook flags the plugin needs to find
// the resource that go/v4 just recorded in the PROJECT file.
type gvkArgs struct {
	group, version, kind string
	controllerName       string
	controller           bool
}

func parseGVKArgs(name string, args []string) (*gvkArgs, error) {
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.ParseErrorsAllowlist.UnknownFlags = true

	a := &gvkArgs{}
	fs.StringVar(&a.group, "group", "", "")
	fs.StringVar(&a.version, "version", "", "")
	fs.StringVar(&a.kind, "kind", "", "")
	fs.StringVar(&a.controllerName, "controller-name", "", "")
	fs.BoolVar(&a.controller, "controller", true, "")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("failed to parse flags: %w", err)
	}
	if a.version == "" || a.kind == "" {
		return nil, fmt.Errorf("--version and --kind are required")
	}

	return a, nil
}

// findResource returns the resource matching the command line from cfg.
func findResource(cfg config.Config, a *gvkArgs) (*resource.Resource, error) {
	resources, err := cfg.GetResources()
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}

	for i := range resources {
		r := resources[i]
		if r.Group == a.group && r.Version == a.version && r.Kind == a.kind {
			return &r, nil
		}
	}

	return nil, fmt.Errorf("resource %s/%s, Kind=%s not found in PROJECT; run this plugin after go/v4",
		a.group, a.version, a.kind)
}

// CreateAPI replaces the go/v4 controller and its test with
// multicluster-runtime versions and fixes the registration in cmd/main.go.
func CreateAPI(req *external.PluginRequest) (map[string]string, error) {
	universe := req.Universe
	cfg, err := loadConfig(req)
	if err != nil {
		return nil, err
	}

	a, err := parseGVKArgs("api", req.Args)
	if err != nil {
		return nil, err
	}

	if !a.controller {
		return universe, nil
	}

	res, err := findResource(cfg, a)
	if err != nil {
		return nil, err
	}
	if !res.HasController() {
		return universe, nil
	}

	if !isConverted(universe[mainFile]) {
		return nil, fmt.Errorf("%s does not use the kcp provider; initialize the project with "+
			"--plugins go/v4,%s or run kubebuilder edit --plugins %s first", mainFile, PluginKey, PluginKey)
	}

	controller := &templates.Controller{ControllerName: a.controllerName}
	controllerTest := &templates.ControllerTest{ControllerName: a.controllerName, DoAPI: res.HasAPI()}

	rendered, err := render(cfg, res, universe[boilerplateFile], controller, controllerTest)
	if err != nil {
		return nil, err
	}

	for path, content := range rendered {
		// Only replace what go/v4 generated in this run. A controller that is
		// already multicluster-aware, or was edited by hand, is left alone.
		if existing, ok := universe[path]; ok && !isGoV4Scaffold(existing) {
			continue
		}
		universe[path] = content
	}

	main, err := patchReconcilerSetup(universe[mainFile], controller.ReconcilerName())
	if err != nil {
		return nil, err
	}
	universe[mainFile] = main

	return universe, nil
}

// isGoV4Scaffold reports whether a controller or controller test file is the
// unmodified go/v4 output, which uses a controller-runtime manager and client.
func isGoV4Scaffold(src string) bool {
	if strings.Contains(src, "sigs.k8s.io/multicluster-runtime") {
		return false
	}

	return strings.Contains(src, "ctrl.NewControllerManagedBy(mgr)") ||
		strings.Contains(src, "Client: k8sClient,")
}
