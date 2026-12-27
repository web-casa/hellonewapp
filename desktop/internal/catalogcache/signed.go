package catalogcache

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.etcd.io/bbolt"
)

var (
	keySignedRaw = []byte("snapshot_signed_raw")
	keySignedSig = []byte("snapshot_signed_sig")
	keySignedKey = []byte("snapshot_signed_pub")
	keySignedKID = []byte("snapshot_signed_kid")

	ErrInvalidSignature = errors.New("catalogcache: invalid Ed25519 snapshot signature")
	ErrKeyMismatch      = errors.New("catalogcache: snapshot public key does not match pinned key")
	ErrRollbackRejected = errors.New("catalogcache: refusing snapshot revision rollback or conflicting payload")
)

// SignedPayload mirrors api/openapi.yaml CatalogSnapshotPayload without importing internal/.
type SignedPayload struct {
	SchemaVersion int             `json:"schema_version"`
	Revision      int64           `json:"revision"`
	Locale        string          `json:"locale"`
	GeneratedAt   time.Time       `json:"generated_at"`
	ExpiresAt     time.Time       `json:"expires_at"`
	Taxonomies    json.RawMessage `json:"taxonomies"`
	Subjects      json.RawMessage `json:"subjects"`
	Apps          json.RawMessage `json:"apps"`
}

// VerifyAndSaveSignedSnapshot validates an Ed25519-signed catalog snapshot against
// trustedPub (or pins envelopePub on first use when trustedPub is nil and no key is
// pinned yet), enforces monotonic revision anti-rollback, and stores both the raw
// signed envelope and indexed summaries atomically in bbolt.
func (s *Store) VerifyAndSaveSignedSnapshot(
	rawPayload string,
	sigB64 string,
	envelopePubB64 string,
	trustedPub ed25519.PublicKey,
	keyID string,
	etag string,
	apps []CachedApp,
) (SignedPayload, error) {
	pub := trustedPub
	if len(pub) == 0 {
		decoded, err := base64.StdEncoding.DecodeString(envelopePubB64)
		if err != nil || len(decoded) != ed25519.PublicKeySize {
			return SignedPayload{}, fmt.Errorf("%w: malformed public key", ErrInvalidSignature)
		}
		pub = ed25519.PublicKey(decoded)
	}
	if len(pub) != ed25519.PublicKeySize {
		return SignedPayload{}, fmt.Errorf("%w: invalid trusted public key size", ErrInvalidSignature)
	}

	s.mu.RLock()
	currentRev := s.meta.Revision
	currentSigned := s.meta.Signed
	pinnedPubB64 := s.meta.PublicKey
	s.mu.RUnlock()

	if pinnedPubB64 != "" {
		pinnedBytes, err := base64.StdEncoding.DecodeString(pinnedPubB64)
		if err != nil || len(pinnedBytes) != ed25519.PublicKeySize {
			return SignedPayload{}, ErrKeyMismatch
		}
		if len(trustedPub) == 0 && !ed25519.PublicKey(pinnedBytes).Equal(pub) {
			return SignedPayload{}, ErrKeyMismatch
		}
	}

	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return SignedPayload{}, fmt.Errorf("%w: malformed signature", ErrInvalidSignature)
	}
	if !ed25519.Verify(pub, []byte(rawPayload), sig) {
		return SignedPayload{}, ErrInvalidSignature
	}

	var payload SignedPayload
	if err := json.Unmarshal([]byte(rawPayload), &payload); err != nil {
		return SignedPayload{}, fmt.Errorf("catalogcache: decode signed payload: %w", err)
	}
	if payload.SchemaVersion != 1 {
		return SignedPayload{}, fmt.Errorf("catalogcache: unsupported signed snapshot schema_version %d", payload.SchemaVersion)
	}
	// Only compare anti-rollback revisions against a previously signed snapshot so an
	// unsigned fallback cache timestamp never permanently rejects a valid signed snapshot.
	if currentSigned && payload.Revision < currentRev {
		return SignedPayload{}, fmt.Errorf("%w: got %d < current %d", ErrRollbackRejected, payload.Revision, currentRev)
	}

	pubB64 := base64.StdEncoding.EncodeToString(pub)
	meta := SnapshotMeta{
		SchemaVersion: payload.SchemaVersion,
		Revision:      payload.Revision,
		ETag:          etag,
		GeneratedAt:   payload.GeneratedAt,
		ExpiresAt:     payload.ExpiresAt,
		Signed:        true,
		Locale:        payload.Locale,
		KeyID:         keyID,
		PublicKey:     pubB64,
	}

	err = s.db.Update(func(tx *bbolt.Tx) error {
		if bm := tx.Bucket(bucketMeta); bm != nil && currentSigned && payload.Revision == currentRev {
			if prevRaw := bm.Get(keySignedRaw); len(prevRaw) > 0 && string(prevRaw) != rawPayload {
				return fmt.Errorf("%w: revision %d payload differs from stored copy", ErrRollbackRejected, payload.Revision)
			}
		}
		_ = tx.DeleteBucket(bucketApps)
		ba, err := tx.CreateBucket(bucketApps)
		if err != nil {
			return err
		}
		for _, a := range apps {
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
		if err := bm.Put(keyMeta, mb); err != nil {
			return err
		}
		if err := bm.Put(keySignedRaw, []byte(rawPayload)); err != nil {
			return err
		}
		if err := bm.Put(keySignedSig, []byte(sigB64)); err != nil {
			return err
		}
		if err := bm.Put(keySignedKey, []byte(pubB64)); err != nil {
			return err
		}
		return bm.Put(keySignedKID, []byte(keyID))
	})
	if err != nil {
		return SignedPayload{}, err
	}

	cp := make([]CachedApp, len(apps))
	copy(cp, apps)
	s.mu.Lock()
	s.meta = meta
	s.items = cp
	s.mu.Unlock()
	return payload, nil
}

// LoadVerifiedSignedSnapshot re-reads and cryptographically verifies the stored
// Ed25519 envelope on disk before trusting its payload.
func (s *Store) LoadVerifiedSignedSnapshot(trustedPub ed25519.PublicKey) (SignedPayload, SnapshotMeta, error) {
	var rawPayload, sigB64, pubB64, kid string
	var meta SnapshotMeta
	err := s.db.View(func(tx *bbolt.Tx) error {
		bm := tx.Bucket(bucketMeta)
		if bm == nil {
			return ErrEmptyCache
		}
		if mb := bm.Get(keyMeta); len(mb) > 0 {
			if err := json.Unmarshal(mb, &meta); err != nil {
				return err
			}
		}
		rawPayload = string(bm.Get(keySignedRaw))
		sigB64 = string(bm.Get(keySignedSig))
		pubB64 = string(bm.Get(keySignedKey))
		kid = string(bm.Get(keySignedKID))
		return nil
	})
	if err != nil {
		return SignedPayload{}, SnapshotMeta{}, err
	}
	if rawPayload == "" || sigB64 == "" {
		return SignedPayload{}, SnapshotMeta{}, ErrEmptyCache
	}
	pub := trustedPub
	if len(pub) == 0 {
		decoded, err := base64.StdEncoding.DecodeString(pubB64)
		if err != nil || len(decoded) != ed25519.PublicKeySize {
			return SignedPayload{}, SnapshotMeta{}, ErrInvalidSignature
		}
		pub = ed25519.PublicKey(decoded)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, []byte(rawPayload), sig) {
		return SignedPayload{}, SnapshotMeta{}, ErrInvalidSignature
	}
	var payload SignedPayload
	if err := json.Unmarshal([]byte(rawPayload), &payload); err != nil {
		return SignedPayload{}, SnapshotMeta{}, err
	}
	meta.Signed = true
	meta.KeyID = kid
	meta.PublicKey = pubB64
	return payload, meta, nil
}

// EnforceTrustedKey verifies any stored snapshot against a pinned Ed25519 key.
// If verification fails (or the cache contains tampered/untrusted signed data),
// it fails closed by wiping the in-memory index and metadata.
func (s *Store) EnforceTrustedKey(trustedPub ed25519.PublicKey) error {
	if len(trustedPub) == 0 {
		return nil
	}
	var hasSigned bool
	_ = s.db.View(func(tx *bbolt.Tx) error {
		bm := tx.Bucket(bucketMeta)
		if bm == nil {
			return nil
		}
		if len(bm.Get(keySignedRaw)) > 0 {
			hasSigned = true
			return nil
		}
		if mb := bm.Get(keyMeta); len(mb) > 0 {
			var m SnapshotMeta
			if json.Unmarshal(mb, &m) == nil && m.Signed {
				hasSigned = true
			}
		}
		return nil
	})
	if !hasSigned {
		return nil
	}
	if _, _, err := s.LoadVerifiedSignedSnapshot(trustedPub); err != nil {
		s.mu.Lock()
		s.meta = SnapshotMeta{}
		s.items = nil
		s.mu.Unlock()
		return err
	}
	return nil
}
