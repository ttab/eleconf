package eleconf

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsimple"
	"github.com/zclconf/go-cty/cty"
)

// Config is a configuration tree's HCL, merged across its files: the
// repository's configuration, and the environment's blocks. The tree holds
// only what installations share; a deployment's own values are its
// configuration, never the tree's.
type Config struct {
	Documents  []DocumentConfig
	SchemaSets []SchemaSet
	Metric     []MetricKind

	// Environment holds the environment blocks, merged across the
	// files: the content of the deployment's one environment.
	Environment EnvironmentBlocks
}

// fileBody is what one .hcl file may hold.
type fileBody struct {
	Documents  []DocumentConfig `hcl:"document,block"`
	SchemaSets []schemaSetBlock `hcl:"schema_set,block"`
	Metric     []MetricKind     `hcl:"metric,block"`

	Identity *identityBlock  `hcl:"environment,block"`
	Core     *CoreBlock      `hcl:"core,block"`
	Plugins  []PluginBlock   `hcl:"plugin,block"`
	Flags    map[string]bool `hcl:"flags,optional"`
	Units    []UnitBlock     `hcl:"unit,block"`
	Host     *hostBlock      `hcl:"host,block"`

	// Services was an environment's public service addresses. It is
	// decoded only so that a tree that still sets it fails with a
	// message saying what to change.
	Services cty.Value `hcl:"services,optional"`
}

// identityBlock is the "environment" block as written. Label is decoded
// only to refuse it with a message saying what to change.
type identityBlock struct {
	Name     string  `hcl:"name,optional"`
	Language string  `hcl:"language,optional"`
	Label    *string `hcl:"label,optional"`
}

// hostBlock is the "host" block as written. ObservabilityCollector is
// decoded only to refuse it with a message saying what to change.
type hostBlock struct {
	ObservabilityCollector *string   `hcl:"observability_collector,optional"`
	UIConfiguration        cty.Value `hcl:"ui_configuration,optional"`
}

// removedFromFormat says what to do about an environment attribute that is
// per-installation and has left the format.
const removedFromFormat = "the configuration directory holds only what " +
	"installations share, and %s is the deployment's configuration now: " +
	"remove it here, and set it %s"

// environmentBlocks answers the file's environment blocks, refusing what
// has left the format.
func (b *fileBody) environmentBlocks(file string) (EnvironmentBlocks, error) {
	if b.Services.Type() != cty.NilType && !b.Services.IsNull() {
		return EnvironmentBlocks{}, fmt.Errorf(
			"%s: \"services\" is no longer supported: "+removedFromFormat,
			file, "every service address",
			"in the newsroom client's deployment")
	}

	eb := EnvironmentBlocks{
		Core:    b.Core,
		Plugins: b.Plugins,
		Flags:   b.Flags,
		Units:   b.Units,
	}

	if b.Identity != nil {
		if b.Identity.Label != nil {
			return EnvironmentBlocks{}, fmt.Errorf(
				"%s: \"label\" in the environment block is no longer supported: "+
					removedFromFormat,
				file, "the label",
				"with elephant-environment's --environment-label")
		}

		eb.Identity = &IdentityBlock{
			Name:     b.Identity.Name,
			Language: b.Identity.Language,
		}
	}

	if b.Host != nil {
		if b.Host.ObservabilityCollector != nil {
			return EnvironmentBlocks{}, fmt.Errorf(
				"%s: \"observability_collector\" in the host block is no longer supported: "+
					removedFromFormat,
				file, "the observability collector",
				"in the newsroom client's deployment")
		}

		eb.Host = &HostBlock{UIConfiguration: b.Host.UIConfiguration}
	}

	return eb, nil
}

type DocumentConfig struct {
	Type              string             `hcl:"type,label"`
	MetaDocType       string             `hcl:"meta_doc,optional"`
	Statuses          []string           `hcl:"statuses,optional"`
	Workflow          *DocumentWorkflow  `hcl:"workflow,optional"`
	Attachments       []AttachmentConfig `hcl:"attachment,block"`
	BoundedCollection bool               `hcl:"bounded_collection,optional"`
	TimeExpressions   []TimeExpression   `hcl:"time_expression,block"`
	LabelExpressions  []LabelExpression  `hcl:"label_expression,block"`
	Variants          []string           `hcl:"variants,optional"`
}

type TimeExpression struct {
	// Expression is a newsdoc value extraction expression.
	Expression string `hcl:"expression" json:"expression"`
	// Layout is the time/date format to use when parsing. Optional,
	// defaults to RFC3339 or ISO 8601 for values annotated as dates.
	Layout string `hcl:"layout,optional" json:"layout,omitempty"`
	// Timezone is the timezone the time should be parsed in. Optional, most
	// timestamps should include timezone information, if they don't,
	// parsing will fall back to the default timezone that the repository
	// has been configured with.
	Timezone string `hcl:"timezone,optional" json:"timezone,omitempty"`
}

type LabelExpression struct {
	// Expression is a newsdoc value extraction expression.
	Expression string `hcl:"expression" json:"expression"`
	// Template is the template that turns the extracted values into a
	// label.
	Template string `hcl:"template" json:"template"`
}

type DocumentWorkflow struct {
	StepZero           string   `cty:"step_zero" json:"step_zero"`
	Checkpoint         string   `cty:"checkpoint" json:"checkpoint"`
	NegativeCheckpoint string   `cty:"negative_checkpoint" json:"negative_checkpoint"`
	Steps              []string `cty:"steps" json:"steps"`
}

// SchemaSet names a version and the schemas loaded at it: a name, a
// version and the schemas, which the hub holds as signed artifacts. Where
// the schemas are loaded from is up to the SchemaSetSource the caller
// supplies, never the configuration.
type SchemaSet struct {
	Name    string
	Version string
	Schemas []string
}

// schemaSetBlock is a schema_set block as written. It decodes the
// attributes that used to name where a set's schemas were fetched from
// only so that a tree still using them fails with a message saying what to
// change, rather than HCL's "Unsupported argument".
type schemaSetBlock struct {
	Name    string   `hcl:"name,label"`
	Version string   `hcl:"version"`
	Schemas []string `hcl:"schemas"`

	Repository  *string `hcl:"repository,optional"`
	URLTemplate *string `hcl:"url_template,optional"`
}

func (b schemaSetBlock) schemaSet(file string) (SchemaSet, error) {
	for _, removed := range []struct {
		attr string
		set  bool
	}{
		{"repository", b.Repository != nil},
		{"url_template", b.URLTemplate != nil},
	} {
		if !removed.set {
			continue
		}

		attr := removed.attr

		return SchemaSet{}, fmt.Errorf(
			"%s: schema_set %q: %q is no longer supported, schemas are "+
				"loaded from the hub only: remove %q, publish the set's "+
				"schemas on the hub at version %q if they are not, and run "+
				"\"eleconf update\" to refresh %s",
			file, b.Name, attr, attr, b.Version, LockFileName)
	}

	return SchemaSet{
		Name:    b.Name,
		Version: b.Version,
		Schemas: b.Schemas,
	}, nil
}

type AttachmentConfig struct {
	Name          string   `hcl:"name,label"`
	Required      bool     `hcl:"required"`
	MatchMimetype []string `hcl:"match_mimetype"`
}

type MetricKind struct {
	Kind        string            `hcl:"kind,label"`
	Aggregation MetricAggregation `hcl:"aggregation,optional"`
}

type MetricAggregation string

const (
	MetricAggregationReplace   MetricAggregation = "replace"
	MetricAggregationIncrement MetricAggregation = "increment"
)

// ParseDocumentType splits a document type string into its base type and
// optional variant. For "core/article#timeless" it returns
// ("core/article", "timeless"). For "core/article" it returns
// ("core/article", "").
func ParseDocumentType(docType string) (baseType, variant string) {
	base, v, _ := strings.Cut(docType, "#")

	return base, v
}

type SchemaLock struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

// LockFileName is the lockfile's name in a configuration tree.
const LockFileName = "schema.lock.json"

// removedEnvironmentFileSuffix ended the name of a file that held one
// environment's values, which has left the format. A file named so is
// refused rather than read as a shared one.
const removedEnvironmentFileSuffix = ".env.hcl"

func LockFilePath(dir string) string {
	return filepath.Join(dir, LockFileName)
}

// ReadConfigFromDirectory reads the configuration in a directory on disk.
// It reads it as ReadConfig does, symlinks refused.
func ReadConfigFromDirectory(path string, opts ...TreeOption) (*Config, error) {
	return ReadConfig(os.DirFS(path), opts...)
}

// ReadConfig reads and merges the .hcl files at the root of fsys. HCL is
// evaluated without variables or functions. Every file is shared: a block
// or attribute set in two files is an error, never a merge. A file named
// "<environment id>.env.hcl", an environment file of an older format, is
// refused with a message saying what to change. A symlink, a file over the
// size limit, or more entries than the file limit fail the read.
func ReadConfig(fsys fs.FS, opts ...TreeOption) (*Config, error) {
	r := newTreeReader(fsys, opts)

	return r.readConfig()
}

func (r *treeReader) readConfig() (*Config, error) {
	entries, err := r.readDir(".")
	if err != nil {
		return nil, err
	}

	var tutti Config

	env := newBlockMerger()

	for _, entry := range entries {
		name := entry.Name()

		if entry.IsDir() || !strings.HasSuffix(name, ".hcl") {
			continue
		}

		if strings.HasSuffix(name, removedEnvironmentFileSuffix) {
			return nil, fmt.Errorf(
				"%q: environment files (\"<environment id>%s\") are no longer "+
					"supported, the configuration directory holds only what "+
					"installations share: move its shared blocks into an "+
					"ordinary .hcl file, set its label, services and "+
					"observability_collector in the deployments' configuration "+
					"instead, and delete the file",
				name, removedEnvironmentFileSuffix)
		}

		data, err := r.readFile(name, entry)
		if err != nil {
			return nil, err
		}

		c, err := parseFile(name, data)
		if err != nil {
			return nil, fmt.Errorf("parse %q: %w", name, err)
		}

		blocks, err := c.environmentBlocks(name)
		if err != nil {
			return nil, err
		}

		err = env.add(name, blocks)
		if err != nil {
			return nil, err
		}

		for _, b := range c.SchemaSets {
			set, err := b.schemaSet(name)
			if err != nil {
				return nil, err
			}

			tutti.SchemaSets = append(tutti.SchemaSets, set)
		}
		tutti.Documents = append(tutti.Documents, c.Documents...)
		tutti.Metric = append(tutti.Metric, c.Metric...)
	}

	tutti.Environment = env.blocks

	// Settings that are not objects, and a plugin's settings set in two
	// places, are found when the content is built (EnvironmentContent),
	// so that the repository's half of a tree still reads.

	err = checkDocuments(tutti.Documents)
	if err != nil {
		return nil, err
	}

	return &tutti, nil
}

func checkDocuments(docs []DocumentConfig) error {
	seen := make(map[string]bool, len(docs))

	for _, doc := range docs {
		if seen[doc.Type] {
			return fmt.Errorf(
				"duplicate document type %q", doc.Type)
		}

		seen[doc.Type] = true
	}

	// Build a map of base type -> declared variants for validation.
	baseVariants := make(map[string]map[string]bool)

	for _, doc := range docs {
		_, variant := ParseDocumentType(doc.Type)
		if variant != "" {
			continue
		}

		if len(doc.Variants) > 0 {
			vs := make(map[string]bool, len(doc.Variants))
			for _, v := range doc.Variants {
				vs[v] = true
			}

			baseVariants[doc.Type] = vs
		}
	}

	for _, doc := range docs {
		base, variant := ParseDocumentType(doc.Type)
		if variant == "" {
			continue
		}

		if len(doc.Variants) > 0 {
			return fmt.Errorf(
				"variant document %q must not define variants",
				doc.Type)
		}

		if !seen[base] {
			return fmt.Errorf(
				"variant document %q: base type %q has not been defined",
				doc.Type, base)
		}

		declared := baseVariants[base]
		if !declared[variant] {
			return fmt.Errorf(
				"variant document %q: variant %q has not been declared for %q",
				doc.Type, variant, base)
		}
	}

	return nil
}

// parseFile decodes one file without an evaluation context, so that HCL
// variables and function calls are errors.
func parseFile(name string, data []byte) (*fileBody, error) {
	var c fileBody

	err := hclsimple.Decode(name, data, nil, &c)
	if err != nil {
		return nil, fmt.Errorf(
			"decode file: %w", err)
	}

	for _, m := range c.Metric {
		switch m.Aggregation {
		case "", MetricAggregationIncrement, MetricAggregationReplace:
		default:
			return nil, fmt.Errorf(
				"unknown %q metric aggregation %q",
				m.Kind,
				m.Aggregation)
		}
	}

	return &c, nil
}

type LoadedSchema struct {
	Lock SchemaLock
	Data []byte
}
