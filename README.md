# TFGo

A Terraform CLI for multi-workspace projects. Discover workspaces, review plans and explore dependencies locally.

## Install

Build from this checkout with Go 1.25+.

```sh
go install ./cmd/tfgo
```

Put the Go bin directory on PATH. For a local build, run `go build -trimpath -o bin/tfgo ./cmd/tfgo` and invoke `bin/tfgo` directly.

## Use

Start with the [portable example](testdata/portable/tf/customize). Terraform and policy tools are installed separately.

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
| `-o [name]` / `-oj [name]` | Output / JSON output |

`-oj` runs `terraform output -json`. Without a name it returns all outputs, including sensitive values in plain text. Use `-oj NAME` to request one output.

Use explicit commands in automation. The interactive default can be apply. Keep state, plans, logs and HTML private. Review displays instance keys and masks Terraform-sensitive values. Dashboard shows explicit and inferred links, which do not determine execution order.

## Customize

Keep YAML in `tf/customize/`. Only [config.yaml](testdata/portable/tf/customize/config.yaml) is needed for project discovery.

| File | Purpose |
| --- | --- |
| [dashboard.yaml](testdata/portable/tf/customize/dashboard.yaml) | Resource labels and output projection |
| [review.yaml](testdata/portable/tf/customize/review.yaml) | Collection comparisons |
| [ops.yaml](testdata/portable/tf/customize/ops.yaml) | Script routing |

OPS discovers scripts under `scripts/`. In [ops.yaml](testdata/portable/tf/customize/ops.yaml), `allow` limits discovery by directory name and filename. Explicit routes override discovery. Use `log.flags` for switches, `log.values` for exact public values and `log.skip` for command names to omit from logs.

Without `workspace.defaultStack`, specify a stack when multiple base stacks exist. Logs default to UTC. Set `runLog.utcOffsetMinutes` for a different timezone.

The [project example](testdata/project/tf/customize/config.yaml) sets required Conftest files under `tf/customize/policies/`. The project profile requires `sourcePolicies.all`. Infra stacks also run `sourcePolicies.infra`. Configure advisory TFLint plugins and rules in `advisories.plugins`, `rules` and `moduleRules`. Set `internal: true` on a Dashboard resource type to classify it as internal.

See the [settings schema](internal/core/config.schema.json) and [plugin layout](DESIGN.md).

## Development

With Go and pre-commit installed, run `pre-commit install --install-hooks` once.
Commits check formatting, module files, vet, Go tests, YAML, JSON, conflicts and staged secrets.
Run `pre-commit run --all-files` to check tracked files. Gitleaks still scans staged changes locally.

CI scans the full checkout and also runs browser and install tests. To reproduce those tests with Chrome or Chromium and Python 3 installed, run:

```sh
go -C parity/browser test ./...
go mod download
python3 parity/install.py
```

## License

[Apache-2.0](LICENSE). Include the [third-party notices](THIRD_PARTY_NOTICES.md) with binary distributions.
