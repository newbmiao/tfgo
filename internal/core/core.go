// Package core owns checkout settings and private file handling.
package core

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"time"
)

type UIConfig struct{ Theme, Accent string }

type Config struct {
	SchemaVersion int

	UI     UIConfig
	RunLog struct {
		Enabled                         bool
		RetentionDays, UTCOffsetMinutes int
	}
	SourcePolicies struct{ All, Infra []string }
	Advisories     struct{ Plugins, Rules, ModuleRules []string }
	PlanAudit      struct{ SaveJSON bool }
	Extensions     []string
	Workspace      struct {
		Profile, DefaultStack, InteractiveDefault, TargetSource string
		LintTestStack                                           string
		EnvironmentOrder                                        []string
		RequireVars                                             bool
	}
	Plugins map[string]struct {
		Enabled  *bool
		Commands []string
	}
	Commands map[string]string `json:"-"`
}

type App struct {
	*os.Root
	Config
	Zone       *time.Location
	Now        time.Time
	AfterApply func()
}

var ErrNoProject = errors.New("no TFGo project found; specify --root DIR or set a default with tfgo use DIR")

func FindRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if err := CheckProject(dir); err == nil {
			return dir, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		// A nested checkout must never inherit its parent's workspace.
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return "", ErrNoProject
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return defaultRoot()
		}
		dir = parent
	}
}

func Open(root string) (*App, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	a := &App{Root: r}
	a.SchemaVersion = 1
	a.UI = UIConfig{Theme: "auto", Accent: "#7B42BC"}
	a.Workspace.Profile = "portable"
	a.Workspace.InteractiveDefault = "plan"
	a.Workspace.TargetSource = "local"
	a.RunLog.Enabled = true
	a.RunLog.RetentionDays = 7
	a.PlanAudit.SaveJSON = true
	spec, err := configSchema()
	if err != nil {
		r.Close()
		return nil, err
	}
	if err = a.LoadYAML("tf/customize/config.yaml", spec, &a.Config); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.Close()
		return nil, fmt.Errorf("config.yaml: %w", err)
	}
	if err = a.validate(); err != nil {
		r.Close()
		return nil, err
	}
	a.Zone = time.FixedZone("local", a.RunLog.UTCOffsetMinutes*60)
	a.Now = time.Now().In(a.Zone)
	return a, nil
}

func (a *App) validate() error {
	if a.Workspace.Profile == "project" && len(a.SourcePolicies.All) == 0 {
		return errors.New("project profile requires sourcePolicies.all in tf/customize/config.yaml")
	}
	a.Commands = make(map[string]string)
	for id, p := range a.Plugins {
		if p.Enabled != nil && !*p.Enabled {
			continue
		}
		for _, name := range p.Commands {
			if _, ok := a.Commands[name]; ok {
				return fmt.Errorf("duplicate command %q", name)
			}
			a.Commands[name] = id
		}
	}
	for key, dest := range map[string]*bool{"RUN_LOG": &a.RunLog.Enabled, "TF_FEATURE_PLAN_JSON": &a.PlanAudit.SaveJSON} {
		if v, ok := os.LookupEnv(key); ok {
			switch v {
			case "0":
				*dest = false
			case "1":
				*dest = true
			default:
				return fmt.Errorf("%s must be 0 or 1", key)
			}
		}
	}
	return nil
}

func (a *App) Regular(name string) (*os.File, error) {
	st, e := a.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	return a.Root.Open(name)
}

var PlanID = regexp.MustCompile("^[a-f0-9]{12}$")
var indexed = regexp.MustCompile(`\["(?:[^"\\]|\\.)*"\]`)

const part = `[a-zA-Z_][\w-]*(?:\[(?:[0-9]+|\*)\])?`

var address = regexp.MustCompile("^" + part + "(\\." + part + ")+$")

func Address(raw string) string {
	masked := indexed.ReplaceAllString(raw, "[*]")
	if !address.MatchString(masked) {
		return "<redacted>"
	}
	return masked
}

const RuntimeDir = "tf/tmp"

// Never rotate or write through a redirected output directory.
func (a *App) Prepare(dir string) error {
	for _, path := range []string{"tf", RuntimeDir, RuntimeDir + "/" + dir} {
		st, err := a.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err = a.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			st, err = a.Lstat(path)
		}
		if err != nil || !st.IsDir() {
			return fmt.Errorf("unsafe directory %s", path)
		}
	}
	return nil
}

// PluginCommand resolves only commands registered by this checkout.
func (a *App) PluginCommand(name string, args []string) (*exec.Cmd, error) {
	id, ok := a.Commands[name]
	if !ok {
		return nil, fmt.Errorf("unknown plugin command %q", name)
	}
	path := filepath.Join(a.Name(), RuntimeDir, "bin", id)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("build the %s project plugin first", id)
	}
	c := exec.Command(path, append([]string{name}, args...)...)
	c.Dir = a.Name()
	return c, nil
}
