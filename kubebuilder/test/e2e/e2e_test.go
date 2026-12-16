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

// Package e2e scaffolds projects with a real kubebuilder binary and the
// plugin, and checks that they build and pass their own tests.
//
// It needs network access (go mod tidy) and a kubebuilder binary, either on
// PATH or in $KUBEBUILDER. Set E2E_MAKE_TEST=true to also run the scaffolded
// project's envtest suite (make test), which downloads envtest assets.
package e2e

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const pluginKey = "kcp-multicluster-provider/v1-alpha"

func TestScaffoldedProjects(t *testing.T) {
	kubebuilder := os.Getenv("KUBEBUILDER")
	if kubebuilder == "" {
		var err error
		if kubebuilder, err = exec.LookPath("kubebuilder"); err != nil {
			t.Skip("kubebuilder not found; set $KUBEBUILDER or add it to PATH")
		}
	}

	pluginsPath := buildPlugin(t)

	t.Run("init", func(t *testing.T) {
		dir := projectDir(t)
		kb := runner(t, dir, kubebuilder, pluginsPath)

		kb("init", "--plugins", "go/v4,"+pluginKey, "--domain", "example.com",
			"--repo", "example.com/widgets", "--apiexport-endpointslice", "widgets.example.com")
		kb("create", "api", "--group", "widgets", "--version", "v1alpha1", "--kind", "Widget",
			"--resource", "--controller")
		kb("create", "webhook", "--group", "widgets", "--version", "v1alpha1", "--kind", "Widget",
			"--defaulting", "--programmatic-validation")

		main := readFile(t, filepath.Join(dir, "cmd", "main.go"))
		for _, want := range []string{
			"mcmanager.New(cfg, provider, ",
			`"apiexport-endpointslice", "widgets.example.com"`,
			"(&controller.WidgetReconciler{\n\t\tManager: mgr,\n\t})",
			"SetupWidgetWebhookWithManager(mgr.GetLocalManager())",
		} {
			if !strings.Contains(main, want) {
				t.Errorf("cmd/main.go is missing %q", want)
			}
		}

		checkProject(t, dir)
	})

	t.Run("multigroup", func(t *testing.T) {
		dir := projectDir(t)
		kb := runner(t, dir, kubebuilder, pluginsPath)

		kb("init", "--plugins", "go/v4,"+pluginKey, "--domain", "example.com",
			"--repo", "example.com/fleet", "--multigroup")
		kb("create", "api", "--group", "ship", "--version", "v1", "--kind", "Frigate",
			"--resource", "--controller", "--controller-name", "frigate-sync")
		kb("create", "api", "--group", "core", "--version", "v1", "--kind", "ConfigMap",
			"--resource=false", "--controller")

		checkProject(t, dir)
	})

	t.Run("edit", func(t *testing.T) {
		dir := projectDir(t)
		kb := runner(t, dir, kubebuilder, pluginsPath)

		kb("init", "--domain", "example.com", "--repo", "example.com/gadgets")
		kb("edit", "--plugins", pluginKey)
		// edit does not record the plugin in the PROJECT layout.
		kb("create", "api", "--plugins", "go/v4,"+pluginKey, "--group", "gadgets", "--version", "v1",
			"--kind", "Gadget", "--resource", "--controller")

		checkProject(t, dir)
	})
}

// projectDir returns a temporary directory for a scaffolded project. Unlike
// t.TempDir it can be removed after "make test", which installs envtest
// binaries read-only.
func projectDir(t *testing.T) string {
	t.Helper()

	dir, err := os.MkdirTemp("", "kcp-kubebuilder-e2e-")
	if err != nil {
		t.Fatalf("failed to create project directory: %v", err)
	}

	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("failed to remove %s: %v", dir, err)
		}
	})

	return dir
}

// buildPlugin builds the plugin into a temporary EXTERNAL_PLUGINS_PATH.
func buildPlugin(t *testing.T) string {
	t.Helper()

	_, file, _, _ := runtime.Caller(0)
	pluginDir := filepath.Join(filepath.Dir(file), "..", "..")

	root := t.TempDir()
	bin := filepath.Join(root, "kcp-multicluster-provider", "v1-alpha", "kcp-multicluster-provider")

	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = pluginDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build plugin: %v\n%s", err, out)
	}

	return root
}

func runner(t *testing.T, dir, kubebuilder, pluginsPath string) func(args ...string) {
	return func(args ...string) {
		t.Helper()

		cmd := exec.Command(kubebuilder, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "EXTERNAL_PLUGINS_PATH="+pluginsPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kubebuilder %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

func checkProject(t *testing.T, dir string) {
	t.Helper()

	commands := [][]string{
		{"go", "build", "./..."},
		{"go", "vet", "./..."},
	}
	if os.Getenv("E2E_MAKE_TEST") == "true" {
		commands = append(commands, []string{"make", "test"})
	}

	for _, args := range commands {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read %s: %v", path, err)
	}

	return string(data)
}
