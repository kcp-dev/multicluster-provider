# Kubebuilder plugin for kcp

`kcp-multicluster-provider/v1-alpha` is a [Kubebuilder external plugin](https://book.kubebuilder.io/plugins/extending/external-plugins.html). It scaffolds controllers that run against [kcp](https://kcp.io).

The plugin runs after `go/v4` in the plugin chain and adjusts what go/v4 generates:

- **`cmd/main.go`** creates a [multicluster-runtime](https://github.com/kubernetes-sigs/multicluster-runtime) manager. The manager is backed by the [APIExport provider](../apiexport) from this repository.
- The provider watches an `APIExportEndpointSlice` and engages every kcp workspace that binds the APIExport.
- **Controllers** receive an `mcreconcile.Request`. Its `ClusterName` field names the workspace. Controllers read and write through that workspace's client, from `Manager.GetCluster(ctx, req.ClusterName)`.
- **Controller tests** run the reconciler against envtest through a multicluster manager.
- **Webhooks** are registered with the local manager, the one that owns the webhook server.
- **`make apiresourceschemas`** turns the generated CRDs into kcp `APIResourceSchema`s and `APIExport`s, using kcp's `apigen`.

Everything else (APIs, RBAC, kustomize, Dockerfile, e2e tests) is plain go/v4 output.

## Install

kubebuilder looks for the plugin binary in a fixed directory:

- macOS: `~/Library/Application Support/kubebuilder/plugins/kcp-multicluster-provider/v1-alpha/`
- Linux: `~/.config/kubebuilder/plugins/kcp-multicluster-provider/v1-alpha/`
- Anywhere else: set `EXTERNAL_PLUGINS_PATH` to a plugins root, both when installing and when running kubebuilder.

From a [release](https://github.com/kcp-dev/multicluster-provider/releases) (tags `kubebuilder/v*`):

```sh
VERSION=v0.1.0
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')
case "$OS" in
  darwin) ROOT="${EXTERNAL_PLUGINS_PATH:-$HOME/Library/Application Support/kubebuilder/plugins}" ;;
  *)      ROOT="${EXTERNAL_PLUGINS_PATH:-${XDG_CONFIG_HOME:-$HOME/.config}/kubebuilder/plugins}" ;;
esac
DIR="$ROOT/kcp-multicluster-provider/v1-alpha"
NAME="kcp-multicluster-provider_${VERSION}_${OS}_${ARCH}"

mkdir -p "$DIR"
curl -sSfL "https://github.com/kcp-dev/multicluster-provider/releases/download/kubebuilder%2F${VERSION}/${NAME}.tar.gz" \
  | tar -xz -C "$DIR" --strip-components=1 "${NAME}/kcp-multicluster-provider"
```

From source:

```sh
make install
```

The plugin is tested with kubebuilder v4.16.0.

## Usage

### New project

```sh
kubebuilder init --plugins go/v4,kcp-multicluster-provider/v1-alpha \
  --domain example.com --repo example.com/widget-operator \
  --apiexport-endpointslice widgets.example.com

kubebuilder create api --group widgets --version v1alpha1 --kind Widget
```

`init` records the plugin chain in `PROJECT`, so later `create api` and `create webhook` calls use the plugin automatically.

`--apiexport-endpointslice` sets the default of the manager's flag with the same name. kcp creates one endpoint slice per APIExport, with the same name. `make apiresourceschemas` creates one APIExport per API group, named after the group (`widgets.example.com` above). If the flag is omitted, the project name is used.

### Existing project

```sh
kubebuilder edit --plugins kcp-multicluster-provider/v1-alpha
```

`edit` only converts projects that do not have controllers yet. Existing controllers are written against controller-runtime's manager and have to be ported by hand.

kubebuilder does not record plugins used with `edit` in `PROJECT`. After `edit`, choose one of:

- Pass `--plugins go/v4,kcp-multicluster-provider/v1-alpha` to every `create api` and `create webhook`.
- Add `kcp-multicluster-provider/v1-alpha` under `layout:` in `PROJECT`.

Without one of these, go/v4 registers new controllers the single-cluster way, and `cmd/main.go` stops compiling.

## Run against kcp

1. Generate the kcp API definitions:

   ```sh
   make apiresourceschemas   # needs a git repository with at least one commit
   ```

   The files are written to `config/kcp/`.

2. Apply them to the kcp workspace that provides the API:

   ```sh
   kubectl apply -f config/kcp/
   ```

3. In the consumer workspaces, bind the APIExport, e.g. with `kubectl kcp bind apiexport`.

4. Run the controller with a kubeconfig that points at the provider workspace:

   ```sh
   make run
   ```

   To use a different endpoint slice, run `go run ./cmd/main.go --apiexport-endpointslice <name>`.

The controller reconciles `Widget` objects in every workspace that binds the APIExport.

The `+kubebuilder:rbac` markers only grant permissions in the cluster the controller runs in. In bound workspaces, kcp grants access through the APIExport. Access to other resources there is requested with `permissionClaims`.

See [examples/apiexport](../examples/apiexport) for a step-by-step setup.

## Development

```sh
make test       # unit tests
make test-e2e   # scaffold projects with kubebuilder + the plugin and build them
E2E_MAKE_TEST=true make test-e2e   # also run the scaffolded envtest suites
make release-snapshot   # build the release archives into dist/ with GoReleaser
```

Releases are cut by pushing a `kubebuilder/v<version>` tag, see [RELEASE.md](../RELEASE.md#kubebuilder-plugin-release).

When a new provider release is cut, update the versions in [internal/scaffolds/scaffolds.go](internal/scaffolds/scaffolds.go). They are the provider tag and the multicluster-runtime and kcp SDK versions in that tag's `go.mod`.

### How it works

kubebuilder runs the plugin as a subprocess. It writes a `PluginRequest` as JSON to stdin and reads a `PluginResponse` from stdout.

The request carries the project configuration and every file in the project. The plugin returns only the files it changed. Returning unchanged files would rewrite every file in the project, and binaries in `bin/` get corrupted by the JSON string encoding.

The changes to go/v4 files are anchored on code go/v4 is known to generate. If a go/v4 release changes that code, the plugin fails with an error that names the missing anchor. It does not produce a project that fails to compile.
