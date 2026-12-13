# Install the latest tsp on this machine

Run after the release PR is merged and the tag is pushed, never before: `vX.Y.Z` is what publishes both
channels, and a version the workflow has not built has nothing to install. `$S` is a scratch directory.

Two channels, same build — install from one of them, never from a working tree, and never from a
`git worktree` build (it loses the VCS stamp, so `tsp version` prints `unknown`):

| Channel | Command | What verifies it |
|---|---|---|
| Release assets | `curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh \| TSP_VERSION=vX.Y.Z sh` | `install.sh` compares the archive with the release's `checksums.txt` and refuses a version with no asset |
| Go module proxy | `go install github.com/alesierraalta/tsp/cmd/tsp@vX.Y.Z` | the proxy only serves tagged releases; `tsp update` reads `https://proxy.golang.org/github.com/alesierraalta/tsp/@latest` |

## 1. Stage the build

Write it outside the real install directory and skip setup, so the current config is untouched until the
binary has proved itself:

```sh
curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh \
  | TSP_VERSION=vX.Y.Z TSP_INSTALL_DIR="$S/bin" TSP_NO_SETUP=1 sh
"$S/bin/tsp" version     # X.Y.Z (<merge sha>), no +dirty
```

Go channel instead — the pinned path is its own proof that the proxy serves the tag:

```sh
GOBIN="$S/bin" go install github.com/alesierraalta/tsp/cmd/tsp@vX.Y.Z
"$S/bin/tsp" version
```

Check the artefacts by hand, the way the installer does. The release carries both architectures and one
`checksums.txt`; `--ignore-missing` keeps the check to the archive this machine would install:

```sh
base=https://github.com/alesierraalta/tsp/releases/download/vX.Y.Z
curl -fsSL -O "$base/checksums.txt"
curl -fsSL -O "$base/tsp_X.Y.Z_linux_amd64.tar.gz"    # asset names carry no leading v
sha256sum -c --ignore-missing checksums.txt
```

When `vX.Y.Z` is the newest release, both channels must also agree with the proxy:
`curl -fsSL https://proxy.golang.org/github.com/alesierraalta/tsp/@latest` answers it. For an older
pinned version the pinned `go install` above is the proxy proof instead.

## 2. Rehearse, then install for real

`--dry-run` prints the plan and writes nothing, so the staged binary can read the config the current
install wrote without changing it:

```sh
"$S/bin/tsp" sync --dry-run
```

Install for real with the same version pinned — drop `TSP_NO_SETUP=1`, keep `TSP_VERSION`:

```sh
curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | TSP_VERSION=vX.Y.Z sh
tsp version
```

On a machine still running the pre-rename `tpp` or `rdd-plus`, the installer writes `tsp` beside it and
`tsp sync` rewires the old gate hook to the new binary; the old binary stays where it was, so nothing is
lost while the swap is checked.

## 3. Sync the skills and read doctor

```sh
tsp sync            # --hosts pi is the only way the Pi extension is installed
tsp doctor          # must exit 0 with verdict: healthy
```

`tsp sync` snapshots every managed file it replaces into the backup store, so it is reversible. Doctor
reports `binaries_differ` when the Stop-hook binary and the PATH binary are different files: run
`tsp sync` again from the PATH binary and re-check, because two verified binaries are still one install.

## Rollback

Both channels keep the old release, so a rollback is an install of the previous version, not a build:

```sh
curl -fsSL https://raw.githubusercontent.com/alesierraalta/tsp/main/install.sh | TSP_VERSION=vOLD sh
tsp sync            # the old binary rewrites its own skills over the new ones
tsp doctor
```

Anything you had edited by hand comes back with `tsp restore --dry-run` and then `tsp restore` (default:
the latest backup store entry; `tsp restore --id <backup-id>` picks an older one).
