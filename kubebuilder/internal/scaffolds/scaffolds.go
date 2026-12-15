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

// Package scaffolds holds the init, edit, create api and create webhook
// scaffolders of the plugin.
//
// Every scaffolder runs after go/v4 in the plugin chain. It receives the
// project files go/v4 wrote (the "universe"), changes the ones that need to
// be multicluster-aware and returns the universe to Kubebuilder, which
// writes every returned file back to disk.
package scaffolds

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/spf13/afero"

	"sigs.k8s.io/kubebuilder/v4/pkg/config"
	cfgv3 "sigs.k8s.io/kubebuilder/v4/pkg/config/v3"
	"sigs.k8s.io/kubebuilder/v4/pkg/machinery"
	"sigs.k8s.io/kubebuilder/v4/pkg/model/resource"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"
	"sigs.k8s.io/yaml"
)

// Func is the signature shared by all scaffolders: it takes the plugin request
// (universe, raw command line arguments and project config) and returns the
// updated universe.
type Func func(req *external.PluginRequest) (map[string]string, error)

const (
	// PluginName is the name Kubebuilder knows the plugin by. It must match the
	// directory the binary is installed in.
	PluginName = "kcp-multicluster-provider"

	// PluginVersion is the plugin version, also part of the install path.
	PluginVersion = "v1-alpha"

	// PluginKey is used in --plugins.
	PluginKey = PluginName + "/" + PluginVersion
)

// Versions of the Go modules added to the scaffolded project. Keep them in
// sync with ../go.mod of this repository: the provider release and the
// multicluster-runtime and kcp SDK versions it was built against.
const (
	KCPProviderModule  = "github.com/kcp-dev/multicluster-provider"
	KCPProviderVersion = "v0.10.0"

	MulticlusterRuntimeModule  = "sigs.k8s.io/multicluster-runtime"
	MulticlusterRuntimeVersion = "v0.25.2"

	KCPSDKModule  = "github.com/kcp-dev/sdk"
	KCPSDKVersion = "v0.34.0"
)

const (
	projectFile     = "PROJECT"
	mainFile        = "cmd/main.go"
	goModFile       = "go.mod"
	makefileFile    = "Makefile"
	boilerplateFile = "hack/boilerplate.go.txt"
)

// loadConfig returns the project configuration. Kubebuilder sends its
// in-memory configuration with the request, so it also contains what go/v4
// recorded earlier in the same command (PROJECT is only written at the end of
// the command, and does not exist yet during init).
func loadConfig(req *external.PluginRequest) (config.Config, error) {
	var data []byte
	switch {
	case len(req.Config) > 0:
		var err error
		if data, err = yaml.Marshal(req.Config); err != nil {
			return nil, fmt.Errorf("failed to marshal project config: %w", err)
		}
	case req.Universe[projectFile] != "":
		data = []byte(req.Universe[projectFile])
	default:
		return nil, errors.New("project config not found; run this plugin after go/v4, " +
			"e.g. --plugins go/v4," + PluginKey)
	}

	cfg, err := config.New(cfgv3.Version)
	if err != nil {
		return nil, fmt.Errorf("failed to create project config: %w", err)
	}

	if err := cfg.UnmarshalYAML(data); err != nil {
		return nil, fmt.Errorf("failed to parse PROJECT file: %w", err)
	}

	if cfg.IsNamespaced() {
		return nil, errors.New("namespace-scoped projects are not supported: a kcp controller " +
			"watches its resources across workspaces, not in a single namespace")
	}

	return cfg, nil
}

// render executes kubebuilder machinery templates against an in-memory
// filesystem and returns the files they produced, keyed by path.
func render(cfg config.Config, res *resource.Resource, boilerplate string, builders ...machinery.Builder) (map[string]string, error) {
	memFS := afero.NewMemMapFs()

	options := []machinery.ScaffoldOption{
		machinery.WithConfig(cfg),
		machinery.WithBoilerplate(boilerplate),
	}
	if res != nil {
		options = append(options, machinery.WithResource(res))
	}

	scaffold := machinery.NewScaffold(machinery.Filesystem{FS: memFS}, options...)
	if err := scaffold.Execute(builders...); err != nil {
		return nil, fmt.Errorf("failed to render templates: %w", err)
	}

	// Templates are pointers, so their final path is known after Execute.
	out := map[string]string{}
	for _, b := range builders {
		path := b.GetPath()
		data, err := afero.ReadFile(memFS, path)
		if err != nil {
			return nil, fmt.Errorf("failed to read rendered %s: %w", path, err)
		}
		out[filepath.ToSlash(path)] = string(data)
	}

	return out, nil
}
