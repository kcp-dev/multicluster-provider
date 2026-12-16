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

// Command kcp-multicluster-provider is a Kubebuilder external plugin that
// turns a go/v4 project into a multicluster controller for kcp. Controllers
// are built on sigs.k8s.io/multicluster-runtime and discover kcp workspaces
// through the APIExport provider from github.com/kcp-dev/multicluster-provider.
//
// Kubebuilder runs the plugin as a subprocess: it writes a PluginRequest as
// JSON to stdin and reads a PluginResponse as JSON from stdout. See
// https://book.kubebuilder.io/plugins/extending/external-plugins.
package main

import (
	"fmt"
	"os"

	"github.com/kcp-dev/multicluster-provider/kubebuilder/internal/cmd"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	// Kubebuilder never passes arguments; they are only for humans.
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}

	os.Exit(cmd.Run(os.Stdin, os.Stdout))
}
