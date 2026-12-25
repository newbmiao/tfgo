package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

type userConfig struct {
	DefaultRoot string `yaml:"defaultRoot"`
}

func userConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".tfgo", "config.yaml"), nil
}

// ProjectPath expands a quoted home directory as well as paths in YAML.
func ProjectPath(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("missing project directory")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[1:])
	}
	return filepath.Abs(dir)
}

func defaultRoot() (string, error) {
	path, err := userConfigPath()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return "", ErrNoProject
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	var cfg userConfig
	if err := DecodeSettings(f, &cfg); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if !filepath.IsAbs(cfg.DefaultRoot) && !strings.HasPrefix(cfg.DefaultRoot, "~/") && cfg.DefaultRoot != "~" {
		return "", fmt.Errorf("%s: defaultRoot must be absolute or start with ~/", path)
	}
	root, err := ProjectPath(cfg.DefaultRoot)
	if err != nil {
		return "", err
	}
	if err := CheckProject(root); err != nil {
		return "", fmt.Errorf("defaultRoot: %w (run tfgo use DIR or tfgo use --unset)", err)
	}
	return root, nil
}

func CheckProject(dir string) error {
	info, err := os.Stat(filepath.Join(dir, "tf/customize/config.yaml"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular tf/customize/config.yaml")
	}
	return nil
}

// SetDefaultRoot saves a validated absolute path. An empty path clears it.
func SetDefaultRoot(root string) error {
	path, err := userConfigPath()
	if err != nil {
		return err
	}
	if root == "" {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	data, err := yaml.Marshal(userConfig{DefaultRoot: root})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
