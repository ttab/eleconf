package eleconf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"time"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// NewGitTreeFS answers a read-only fs.FS over a git tree, such as a
// commit's, so that a configuration is read straight from the object store
// and never checked out to disk. Symlinks are listed with fs.ModeSymlink
// and submodules with fs.ModeIrregular, and opening either fails, so
// ReadTree refuses both. Narrow it to the configuration's path with fs.Sub.
//
// The FS is not safe for concurrent use: go-git caches subtrees in the
// tree without locking.
func NewGitTreeFS(tree *object.Tree) fs.FS {
	return &gitTreeFS{root: tree}
}

type gitTreeFS struct {
	root *object.Tree
}

var (
	_ fs.ReadDirFS  = &gitTreeFS{}
	_ fs.ReadFileFS = &gitTreeFS{}
)

func (g *gitTreeFS) dir(name string) (*object.Tree, error) {
	if name == "." {
		return g.root, nil
	}

	entry, err := g.root.FindEntry(name)
	if err != nil {
		return nil, fs.ErrNotExist
	}

	if entry.Mode != filemode.Dir {
		return nil, errors.New("not a directory")
	}

	t, err := g.root.Tree(name)
	if err != nil {
		return nil, fmt.Errorf("read tree: %w", err)
	}

	return t, nil
}

// ReadDir implements fs.ReadDirFS. Entries are in git's order, which is
// sorted by name.
func (g *gitTreeFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}

	t, err := g.dir(name)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}

	entries := make([]fs.DirEntry, 0, len(t.Entries))

	for _, e := range t.Entries {
		entries = append(entries, &gitEntry{tree: t, entry: e})
	}

	return entries, nil
}

// ReadFile implements fs.ReadFileFS.
func (g *gitTreeFS) ReadFile(name string) ([]byte, error) {
	f, err := g.Open(name)
	if err != nil {
		return nil, err
	}

	gf, ok := f.(*gitFile)
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}

	return bytes.Clone(gf.data), nil
}

// Open implements fs.FS.
func (g *gitTreeFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}

	if name == "." {
		return &gitDir{info: gitDirInfo(".")}, nil
	}

	entry, err := g.root.FindEntry(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}

	switch entry.Mode {
	case filemode.Dir:
		return &gitDir{info: gitDirInfo(path.Base(name))}, nil
	case filemode.Regular, filemode.Executable, filemode.Deprecated:
	default:
		return nil, &fs.PathError{Op: "open", Path: name, Err: ErrSymlink}
	}

	file, err := g.root.TreeEntryFile(entry)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}

	r, err := file.Reader()
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}

	data, err := io.ReadAll(r)

	cErr := r.Close()

	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}

	if cErr != nil {
		return nil, &fs.PathError{Op: "close", Path: name, Err: cErr}
	}

	return &gitFile{
		info: gitInfo{
			name: path.Base(name),
			size: int64(len(data)),
			mode: fileMode(entry.Mode),
		},
		data: data,
	}, nil
}

func fileMode(m filemode.FileMode) fs.FileMode {
	switch m {
	case filemode.Dir:
		return fs.ModeDir | 0o755
	case filemode.Regular, filemode.Deprecated:
		return 0o644
	case filemode.Executable:
		return 0o755
	case filemode.Symlink:
		return fs.ModeSymlink | 0o777
	default:
		return fs.ModeIrregular
	}
}

type gitEntry struct {
	tree  *object.Tree
	entry object.TreeEntry
}

func (e *gitEntry) Name() string      { return e.entry.Name }
func (e *gitEntry) IsDir() bool       { return e.entry.Mode == filemode.Dir }
func (e *gitEntry) Type() fs.FileMode { return fileMode(e.entry.Mode).Type() }

// Info answers the entry's size without reading the blob into memory, so
// that a size limit is checked before reading.
func (e *gitEntry) Info() (fs.FileInfo, error) {
	info := gitInfo{
		name: e.entry.Name,
		mode: fileMode(e.entry.Mode),
	}

	if e.entry.Mode.IsFile() {
		size, err := e.tree.Size(e.entry.Name)
		if err != nil {
			return nil, fmt.Errorf("size of %q: %w", e.entry.Name, err)
		}

		info.size = size
	}

	return info, nil
}

type gitInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func gitDirInfo(name string) gitInfo {
	return gitInfo{name: name, mode: fs.ModeDir | 0o755}
}

func (i gitInfo) Name() string       { return i.name }
func (i gitInfo) Size() int64        { return i.size }
func (i gitInfo) Mode() fs.FileMode  { return i.mode }
func (i gitInfo) ModTime() time.Time { return time.Time{} }
func (i gitInfo) IsDir() bool        { return i.mode.IsDir() }
func (i gitInfo) Sys() any           { return nil }

type gitFile struct {
	info   gitInfo
	data   []byte
	offset int
}

func (f *gitFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *gitFile) Close() error               { return nil }

func (f *gitFile) Read(p []byte) (int, error) {
	if f.offset >= len(f.data) {
		return 0, io.EOF
	}

	n := copy(p, f.data[f.offset:])
	f.offset += n

	return n, nil
}

type gitDir struct {
	info gitInfo
}

func (d *gitDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *gitDir) Close() error               { return nil }

func (d *gitDir) Read(_ []byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: errors.New("is a directory")}
}
