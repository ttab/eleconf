package eleconf_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/ttab/eleconf"
)

func writeHCL(t *testing.T, dir, name, content string) {
	t.Helper()

	err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseDocumentType(t *testing.T) {
	tests := []struct {
		input       string
		wantBase    string
		wantVariant string
	}{
		{"core/article", "core/article", ""},
		{"core/article#timeless", "core/article", "timeless"},
		{"tt/print#special", "tt/print", "special"},
	}

	for _, tt := range tests {
		base, variant := eleconf.ParseDocumentType(tt.input)
		if base != tt.wantBase || variant != tt.wantVariant {
			t.Errorf("ParseDocumentType(%q) = (%q, %q), want (%q, %q)",
				tt.input, base, variant, tt.wantBase, tt.wantVariant)
		}
	}
}

func TestReadConfigFromDirectory_VariantOnVariant(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "test.hcl", `
document "core/article" {
  variants = ["timeless"]
  statuses = ["draft"]
}
document "core/article#timeless" {
  variants = ["bad"]
  statuses = ["draft"]
}
`)

	_, err := eleconf.ReadConfigFromDirectory(dir)
	if err == nil || !strings.Contains(err.Error(), "must not define variants") {
		t.Fatalf("expected variant-on-variant error, got: %v", err)
	}
}

func TestReadConfigFromDirectory_UndeclaredVariant(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "test.hcl", `
document "core/article" {
  statuses = ["draft"]
}
document "core/article#timeless" {
  statuses = ["draft"]
}
`)

	_, err := eleconf.ReadConfigFromDirectory(dir)
	if err == nil || !strings.Contains(err.Error(), "has not been declared") {
		t.Fatalf("expected undeclared variant error, got: %v", err)
	}
}

func TestReadConfigFromDirectory_MissingBaseType(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "test.hcl", `
document "core/article#timeless" {
  statuses = ["draft"]
}
`)

	_, err := eleconf.ReadConfigFromDirectory(dir)
	if err == nil || !strings.Contains(err.Error(), "base type") {
		t.Fatalf("expected missing base type error, got: %v", err)
	}
}

func TestReadConfigFromDirectory_ValidVariantConfig(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "test.hcl", `
document "core/article" {
  variants = ["timeless"]
  statuses = ["draft", "done", "usable"]
  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps = ["draft", "done"]
  }
}
document "core/article#timeless" {
  statuses = ["draft", "done"]
  workflow = {
    step_zero  = "draft"
    checkpoint = "done"
    negative_checkpoint = "cancelled"
    steps = ["draft", "done"]
  }
}
`)

	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	if len(conf.Documents) != 2 {
		t.Fatalf("expected 2 documents, got %d", len(conf.Documents))
	}
}

func TestReadConfigFromDirectory_Example(t *testing.T) {
	_, err := eleconf.ReadConfigFromDirectory(filepath.Join("examples", "tt"))
	if err != nil {
		t.Fatalf("read example configuration: %v", err)
	}
}

func TestReadTree_Example(t *testing.T) {
	tree, err := eleconf.ReadTree(os.DirFS(filepath.Join("examples", "tt")))
	if err != nil {
		t.Fatalf("read example tree: %v", err)
	}

	if tree.Lockfile == nil || len(tree.Config.SchemaSets) == 0 {
		t.Fatal("expected the example's lockfile and schema sets")
	}

	if len(tree.Config.EnvironmentIDs()) != 0 {
		t.Error("the repository example has no environments")
	}
}

func TestReadConfigFromDirectory_SchemaSetAddress(t *testing.T) {
	for _, attr := range []string{"repository", "url_template"} {
		t.Run(attr, func(t *testing.T) {
			dir := t.TempDir()
			writeHCL(t, dir, "schemas.hcl", `
schema_set "core" {
  version = "v1.0.0"
  `+attr+` = "https://example.com/schemas"
  schemas = ["core"]
}
`)

			_, err := eleconf.ReadConfigFromDirectory(dir)
			if err == nil {
				t.Fatalf("expected a schema set with %q to be refused", attr)
			}

			for _, want := range []string{
				`schemas.hcl`, `schema_set "core"`,
				`remove "` + attr + `"`, "hub", "eleconf update",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected the error to mention %q, got: %v",
						want, err)
				}
			}
		})
	}
}

func TestReadConfigFromDirectory_SchemaSet(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "schemas.hcl", `
schema_set "core" {
  version = "v1.0.0"
  schemas = ["core", "core-planning"]
}
`)

	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		t.Fatalf("read the configuration: %v", err)
	}

	want := []eleconf.SchemaSet{{
		Name:    "core",
		Version: "v1.0.0",
		Schemas: []string{"core", "core-planning"},
	}}

	if diff := cmp.Diff(want, conf.SchemaSets); diff != "" {
		t.Errorf("schema sets (-want +got):\n%s", diff)
	}
}
