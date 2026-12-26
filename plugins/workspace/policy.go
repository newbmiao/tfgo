package workspace

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/shlex"
)

// Normalize Terraform flags while preserving TFGo's own --save-plan.
func splitFlag(arg string) (string, string, bool) {
	key, value, inline := strings.Cut(arg, "=")
	if strings.HasPrefix(key, "--") && key != "--save-plan" {
		key = key[1:]
	}
	return key, value, inline
}

func off(v string) bool {
	return slices.Contains([]string{"false", "0", "f", "no", "off"}, strings.ToLower(v))
}

// Terraform parses forwarded defaults itself. Inspect their flags conservatively,
// including tokens after a '#' that a shell lexer would discard as a comment.
var unquoteFlags = strings.NewReplacer("'", "", "\"", "", "\\", "")

func (x *execution) checkFlags(r *Request) error {
	keys := []string{"TF_CLI_ARGS", "TF_CLI_ARGS_" + r.Op}
	if r.Op == "apply" {
		keys = append(keys, "TF_CLI_ARGS_plan")
	}
	batch := x.batch && r.planning()
	var extra []string
	for _, key := range keys {
		raw := x.env[key]
		if raw == "" {
			continue
		}
		// Only apply defaults are consumed by TFGo, before planning.
		consume := key == "TF_CLI_ARGS_apply"
		if !consume {
			extra = append(extra, strings.Fields(unquoteFlags.Replace(raw))...)
		}
		if !batch && !consume {
			continue
		}
		args, err := shlex.Split(raw)
		if err != nil {
			return fmt.Errorf("invalid %s", key)
		}
		if batch {
			if err := checkPlanScope(args); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		if consume {
			if slices.ContainsFunc(args, savedPlanArg) {
				return errors.New("pass saved plans explicitly, not through TF_CLI_ARGS_apply")
			}
			r.Args = append(args, r.Args...)
			delete(x.env, key)
		}
	}
	return x.guard(*r, extra)
}

func (x *execution) guard(r Request, extra []string) error {
	op, args := r.Op, r.Args
	sub := ""
	if op == "state" && len(args) > 0 {
		sub = args[0]
	}
	if op == "destroy" {
		return errors.New("destroy is disabled")
	}
	if op == "state" && slices.Contains([]string{"rm", "mv", "push", "pull"}, sub) && x.env["TF_STATE_CONFIRM"] != "yes" {
		return errors.New("state operation requires TF_STATE_CONFIRM=yes")
	}
	mutation := slices.Contains([]string{"apply", "refresh", "import", "taint", "untaint", "force-unlock"}, op) || slices.Contains([]string{"mv", "rm", "push", "replace-provider"}, sub)
	replace, target := false, false
	for _, v := range slices.Concat(args, extra) {
		k, val, _ := splitFlag(v)
		switch k {
		case "-destroy":
			if op == "apply" && !off(val) {
				return errors.New("apply -destroy is disabled")
			}
		case "-auto-approve":
			if op == "apply" && !off(val) {
				return errors.New("automatic approval is blocked")
			}
		case "-lock":
			if mutation && off(val) && !off(x.env["TF_POLICY_BLOCK_LOCK_FALSE"]) {
				return errors.New("mutations require locking")
			}
		case "-replace":
			replace = true
		case "-target":
			target = true
		case "-var", "-var-file", "-backend-config":
			if !x.app.ProjectProfile() {
				return errors.New("use workspace variables and backend configuration")
			}
		case "-chdir":
			return errors.New("workspace changes are not allowed")
		}
	}
	if replace && !target && !off(x.env["TF_POLICY_REQUIRE_REPLACE_TARGET"]) {
		return errors.New("-replace requires -target")
	}
	return nil
}

type document struct {
	Path     string         `json:"path"`
	Contents map[string]any `json:"contents"`
}

func (x *execution) parse(files []string, docs map[string]document) ([]document, error) {
	if len(files) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	args := append([]string{"parse", "--combine"}, files...)
	if err := x.tool("conftest", nil, &buf, args...); err != nil {
		return nil, err
	}
	var parsed []document
	if json.Unmarshal(buf.Bytes(), &parsed) != nil || len(parsed) == 0 {
		return nil, errors.New("cannot parse Terraform sources")
	}
	for _, d := range parsed {
		docs[d.Path] = d
	}
	return parsed, nil
}

// Evaluate project source policies for local modules and embedded saved-plan sources.
func (x *execution) sourcePolicy(saved string) error {
	policyDir := filepath.Join(x.app.Name(), "tf/customize/policies")
	policies := x.app.SourcePolicies.All
	if x.u.Env != "" {
		policies = slices.Concat(policies, x.app.SourcePolicies.Infra)
	}
	if len(policies) == 0 {
		return nil
	}
	if _, err := exec.LookPath("conftest"); err != nil {
		return errors.New("conftest required for source policies")
	}
	docs := map[string]document{}
	if err := x.localSources(docs); err != nil {
		return err
	}
	if saved != "" {
		if err := x.planSources(saved, docs); err != nil {
			return err
		}
	}
	args := []string{"test", "--quiet", "--parser", "json"}
	for _, p := range policies {
		path := filepath.Join(policyDir, p)
		if !exists(path) {
			return fmt.Errorf("missing required source policy: %s", p)
		}
		args = append(args, "--policy", path)
	}
	raw, err := json.Marshal(docs)
	if err != nil {
		return err
	}
	return x.tool("conftest", bytes.NewReader(raw), x.errOut, append(args, "-")...)
}

func localModules(contents map[string]any) []string {
	var sources []string
	modules, _ := contents["module"].(map[string]any)
	for _, v := range modules {
		blocks, ok := v.([]any)
		if !ok {
			blocks = []any{v}
		}
		for _, b := range blocks {
			block, _ := b.(map[string]any)
			source, _ := block["source"].(string)
			if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") {
				sources = append(sources, source)
			}
		}
	}
	return sources
}

func terraformSource(name string) bool {
	return strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")
}

func (x *execution) localSources(docs map[string]document) error {
	pending := []string{x.dir}
	seen := map[string]bool{}
	for len(pending) > 0 {
		dir, err := filepath.EvalSymlinks(pending[0])
		if err != nil {
			return err
		}
		pending = pending[1:]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		var files []string
		for _, e := range entries {
			n := e.Name()
			if !e.IsDir() && !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "#") && terraformSource(n) {
				files = append(files, filepath.Join(dir, n))
			}
		}
		parsed, err := x.parse(files, docs)
		if err != nil {
			return err
		}
		for _, d := range parsed {
			for _, source := range localModules(d.Contents) {
				pending = append(pending, filepath.Join(dir, source))
			}
		}
	}
	return nil
}

func (x *execution) planSources(saved string, docs map[string]document) error {
	archive, err := zip.OpenReader(saved)
	if err != nil {
		return err
	}
	defer archive.Close() //nolint:errcheck // Read-only file.
	tmp, err := os.MkdirTemp("", "tfgo-policy-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(tmp); err != nil {
			diagnostic(x.errOut, "Warning: could not remove temporary policy files:", err)
		}
	}()
	var files []string
	modules := map[string]string{}
	for _, f := range archive.File {
		if !strings.HasPrefix(f.Name, "tfconfig/m-") || !terraformSource(f.Name) {
			continue
		}
		if f.UncompressedSize64 > 32<<20 {
			return errors.New("oversized plan source")
		}
		input, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(input)
		_ = input.Close()
		if err != nil {
			return err
		}
		// Keep references scoped to their module without extracting archive paths.
		module := filepath.Dir(f.Name)
		if modules[module] == "" {
			dir := filepath.Join(tmp, fmt.Sprint(len(modules)))
			if err := os.Mkdir(dir, 0700); err != nil {
				return err
			}
			modules[module] = dir
		}
		path := filepath.Join(modules[module], filepath.Base(f.Name))
		if exists(path) {
			return errors.New("duplicate plan source")
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			return err
		}
		files = append(files, path)
	}
	if len(files) == 0 {
		return errors.New("missing embedded plan configuration")
	}
	_, err = x.parse(files, docs)
	return err
}
