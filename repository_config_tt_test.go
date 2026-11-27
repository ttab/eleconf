package eleconf_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
)

// realisticTree is a copy of TT's configuration repository (ttab/repository-config-tt)
// in the shape the planner reads: the repository's blocks, the environments'
// shared blocks in chrome.hcl and stage's own values in tt-stage.env.hcl.
// Resync it with the repository when the format changes.
var realisticTree = filepath.Join("testdata", "repository-config-tt")

// realisticStage is the environment id of stage's file in the copy, itself
// a placeholder for the id TT's stage environment is created with.
const realisticStage = "tt-stage"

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
		if set.Repository != "" || set.URLTemplate != "" {
			t.Errorf("schema set %q names an address; schemas load from the hub only",
				set.Name)
		}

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
			case lock.URL != "":
				t.Errorf("schema %q is locked with an address", name)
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

func TestRealisticTree_Environments(t *testing.T) {
	conf := readRealisticTree(t).Config

	ids := conf.EnvironmentIDs()
	if !slices.Equal(ids, []string{realisticStage}) {
		t.Fatalf("expected only stage's environment file, got %v", ids)
	}

	// The shared blocks: what every environment has in common.
	shared := conf.Environment

	if shared.Core == nil || len(shared.Plugins) == 0 ||
		len(shared.Flags) == 0 || len(shared.Units) == 0 {
		t.Errorf("expected the core, plugins, flags and units in the shared blocks, got %+v",
			shared)
	}

	if shared.Identity != nil || shared.Services != nil || shared.Host != nil {
		t.Error("identity, services and host belong in the environment's own file")
	}

	c, err := conf.EnvironmentContent(realisticStage)
	if err != nil {
		t.Fatalf("build stage's content: %v", err)
	}

	if c.GetIdentity().GetLabel() != "stage" || c.GetIdentity().GetLanguage() == "" {
		t.Errorf("unexpected identity %v", c.GetIdentity())
	}

	repo := c.GetServices()["repository"]
	if !strings.HasPrefix(repo, "https://") {
		t.Errorf("expected an https repository address, got %q", repo)
	}

	if c.GetCore().GetVersion() == "" {
		t.Error("expected stage to get the shared core module")
	}

	if c.GetHost().GetObservabilityCollector() == "" ||
		c.GetHost().GetUiConfiguration() == "" {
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

	envs := &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
		realisticStage: {Exists: true, Revision: 1},
	}}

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
		eleconf.WithEnvironments(envs)).Plan(t.Context(), tree)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}

	if len(p.Repository) == 0 {
		t.Error("expected repository changes against an empty repository")
	}

	if len(p.Environments) != 1 || len(p.NotHeld) != 0 {
		t.Fatalf("expected stage to be planned, got %d planned and %v not held",
			len(p.Environments), p.NotHeld)
	}

	if len(envs.validated) != 1 {
		t.Errorf("expected stage's content to be validated once, got %d",
			len(envs.validated))
	}

	_, err = p.Digest()
	if err != nil {
		t.Errorf("digest the plan: %v", err)
	}
}
