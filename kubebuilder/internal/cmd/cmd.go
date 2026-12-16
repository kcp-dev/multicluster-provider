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

// Package cmd implements the stdin/stdout protocol of a Kubebuilder external
// plugin and routes each request to the matching scaffolder.
package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"

	"github.com/kcp-dev/multicluster-provider/kubebuilder/internal/scaffolds"
)

const apiVersion = "v1alpha1"

// Kubebuilder subcommand names as they appear in PluginRequest.Command, and
// as the "--<name>" argument of the flags and metadata requests.
const (
	commandInit    = "init"
	commandEdit    = "edit"
	commandAPI     = "create api"
	commandWebhook = "create webhook"
	commandFlags   = "flags"
	commandMeta    = "metadata"
)

// Run reads a single PluginRequest from in, handles it and writes the
// PluginResponse to out. stdout is reserved for the response, so nothing else
// may be written to out. It returns the process exit code.
func Run(in io.Reader, out io.Writer) int {
	resp := handle(in)

	data, err := json.Marshal(resp)
	if err != nil {
		// Should never happen for these types, but keep the protocol intact.
		data = []byte(`{"apiVersion":"` + apiVersion + `","error":true,"errorMsgs":["failed to marshal response"]}`)
	}

	if _, err := out.Write(data); err != nil {
		return 1
	}

	return 0
}

func handle(in io.Reader) external.PluginResponse {
	input, err := io.ReadAll(in)
	if err != nil {
		return errorResponse("", fmt.Errorf("failed to read request from stdin: %w", err))
	}

	req := &external.PluginRequest{}
	if err := json.Unmarshal(input, req); err != nil {
		return errorResponse("", fmt.Errorf("failed to unmarshal request: %w", err))
	}

	if req.Universe == nil {
		req.Universe = map[string]string{}
	}

	var scaffold scaffolds.Func
	switch req.Command {
	case commandInit:
		scaffold = scaffolds.Init
	case commandEdit:
		scaffold = scaffolds.Edit
	case commandAPI:
		scaffold = scaffolds.CreateAPI
	case commandWebhook:
		scaffold = scaffolds.CreateWebhook
	case commandFlags:
		return flags(req)
	case commandMeta:
		return metadata(req)
	default:
		return errorResponse(req.Command, fmt.Errorf("unknown subcommand %q", req.Command))
	}

	original := maps.Clone(req.Universe)

	universe, err := scaffold(req)
	if err != nil {
		return errorResponse(req.Command, err)
	}

	return external.PluginResponse{
		APIVersion: apiVersion,
		Command:    req.Command,
		Universe:   changedFiles(original, universe),
	}
}

// changedFiles returns the files of updated that are new or differ from
// original. Kubebuilder sends every file of the project, binaries in bin/
// included, and writes back every file of the response. Returning only the
// changes keeps it from rewriting (and, for binaries, corrupting through the
// JSON string encoding) files the plugin never touched.
func changedFiles(original, updated map[string]string) map[string]string {
	out := map[string]string{}
	for path, content := range updated {
		if old, ok := original[path]; !ok || old != content {
			out[path] = content
		}
	}

	return out
}

// subcommandFromArgs returns the subcommand named by the "--init", "--edit",
// "--api" or "--webhook" argument of a flags or metadata request.
func subcommandFromArgs(args []string) string {
	for _, sub := range []string{"init", "edit", "api", "webhook"} {
		if slices.Contains(args, "--"+sub) {
			return sub
		}
	}

	return ""
}

func flags(req *external.PluginRequest) external.PluginResponse {
	resp := external.PluginResponse{
		APIVersion: apiVersion,
		Command:    req.Command,
		Universe:   req.Universe,
		Flags:      []external.Flag{},
	}

	switch sub := subcommandFromArgs(req.Args); sub {
	case "init", "edit":
		resp.Flags = scaffolds.InitFlags
	case "api", "webhook":
		// No plugin-specific flags; go/v4 owns --group/--version/--kind etc.
	default:
		return errorResponse(req.Command, fmt.Errorf("unrecognized subcommand in args %v", req.Args))
	}

	return resp
}

func metadata(req *external.PluginRequest) external.PluginResponse {
	resp := external.PluginResponse{
		APIVersion: apiVersion,
		Command:    req.Command,
		Universe:   req.Universe,
	}

	var meta plugin.SubcommandMetadata
	switch sub := subcommandFromArgs(req.Args); sub {
	case "init":
		meta = scaffolds.InitMeta
	case "edit":
		meta = scaffolds.EditMeta
	case "api":
		meta = scaffolds.APIMeta
	case "webhook":
		meta = scaffolds.WebhookMeta
	default:
		return errorResponse(req.Command, fmt.Errorf("unrecognized subcommand in args %v", req.Args))
	}

	resp.Metadata = meta

	return resp
}

func errorResponse(command string, err error) external.PluginResponse {
	return external.PluginResponse{
		APIVersion: apiVersion,
		Command:    command,
		Error:      true,
		ErrorMsgs:  []string{err.Error()},
	}
}
