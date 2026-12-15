// Package service manages one local custom Responses provider per user.
package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

type setting struct {
	URL  string `toml:"base_url"`
	Wire string `toml:"wire_api"`
	WS   bool   `toml:"supports_websockets"`
}
type document struct {
	Provider  string             `toml:"model_provider"`
	Providers map[string]setting `toml:"model_providers"`
}
type field struct {
	id, url, literal string
	start, end       int
}

func inspect(data []byte, id string) (field, error) {
	var d document
	if err := toml.Unmarshal(data, &d); err != nil {
		return field{}, errors.New("invalid provider configuration")
	}
	if id == "" {
		id = d.Provider
	}
	p, ok := d.Providers[id]
	if id == "" || !ok || p.URL == "" || p.WS || (p.Wire != "" && p.Wire != "responses") {
		return field{}, errors.New("requires an explicit custom Responses provider with base_url and WebSocket disabled")
	}
	var tree unstable.Parser
	tree.Reset(data)
	var section []string
	for tree.NextExpression() {
		node := tree.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable && node.Kind != unstable.KeyValue {
			continue
		}
		var path []string
		it := node.Key()
		for it.Next() {
			path = append(path, string(it.Node().Data))
		}
		if node.Kind != unstable.KeyValue {
			section = path
			continue
		}
		if !slices.Equal(append(section, path...), []string{"model_providers", id, "base_url"}) {
			continue
		}
		value := node.Value()
		if value.Kind != unstable.String || value.Raw.Length == 0 {
			break
		}
		raw := string(tree.Raw(value.Raw))
		if strings.ContainsAny(raw, "\n\r") {
			break
		}
		i := int(value.Raw.Offset)
		return field{id, p.URL, raw, i, i + len(raw)}, nil
	}
	return field{}, errors.New("expected a single-line base_url field in the provider table")
}

func atomicWrite(file string, b []byte, mode os.FileMode) error {
	f, e := os.CreateTemp(filepath.Dir(file), ".imagebudget-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), file)
}
func (s State) switchURL(enable bool) error {
	data, e := os.ReadFile(s.Config)
	if e != nil {
		return e
	}
	a, e := inspect(data, s.Provider)
	if e != nil {
		return e
	}
	from, to, lit := s.Local(), s.Upstream, s.Original
	if enable {
		from, to = s.Upstream, s.Local()
		b, _ := json.Marshal(to)
		lit = string(b)
	}
	if a.url == to {
		return nil
	}
	if a.url != from {
		return errors.New("base_url changed externally; no settings overwritten")
	}
	if enable {
		active, e := inspect(data, "")
		if e != nil || active.id != s.Provider {
			return errors.New("selected provider changed")
		}
	}
	patched := bytes.Join([][]byte{data[:a.start], []byte(lit), data[a.end:]}, nil)
	got, e := inspect(patched, s.Provider)
	if e != nil || got.url != to {
		return errors.New("cannot validate edited config")
	}
	current, e := os.ReadFile(s.Config)
	if e != nil || !bytes.Equal(current, data) {
		return fmt.Errorf("config changed while editing")
	}
	st, e := os.Lstat(s.Config)
	if e != nil || !st.Mode().IsRegular() {
		return errors.New("configuration target must be a regular file")
	}
	return atomicWrite(s.Config, patched, st.Mode().Perm())
}
