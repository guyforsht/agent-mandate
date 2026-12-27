package store

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

// Start opens the database of a program that starts. A new one knows no revokes, and no payments, so say it: if this is not the
// first start, the old file is missing and revoked mandates would work again, and the totals would start from zero.
func Start(path string) (*Store, error) {
	info, err := os.Stat(path)
	if err == nil && info.Size() == 0 {
		// SQLite would accept it as a new database, and nobody would know that the revokes are gone.
		return nil, fmt.Errorf("the database %s is empty, so its revokes are lost", path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("no database at %s: creating a new one, with no revokes, no payments and an empty log", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create database folder: %w", err)
	}
	return Open(path)
}
