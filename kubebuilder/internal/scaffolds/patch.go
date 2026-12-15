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
	"go/format"
	"regexp"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// The patches below edit files go/v4 generated. Each one looks for an anchor
// that go/v4 is known to produce and fails loudly when the anchor is missing,
// so that a change in go/v4 surfaces as a clear error instead of a project
// that does not compile.

const (
	importsMarker   = "// +kubebuilder:scaffold:imports"
	schemeAnchor    = "utilruntime.Must(clientgoscheme.AddToScheme(scheme))"
	flagsAnchor     = "opts := zap.Options{"
	newManagerCall  = "ctrl.NewManager(ctrl.GetConfigOrDie(), "
	convertedMarker = "mcmanager.New(cfg, provider, "
)

const mainImports = `mcmanager "sigs.k8s.io/multicluster-runtime/pkg/manager"

	apisv1alpha1 "github.com/kcp-dev/sdk/apis/apis/v1alpha1"

	"github.com/kcp-dev/multicluster-provider/apiexport"
	`

const mainScheme = `
	utilruntime.Must(apisv1alpha1.AddToScheme(scheme))`

const mainFlags = `var apiExportEndpointSlice string
	flag.StringVar(&apiExportEndpointSlice, "apiexport-endpointslice", %q,
		"The name of the kcp APIExportEndpointSlice to discover workspaces from. kcp creates one "+
			"for every APIExport, with the same name as the APIExport.")
	`

const mainProvider = `// The rest config must point at the kcp workspace that holds the APIExportEndpointSlice.
	cfg := ctrl.GetConfigOrDie()

	// The kcp APIExport provider watches the APIExportEndpointSlice and engages every
	// workspace (logical cluster) that binds the APIExport. Controllers registered with
	// the multicluster manager below reconcile objects in all of those workspaces;
	// mcreconcile.Request.ClusterName tells them which workspace an object belongs to.
	// More info: https://github.com/kcp-dev/multicluster-provider
	provider, err := apiexport.New(cfg, apiExportEndpointSlice, apiexport.Options{Scheme: scheme})
	if err != nil {
		setupLog.Error(err, "Failed to create kcp apiexport provider")
		os.Exit(1)
	}

	`

// isConverted reports whether cmd/main.go already uses the kcp provider.
func isConverted(main string) bool {
	return strings.Contains(main, convertedMarker)
}

// patchMain switches the go/v4 manager in cmd/main.go to a multicluster-runtime
// manager backed by the kcp APIExport provider. It is a no-op on a converted file.
func patchMain(src, endpointSlice string) (string, error) {
	if isConverted(src) {
		return src, nil
	}

	var err error
	src, err = insertBefore(src, importsMarker, mainImports)
	if err != nil {
		return "", err
	}

	src, err = insertAfter(src, schemeAnchor, mainScheme)
	if err != nil {
		return "", err
	}

	src, err = insertBefore(src, flagsAnchor, fmt.Sprintf(mainFlags, endpointSlice))
	if err != nil {
		return "", err
	}

	// "mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ...)" becomes
	// "mgr, err := mcmanager.New(cfg, provider, ...)", preceded by the provider.
	idx := strings.Index(src, newManagerCall)
	if idx < 0 {
		return "", anchorError(mainFile, newManagerCall)
	}
	lineStart := strings.LastIndex(src[:idx], "\n") + 1
	src = src[:lineStart] + "\t" + mainProvider + strings.TrimLeft(src[lineStart:idx], "\t") +
		convertedMarker + src[idx+len(newManagerCall):]

	return formatGo(mainFile, src)
}

// reconcilerSetupRegexp matches the reconciler registration go/v4 inserts into
// cmd/main.go for a new controller.
var reconcilerSetupRegexp = regexp.MustCompile(
	`\(&(\w+)\.(\w+)\{\s*Client:\s*mgr\.GetClient\(\),\s*Scheme:\s*mgr\.GetScheme\(\),\s*\}\)\.SetupWithManager\(mgr\)`)

// patchReconcilerSetup rewrites go/v4's registration of the named reconciler
// to hand it the multicluster manager.
func patchReconcilerSetup(src, reconciler string) (string, error) {
	found := false
	src = reconcilerSetupRegexp.ReplaceAllStringFunc(src, func(m string) string {
		sub := reconcilerSetupRegexp.FindStringSubmatch(m)
		if sub[2] != reconciler {
			return m
		}
		found = true

		return fmt.Sprintf("(&%s.%s{\n\t\tManager: mgr,\n\t}).SetupWithManager(mgr)", sub[1], sub[2])
	})

	if !found && !strings.Contains(src, reconciler+"{\n\t\tManager: mgr,") {
		return "", fmt.Errorf("could not find the setup of %s in %s; register it with "+
			"(&controller.%s{Manager: mgr}).SetupWithManager(mgr)", reconciler, mainFile, reconciler)
	}

	return formatGo(mainFile, src)
}

// webhookSetupRegexp matches go/v4's webhook registrations, which take a
// controller-runtime manager.
var webhookSetupRegexp = regexp.MustCompile(`\.Setup(\w+)WebhookWithManager\(mgr\)`)

// patchWebhookSetup hands webhooks the local (host) manager: admission
// requests are served by the local webhook server, not per workspace.
func patchWebhookSetup(src string) (string, error) {
	src = webhookSetupRegexp.ReplaceAllString(src, ".Setup${1}WebhookWithManager(mgr.GetLocalManager())")
	return formatGo(mainFile, src)
}

// patchGoMod adds the modules the patched code imports, so that go/v4's
// "go mod tidy" resolves known-good versions instead of the latest ones.
func patchGoMod(src string) (string, error) {
	f, err := modfile.Parse(goModFile, []byte(src), nil)
	if err != nil {
		return "", fmt.Errorf("failed to parse %s: %w", goModFile, err)
	}

	for _, mod := range []struct{ path, version string }{
		{KCPProviderModule, KCPProviderVersion},
		{MulticlusterRuntimeModule, MulticlusterRuntimeVersion},
		{KCPSDKModule, KCPSDKVersion},
	} {
		current := ""
		for _, r := range f.Require {
			if r.Mod.Path == mod.path {
				current = r.Mod.Version
			}
		}
		if current != "" && semver.Compare(current, mod.version) >= 0 {
			continue
		}
		if err := f.AddRequire(mod.path, mod.version); err != nil {
			return "", fmt.Errorf("failed to add %s to %s: %w", mod.path, goModFile, err)
		}
	}

	f.Cleanup()
	out, err := f.Format()
	if err != nil {
		return "", fmt.Errorf("failed to format %s: %w", goModFile, err)
	}

	return string(out), nil
}

const makefileTargets = `
##@ kcp

APIGEN ?= $(LOCALBIN)/apigen
APIGEN_VERSION ?= ` + KCPSDKVersion + `

.PHONY: apiresourceschemas
apiresourceschemas: manifests apigen ## Generate kcp APIResourceSchemas and APIExports (one per API group) in config/kcp from the CRDs.
	$(APIGEN) --input-dir config/crd/bases --output-dir config/kcp

.PHONY: apigen
apigen: $(APIGEN) ## Download apigen locally if necessary.
$(APIGEN): $(LOCALBIN)
	$(call go-install-tool,$(APIGEN),github.com/kcp-dev/sdk/cmd/apigen,$(APIGEN_VERSION))
`

// patchMakefile appends targets that turn CRDs into kcp APIResourceSchemas.
func patchMakefile(src string) string {
	if strings.Contains(src, "\napiresourceschemas:") {
		return src
	}

	return strings.TrimRight(src, "\n") + "\n" + makefileTargets
}

func insertBefore(src, anchor, text string) (string, error) {
	idx := strings.Index(src, anchor)
	if idx < 0 {
		return "", anchorError(mainFile, anchor)
	}

	return src[:idx] + text + src[idx:], nil
}

func insertAfter(src, anchor, text string) (string, error) {
	idx := strings.Index(src, anchor)
	if idx < 0 {
		return "", anchorError(mainFile, anchor)
	}
	idx += len(anchor)

	return src[:idx] + text + src[idx:], nil
}

func anchorError(file, anchor string) error {
	return fmt.Errorf("%s does not contain %q; it was changed by hand or generated by an "+
		"unsupported go/v4 version", file, anchor)
}

func formatGo(file, src string) (string, error) {
	out, err := format.Source([]byte(src))
	if err != nil {
		return "", fmt.Errorf("patched %s is not valid Go: %w", file, err)
	}

	return string(out), nil
}
