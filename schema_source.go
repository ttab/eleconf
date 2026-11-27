package eleconf

import (
	"context"
	"fmt"
)

// SchemaSource loads the schemas of one schema set at its version.
type SchemaSource interface {
	LoadSchema(ctx context.Context, name string) (LoadedSchema, error)
}

// SchemaSetSource opens the SchemaSource a schema set loads from. The
// caller supplies it, so that where schemas come from is the caller's
// decision and never the configuration's: a service reads them from the
// hub as signed artifacts with its own client, and eleconf on an
// operator's machine with NewHubSchemaSource and the operator's hub token.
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
		return nil, errMissingLockfile()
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
