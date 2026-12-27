package catalogcache

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

func TestSignedSnapshotVerifyRollbackAndTamper(t *testing.T) {
	var seed [ed25519.SeedSize]byte
	if _, err := rand.Read(seed[:]); err != nil {
		t.Fatal(err)
	}
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	var otherSeed [ed25519.SeedSize]byte
	_, _ = rand.Read(otherSeed[:])
	otherPriv := ed25519.NewKeyFromSeed(otherSeed[:])
	otherPub := otherPriv.Public().(ed25519.PublicKey)
	otherPubB64 := base64.StdEncoding.EncodeToString(otherPub)

	makeRaw := func(rev int64, tagline string) string {
		p := SignedPayload{
			SchemaVersion: 1,
			Revision:      rev,
			Locale:        "en",
			GeneratedAt:   time.UnixMilli(rev).UTC(),
			ExpiresAt:     time.UnixMilli(rev).UTC().Add(24 * time.Hour),
			Taxonomies:    json.RawMessage(`{}`),
			Subjects:      json.RawMessage(`[]`),
			Apps:          json.RawMessage(`[{"slug":"ripgrep","tagline":"` + tagline + `"}]`),
		}
		b, _ := json.Marshal(p)
		return string(b)
	}

	dbPath := filepath.Join(t.TempDir(), "catalog.bbolt")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	raw10 := makeRaw(1000, "rev10")
	sig10 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(raw10)))
	apps := []CachedApp{{Slug: "ripgrep", Name: "ripgrep", Tagline: "rev10", AppType: "cli", Security: "verified_clean"}}

	// 1. Tampered payload MUST fail verification.
	if _, err := st.VerifyAndSaveSignedSnapshot(raw10+" ", sig10, pubB64, pub, "kid1", `"e10"`, apps); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on tampered payload, got %v", err)
	}

	// 2. Signature from wrong key MUST fail verification.
	badSig := base64.StdEncoding.EncodeToString(ed25519.Sign(otherPriv, []byte(raw10)))
	if _, err := st.VerifyAndSaveSignedSnapshot(raw10, badSig, pubB64, pub, "kid1", `"e10"`, apps); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on wrong key, got %v", err)
	}

	// 3. Valid snapshot succeeds and pins key.
	if _, err := st.VerifyAndSaveSignedSnapshot(raw10, sig10, pubB64, nil, "kid1", `"e10"`, apps); err != nil {
		t.Fatalf("valid signed snapshot rejected: %v", err)
	}

	// 4. Key swap attempt (TOFU pinned key) MUST fail with ErrKeyMismatch.
	raw20 := makeRaw(2000, "rev20")
	sig20Other := base64.StdEncoding.EncodeToString(ed25519.Sign(otherPriv, []byte(raw20)))
	if _, err := st.VerifyAndSaveSignedSnapshot(raw20, sig20Other, otherPubB64, nil, "kid2", `"e20"`, apps); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("expected ErrKeyMismatch on key swap, got %v", err)
	}

	// 5. Rollback attempt (rev 500 < 1000) MUST fail with ErrRollbackRejected.
	raw5 := makeRaw(500, "rollback")
	sig5 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(raw5)))
	if _, err := st.VerifyAndSaveSignedSnapshot(raw5, sig5, pubB64, pub, "kid1", `"e5"`, apps); !errors.Is(err, ErrRollbackRejected) {
		t.Fatalf("expected ErrRollbackRejected, got %v", err)
	}

	// 6. Same revision with conflicting payload MUST fail with ErrRollbackRejected.
	raw10Conflict := makeRaw(1000, "conflict")
	sig10Conflict := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(raw10Conflict)))
	if _, err := st.VerifyAndSaveSignedSnapshot(raw10Conflict, sig10Conflict, pubB64, pub, "kid1", `"e10c"`, apps); !errors.Is(err, ErrRollbackRejected) {
		t.Fatalf("expected ErrRollbackRejected on conflicting same revision, got %v", err)
	}

	// 7. Tampering raw bytes directly inside bbolt on disk MUST fail reload & LoadVerifiedSignedSnapshot.
	if err := st.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(bucketMeta).Put(keySignedRaw, []byte(raw10Conflict))
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LoadVerifiedSignedSnapshot(pub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature after on-disk bbolt tamper, got %v", err)
	}
	_ = st.Close()

	st2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if got := st2.Filter(FilterQuery{}); len(got) != 0 {
		t.Fatalf("tampered on-disk signed snapshot must fail closed to empty, got %d items", len(got))
	}
}

func TestUnsignedFallbackDoesNotBlockSignedSnapshotAndEnforceTrustedKey(t *testing.T) {
	var seed [ed25519.SeedSize]byte
	_, _ = rand.Read(seed[:])
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	var wrongSeed [ed25519.SeedSize]byte
	_, _ = rand.Read(wrongSeed[:])
	wrongPub := ed25519.NewKeyFromSeed(wrongSeed[:]).Public().(ed25519.PublicKey)

	dbPath := filepath.Join(t.TempDir(), "catalog.bbolt")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Simulate an unsigned fallback snapshot using current UnixMilli timestamp.
	apps := []CachedApp{{Slug: "ripgrep", Name: "ripgrep", Tagline: "fallback", AppType: "cli", Security: "verified_clean"}}
	if err := st.SaveSnapshot(SnapshotMeta{
		SchemaVersion: 1,
		Revision:      time.Now().UnixMilli(),
		GeneratedAt:   time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
	}, apps); err != nil {
		t.Fatal(err)
	}

	// Signed snapshot with smaller monotonic revision must still succeed.
	p := SignedPayload{
		SchemaVersion: 1,
		Revision:      42,
		Locale:        "en",
		GeneratedAt:   time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(24 * time.Hour),
		Taxonomies:    json.RawMessage(`{}`),
		Subjects:      json.RawMessage(`[]`),
		Apps:          json.RawMessage(`[{"slug":"ripgrep","tagline":"signed"}]`),
	}
	rawBytes, _ := json.Marshal(p)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, rawBytes))
	if _, err := st.VerifyAndSaveSignedSnapshot(string(rawBytes), sig, pubB64, pub, "kid1", `"e42"`, apps); err != nil {
		t.Fatalf("unsigned fallback blocked valid signed snapshot: %v", err)
	}

	// Subsequent unsigned fallback must NOT overwrite the verified signed snapshot.
	if err := st.SaveSnapshot(SnapshotMeta{
		SchemaVersion: 1,
		Revision:      time.Now().UnixMilli() + 1000,
	}, []CachedApp{{Slug: "evil"}}); err != nil {
		t.Fatal(err)
	}
	if meta, _, err := st.Meta(); err != nil || !meta.Signed || meta.Revision != 42 {
		t.Fatalf("expected signed snapshot rev=42 to remain intact, got meta=%+v err=%v", meta, err)
	}

	// EnforceTrustedKey with a different key must fail closed and clear in-memory cache.
	if err := st.EnforceTrustedKey(wrongPub); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for wrong pinned key, got %v", err)
	}
	if got := st.Filter(FilterQuery{}); len(got) != 0 {
		t.Fatalf("expected empty cache after EnforceTrustedKey failure, got %d items", len(got))
	}
}
