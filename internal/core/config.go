package core

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

//go:embed *.schema.json
var schemas embed.FS

func schema(name string) func() (*jsonschema.Schema, error) {
	return sync.OnceValues(func() (*jsonschema.Schema, error) {
		data, err := schemas.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var doc any
		if err = json.Unmarshal(data, &doc); err != nil {
			return nil, err
		}
		c := jsonschema.NewCompiler()
		url := "https://example.invalid/" + name
		if err = c.AddResource(url, doc); err != nil {
			return nil, err
		}
		return c.Compile(url)
	})
}

var configSchema = schema("config.schema.json")
var OpsSchema = schema("ops.schema.json")
var ViewSchema = schema("view.schema.json")

func (a *App) LoadYAML(path string, spec *jsonschema.Schema, dst any) error {
	f, err := a.Regular(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	var obj any
	if err = dec.Decode(&obj); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one YAML document")
	}
	data, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("invalid YAML mapping in %s", path)
	}
	if err = json.Unmarshal(data, &obj); err != nil {
		return err
	}
	if err = spec.Validate(obj); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return json.Unmarshal(data, dst)
}

// DecodeSettings reads one plugin configuration and rejects unknown options.
func DecodeSettings(r io.Reader, dst any) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one YAML document")
	}
	return nil
}
