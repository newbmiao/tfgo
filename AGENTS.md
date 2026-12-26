# TFGo

- Follow [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) and [DESIGN.md](DESIGN.md). Prefer clear control flow and explicit errors over shorter code.
- Check the Go standard library, existing dependencies and local helpers before writing custom code. Use APIs supported by the module's Go version. Add a dependency only when it materially simplifies a real requirement.
- Keep behavior in its owning package. Share stable rules across packages through focused `internal` packages. Avoid speculative interfaces and generic utility packages.
- Preserve policy checks, approval, environment isolation and audit redaction. Use the existing Terraform stubs and fixtures to test observable behavior. Never run live mutations in tests.
- Format changed Go files and run the relevant checks in [.pre-commit-config.yaml](.pre-commit-config.yaml). For web changes, also run `go -C parity/browser test ./...`.
- Review lint findings in context. Handle errors that affect correctness or persisted data. Avoid mechanical suppressions or splitting functions solely to meet a complexity score.
