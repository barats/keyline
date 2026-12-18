package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Connection modes. 0.1 creates and opens direct profiles only.
const (
	ModeDirect   = "direct"
	ModeSentinel = "sentinel"
	ModeCluster  = "cluster"
)

// Secret reference schemes stored on a profile (ADR 0002).
const (
	// SecretRefStore points at the OS secret store: the account is the
	// profile id, the service is "keyline".
	SecretRefStore = "store:"
	// SecretRefFile marks the plaintext fallback: the password sits in
	// the profile's Password field in profiles.json, written at 0600.
	SecretRefFile = "file:"
)

// TLS options of a profile.
type TLS struct {
	Enabled            bool   `json:"enabled"`
	ServerName         string `json:"server_name"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
}

// Profile is one saved connection, per Tech_Design §3. Password is set only
// when SecretRef starts with SecretRefFile (the plaintext fallback).
type Profile struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Mode            string   `json:"mode"`
	Addrs           []string `json:"addrs"`
	Username        string   `json:"username"`
	DB              int      `json:"db"`
	TLS             TLS      `json:"tls"`
	SecretRef       string   `json:"secret_ref"`
	Password        string   `json:"password,omitempty"`
	CreatedAt       string   `json:"created_at"`
	LastConnectedAt string   `json:"last_connected_at"`
	LastError       string   `json:"last_error"`
}

// Document is the profiles.json file: version 1 holds a list of profiles.
type Document struct {
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

const documentVersion = 1

// ErrNotFound is returned when a profile with the given id does not exist.
var ErrNotFound = errors.New("store: profile not found")

// DefaultPath returns the profiles.json path per Tech_Design §10:
// ~/Library/Application Support/keyline on macOS, the XDG config dir on
// Linux, %APPDATA%\keyline on Windows.
func DefaultPath() (string, error) {
	return pathInAppDir("profiles.json")
}

// NewProfile returns an empty direct-mode profile with a fresh id and
// creation timestamp.
func NewProfile(name string) Profile {
	return Profile{
		ID:        NewID(),
		Name:      name,
		Mode:      ModeDirect,
		CreatedAt: Now(),
	}
}

// LoadDocument reads profiles.json. A missing file yields an empty
// version-1 document; a malformed one is an error the caller surfaces.
// The schema stays version 1 in v0.2, so a valid file is never rewritten
// on load; a newer version is refused instead of overwritten.
func LoadDocument(path string) (*Document, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Document{Version: documentVersion, Profiles: []Profile{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read profiles: %w", err)
	}
	var doc Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("store: parse %s: %w", path, err)
	}
	if doc.Version > documentVersion {
		return nil, fmt.Errorf("%w: %s has version %d, this build supports up to %d",
			ErrNewerVersion, path, doc.Version, documentVersion)
	}
	if doc.Version == 0 {
		doc.Version = documentVersion
	}
	if doc.Profiles == nil {
		doc.Profiles = []Profile{}
	}
	return &doc, nil
}

// SaveDocument writes profiles.json atomically at 0600: the plaintext
// fallback may carry a password (ADR 0002), so the file never opens to
// other users even when it holds references only.
func SaveDocument(path string, doc *Document) error {
	if doc.Version == 0 {
		doc.Version = documentVersion
	}
	if doc.Profiles == nil {
		doc.Profiles = []Profile{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode profiles: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Profile returns the profile with id.
func (d *Document) Profile(id string) (Profile, bool) {
	for _, p := range d.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// Upsert replaces the profile with the same id, or appends it.
func (d *Document) Upsert(p Profile) {
	for i := range d.Profiles {
		if d.Profiles[i].ID == p.ID {
			d.Profiles[i] = p
			return
		}
	}
	d.Profiles = append(d.Profiles, p)
}

// Remove deletes the profile with id; it reports ErrNotFound when absent.
func (d *Document) Remove(id string) error {
	for i := range d.Profiles {
		if d.Profiles[i].ID == id {
			d.Profiles = append(d.Profiles[:i], d.Profiles[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

// Now returns the timestamp format used in profile fields.
func Now() string { return time.Now().UTC().Format(time.RFC3339) }

// NewID returns a random RFC 4122 version 4 UUID. Kept dependency-free.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("store: entropy unavailable: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func pathInAppDir(name string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("store: resolve config dir: %w", err)
	}
	return filepath.Join(base, "keyline", name), nil
}
