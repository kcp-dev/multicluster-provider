# Release Process

This document describes how releases are created for multicluster-provider.

## Versioning

The project follows [Semantic Versioning](https://semver.org/). All release tags use the `v` prefix (e.g., `v0.5.1`).

This repository contains two Go modules that are tagged independently:

| Module | Tag format | Example |
|--------|-----------|---------|
| `github.com/kcp-dev/multicluster-provider` (root) | `v<version>` | `v0.6.0` |
| `github.com/kcp-dev/multicluster-provider/client` | `client/v<version>` | `client/v0.6.0` |

Both modules must be tagged for each release.

## Release Branches

Release branches are maintained for each minor version:

- `release-0.2`, `release-0.3`, `release-0.4`, `release-0.5`, etc.

Patch releases are tagged from the corresponding release branch. New features target `main` and go into the next minor release.

## Creating a Release

The release branch and the release tag must point at the same commit as
`main` at the time of the release. To achieve that, the client module is
tagged and the root module's dependency on it is bumped on `main` *before*
the release branch is cut.

### Minor Release (e.g., v0.6.0)

1. Tag the client module at the current `main` (signed):
   ```sh
   git fetch upstream
   git checkout --detach upstream/main
   git tag -s client/v0.6.0 -m "client/v0.6.0"
   git push upstream client/v0.6.0
   ```

2. Bump the root module's dependency on the client via a regular PR to `main`:
   ```sh
   git checkout -b bump-client-v0.6.0 --no-track upstream/main
   go mod edit -require=github.com/kcp-dev/multicluster-provider/client@v0.6.0
   go mod tidy
   git add go.mod go.sum
   git commit -s -m "Bump client/v0.6.0"
   git push <fork> bump-client-v0.6.0
   ```

3. Create the release branch from `main` (which now contains the bump) and tag
   the root module (signed):
   ```sh
   git fetch upstream
   git checkout -b release-0.6 --no-track upstream/main
   git push upstream release-0.6
   git tag -s v0.6.0 -m "v0.6.0"
   git push upstream v0.6.0
   ```

   `main`, `release-0.6` and `v0.6.0` now all point at the same commit.

4. The GoReleaser workflow builds binaries for Linux and macOS (amd64/arm64) and creates a **draft** GitHub release.

5. Review the draft release on GitHub, edit release notes as needed, and publish it.

### Patch Release (e.g., v0.6.1)

Patch releases are cut from the release branch, so the client bump happens
there instead of on `main`.

1. Cherry-pick fixes into the release branch:
   ```sh
   git checkout -b release-0.6 --no-track upstream/release-0.6
   git cherry-pick <commit-sha>
   ```

2. Tag the client module (signed) and bump the root module's dependency on it:
   ```sh
   git tag -s client/v0.6.1 -m "client/v0.6.1"
   git push upstream client/v0.6.1

   go mod edit -require=github.com/kcp-dev/multicluster-provider/client@v0.6.1
   go mod tidy
   git add go.mod go.sum
   git commit -s -m "Bump client/v0.6.1"
   git push upstream release-0.6
   ```

3. Tag the root module (signed):
   ```sh
   git tag -s v0.6.1 -m "v0.6.1"
   git push upstream v0.6.1
   ```

4. Review and publish the draft GitHub release.
