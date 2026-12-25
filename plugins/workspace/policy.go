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
)

func off(v string) bool {
	return slices.Contains([]string{"false", "0", "f", "no", "off"}, strings.ToLower(v))
}
func guard(op string, args []string, env map[string]string, restricted bool) error {
	sub := ""
	if op == "state" && len(args) > 0 {
		sub = args[0]
	}
	if op == "destroy" {
		return errors.New("destroy is disabled")
	}
	if op == "state" && slices.Contains([]string{"rm", "mv", "push", "pull"}, sub) && env["TF_STATE_CONFIRM"] != "yes" {
		return errors.New("state operation requires TF_STATE_CONFIRM=yes")
	}
	mutation := slices.Contains([]string{"apply", "refresh", "import", "taint", "untaint", "force-unlock"}, op) || slices.Contains([]string{"mv", "rm", "push", "replace-provider"}, sub)
	extra := env["TF_CLI_ARGS"] + " " + env["TF_CLI_ARGS_"+op]
	if op == "apply" {
		extra += " " + env["TF_CLI_ARGS_plan"]
	}
	extra = strings.NewReplacer("'", "", "\"", "", "\\", "").Replace(extra)
	replace, target := false, false
	for _, v := range append(slices.Clone(args), strings.Fields(extra)...) {
		k, val, _ := strings.Cut(v, "=")
		if strings.HasPrefix(k, "--") {
			k = k[1:]
		}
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
			if mutation && off(val) && !off(env["TF_POLICY_BLOCK_LOCK_FALSE"]) {
				return errors.New("mutations require locking")
			}
		case "-replace":
			replace = true
		case "-target":
			target = true
		case "-var", "-var-file", "-backend-config":
			if restricted {
				return errors.New("use workspace variables and backend configuration")
			}
		case "-chdir":
			return errors.New("workspace changes are not allowed")
		}
	}
	if replace && !target && !off(env["TF_POLICY_REQUIRE_REPLACE_TARGET"]) {
		return errors.New("-replace requires -target")
	}
	return nil
}

type document struct {
	Path     string         `json:"path"`
	Contents map[string]any `json:"contents"`
}

func (x *execution) parse(files []string) ([]document, error) {
	if len(files) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	args := append([]string{"parse", "--combine"}, files...)
	if err := x.tool("conftest", nil, &buf, args...); err != nil {
		return nil, err
	}
	var docs []document
	if json.Unmarshal(buf.Bytes(), &docs) != nil || len(docs) == 0 {
		return nil, errors.New("cannot parse Terraform sources")
	}
	return docs, nil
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
			if !e.IsDir() && !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "#") && (strings.HasSuffix(n, ".tf") || strings.HasSuffix(n, ".tf.json")) {
				files = append(files, filepath.Join(dir, n))
			}
		}
		parsed, err := x.parse(files)
		if err != nil {
			return err
		}
		for _, d := range parsed {
			docs[d.Path] = d
			modules, _ := d.Contents["module"].(map[string]any)
			for _, v := range modules {
				blocks, ok := v.([]any)
				if !ok {
					blocks = []any{v}
				}
				for _, b := range blocks {
					block, _ := b.(map[string]any)
					source, _ := block["source"].(string)
					if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") {
						pending = append(pending, filepath.Join(dir, source))
					}
				}
			}
		}
	}
	if saved != "" {
		archive, err := zip.OpenReader(saved)
		if err != nil {
			return err
		}
		defer archive.Close()
		tmp, err := os.MkdirTemp("", "tfgo-policy-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		var files []string
		modules := map[string]string{}
		for _, f := range archive.File {
			if !strings.HasPrefix(f.Name, "tfconfig/m-") || !(strings.HasSuffix(f.Name, ".tf") || strings.HasSuffix(f.Name, ".tf.json")) {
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
			input.Close()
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
		parsed, err := x.parse(files)
		if err != nil {
			return err
		}
		for _, d := range parsed {
			docs[d.Path] = d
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
