package eleconf

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/ttab/newsdoc"
)

// ExemplarLock is a locked exemplar entry in the lockfile.
type ExemplarLock struct {
	DocType string `json:"doc_type"`
	Name    string `json:"name"`
	Hash    string `json:"hash"`
}

// LoadedExemplar is an exemplar document loaded from disk with its canonical
// form and hash.
type LoadedExemplar struct {
	Lock      ExemplarLock
	Document  newsdoc.Document
	Canonical []byte
}

// LoadExemplars recursively loads all .json files from the exemplars
// directory of a configuration directory on disk, symlinks refused. The
// document type is determined from the "type" field in each document, not
// from the directory structure.
func LoadExemplars(dir string, opts ...TreeOption) ([]LoadedExemplar, error) {
	return LoadExemplarsFS(os.DirFS(dir), opts...)
}

// LoadExemplarsFS loads the exemplars under "exemplars" in fsys, as
// LoadExemplars does.
func LoadExemplarsFS(fsys fs.FS, opts ...TreeOption) ([]LoadedExemplar, error) {
	return newTreeReader(fsys, opts).readExemplars()
}

const exemplarsDir = "exemplars"

func (r *treeReader) readExemplars() ([]LoadedExemplar, error) {
	entry, err := r.stat(exemplarsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	if !entry.IsDir() {
		return nil, fmt.Errorf("exemplars path is not a directory: %s",
			exemplarsDir)
	}

	var exemplars []LoadedExemplar

	err = r.walkExemplars(exemplarsDir, &exemplars)
	if err != nil {
		return nil, err
	}

	return exemplars, nil
}

func (r *treeReader) walkExemplars(dir string, out *[]LoadedExemplar) error {
	entries, err := r.readDir(dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		name := path.Join(dir, e.Name())

		if e.IsDir() {
			err := r.walkExemplars(name, out)
			if err != nil {
				return err
			}

			continue
		}

		if path.Ext(name) != ".json" {
			continue
		}

		relPath := strings.TrimPrefix(name, exemplarsDir+"/")

		data, err := r.readFile(name, e)
		if err != nil {
			return fmt.Errorf("load exemplar %q: %w", relPath, err)
		}

		ex, err := parseExemplar(data)
		if err != nil {
			return fmt.Errorf("load exemplar %q: %w", relPath, err)
		}

		*out = append(*out, ex)
	}

	return nil
}

func parseExemplar(data []byte) (LoadedExemplar, error) {
	var doc newsdoc.Document

	err := json.Unmarshal(data, &doc)
	if err != nil {
		return LoadedExemplar{}, fmt.Errorf("parse document: %w", err)
	}

	if doc.Type == "" {
		return LoadedExemplar{}, errors.New("document has no type field")
	}

	// Canonicalize by re-marshalling through encoding/json (sorts keys).
	canonical, err := json.Marshal(doc)
	if err != nil {
		return LoadedExemplar{}, fmt.Errorf("canonicalize document: %w", err)
	}

	h := sha256.Sum256(canonical)
	hash := "sha256:" + hex.EncodeToString(h[:])

	if doc.URI == "" {
		return LoadedExemplar{}, errors.New("document has no uri field")
	}

	return LoadedExemplar{
		Lock: ExemplarLock{
			DocType: doc.Type,
			Name:    doc.URI,
			Hash:    hash,
		},
		Document:  doc,
		Canonical: canonical,
	}, nil
}

// ExemplarLocks extracts the lock entries from loaded exemplars.
func ExemplarLocks(exemplars []LoadedExemplar) []ExemplarLock {
	locks := make([]ExemplarLock, len(exemplars))
	for i, ex := range exemplars {
		locks[i] = ex.Lock
	}

	return locks
}
