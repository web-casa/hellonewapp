package catalogcache

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.etcd.io/bbolt"
)

var (
	bucketApps = []byte("apps")
	bucketMeta = []byte("meta")
	keyMeta    = []byte("snapshot_meta")
)

// ErrEmptyCache is returned when no cached snapshot exists yet.
var ErrEmptyCache = errors.New("catalogcache: empty cache")

// SnapshotMeta records cache freshness and anti-rollback revision metadata.
type SnapshotMeta struct {
	SchemaVersion int       `json:"schema_version"`
	Revision      int64     `json:"revision"`
	ETag          string    `json:"etag,omitempty"`
	GeneratedAt   time.Time `json:"generated_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	Signed        bool      `json:"signed,omitempty"`
	Locale        string    `json:"locale,omitempty"`
	KeyID         string    `json:"key_id,omitempty"`
	PublicKey     string    `json:"public_key,omitempty"`
}

// TargetEntry identifies one supported OS/arch tuple for fast in-memory faceting.
type TargetEntry struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	SupportMode string `json:"support_mode"` // native | universal | neutral | emulated | unknown
}

// CachedApp is the lightweight offline summary stored in bbolt and indexed in RAM.
type CachedApp struct {
	Slug          string        `json:"slug"`
	Name          string        `json:"name"`
	Tagline       string        `json:"tagline"`
	AppType       string        `json:"app_type"`
	Categories    []string      `json:"categories"`
	Targets       []TargetEntry `json:"targets"`
	LatestVersion string        `json:"latest_version"`
	Security      string        `json:"security"`
	IconURL       string        `json:"icon_url,omitempty"`
}

// FilterQuery holds multi-architecture faceted search parameters.
type FilterQuery struct {
	Query      string
	OS         string
	Arch       string
	NativeOnly bool
	AppType    string
	Category   string
}

// Store persists catalog snapshots in pure-Go bbolt and keeps an in-memory slice
// for microsecond-level faceted filtering (selected via ADR 0003).
type Store struct {
	db    *bbolt.DB
	mu    sync.RWMutex
	meta  SnapshotMeta
	items []CachedApp
}

// Open initializes or loads a local bbolt catalog cache.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.reload(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) reload() error {
	var meta SnapshotMeta
	var items []CachedApp
	err := s.db.View(func(tx *bbolt.Tx) error {
		if bm := tx.Bucket(bucketMeta); bm != nil {
			if raw := bm.Get(keyMeta); len(raw) > 0 {
				if err := json.Unmarshal(raw, &meta); err != nil {
					return err
				}
			}
		}
		if ba := tx.Bucket(bucketApps); ba != nil {
			return ba.ForEach(func(_, v []byte) error {
				var a CachedApp
				if err := json.Unmarshal(v, &a); err != nil {
					return err
				}
				items = append(items, a)
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if meta.Signed {
		if _, _, err := s.LoadVerifiedSignedSnapshot(nil); err != nil {
			// Tampered signed snapshot on disk: fail closed (drop cached items, surface empty).
			s.mu.Lock()
			s.meta = SnapshotMeta{}
			s.items = nil
			s.mu.Unlock()
			return nil
		}
	}
	s.mu.Lock()
	s.meta = meta
	s.items = items
	s.mu.Unlock()
	return nil
}

// SaveSnapshot atomically replaces the last-known-good catalog snapshot,
// refusing revision regressions (anti-rollback guard).
func (s *Store) SaveSnapshot(meta SnapshotMeta, items []CachedApp) error {
	s.mu.RLock()
	currentRev := s.meta.Revision
	currentSigned := s.meta.Signed
	s.mu.RUnlock()
	if currentSigned && !meta.Signed {
		return nil
	}
	if meta.Revision < currentRev {
		return errors.New("catalogcache: refusing snapshot revision rollback")
	}

	err := s.db.Update(func(tx *bbolt.Tx) error {
		_ = tx.DeleteBucket(bucketApps)
		ba, err := tx.CreateBucket(bucketApps)
		if err != nil {
			return err
		}
		for _, a := range items {
			raw, err := json.Marshal(a)
			if err != nil {
				return err
			}
			if err := ba.Put([]byte(a.Slug), raw); err != nil {
				return err
			}
		}
		bm, err := tx.CreateBucketIfNotExists(bucketMeta)
		if err != nil {
			return err
		}
		mb, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		return bm.Put(keyMeta, mb)
	})
	if err != nil {
		return err
	}

	cp := make([]CachedApp, len(items))
	copy(cp, items)
	s.mu.Lock()
	s.meta = meta
	s.items = cp
	s.mu.Unlock()
	return nil
}

// Meta reports current snapshot metadata and whether the cache has expired.
func (s *Store) Meta() (SnapshotMeta, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.meta.Revision == 0 && len(s.items) == 0 {
		return SnapshotMeta{}, true, ErrEmptyCache
	}
	stale := !s.meta.ExpiresAt.IsZero() && time.Now().After(s.meta.ExpiresAt)
	return s.meta, stale, nil
}

// Filter executes zero-IO faceted filtering against the in-memory index.
func (s *Store) Filter(q FilterQuery) []CachedApp {
	s.mu.RLock()
	defer s.mu.RUnlock()
	needle := strings.TrimSpace(strings.ToLower(q.Query))
	out := make([]CachedApp, 0, len(s.items))
	for _, a := range s.items {
		if q.AppType != "" && a.AppType != q.AppType {
			continue
		}
		if q.Category != "" {
			hasCat := false
			for _, c := range a.Categories {
				if c == q.Category {
					hasCat = true
					break
				}
			}
			if !hasCat {
				continue
			}
		}
		if q.OS != "" || q.Arch != "" {
			matched := false
			for _, t := range a.Targets {
				if q.OS != "" && t.OS != q.OS {
					continue
				}
				if q.Arch != "" && t.Arch != q.Arch {
					continue
				}
				if q.NativeOnly && t.SupportMode != "native" && t.SupportMode != "universal" && t.SupportMode != "neutral" {
					continue
				}
				matched = true
				break
			}
			if !matched {
				continue
			}
		}
		if needle != "" {
			hay := strings.ToLower(a.Slug + " " + a.Name + " " + a.Tagline)
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}
