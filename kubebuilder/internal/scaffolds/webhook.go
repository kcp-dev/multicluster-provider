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
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin"
	"sigs.k8s.io/kubebuilder/v4/pkg/plugin/external"
)

// WebhookMeta is shown by `kubebuilder create webhook --help`.
var WebhookMeta = plugin.SubcommandMetadata{
	Description: `Register the webhook scaffolded by go/v4 with the local manager.

Webhooks are served by the controller's own webhook server. In kcp, admission
webhooks for an APIExport are configured in the workspaces that need them and
must be able to reach that server.`,
	Examples: `  kubebuilder create webhook --group widgets --version v1alpha1 --kind Widget --defaulting`,
}

// CreateWebhook passes the local manager to the go/v4 webhook setup.
func CreateWebhook(req *external.PluginRequest) (map[string]string, error) {
	universe := req.Universe
	src, ok := universe[mainFile]
	if !ok || !isConverted(src) {
		return universe, nil
	}

	main, err := patchWebhookSetup(src)
	if err != nil {
		return nil, err
	}
	universe[mainFile] = main

	return universe, nil
}
