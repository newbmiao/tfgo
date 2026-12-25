# Extension points

- `cmd/tfgo` dispatches commands. `internal/core` loads project configuration and validates plugin registration.
- `plugins/workspace` owns discovery, policy checks, locking, saved plans and approval. Never retry a failed operation through another executor.
- `internal/resourcegraph` resolves ownership and hierarchy for Review and Dashboard. External IDs alone never create dependencies.
- `plugins/` contains portable capabilities. Prefer generic behavior, then optional validated YAML. Keep organization-specific logic in project executables.
- Project commands are registered in `tf/customize/config.yaml` and served by `tf/tmp/bin/<plugin>`. The [project fixture](testdata/project/tf/) shows the optional build step for a local plugin.
- Runtime data belongs to the consuming checkout under `tf/tmp/`. Keep it outside version control.
