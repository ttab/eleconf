package eleconf_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ttab/eleconf"
)

// A service names why a plan failed by these causes, so every refusal
// over the lockfile has to carry ErrLockMismatch.
func TestLockfileRefusalsAreLockMismatches(t *testing.T) {
	lf := &eleconf.SchemaLockfile{
		Schemas: map[string]eleconf.SchemaLock{
			"core": {Name: "core", Version: "v1.0.0", Hash: "abc"},
		},
	}

	loaded := func(name, version, hash string) eleconf.LoadedSchema {
		return eleconf.LoadedSchema{Lock: eleconf.SchemaLock{
			Name: name, Version: version, Hash: hash,
		}}
	}

	cases := map[string]error{
		"no entry":  lf.Check("other", loaded("other", "v1.0.0", "abc"), false),
		"version":   lf.Check("core", loaded("core", "v1.1.0", "abc"), false),
		"hash":      lf.Check("core", loaded("core", "v1.0.0", "def"), false),
		"exemplars": lf.CheckExemplars([]eleconf.LoadedExemplar{{}}),
	}

	for name, err := range cases {
		if !errors.Is(err, eleconf.ErrLockMismatch) {
			t.Errorf("%s: %v is not a lock mismatch", name, err)
		}
	}

	if err := lf.Check("core", loaded("core", "v1.0.0", "abc"), false); err != nil {
		t.Errorf("a matching schema: %v", err)
	}

	dir := writePlanTree(t, `{}`)

	err := os.Remove(filepath.Join(dir, eleconf.LockFileName))
	if err != nil {
		t.Fatal(err)
	}

	tree, err := eleconf.ReadTree(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}

	_, err = eleconf.NewPlanner(&eleconf.StaticClients{}, fakeSources).Plan(t.Context(), tree)
	if !errors.Is(err, eleconf.ErrLockMismatch) {
		t.Errorf("a tree without a lockfile: %v", err)
	}
}

func TestPlanRefusesAnEnvironmentTheTreeCannotMake(t *testing.T) {
	dir := writePlanTree(t, `{}`)

	// flags are set in stage.env.hcl too.
	writeHCL(t, dir, "shared.hcl", `flags = { "x" = true }`)

	tree, err := eleconf.ReadTree(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}

	envs := &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
		"stage": stageState(7, "user-1"),
	}}

	_, err = eleconf.NewPlanner(&eleconf.StaticClients{
		Schemas:   fakeSchemas{},
		Workflows: fakeWorkflows{},
		Metrics:   fakeMetrics{},
	}, fakeSources, eleconf.WithEnvironments(envs)).Plan(t.Context(), tree)
	if !errors.Is(err, eleconf.ErrInvalidEnvironment) {
		t.Errorf("an environment set twice: %v", err)
	}
}
