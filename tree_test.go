package eleconf_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/ttab/eleconf"
)

func TestReadTree_RefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "real.hcl", `metric "a" {}`)

	err := os.Symlink(filepath.Join(dir, "real.hcl"), filepath.Join(dir, "link.hcl"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = eleconf.ReadTree(os.DirFS(dir))
	if !errors.Is(err, eleconf.ErrSymlink) {
		t.Fatalf("expected ErrSymlink, got: %v", err)
	}
}

func TestReadTree_RefusesSymlinkedExemplars(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()

	err := os.Symlink(other, filepath.Join(dir, "exemplars"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = eleconf.ReadTree(os.DirFS(dir))
	if !errors.Is(err, eleconf.ErrSymlink) {
		t.Fatalf("expected ErrSymlink, got: %v", err)
	}
}

func TestReadTree_Limits(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "a.hcl", `metric "a" {}`)
	writeHCL(t, dir, "b.hcl", `metric "b" {}`)
	writeHCL(t, dir, "c.hcl", `metric "c" {}`)

	_, err := eleconf.ReadTree(os.DirFS(dir), eleconf.WithMaxFiles(2))
	if !errors.Is(err, eleconf.ErrTreeLimit) {
		t.Fatalf("expected ErrTreeLimit for file count, got: %v", err)
	}

	_, err = eleconf.ReadTree(os.DirFS(dir), eleconf.WithMaxFileSize(5))
	if !errors.Is(err, eleconf.ErrTreeLimit) {
		t.Fatalf("expected ErrTreeLimit for file size, got: %v", err)
	}

	_, err = eleconf.ReadTree(os.DirFS(dir), eleconf.WithMaxTreeSize(30))
	if !errors.Is(err, eleconf.ErrTreeLimit) {
		t.Fatalf("expected ErrTreeLimit for tree size, got: %v", err)
	}

	tree, err := eleconf.ReadTree(os.DirFS(dir))
	if err != nil {
		t.Fatalf("read within limits: %v", err)
	}

	if len(tree.Config.Metric) != 3 {
		t.Fatalf("expected 3 metrics, got %d", len(tree.Config.Metric))
	}
}

func TestReadConfig_NoFunctionsOrVariables(t *testing.T) {
	for name, src := range map[string]string{
		"function": `metric "a" { aggregation = lower("REPLACE") }`,
		"variable": `metric "a" { aggregation = var.agg }`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeHCL(t, dir, "a.hcl", src)

			_, err := eleconf.ReadConfigFromDirectory(dir)
			if err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func commitTree(t *testing.T, files map[string]string, links map[string]string) *object.Tree {
	t.Helper()

	wfs := memfs.New()

	repo, err := git.Init(memory.NewStorage(), wfs)
	if err != nil {
		t.Fatal(err)
	}

	for name, content := range files {
		f, err := wfs.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		_, err = f.Write([]byte(content))
		if err != nil {
			t.Fatal(err)
		}

		err = f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	for name, target := range links {
		err := wfs.Symlink(target, name)
		if err != nil {
			t.Fatal(err)
		}
	}

	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	err = wt.AddWithOptions(&git.AddOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}

	hash, err := wt.Commit("test", &git.CommitOptions{
		Author: &object.Signature{Name: "test", When: time.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}

	commit, err := repo.CommitObject(hash)
	if err != nil {
		t.Fatal(err)
	}

	tree, err := commit.Tree()
	if err != nil {
		t.Fatal(err)
	}

	return tree
}

func TestGitTreeFS(t *testing.T) {
	tree := commitTree(t, map[string]string{
		"README.md":                     "not configuration",
		"config/schemas.hcl":            `metric "a" {}`,
		"config/tt-stage.env.hcl":       `flags = { "x" = true }`,
		"config/exemplars/a/one.json":   `{"uri":"core://exemplar/1","type":"core/article"}`,
		"config/exemplars/notjson.text": "ignored",
	}, nil)

	sub, err := fs.Sub(eleconf.NewGitTreeFS(tree), "config")
	if err != nil {
		t.Fatal(err)
	}

	got, err := eleconf.ReadTree(sub)
	if err != nil {
		t.Fatalf("read the tree: %v", err)
	}

	if len(got.Config.Metric) != 1 {
		t.Errorf("expected one metric, got %d", len(got.Config.Metric))
	}

	if ids := got.Config.EnvironmentIDs(); len(ids) != 1 || ids[0] != "tt-stage" {
		t.Errorf("expected the tt-stage environment, got %v", ids)
	}

	if len(got.Exemplars) != 1 || got.Exemplars[0].Lock.Name != "core://exemplar/1" {
		t.Errorf("expected one exemplar, got %+v", got.Exemplars)
	}
}

func TestGitTreeFS_RefusesSymlink(t *testing.T) {
	tree := commitTree(t,
		map[string]string{"real.hcl": `metric "a" {}`},
		map[string]string{"link.hcl": "real.hcl"})

	_, err := eleconf.ReadTree(eleconf.NewGitTreeFS(tree))
	if !errors.Is(err, eleconf.ErrSymlink) {
		t.Fatalf("expected ErrSymlink, got: %v", err)
	}
}

func TestGitTreeFS_SizeLimit(t *testing.T) {
	tree := commitTree(t, map[string]string{
		"a.hcl": `metric "a" {}` + strings.Repeat(" ", 100),
	}, nil)

	_, err := eleconf.ReadTree(eleconf.NewGitTreeFS(tree),
		eleconf.WithMaxFileSize(50))
	if !errors.Is(err, eleconf.ErrTreeLimit) {
		t.Fatalf("expected ErrTreeLimit, got: %v", err)
	}
}
