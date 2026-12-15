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
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/pflag"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"
)

const flagEndpointSlice = "apiexport-endpointslice"

// InitFlags are the flags accepted by init and edit.
var InitFlags = []external.Flag{
	{
		Name: flagEndpointSlice,
		Type: "string",
		Usage: "Default value of the --apiexport-endpointslice flag of the manager: the name of the " +
			"APIExportEndpointSlice used to discover kcp workspaces. kcp creates one per APIExport, " +
			"with the same name. Defaults to the project name.",
	},
}

// InitMeta is shown by `kubebuilder init --help`.
var InitMeta = plugin.SubcommandMetadata{
	Description: `Scaffold a multicluster controller manager for kcp.

Run after go/v4. The manager in cmd/main.go is replaced by a multicluster-runtime
manager that uses the kcp APIExport provider: it watches an APIExportEndpointSlice
and reconciles objects in every workspace that binds the APIExport.

A "make apiresourceschemas" target is added to turn the generated CRDs into
kcp APIResourceSchemas and an APIExport.`,
	Examples: `  kubebuilder init --plugins go/v4,` + PluginKey + ` \
    --domain example.com --repo example.com/widget-operator \
    --apiexport-endpointslice widgets.example.com`,
}

// EditMeta is shown by `kubebuilder edit --help`.
var EditMeta = plugin.SubcommandMetadata{
	Description: `Convert an existing go/v4 project into a multicluster controller manager for kcp.

Only projects without controllers can be converted: existing controllers are
written against controller-runtime's manager and would no longer compile.`,
	Examples: `  kubebuilder edit --plugins ` + PluginKey + ` --apiexport-endpointslice widgets.example.com`,
}

// Init patches the go/v4 scaffold of a new project.
func Init(req *external.PluginRequest) (map[string]string, error) {
	return convertProject(req)
}

// Edit converts an existing project. Projects that already have controllers
// are rejected rather than half-converted.
func Edit(req *external.PluginRequest) (map[string]string, error) {
	cfg, err := loadConfig(req)
	if err != nil {
		return nil, err
	}

	resources, err := cfg.GetResources()
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}

	var withController []string
	for _, res := range resources {
		if res.HasController() {
			withController = append(withController, res.Kind)
		}
	}
	if len(withController) > 0 && !isConverted(req.Universe[mainFile]) {
		return nil, fmt.Errorf("the project already has controllers for %s; convert them to "+
			"multicluster-runtime by hand or start from a new project with --plugins go/v4,%s",
			strings.Join(withController, ", "), PluginKey)
	}

	return convertProject(req)
}

func convertProject(req *external.PluginRequest) (map[string]string, error) {
	universe := req.Universe
	cfg, err := loadConfig(req)
	if err != nil {
		return nil, err
	}

	fs := pflag.NewFlagSet("init", pflag.ContinueOnError)
	fs.ParseErrorsAllowlist.UnknownFlags = true // flags of go/v4 and other plugins
	endpointSlice := fs.String(flagEndpointSlice, "", "")
	if err := fs.Parse(req.Args); err != nil {
		return nil, fmt.Errorf("failed to parse flags: %w", err)
	}

	if *endpointSlice == "" {
		*endpointSlice = cfg.GetProjectName()
	}
	if *endpointSlice == "" {
		return nil, errors.New("--" + flagEndpointSlice + " is required when the project has no name")
	}

	src, ok := universe[mainFile]
	if !ok {
		return nil, fmt.Errorf("%s not found; run this plugin after go/v4", mainFile)
	}

	main, err := patchMain(src, *endpointSlice)
	if err != nil {
		return nil, err
	}
	// Webhooks that already exist (edit) keep working on the local manager.
	if main, err = patchWebhookSetup(main); err != nil {
		return nil, err
	}
	universe[mainFile] = main

	if mod, ok := universe[goModFile]; ok {
		mod, err := patchGoMod(mod)
		if err != nil {
			return nil, err
		}
		universe[goModFile] = mod
	}

	if mk, ok := universe[makefileFile]; ok {
		universe[makefileFile] = patchMakefile(mk)
	}

	return universe, nil
}
