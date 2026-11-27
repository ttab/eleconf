package eleconf

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// EnvironmentBlocks are the environment's blocks and attributes as written
// in one or more files. User targets and the publisher allow-list are not
// part of the format, and neither is a lowering: the apply says "lower".
type EnvironmentBlocks struct {
	// Identity is the "environment" block.
	Identity *IdentityBlock
	// Services is the "services" attribute: public service name to public
	// address.
	Services map[string]string
	Core     *CoreBlock
	Plugins  []PluginBlock
	// Flags is the "flags" attribute, the base flags.
	Flags map[string]bool
	Units []UnitBlock
	Host  *HostBlock
}

// IdentityBlock is the "environment" block.
type IdentityBlock struct {
	Name     string `hcl:"name,optional"`
	Language string `hcl:"language,optional"`
	Label    string `hcl:"label,optional"`
}

// CoreBlock is the "core" block: the mirror core module's version.
type CoreBlock struct {
	Version string `hcl:"version"`
}

// PluginBlock is a "plugin" block in the base set or in a unit. A built-in
// plugin has no version. Settings is an HCL object, encoded to the JSON
// text the API holds; a plugin's settings are set in one place only.
type PluginBlock struct {
	ID       string    `hcl:"id,label"`
	Version  string    `hcl:"version,optional"`
	Settings cty.Value `hcl:"settings,optional"`
}

// UnitBlock is a "unit" block: a unit target.
type UnitBlock struct {
	Subject           string            `hcl:"subject,label"`
	Plugins           []PluginBlock     `hcl:"plugin,block"`
	Flags             map[string]bool   `hcl:"flags,optional"`
	PreferredHandlers map[string]string `hcl:"preferred_handlers,optional"`
}

// HostBlock is the "host" block. UIConfiguration is an HCL object, encoded
// to the JSON text the API holds.
type HostBlock struct {
	ObservabilityCollector string    `hcl:"observability_collector,optional"`
	UIConfiguration        cty.Value `hcl:"ui_configuration,optional"`
}

// blockMerger collects environment blocks from several files, and refuses a
// block or attribute that is set more than once.
type blockMerger struct {
	blocks EnvironmentBlocks
	origin map[string]string
}

func newBlockMerger() *blockMerger {
	return &blockMerger{origin: make(map[string]string)}
}

func (m *blockMerger) claim(file, slot string) error {
	prev, taken := m.origin[slot]
	if taken {
		if prev == file {
			return fmt.Errorf("%s is set twice in %q", slot, file)
		}

		return fmt.Errorf("%s is set both in %q and in %q", slot, prev, file)
	}

	m.origin[slot] = file

	return nil
}

func (m *blockMerger) add(file string, b EnvironmentBlocks) error {
	if b.Identity != nil {
		err := m.claim(file, "the environment block")
		if err != nil {
			return err
		}

		m.blocks.Identity = b.Identity
	}

	if b.Services != nil {
		err := m.claim(file, "services")
		if err != nil {
			return err
		}

		m.blocks.Services = b.Services
	}

	if b.Core != nil {
		err := m.claim(file, "the core block")
		if err != nil {
			return err
		}

		m.blocks.Core = b.Core
	}

	if b.Flags != nil {
		err := m.claim(file, "flags")
		if err != nil {
			return err
		}

		m.blocks.Flags = b.Flags
	}

	if b.Host != nil {
		err := m.claim(file, "the host block")
		if err != nil {
			return err
		}

		m.blocks.Host = b.Host
	}

	for _, p := range b.Plugins {
		err := m.claim(file, fmt.Sprintf("plugin %q", p.ID))
		if err != nil {
			return err
		}

		m.blocks.Plugins = append(m.blocks.Plugins, p)
	}

	for _, u := range b.Units {
		err := m.claim(file, fmt.Sprintf("unit %q", u.Subject))
		if err != nil {
			return err
		}

		m.blocks.Units = append(m.blocks.Units, u)
	}

	return nil
}

// environmentBlocksFor merges the shared blocks with the environment's own
// file.
func (c *Config) environmentBlocksFor(id string) (EnvironmentBlocks, error) {
	own, ok := c.EnvironmentFiles[id]
	if !ok {
		return EnvironmentBlocks{}, fmt.Errorf(
			"no %s%s file", id, EnvironmentFileSuffix)
	}

	m := newBlockMerger()

	if c.environmentOrigin != nil {
		m.blocks = c.Environment
		m.blocks.Plugins = slices.Clone(c.Environment.Plugins)
		m.blocks.Units = slices.Clone(c.Environment.Units)
		m.origin = maps.Clone(c.environmentOrigin)
	} else {
		err := m.add("a shared file", c.Environment)
		if err != nil {
			return EnvironmentBlocks{}, err
		}
	}

	err := m.add(id+EnvironmentFileSuffix, own)
	if err != nil {
		return EnvironmentBlocks{}, err
	}

	return m.blocks, nil
}

// EnvironmentContent builds the content the tree says the environment
// should have: the shared blocks and the environment's own file. It holds
// no user targets and no pins, and is not normalised.
func (c *Config) EnvironmentContent(id string) (*environmentv1.EnvironmentContent, error) {
	b, err := c.environmentBlocksFor(id)
	if err != nil {
		return nil, err
	}

	content := environmentv1.EnvironmentContent{
		Services: maps.Clone(b.Services),
		Flags:    maps.Clone(b.Flags),
		Settings: make(map[string]string),
	}

	if b.Identity != nil {
		content.Identity = &environmentv1.Identity{
			Name:     b.Identity.Name,
			Language: b.Identity.Language,
			Label:    b.Identity.Label,
		}
	}

	if b.Core != nil {
		content.Core = &environmentv1.CoreModule{
			Version: b.Core.Version,
		}
	}

	settingsFrom := make(map[string]string)

	setSettings := func(where string, p PluginBlock) error {
		text, set, err := jsonObject(p.Settings)
		if err != nil {
			return fmt.Errorf("%s settings: %w", where, err)
		}

		if !set {
			return nil
		}

		prev, dup := settingsFrom[p.ID]
		if dup {
			return fmt.Errorf(
				"settings for plugin %q are set both in %s and in %s",
				p.ID, prev, where)
		}

		settingsFrom[p.ID] = where
		content.Settings[p.ID] = text

		return nil
	}

	for _, p := range b.Plugins {
		content.Plugins = append(content.Plugins, &environmentv1.PluginEntry{
			Id:      p.ID,
			Version: p.Version,
		})

		err := setSettings(fmt.Sprintf("plugin %q", p.ID), p)
		if err != nil {
			return nil, err
		}
	}

	for _, u := range b.Units {
		t := environmentv1.Target{
			Kind:    environmentv1.TargetKind_TARGET_KIND_UNIT,
			Subject: u.Subject,
			Flags:   maps.Clone(u.Flags),
		}

		seen := make(map[string]bool, len(u.Plugins))

		for _, p := range u.Plugins {
			if seen[p.ID] {
				return nil, fmt.Errorf(
					"unit %q: plugin %q is set twice", u.Subject, p.ID)
			}

			seen[p.ID] = true

			t.Plugins = append(t.Plugins, &environmentv1.TargetPlugin{
				Id:      p.ID,
				Version: p.Version,
			})

			err := setSettings(fmt.Sprintf(
				"unit %q plugin %q", u.Subject, p.ID), p)
			if err != nil {
				return nil, err
			}
		}

		for _, docType := range slices.Sorted(maps.Keys(u.PreferredHandlers)) {
			t.PreferredHandlers = append(t.PreferredHandlers,
				&environmentv1.PreferredHandler{
					DocumentType: docType,
					PluginId:     u.PreferredHandlers[docType],
				})
		}

		content.Targets = append(content.Targets, &t)
	}

	if b.Host != nil {
		ui, _, err := jsonObject(b.Host.UIConfiguration)
		if err != nil {
			return nil, fmt.Errorf("host ui_configuration: %w", err)
		}

		content.Host = &environmentv1.HostSettings{
			UiConfiguration:        ui,
			ObservabilityCollector: b.Host.ObservabilityCollector,
		}
	}

	slices.SortStableFunc(content.Plugins, func(a, b *environmentv1.PluginEntry) int {
		return cmp.Compare(a.Id, b.Id)
	})

	return &content, nil
}

// jsonObject encodes an HCL object or map as canonical JSON text. An unset
// attribute answers false.
func jsonObject(v cty.Value) (string, bool, error) {
	if v.Type() == cty.NilType || v.IsNull() {
		return "", false, nil
	}

	ty := v.Type()

	if !ty.IsObjectType() && !ty.IsMapType() {
		return "", false, errors.New("must be an object")
	}

	if !v.IsWhollyKnown() {
		return "", false, errors.New("must be a constant value")
	}

	data, err := ctyjson.Marshal(v, ty)
	if err != nil {
		return "", false, fmt.Errorf("encode as JSON: %w", err)
	}

	text, err := canonicalJSON(data)
	if err != nil {
		return "", false, err
	}

	return text, true, nil
}

// canonicalJSON re-encodes JSON text so that two texts that mean the same
// thing are the same bytes: object members sorted, no insignificant space,
// numbers in canonical decimal form (see canonicalNumber). Numbers never
// pass through float64, so an integer above 2^53 or a value beyond
// float64's range keeps its exact value.
func canonicalJSON(data []byte) (string, error) {
	var v any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	err := dec.Decode(&v)
	if err != nil {
		return "", fmt.Errorf("parse JSON: %w", err)
	}

	if dec.More() {
		return "", errors.New("trailing data after the JSON value")
	}

	v, err = canonicalNumbers(v)
	if err != nil {
		return "", err
	}

	out, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode JSON: %w", err)
	}

	return string(out), nil
}

// canonicalNumbers replaces every json.Number in a decoded value with its
// canonical form.
func canonicalNumbers(v any) (any, error) {
	switch t := v.(type) {
	case json.Number:
		n, err := canonicalNumber(string(t))
		if err != nil {
			return nil, err
		}

		return json.Number(n), nil
	case map[string]any:
		for k, e := range t {
			c, err := canonicalNumbers(e)
			if err != nil {
				return nil, err
			}

			t[k] = c
		}
	case []any:
		for i, e := range t {
			c, err := canonicalNumbers(e)
			if err != nil {
				return nil, err
			}

			t[i] = c
		}
	}

	return v, nil
}
