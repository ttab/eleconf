package eleconf

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsimple"
)

// Config is a configuration tree's HCL, merged across its files: the
// repository's configuration, and the environments' blocks.
type Config struct {
	Documents  []DocumentConfig
	SchemaSets []SchemaSet
	Metric     []MetricKind

	// Environment holds the environment blocks of the ordinary .hcl
	// files, which every planned environment shares.
	Environment EnvironmentBlocks
	// EnvironmentFiles holds the blocks of each "<environment id>.env.hcl"
	// file by environment id. Only the environments named here that the
	// installation also holds are planned.
	EnvironmentFiles map[string]EnvironmentBlocks

	// environmentOrigin names the shared file each environment block
	// came from, for errors.
	environmentOrigin map[string]string
}

// EnvironmentIDs answers the ids of the environments the tree has a
// "<environment id>.env.hcl" file for, sorted.
func (c *Config) EnvironmentIDs() []string {
	ids := make([]string, 0, len(c.EnvironmentFiles))

	for id := range c.EnvironmentFiles {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	return ids
}

// fileBody is what one .hcl file may hold. The repository's blocks are only
// allowed in ordinary files.
type fileBody struct {
	Documents  []DocumentConfig `hcl:"document,block"`
	SchemaSets []SchemaSet      `hcl:"schema_set,block"`
	Metric     []MetricKind     `hcl:"metric,block"`

	Identity *IdentityBlock    `hcl:"environment,block"`
	Services map[string]string `hcl:"services,optional"`
	Core     *CoreBlock        `hcl:"core,block"`
	Plugins  []PluginBlock     `hcl:"plugin,block"`
	Flags    map[string]bool   `hcl:"flags,optional"`
	Units    []UnitBlock       `hcl:"unit,block"`
	Host     *HostBlock        `hcl:"host,block"`
}

func (b *fileBody) environmentBlocks() EnvironmentBlocks {
	return EnvironmentBlocks{
		Identity: b.Identity,
		Services: b.Services,
		Core:     b.Core,
		Plugins:  b.Plugins,
		Flags:    b.Flags,
		Units:    b.Units,
		Host:     b.Host,
	}
}

func (b *fileBody) hasRepositoryBlocks() bool {
	return len(b.Documents) > 0 || len(b.SchemaSets) > 0 || len(b.Metric) > 0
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

// SchemaSet names a version and the schemas loaded at it. Where the schemas
// are loaded from is up to the SchemaSetSource the caller supplies;
// URLTemplate and Repository are only read by AddressedSchemaSources.
type SchemaSet struct {
	Name        string   `hcl:"name,label"`
	Version     string   `hcl:"version"`
	URLTemplate string   `hcl:"url_template,optional"`
	Repository  string   `hcl:"repository,optional"`
	Schemas     []string `hcl:"schemas"`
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
	URL     string `json:"url,omitempty"`
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

// LockFileName is the lockfile's name in a configuration tree.
const LockFileName = "schema.lock.json"

// EnvironmentFileSuffix ends the name of a file that holds one
// environment's values: "<environment id>.env.hcl".
const EnvironmentFileSuffix = ".env.hcl"

func LockFilePath(dir string) string {
	return filepath.Join(dir, LockFileName)
}

// ReadConfigFromDirectory reads the configuration in a directory on disk.
// It reads it as ReadConfig does, symlinks refused.
func ReadConfigFromDirectory(path string, opts ...TreeOption) (*Config, error) {
	return ReadConfig(os.DirFS(path), opts...)
}

// ReadConfig reads and merges the .hcl files at the root of fsys. HCL is
// evaluated without variables or functions. A file named
// "<environment id>.env.hcl" holds that environment's values and may hold
// only environment blocks; every other .hcl file is shared. A symlink, a
// file over the size limit, or more entries than the file limit fail the
// read.
func ReadConfig(fsys fs.FS, opts ...TreeOption) (*Config, error) {
	r := newTreeReader(fsys, opts)

	return r.readConfig()
}

func (r *treeReader) readConfig() (*Config, error) {
	entries, err := r.readDir(".")
	if err != nil {
		return nil, err
	}

	tutti := Config{
		EnvironmentFiles: make(map[string]EnvironmentBlocks),
	}

	shared := newBlockMerger()

	for _, entry := range entries {
		name := entry.Name()

		if entry.IsDir() || !strings.HasSuffix(name, ".hcl") {
			continue
		}

		data, err := r.readFile(name, entry)
		if err != nil {
			return nil, err
		}

		c, err := parseFile(name, data)
		if err != nil {
			return nil, fmt.Errorf("parse %q: %w", name, err)
		}

		id, isEnvFile := strings.CutSuffix(name, EnvironmentFileSuffix)
		if isEnvFile {
			if id == "" {
				return nil, fmt.Errorf(
					"%q: an environment file is named \"<environment id>%s\"",
					name, EnvironmentFileSuffix)
			}

			if c.hasRepositoryBlocks() {
				return nil, fmt.Errorf(
					"%q: document, schema_set and metric blocks belong in a shared file, the repository is planned once",
					name)
			}

			own := newBlockMerger()

			err := own.add(name, c.environmentBlocks())
			if err != nil {
				return nil, err
			}

			tutti.EnvironmentFiles[id] = own.blocks

			continue
		}

		err = shared.add(name, c.environmentBlocks())
		if err != nil {
			return nil, err
		}

		tutti.SchemaSets = append(tutti.SchemaSets, c.SchemaSets...)
		tutti.Documents = append(tutti.Documents, c.Documents...)
		tutti.Metric = append(tutti.Metric, c.Metric...)
	}

	tutti.Environment = shared.blocks
	tutti.environmentOrigin = shared.origin

	// A block or attribute set both in a shared file and in an
	// environment's file, and settings that are not objects, are errors
	// of that environment alone: EnvironmentContent finds them when the
	// environment is planned, so that a mistake in one environment's file
	// does not block reading the tree for another deployment.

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

// LoadSchemaSet loads a schema set from the address its configuration
// names, with AddressedSchemaSources. It is for an operator's machine; a
// service supplies its own SchemaSetSource to LoadSchemas instead.
func LoadSchemaSet(
	ctx context.Context,
	set SchemaSet,
	lockfile *SchemaLockfile,
	init bool,
) ([]LoadedSchema, error) {
	return LoadSchemas(ctx, AddressedSchemaSources,
		[]SchemaSet{set}, lockfile, init)
}
