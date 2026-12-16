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

package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"
)

func run(t *testing.T, req external.PluginRequest) external.PluginResponse {
	t.Helper()

	in, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	var out bytes.Buffer
	if code := Run(bytes.NewReader(in), &out); code != 0 {
		t.Fatalf("Run returned %d", code)
	}

	resp := external.PluginResponse{}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, out.String())
	}

	return resp
}

func TestFlags(t *testing.T) {
	resp := run(t, external.PluginRequest{Command: "flags", Args: []string{"--init"}})
	if resp.Error {
		t.Fatalf("unexpected error: %v", resp.ErrorMsgs)
	}
	if len(resp.Flags) != 1 || resp.Flags[0].Name != "apiexport-endpointslice" {
		t.Errorf("unexpected init flags: %+v", resp.Flags)
	}

	resp = run(t, external.PluginRequest{Command: "flags", Args: []string{"--api"}})
	if resp.Error || len(resp.Flags) != 0 {
		t.Errorf("expected no api flags, got %+v (errors %v)", resp.Flags, resp.ErrorMsgs)
	}
}

func TestMetadata(t *testing.T) {
	for _, sub := range []string{"--init", "--edit", "--api", "--webhook"} {
		resp := run(t, external.PluginRequest{Command: "metadata", Args: []string{sub}})
		if resp.Error || resp.Metadata.Description == "" {
			t.Errorf("%s: missing metadata (errors %v)", sub, resp.ErrorMsgs)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	resp := run(t, external.PluginRequest{Command: "frobnicate"})
	if !resp.Error || len(resp.ErrorMsgs) == 0 || !strings.Contains(resp.ErrorMsgs[0], "frobnicate") {
		t.Errorf("expected an error response, got %+v", resp)
	}
}

func TestScaffoldErrorsAreReported(t *testing.T) {
	// init without go/v4 in front of it has no project config.
	resp := run(t, external.PluginRequest{Command: "init", Universe: map[string]string{}})
	if !resp.Error {
		t.Fatalf("expected an error response, got %+v", resp)
	}
}

func TestChangedFiles(t *testing.T) {
	original := map[string]string{
		"bin/controller-gen": "\x7fELF\xff",
		"cmd/main.go":        "old",
		"Makefile":           "same",
	}
	updated := map[string]string{
		"bin/controller-gen": "\x7fELF\xff",
		"cmd/main.go":        "new",
		"Makefile":           "same",
		"internal/x.go":      "added",
	}

	got := changedFiles(original, updated)
	if len(got) != 2 || got["cmd/main.go"] != "new" || got["internal/x.go"] != "added" {
		t.Errorf("unexpected changed files: %v", got)
	}
}
