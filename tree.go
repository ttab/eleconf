package eleconf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
)

// Limits on what reading a configuration tree accepts. A tree comes from
// whoever can push to the configuration repository, so a reader bounds
// what it will hold in memory.
const (
	// DefaultMaxFiles is the most directory entries a read visits: the
	// root's and those under "exemplars".
	DefaultMaxFiles = 2000
	// DefaultMaxFileSize is the largest file a read accepts, in bytes.
	DefaultMaxFileSize int64 = 4 << 20
	// DefaultMaxTreeSize is the most bytes a read accepts in all.
	DefaultMaxTreeSize int64 = 64 << 20
)

// ErrSymlink is the cause of a read that met a symlink, or any entry that
// is neither a regular file nor a directory, such as a submodule.
var ErrSymlink = errors.New("symlinks and special files are not allowed in a configuration tree")

// ErrTreeLimit is the cause of a read that went over one of its limits.
var ErrTreeLimit = errors.New("configuration tree limit exceeded")

// TreeOption changes how a configuration tree is read.
type TreeOption func(l *treeLimits)

type treeLimits struct {
	maxFiles    int
	maxFileSize int64
	maxTreeSize int64
}

// WithMaxFiles sets the most directory entries a read visits, by default
// DefaultMaxFiles.
func WithMaxFiles(n int) TreeOption {
	return func(l *treeLimits) {
		l.maxFiles = n
	}
}

// WithMaxFileSize sets the largest file a read accepts, by default
// DefaultMaxFileSize.
func WithMaxFileSize(n int64) TreeOption {
	return func(l *treeLimits) {
		l.maxFileSize = n
	}
}

// WithMaxTreeSize sets the most bytes a read accepts in all, by default
// DefaultMaxTreeSize.
func WithMaxTreeSize(n int64) TreeOption {
	return func(l *treeLimits) {
		l.maxTreeSize = n
	}
}

// Tree is a configuration tree as read: the merged HCL, the lockfile and
// the exemplars. It holds no reference to where it was read from.
type Tree struct {
	Config *Config
	// Lockfile is nil when the tree has no schema.lock.json.
	Lockfile  *SchemaLockfile
	Exemplars []LoadedExemplar
}

// ReadTree reads a configuration tree from fsys: the .hcl files and
// schema.lock.json at its root, and the .json files under "exemplars". It
// never follows a symlink: one anywhere it looks fails the read with
// ErrSymlink, and so does any other entry that is not a regular file or a
// directory. Going over a limit fails it with ErrTreeLimit.
//
// fsys is typically NewGitTreeFS over a commit's tree, narrowed to the
// configuration's path with fs.Sub, or os.DirFS for a working copy.
func ReadTree(fsys fs.FS, opts ...TreeOption) (*Tree, error) {
	r := newTreeReader(fsys, opts)

	conf, err := r.readConfig()
	if err != nil {
		return nil, err
	}

	t := Tree{Config: conf}

	entry, err := r.stat(LockFileName)

	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		data, err := r.readFile(LockFileName, entry)
		if err != nil {
			return nil, err
		}

		lf, err := ParseLockFile(data)
		if err != nil {
			return nil, err
		}

		t.Lockfile = lf
	}

	exemplars, err := r.readExemplars()
	if err != nil {
		return nil, fmt.Errorf("load exemplars: %w", err)
	}

	t.Exemplars = exemplars

	return &t, nil
}

// LoadSchemas loads the tree's schema sets from src and checks them against
// the tree's lockfile, which must exist.
func (t *Tree) LoadSchemas(
	ctx context.Context, src SchemaSetSource,
) ([]LoadedSchema, error) {
	if t.Lockfile == nil {
		return nil, errors.New("missing lock file, run eleconf update")
	}

	return LoadSchemas(ctx, src, t.Config.SchemaSets, t.Lockfile, false)
}

type treeReader struct {
	fsys   fs.FS
	limits treeLimits
	files  int
	bytes  int64
}

func newTreeReader(fsys fs.FS, opts []TreeOption) *treeReader {
	r := treeReader{
		fsys: fsys,
		limits: treeLimits{
			maxFiles:    DefaultMaxFiles,
			maxFileSize: DefaultMaxFileSize,
			maxTreeSize: DefaultMaxTreeSize,
		},
	}

	for _, o := range opts {
		o(&r.limits)
	}

	return &r
}

// readDir lists a directory, refusing symlinks and special files and
// counting the entries against the file limit.
func (r *treeReader) readDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(r.fsys, name)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", name, err)
	}

	r.files += len(entries)
	if r.files > r.limits.maxFiles {
		return nil, fmt.Errorf("more than %d entries: %w",
			r.limits.maxFiles, ErrTreeLimit)
	}

	for _, e := range entries {
		err := checkEntryType(path.Join(name, e.Name()), e.Type())
		if err != nil {
			return nil, err
		}
	}

	return entries, nil
}

// stat finds one entry by listing its directory, so that the entry's own
// type is seen rather than what a symlink points to.
func (r *treeReader) stat(name string) (fs.DirEntry, error) {
	entries, err := fs.ReadDir(r.fsys, path.Dir(name))
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", path.Dir(name), err)
	}

	for _, e := range entries {
		if e.Name() != path.Base(name) {
			continue
		}

		err := checkEntryType(name, e.Type())
		if err != nil {
			return nil, err
		}

		return e, nil
	}

	return nil, fmt.Errorf("%q: %w", name, fs.ErrNotExist)
}

func checkEntryType(name string, mode fs.FileMode) error {
	if mode.IsDir() || mode.IsRegular() {
		return nil
	}

	return fmt.Errorf("%q: %w", name, ErrSymlink)
}

// readFile reads a file found by readDir or stat, within the size limits.
func (r *treeReader) readFile(name string, entry fs.DirEntry) (_ []byte, outErr error) {
	if !entry.Type().IsRegular() {
		return nil, fmt.Errorf("%q: %w", name, ErrSymlink)
	}

	info, err := entry.Info()
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}

	size := info.Size()

	if size > r.limits.maxFileSize {
		return nil, fmt.Errorf("%q is larger than %d bytes: %w",
			name, r.limits.maxFileSize, ErrTreeLimit)
	}

	if r.bytes+size > r.limits.maxTreeSize {
		return nil, fmt.Errorf("the tree is larger than %d bytes: %w",
			r.limits.maxTreeSize, ErrTreeLimit)
	}

	f, err := r.fsys.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", name, err)
	}

	defer func() {
		cErr := f.Close()
		if cErr != nil && outErr == nil {
			outErr = fmt.Errorf("close %q: %w", name, cErr)
		}
	}()

	// Read one byte past the limit, so that a file that grew since it
	// was listed is refused rather than truncated.
	data, err := io.ReadAll(io.LimitReader(f, r.limits.maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", name, err)
	}

	if int64(len(data)) > r.limits.maxFileSize {
		return nil, fmt.Errorf("%q is larger than %d bytes: %w",
			name, r.limits.maxFileSize, ErrTreeLimit)
	}

	r.bytes += int64(len(data))
	if r.bytes > r.limits.maxTreeSize {
		return nil, fmt.Errorf("the tree is larger than %d bytes: %w",
			r.limits.maxTreeSize, ErrTreeLimit)
	}

	return data, nil
}
