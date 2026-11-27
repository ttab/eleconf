package eleconf_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
)

func TestEnvironmentExample(t *testing.T) {
	conf, err := eleconf.ReadConfigFromDirectory(
		filepath.Join("examples", "environment"))
	if err != nil {
		t.Fatalf("read the example: %v", err)
	}

	ids := conf.EnvironmentIDs()
	if strings.Join(ids, ",") != "tt-prod,tt-stage" {
		t.Fatalf("unexpected environments %v", ids)
	}

	c, err := conf.EnvironmentContent("tt-stage")
	if err != nil {
		t.Fatalf("build the content: %v", err)
	}

	if c.GetIdentity().GetLabel() != "stage" {
		t.Errorf("expected the stage label, got %q", c.GetIdentity().GetLabel())
	}

	if got := c.GetSettings()["se.tt.print"]; got != `{"default_layout":"broadsheet"}` {
		t.Errorf("unexpected print settings %q", got)
	}

	if got := c.GetSettings()["core.editor"]; got != `{"spellcheck":true}` {
		t.Errorf("unexpected editor settings %q", got)
	}

	if got := c.GetHost().GetUiConfiguration(); got != `{"theme":"tt"}` {
		t.Errorf("unexpected UI configuration %q", got)
	}

	if len(c.GetPlugins()) != 2 || c.GetPlugins()[0].GetId() != "core.editor" {
		t.Errorf("unexpected plugins %v", c.GetPlugins())
	}

	if len(c.GetTargets()) != 1 {
		t.Fatalf("expected one unit target, got %d", len(c.GetTargets()))
	}

	unit := c.GetTargets()[0]

	if unit.GetKind() != environmentv1.TargetKind_TARGET_KIND_UNIT ||
		unit.GetSubject() != "core://unit/sport" ||
		unit.GetPreferredHandlers()[0].GetPluginId() != "se.tt.print" ||
		!unit.GetFlags()["live-scores"] {
		t.Errorf("unexpected unit target %v", unit)
	}

	prod, err := conf.EnvironmentContent("tt-prod")
	if err != nil {
		t.Fatalf("build the prod content: %v", err)
	}

	if prod.GetServices()["repository"] == c.GetServices()["repository"] {
		t.Error("stage and prod share a repository address")
	}
}

func TestEnvironmentFormat_Errors(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"shared and own": {
			files: map[string]string{
				"shared.hcl":      `flags = { "a" = true }`,
				"stage.env.hcl":   `flags = { "b" = true }`,
				"unrelated.hcl":   `metric "m" {}`,
				"prod.env.hcl":    `services = {}`,
				"another.env.hcl": `core { version = "v1.0.0" }`,
			},
			want: `flags is set both in "shared.hcl" and in "stage.env.hcl"`,
		},
		"two shared files": {
			files: map[string]string{
				"a.hcl": `plugin "se.a" { version = "v1.0.0" }`,
				"b.hcl": `plugin "se.a" { version = "v1.0.1" }`,
			},
			want: `plugin "se.a" is set both in "a.hcl" and in "b.hcl"`,
		},
		"repository block in an environment file": {
			files: map[string]string{
				"stage.env.hcl": `metric "m" {}`,
			},
			want: "belong in a shared file",
		},
		"settings not an object": {
			files: map[string]string{
				"stage.env.hcl": `plugin "se.a" { settings = "text" }`,
			},
			want: "must be an object",
		},
		"settings twice": {
			files: map[string]string{
				"shared.hcl": `plugin "se.a" { settings = { a = 1 } }`,
				"stage.env.hcl": `unit "core://unit/x" {
  plugin "se.a" {
    version  = "v1.0.0"
    settings = { b = 2 }
  }
}`,
			},
			want: `settings for plugin "se.a" are set both in`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()

			for f, src := range tc.files {
				writeHCL(t, dir, f, src)
			}

			err := readAndBuild(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected an error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

// readAndBuild reads a tree and builds every environment's content, which
// is where an environment's own errors are found.
func readAndBuild(dir string) error {
	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		return err
	}

	for _, id := range conf.EnvironmentIDs() {
		_, err := conf.EnvironmentContent(id)
		if err != nil {
			return err
		}
	}

	return nil
}

func TestEnvironmentFormat_OtherEnvironmentErrorDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "shared.hcl", `flags = { "a" = true }
metric "m" {}`)
	writeHCL(t, dir, "stage.env.hcl", `services = { repository = "https://stage.example" }`)
	// A mistake in production's file: flags are already shared.
	writeHCL(t, dir, "prod.env.hcl", `flags = { "b" = true }`)

	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		t.Fatalf("a mistake in another environment's file blocked the read: %v", err)
	}

	_, err = conf.EnvironmentContent("stage")
	if err != nil {
		t.Fatalf("build stage: %v", err)
	}

	_, err = conf.EnvironmentContent("prod")
	if err == nil {
		t.Fatal("expected prod's duplicate to be an error when it is built")
	}
}

func TestEnvironmentFormat_ExactNumbers(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "stage.env.hcl", `plugin "se.a" {
  version  = "v1.0.0"
  settings = {
    id    = 12345678901234567891
    big   = 1e400
    ratio = 0.25
  }
}`)

	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}

	c, err := conf.EnvironmentContent("stage")
	if err != nil {
		t.Fatal(err)
	}

	want := `{"big":1e400,"id":12345678901234567891,"ratio":0.25}`
	if got := c.GetSettings()["se.a"]; got != want {
		t.Errorf("expected %s, got %s", want, got)
	}
}

func TestEnvironmentFormat_OtherEnvironmentFilesSkipped(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "stage.env.hcl", `services = { repository = "https://stage.example" }`)
	writeHCL(t, dir, "prod.env.hcl", `services = { repository = "https://prod.example" }`)

	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}

	c, err := conf.EnvironmentContent("stage")
	if err != nil {
		t.Fatal(err)
	}

	if c.GetServices()["repository"] != "https://stage.example" {
		t.Fatalf("got the wrong environment's services: %v", c.GetServices())
	}

	_, err = conf.EnvironmentContent("dev")
	if err == nil {
		t.Fatal("expected an error for an environment without a file")
	}
}
