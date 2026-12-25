// Package person recognizes people by a secret that only they have.
// It is for local use only. See docs/scaling.md: a public release needs passkeys.
package person

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
)

var validName = regexp.MustCompile(`^[a-z0-9-]+$`)

// List knows which secret belongs to which person.
type List struct {
	names map[string]string // hash of the secret -> name
}

// Load reads the list from a file. A missing or damaged file is an error.
func Load(path string) (*List, error) {
	hashes, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("load people: %w", err)
	}

	names := make(map[string]string, len(hashes))
	for name, h := range hashes {
		if !validName.MatchString(name) || len(h) != hex.EncodedLen(sha256.Size) {
			return nil, fmt.Errorf("load people: bad entry for %q", name)
		}
		if other, used := names[h]; used {
			return nil, fmt.Errorf("load people: %q and %q have the same secret", name, other)
		}
		names[h] = name
	}
	return &List{names: names}, nil
}

// Identify returns the name of the person who has this secret, or false if nobody does.
func (l *List) Identify(secret string) (string, bool) {
	if secret == "" {
		return "", false
	}
	name, ok := l.names[hash(secret)]
	return name, ok
}

// Add saves a new person in the file. Only the hash of the secret is stored.
func Add(path, name, secret string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("add person: name %q must have only a-z, 0-9 and -", name)
	}
	if secret == "" {
		return errors.New("add person: secret is empty")
	}

	hashes, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		hashes = map[string]string{}
	} else if err != nil {
		return fmt.Errorf("add person: %w", err)
	}
	if _, exists := hashes[name]; exists {
		return fmt.Errorf("add person: %q already exists", name)
	}

	hashes[name] = hash(secret)
	data, err := json.MarshalIndent(hashes, "", "  ")
	if err != nil {
		return fmt.Errorf("add person: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("add person: %w", err)
	}
	return nil
}

// readFile returns name -> hash of the secret.
func readFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	hashes := map[string]string{}
	if err := json.Unmarshal(data, &hashes); err != nil {
		return nil, err
	}
	if hashes == nil {
		return nil, errors.New("file has no list of people")
	}
	return hashes, nil
}

// hash is enough here because our secrets are long and random. Passwords that people
// choose would need a slow hash, such as bcrypt.
func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
