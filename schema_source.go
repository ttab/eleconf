package eleconf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/template"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/ttab/elephantine"
)

// SchemaSource loads the schemas of one schema set at its version.
type SchemaSource interface {
	LoadSchema(ctx context.Context, name string) (LoadedSchema, error)
}

// SchemaSetSource opens the SchemaSource a schema set loads from. The
// caller supplies it, so that where schemas come from is the caller's
// decision and never the configuration's: a service reads them from the
// hub as signed artifacts with its own client, and eleconf on an
// operator's machine may use AddressedSchemaSources.
//
// A loaded schema's Lock carries the set's version and the hex SHA-256 of
// its bytes, which LoadSchemas compares with the lockfile.
type SchemaSetSource interface {
	OpenSchemaSet(ctx context.Context, set SchemaSet) (SchemaSource, error)
}

// SchemaSetSourceFunc is a function that is a SchemaSetSource.
type SchemaSetSourceFunc func(ctx context.Context, set SchemaSet) (SchemaSource, error)

// OpenSchemaSet implements SchemaSetSource.
func (f SchemaSetSourceFunc) OpenSchemaSet(
	ctx context.Context, set SchemaSet,
) (SchemaSource, error) {
	return f(ctx, set)
}

// AddressedSchemaSources loads a schema set from the address its
// configuration names: url_template over HTTPS, or a clone of repository.
// It fetches whatever address the tree's author chose, so it is only for an
// operator's machine, never for a service planning a pushed commit.
var AddressedSchemaSources SchemaSetSource = SchemaSetSourceFunc(openAddressedSchemaSet)

func openAddressedSchemaSet(
	ctx context.Context, set SchemaSet,
) (SchemaSource, error) {
	switch {
	case strings.HasPrefix(set.URLTemplate, "https://"):
		s, err := NewHttpSchemaSource(
			ctx, set.URLTemplate, set.Version)
		if err != nil {
			return nil, fmt.Errorf("create HTTP source: %w", err)
		}

		return s, nil
	case set.Repository != "":
		s, err := NewGitSchemaSource(ctx, set.Repository, set.Version)
		if err != nil {
			return nil, fmt.Errorf("create git source: %w", err)
		}

		return s, nil
	default:
		return nil, errors.New("unknown schema source")
	}
}

// LoadSchemas loads every schema of the sets from src, in order, and checks
// each against the lockfile. With init set, as for refreshing the lockfile,
// schemas missing from the lockfile or at another version are accepted.
func LoadSchemas(
	ctx context.Context,
	src SchemaSetSource,
	sets []SchemaSet,
	lockfile *SchemaLockfile,
	init bool,
) ([]LoadedSchema, error) {
	if lockfile == nil && !init {
		return nil, errors.New("missing lock file, run eleconf update")
	}

	var list []LoadedSchema

	for _, set := range sets {
		source, err := src.OpenSchemaSet(ctx, set)
		if err != nil {
			return nil, fmt.Errorf("open schema set %q: %w", set.Name, err)
		}

		for _, name := range set.Schemas {
			schema, err := source.LoadSchema(ctx, name)
			if err != nil {
				return nil, fmt.Errorf("load schema %q: %w", name, err)
			}

			if lockfile != nil {
				err := lockfile.Check(name, schema, init)
				if err != nil {
					return nil, err
				}
			}

			list = append(list, schema)
		}
	}

	return list, nil
}

func NewHttpSchemaSource(
	cx context.Context,
	urlTemplate string, version string,
) (*HttpSchemaSource, error) {
	urlTpl, err := template.New("url").Parse(urlTemplate)
	if err != nil {
		return nil, fmt.Errorf("parse URL template: %w", err)
	}

	return &HttpSchemaSource{
		tpl:     urlTpl,
		version: version,
	}, nil
}

var _ SchemaSource = &HttpSchemaSource{}

type HttpSchemaSource struct {
	tpl     *template.Template
	version string
}

// LoadSchema implements SchemaSource.
func (h *HttpSchemaSource) LoadSchema(
	ctx context.Context, name string,
) (_ LoadedSchema, outErr error) {
	var buf bytes.Buffer

	lock := SchemaLock{
		Name:    name,
		Version: h.version,
	}

	err := h.tpl.Execute(&buf, lock)
	if err != nil {
		return LoadedSchema{}, fmt.Errorf(
			"execute URL template: %w", err)
	}

	lock.URL = buf.String()

	res, err := http.Get(lock.URL)
	if err != nil {
		return LoadedSchema{}, fmt.Errorf(
			"fetch %s: %w", lock.URL, err)
	}

	defer elephantine.Close("schema response body", res.Body, &outErr)

	buf.Reset()

	hash := sha256.New()

	w := io.MultiWriter(&buf, hash)

	_, err = io.Copy(w, res.Body)
	if err != nil {
		return LoadedSchema{}, fmt.Errorf(
			"download %s: %w", lock.URL, err)
	}

	lock.Hash = fmt.Sprintf("%x", hash.Sum(nil))

	schema := LoadedSchema{
		Lock: lock,
		Data: buf.Bytes(),
	}

	return schema, nil
}

func NewGitSchemaSource(
	ctx context.Context, origin string, version string,
) (*GitSchemaSource, error) {
	repo, err := git.CloneContext(
		ctx, memory.NewStorage(), nil,
		&git.CloneOptions{
			URL:           origin,
			ReferenceName: plumbing.ReferenceName(version),
			Depth:         1,
		})
	if err != nil {
		return nil, fmt.Errorf("clone repository: %w", err)
	}

	return &GitSchemaSource{
		repo:    repo,
		version: version,
	}, nil
}

var _ SchemaSource = &GitSchemaSource{}

type GitSchemaSource struct {
	repo    *git.Repository
	version string
}

// LoadSchema implements SchemaSource.
func (g *GitSchemaSource) LoadSchema(ctx context.Context, name string) (LoadedSchema, error) {
	var z LoadedSchema

	ref, err := g.repo.ResolveRevision(plumbing.Revision(g.version))
	if err != nil {
		return z, fmt.Errorf("get current head: %w", err)
	}

	commit, err := g.repo.CommitObject(*ref)
	if err != nil {
		return z, fmt.Errorf("get commit: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return z, fmt.Errorf("get commit tree: %w", err)
	}

	fileRef, err := tree.File(name + ".json")
	if err != nil {
		return z, fmt.Errorf("get file reference: %w", err)
	}

	file, err := fileRef.Reader()
	if err != nil {
		return z, fmt.Errorf("open file: %w", err)
	}

	hash := sha256.New()

	tee := io.TeeReader(file, hash)

	data, err := io.ReadAll(tee)
	if err != nil {
		return z, fmt.Errorf("read file: %w", err)
	}

	return LoadedSchema{
		Lock: SchemaLock{
			Name:    name,
			Hash:    fmt.Sprintf("%x", hash.Sum(nil)),
			Version: g.version,
		},
		Data: data,
	}, nil
}
