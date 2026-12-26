# TFGo

A Terraform CLI for multi-workspace projects. Discover workspaces, review plans and explore dependencies locally.

## Install

Download the [release](https://github.com/newbmiao/tfgo/releases) for your architecture (amd64 or arm64). Extract the Windows ZIP (`tfgo.exe`) or macOS/Linux tarball (`tfgo`) and add the containing directory to PATH. Install Terraform and policy tools separately.

To install a specific tag with Go, run `go install -trimpath -ldflags="-s -w" github.com/newbmiao/tfgo/cmd/tfgo@v0.0.1`.

To build from this checkout, use Go 1.25+ and Make.

```sh
make release                 # bin/tfgo
make install                 # ~/.local/bin/tfgo
tfgo version
```

Put `~/.local/bin` on PATH or choose a directory with `make install BINDIR=/path/to/bin`.
Release builds use `-trimpath -ldflags="-s -w"`. For a debugger-friendly build use `go build -o bin/tfgo-debug ./cmd/tfgo`. A standard `go install ./cmd/tfgo` also works without Make and uses the Go bin directory.

### Versions

`tfgo version` and `tfgo --version` read Go build metadata without loading a project. Use `tfgo b demo version` to query Terraform for a workspace.

| Checkout | Example output |
| --- | --- |
| Before the first tag | `tfgo v0.0.1-dev+abcdef0` |
| Clean release tag | `tfgo v0.0.1` |
| Later commit with local changes | `tfgo v0.0.2-dev+1234567.dirty` |

Use a new SemVer tag for each release. The development version follows Go's next-patch pseudo-version after a stable tag. The short hash identifies the commit. Uncommitted edits do not change that hash. Builds without module version metadata show `(devel)`. Installing replaces only the local executable and never creates or moves tags.

### Cutting a release

Review a clean commit on `main` that passed CI. From that checkout, push one new annotated tag. This example publishes a patch release.

```sh
git tag -a v0.0.2 -m "TFGo v0.0.2"
git push origin refs/tags/v0.0.2
```

Pushing a `v*` tag adds version verification and Windows configuration and dashboard tests on amd64 and arm64. Once all checks pass, GoReleaser publishes a GitHub Release with a changelog, platform archives and SHA-256 checksums. Verify the release before announcing it. Never move a published tag.

To test packaging locally without publishing, run `goreleaser release --snapshot --clean`. This replaces `dist/`.

## Use

Start with the [Terraform template](https://github.com/NewbMiao/terraform-template) or adapt an existing project. TFGo identifies the project root by [`tf/customize/config.yaml`](testdata/portable/tf/customize/config.yaml) and looks for workspaces in two locations.

- `base/<stack>/` for shared stacks
- `infra/<stack>/config/<env>/` for environment-specific settings

```sh
tfgo use ~/projects/demo       # Save a default project
tfgo root                      # Print the effective project directory
tfgo --root ~/projects/lab conf
tfgo use --unset               # Clear the default
```

`--root DIR` applies to one command. Otherwise TFGo searches upward from the current directory. Outside a Git checkout, a missing project falls back to `defaultRoot`, the only setting in `~/.tfgo/config.yaml`. Inside an unrelated Git checkout, discovery stops at its root. To save a default, choose a project with a valid `tf/customize/config.yaml`.

`tfgo conf` shows the resolved directory and the version reported by Terraform there. With tfenv on PATH, pin the project version in `.terraform-version`. TFGo leaves the global tfenv selection unchanged.

```sh
tfgo config-check
tfgo conf
tfgo b demo plan
tfgo i web staging plan
tfgo review -o review.html < plan.json
tfgo dashboard --offline
tfgo logs -d 7
tfgo ops list
```

### Interactive shortcuts

Run `tfgo` to pick a workspace or use a shortcut after the workspace, such as `tfgo b demo -pt`. Without an action, the menu uses `workspace.interactiveDefault` (plan or apply). The environment variable `TF_FEATURE_INTERACTIVE_DEFAULT` overrides it.

| Shortcut | Action |
| --- | --- |
| `-p` / `-a` | Plan / apply |
| `-t` | Pick a target for the default action |
| `-pt` / `-p -t` | Plan a selected target |
| `-at` / `-a -t` | Apply a selected target |
| `-v` | Validate |
| `-o [name]` | Pick an output by name, or show the named output |
| `-oj [name]` | Pick an output by name, or show the named output, in JSON |

With `-o`, selecting a sensitive output displays its value, just like `terraform output NAME`.

`-oj` displays the selected value in JSON, including sensitive values in plain text. Use the explicit `output -json` command for all outputs.

Use explicit commands in automation. The interactive default can be apply. Keep state, plans, logs and HTML private. Review displays instance keys and masks Terraform-sensitive values. Dashboard shows explicit and inferred links, which do not determine execution order.

Infra environments use separate backend metadata directories under `.terraform/<env>` by default. An explicit `TF_DATA_DIR` takes precedence.

## Core features and test coverage

### Reviewed apply

This path applies when TFGo creates and reviews a plan during `apply`. Each selected workspace gets its own plan.

```mermaid
flowchart LR
    A[Check scope and policies] --> B[Init and plan]
    B -->|No changes| C[Finish]
    B -->|Changes| D[HTML review and plan checks]
    D -->|Passed| E{Approve?}
    E -->|Yes| F[Verify plan digest]
    E -->|No| G[Cancel or skip]
    F -->|Unchanged| H[Apply saved plan]
    F -->|Changed| I[Stop]
    linkStyle 5,7 stroke:#b45309
```

An explicitly supplied saved plan skips the interactive prompt. When TFGo uses native interactive apply, Terraform handles confirmation. Keep the saved plan and the review together. A changed plan fails the digest check.

### What the tests exercise

| Feature | Behavior checked | Tests |
| --- | --- | --- |
| Project selection | Default project, checkout boundaries and configuration validation | [Root discovery](internal/core/root_test.go), [defaults](cmd/tfgo/default_test.go), [CLI](cmd/tfgo/main_test.go) |
| Workspace and target selection | Batch scope, shared modules, environment isolation and output selection | [Workspace](plugins/workspace/catalog_test.go), [CLI parity](parity/parity_test.go) |
| Execution and policy | Rejection before init, approval, changed plans, export failures and cancellation | [CLI parity](parity/parity_test.go), [execution](plugins/workspace/logging_test.go), [interrupts](plugins/workspace/interrupt_test.go) |
| Plan review | Sensitive values, computed fields, grouping and cross-module references | [Preview](plugins/planaudit/audit_test.go), [groups](plugins/planaudit/groups_test.go), [dependencies](plugins/planaudit/dependencies_test.go) |
| Apply and history | Partial results, output suppression, log redaction and report matching | [Events](plugins/applyaudit/stream_test.go), [logs](plugins/runlog/run_test.go), [history](plugins/history/history_test.go) |
| Dashboard | Resource relationships, cached state recovery and browser navigation | [Inventory](plugins/dashboard/inventory_test.go), [browser](parity/browser/dashboard_test.go) |
| OPS and tools | Script discovery, lint routing, installation and scan failures | [OPS](plugins/ops/ops_test.go), [tools](plugins/tools/tools_test.go), [scans](plugins/tools/scan_test.go) |

The CLI parity suite uses fixture projects and stub executables. The browser suite runs separately against generated pages. These tests do not validate changes against a live cloud account.

## Customize

Keep YAML in `tf/customize/`. Only [config.yaml](testdata/portable/tf/customize/config.yaml) is needed for project discovery.

| File | Purpose |
| --- | --- |
| [dashboard.yaml](testdata/portable/tf/customize/dashboard.yaml) | Resource labels and output projection |
| [review.yaml](testdata/portable/tf/customize/review.yaml) | Collection comparisons |
| [ops.yaml](testdata/portable/tf/customize/ops.yaml) | Script routing |

OPS discovers scripts under `scripts/`. On Windows, put `bash` on PATH for shell scripts. In [ops.yaml](testdata/portable/tf/customize/ops.yaml), `allow` limits discovery by directory name and filename. Explicit routes override discovery. Use `log.flags` for switches, `log.values` for exact public values and `log.skip` for command names to omit from logs.

Without `workspace.defaultStack`, specify a stack when multiple base stacks exist. Logs default to UTC. Set `runLog.utcOffsetMinutes` for a different timezone.

The [project example](testdata/project/tf/customize/config.yaml) sets required Conftest files under `tf/customize/policies/`. The project profile requires `sourcePolicies.all`. Infra stacks also run `sourcePolicies.infra`. Configure advisory TFLint plugins and rules in `advisories.plugins`, `rules` and `moduleRules`. Set `internal: true` on a Dashboard resource type to classify it as internal.

See the [settings schema](internal/core/config.schema.json) and [plugin layout](DESIGN.md).

## Development

With Go and pre-commit installed, run `pre-commit install --install-hooks` once.
Commits check formatting, module files, both Go modules with golangci-lint, Go tests, YAML, JSON, conflicts and staged secrets.
Run `pre-commit run --all-files` to check tracked files. Gitleaks still scans staged changes locally.

Measure statement coverage in the main Go module from the repository root. This excludes the separate browser module and code executed in uninstrumented child processes.

```sh
coverage=$(mktemp)
go test -coverprofile="$coverage" ./...
go tool cover -func="$coverage"
rm "$coverage"
```

Branch pushes and pull requests run only the Linux checks, including CLI and browser parity against the same release binary. To reproduce these checks with Chrome or Chromium and Python 3 installed, run

```sh
make release
TFGO_PARITY_BIN="$PWD/bin/tfgo" go test -count=1 ./...
TFGO_PARITY_BIN="$PWD/bin/tfgo" go -C parity/browser test -count=1 ./...
go mod download
python3 parity/install.py
```

## License

[Apache-2.0](LICENSE). Include the [third-party notices](THIRD_PARTY_NOTICES.md) with binary distributions.
