package eleconf_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
)

// realisticTree is a copy of TT's configuration repository (ttab/repository-config-tt)
// in the shape the planner reads: the repository's blocks, and the
// environment's in chrome.hcl. Resync it with the repository when the
// format changes.
var realisticTree = filepath.Join("testdata", "repository-config-tt")

func readRealisticTree(t *testing.T) *eleconf.Tree {
	t.Helper()

	tree, err := eleconf.ReadTree(os.DirFS(realisticTree))
	if err != nil {
		t.Fatalf("read the tree: %v", err)
	}

	return tree
}

func TestRealisticTree_Repository(t *testing.T) {
	tree := readRealisticTree(t)
	conf := tree.Config

	if len(conf.SchemaSets) == 0 {
		t.Fatal("expected schema sets")
	}

	if tree.Lockfile == nil {
		t.Fatal("expected a lockfile")
	}

	for _, set := range conf.SchemaSets {
		if set.Version == "" {
			t.Errorf("schema set %q names no version", set.Name)
		}

		for _, name := range set.Schemas {
			lock, ok := tree.Lockfile.Schemas[name]

			switch {
			case !ok:
				t.Errorf("schema %q of set %q is not in the lockfile",
					name, set.Name)
			case lock.Version != set.Version:
				t.Errorf("schema %q is locked at %s, its set names %s",
					name, lock.Version, set.Version)
			}
		}
	}

	if len(conf.Documents) == 0 || len(conf.Metric) == 0 {
		t.Errorf("expected document and metric blocks, got %d and %d",
			len(conf.Documents), len(conf.Metric))
	}

	err := tree.Lockfile.CheckExemplars(tree.Exemplars)
	if err != nil {
		t.Errorf("check the exemplars against the lockfile: %v", err)
	}
}

func TestRealisticTree_Environment(t *testing.T) {
	conf := readRealisticTree(t).Config

	b := conf.Environment

	if b.Identity == nil || b.Core == nil || len(b.Plugins) == 0 ||
		len(b.Flags) == 0 || len(b.Units) == 0 || b.Host == nil {
		t.Errorf("expected the identity, core, plugins, flags, units and host, got %+v",
			b)
	}

	c, err := conf.EnvironmentContent()
	if err != nil {
		t.Fatalf("build the content: %v", err)
	}

	if c.GetIdentity().GetName() == "" || c.GetIdentity().GetLanguage() == "" {
		t.Errorf("unexpected identity %v", c.GetIdentity())
	}

	if c.GetCore().GetVersion() == "" {
		t.Error("expected the core module")
	}

	if c.GetHost().GetUiConfiguration() == "" {
		t.Errorf("unexpected host settings %v", c.GetHost())
	}

	for id, text := range c.GetSettings() {
		if !strings.HasPrefix(text, "{") {
			t.Errorf("settings for %q are not an object: %s", id, text)
		}
	}

	for _, target := range c.GetTargets() {
		if target.GetKind() != environmentv1.TargetKind_TARGET_KIND_UNIT {
			t.Errorf("the tree holds a %s target; only unit targets belong in git",
				target.GetKind())
		}
	}
}

// lockedSource answers every schema with the version and hash the lockfile
// holds for it, as the hub does when the lockfile is current. The bytes
// are a stand-in, as the copy carries no schemas: the schema named owner
// declares every document type the tree configures, the others nothing.
type lockedSource struct {
	lock     *eleconf.SchemaLockfile
	owner    string
	declares []string
}

func (s lockedSource) OpenSchemaSet(
	_ context.Context, _ eleconf.SchemaSet,
) (eleconf.SchemaSource, error) {
	return s, nil
}

func (s lockedSource) LoadSchema(
	_ context.Context, name string,
) (eleconf.LoadedSchema, error) {
	lock, ok := s.lock.Schemas[name]
	if !ok {
		return eleconf.LoadedSchema{}, fmt.Errorf("%q is not locked", name)
	}

	var declares []map[string]any

	if name == s.owner {
		for _, docType := range s.declares {
			declares = append(declares, map[string]any{"declares": docType})
		}
	}

	data, err := json.Marshal(map[string]any{
		"version":   1,
		"name":      name,
		"documents": declares,
	})
	if err != nil {
		return eleconf.LoadedSchema{}, fmt.Errorf("marshal %q: %w", name, err)
	}

	return eleconf.LoadedSchema{Lock: lock, Data: data}, nil
}

func TestRealisticTree_Plan(t *testing.T) {
	tree := readRealisticTree(t)

	clients := &eleconf.StaticClients{
		Schemas:   fakeSchemas{},
		Workflows: fakeWorkflows{},
		Metrics:   fakeMetrics{},
	}

	// An empty deployment: the plan writes revision 1.
	envs := &fakeEnvironments{}

	src := lockedSource{
		lock:  tree.Lockfile,
		owner: tree.Config.SchemaSets[0].Schemas[0],
	}

	for _, doc := range tree.Config.Documents {
		base, variant := eleconf.ParseDocumentType(doc.Type)
		if variant == "" {
			src.declares = append(src.declares, base)
		}

		if doc.MetaDocType != "" {
			src.declares = append(src.declares, doc.MetaDocType)
		}
	}

	p, err := eleconf.NewPlanner(clients, src,
		eleconf.WithEnvironment(envs)).Plan(t.Context(), tree)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}

	if len(p.Repository) == 0 {
		t.Error("expected repository changes against an empty repository")
	}

	if p.Environment == nil || p.Environment.Change == nil {
		t.Fatal("expected the environment's first revision to be planned")
	}

	if op, _ := p.Environment.Change.Describe(); op != eleconf.OpAdd ||
		p.Environment.Change.Request().GetIfRevision() != 0 {
		t.Errorf("expected a first revision over 0, got %s over %d",
			op, p.Environment.Change.Request().GetIfRevision())
	}

	if len(envs.validated) != 1 {
		t.Errorf("expected the content to be validated once, got %d",
			len(envs.validated))
	}

	_, err = p.Digest()
	if err != nil {
		t.Errorf("digest the plan: %v", err)
	}
}
