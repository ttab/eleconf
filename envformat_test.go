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

	if !conf.HasEnvironment() {
		t.Fatal("expected the example's environment blocks")
	}

	c, err := conf.EnvironmentContent()
	if err != nil {
		t.Fatalf("build the content: %v", err)
	}

	if c.GetIdentity().GetName() != "TT" || c.GetIdentity().GetLanguage() != "sv-se" {
		t.Errorf("unexpected identity %v", c.GetIdentity())
	}

	if c.GetCore().GetVersion() != "v1.4.0" {
		t.Errorf("unexpected core %v", c.GetCore())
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
}

func TestEnvironmentFormat_Errors(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"two files": {
			files: map[string]string{
				"a.hcl": `flags = { "a" = true }`,
				"b.hcl": `flags = { "b" = true }`,
			},
			want: `flags is set both in "a.hcl" and in "b.hcl"`,
		},
		"a plugin in two files": {
			files: map[string]string{
				"a.hcl": `plugin "se.a" { version = "v1.0.0" }`,
				"b.hcl": `plugin "se.a" { version = "v1.0.1" }`,
			},
			want: `plugin "se.a" is set both in "a.hcl" and in "b.hcl"`,
		},
		"settings not an object": {
			files: map[string]string{
				"chrome.hcl": `plugin "se.a" { settings = "text" }`,
			},
			want: "must be an object",
		},
		"settings twice": {
			files: map[string]string{
				"shared.hcl": `plugin "se.a" { settings = { a = 1 } }`,
				"units.hcl": `unit "core://unit/x" {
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

// TestEnvironmentFormat_Removed checks that what left the format fails to
// read, saying what to change, rather than being ignored or failing with
// HCL's "Unsupported argument".
func TestEnvironmentFormat_Removed(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"an environment file": {
			files: map[string]string{
				"chrome.hcl":       `flags = { "a" = true }`,
				"tt-stage.env.hcl": `environment { name = "TT" }`,
			},
			want: []string{
				`"tt-stage.env.hcl"`, "no longer supported",
				"ordinary .hcl file", "delete the file",
			},
		},
		"services": {
			files: map[string]string{
				"chrome.hcl": `services = { repository = "https://repository.example" }`,
			},
			want: []string{
				`chrome.hcl: "services" is no longer supported`,
				"remove it here",
				"newsroom client's deployment",
			},
		},
		"the label": {
			files: map[string]string{
				"chrome.hcl": `environment {
  name  = "TT"
  label = "stage"
}`,
			},
			want: []string{
				`"label" in the environment block is no longer supported`,
				"--environment-label",
			},
		},
		"the observability collector": {
			files: map[string]string{
				"chrome.hcl": `host {
  observability_collector = "https://faro.example/collect"
}`,
			},
			want: []string{
				`"observability_collector" in the host block is no longer supported`,
				"newsroom client's deployment",
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()

			for f, src := range tc.files {
				writeHCL(t, dir, f, src)
			}

			_, err := eleconf.ReadConfigFromDirectory(dir)
			if err == nil {
				t.Fatal("expected the read to fail")
			}

			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected the error to contain %q, got: %v",
						want, err)
				}
			}
		})
	}
}

// readAndBuild reads a tree and builds the environment's content, which is
// where a plugin's settings are checked.
func readAndBuild(dir string) error {
	conf, err := eleconf.ReadConfigFromDirectory(dir)
	if err != nil {
		return err
	}

	_, err = conf.EnvironmentContent()

	return err
}

func TestEnvironmentFormat_ExactNumbers(t *testing.T) {
	dir := t.TempDir()
	writeHCL(t, dir, "chrome.hcl", `plugin "se.a" {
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

	c, err := conf.EnvironmentContent()
	if err != nil {
		t.Fatal(err)
	}

	want := `{"big":1e400,"id":12345678901234567891,"ratio":0.25}`
	if got := c.GetSettings()["se.a"]; got != want {
		t.Errorf("expected %s, got %s", want, got)
	}
}
