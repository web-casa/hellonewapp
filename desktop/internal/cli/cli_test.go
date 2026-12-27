package cli

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"
)

func TestCLISnapshotOfflinePlanDownloadAndReceipts(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	dlDir := filepath.Join(tmp, "downloads")
	appsDir := filepath.Join(tmp, "apps")

	var seed [ed25519.SeedSize]byte
	_, _ = rand.Read(seed[:])
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	// Build a small portable zip fixture.
	zipPath := filepath.Join(tmp, "rg.zip")
	zf, _ := os.Create(zipPath)
	zw := zip.NewWriter(zf)
	h := &zip.FileHeader{Name: "rg", Method: zip.Deflate}
	h.SetMode(0o755)
	w, _ := zw.CreateHeader(h)
	_, _ = w.Write([]byte("rg-binary-bytes"))
	_ = zw.Close()
	_ = zf.Close()
	zipBytes, _ := os.ReadFile(zipPath)
	zsum := sha256.Sum256(zipBytes)
	zipSHA := hex.EncodeToString(zsum[:])

	var serveTampered bool
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/catalog/snapshot":
			payloadObj := map[string]any{
				"schema_version": 1,
				"revision":       time.Now().UnixMilli(),
				"locale":         "en",
				"generated_at":   time.Now().UTC(),
				"expires_at":     time.Now().UTC().Add(24 * time.Hour),
				"taxonomies":     map[string]any{},
				"subjects":       []any{},
				"apps": []map[string]any{{
					"slug":            "ripgrep",
					"name":            "ripgrep",
					"tagline":         "Fast regex search",
					"app_type":        "cli",
					"categories":      []string{"cli"},
					"latest_version":  "16.0.0",
					"security_summary": map[string]any{"status": "verified_clean"},
					"supported_targets": []map[string]any{
						{"os_code": "linux", "arch_code": "aarch64", "target_code": "linux-aarch64-musl", "support_mode": "native"},
					},
				}},
			}
			pb, _ := json.Marshal(payloadObj)
			sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, pb))
			etag := `"snap-1"`
			if r.Header.Get("If-None-Match") == etag {
				w.Header().Set("ETag", etag)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			env := hellonewappsdk.SignedCatalogSnapshot{
				SchemaVersion: 1,
				KeyId:         "testkid",
				PublicKey:     pubB64,
				Algorithm:     "ed25519",
				PayloadJson:   string(pb),
				Signature:     sig,
				Etag:          etag,
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(env)
		case "/v1/install-plans":
			var req hellonewappsdk.InstallPlanRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.AppSlug == "quarantined-app" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"type":"https://hellonewapp.com/problems/asset_quarantined","title":"Blocked","status":409,"detail":"quarantined","code":"asset_quarantined"}`))
				return
			}
			ver := "16.0.0"
			sha := zipSHA
			plan := hellonewappsdk.InstallPlanResponse{
				Status:      hellonewappsdk.ExactMatch,
				AppSlug:     "ripgrep",
				RawVersion:  &ver,
				Explanation: "Exact match",
				ExpiresAt:   time.Now().Add(10 * time.Minute),
				SelectedAsset: &hellonewappsdk.AssetInfo{
					Id:                  uuid.New(),
					Filename:            "rg.zip",
					PackageFormat:       "portable_zip",
					SizeBytes:           int64(len(zipBytes)),
					Sha256:              &sha,
					OfficialDownloadUrl: ts.URL + "/dl/rg.zip",
					SignatureStatus:     "unsigned",
					SecurityStatus:      hellonewappsdk.AssetInfoSecurityStatusVerifiedClean,
					LifecycleStatus:     "active",
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(plan)
		case "/dl/rg.zip":
			if serveTampered {
				_, _ = w.Write([]byte("evil-tampered-bytes"))
				return
			}
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	baseArgs := []string{
		"--api", ts.URL,
		"--cache-dir", cacheDir,
		"--downloads-dir", dlDir,
		"--apps-dir", appsDir,
		"--snapshot-pubkey", pubB64,
		"--json",
	}

	execCLI := func(extra ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Run("hellonewapp", append(append([]string{}, baseArgs...), extra...), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	// 1. cache sync (200 -> synced, repeat -> not_modified)
	if code, out, errOut := execCLI("cache", "sync"); code != 0 || !strings.Contains(out, `"synced"`) {
		t.Fatalf("cache sync failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := execCLI("cache", "sync"); code != 0 || !strings.Contains(out, `"not_modified"`) {
		t.Fatalf("cache sync 304 failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 2. offline search uses verified snapshot
	if code, out, errOut := execCLI("search", "ripgrep", "--offline"); code != 0 || !strings.Contains(out, `"ripgrep"`) {
		t.Fatalf("search --offline failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 3. plan 200 and 409 exit codes
	if code, out, errOut := execCLI("plan", "ripgrep", "--os", "linux", "--arch", "aarch64"); code != 0 || !strings.Contains(out, `"exact_match"`) {
		t.Fatalf("plan 200 failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := execCLI("plan", "quarantined-app", "--os", "linux", "--arch", "aarch64"); code == 0 || !strings.Contains(out+errOut, "asset_quarantined") {
		t.Fatalf("plan 409 expected non-zero exit: code=%d out=%s err=%s", code, out, errOut)
	}

	// 4. tampered download fails and deletes .part
	serveTampered = true
	if code, _, errOut := execCLI("download", "ripgrep", "--os", "linux", "--arch", "aarch64", "--extract"); code == 0 || !strings.Contains(errOut, "SHA-256") {
		t.Fatalf("tampered download must fail: code=%d err=%s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "rg.zip.hellonewapp.part")); !os.IsNotExist(err) {
		t.Fatal(".hellonewapp.part must be deleted after tampered CLI download")
	}

	// 5. valid download --extract writes extracted_portable receipt
	serveTampered = false
	if code, out, errOut := execCLI("download", "ripgrep", "--os", "linux", "--arch", "aarch64", "--extract"); code != 0 || !strings.Contains(out, `"extracted_portable"`) {
		t.Fatalf("download --extract failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := execCLI("receipts", "list"); code != 0 || !strings.Contains(out, `"extracted_portable"`) {
		t.Fatalf("receipts list failed: code=%d out=%s err=%s", code, out, errOut)
	}
}

func TestCLIBundlePlanDownloadAndQuarantine(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	dlDir := filepath.Join(tmp, "downloads")
	appsDir := filepath.Join(tmp, "apps")

	zipPath := filepath.Join(tmp, "rg.zip")
	zf, _ := os.Create(zipPath)
	zw := zip.NewWriter(zf)
	h := &zip.FileHeader{Name: "rg", Method: zip.Deflate}
	h.SetMode(0o755)
	w, _ := zw.CreateHeader(h)
	_, _ = w.Write([]byte("rg-bundle-bytes"))
	_ = zw.Close()
	_ = zf.Close()
	zipBytes, _ := os.ReadFile(zipPath)
	zsum := sha256.Sum256(zipBytes)
	zipSHA := hex.EncodeToString(zsum[:])

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/install-plans":
			var req hellonewappsdk.InstallPlanRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.AppSlug == "quarantined-app" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"type":"https://hellonewapp.com/problems/asset_quarantined","title":"Blocked","status":409,"detail":"quarantined","code":"asset_quarantined"}`))
				return
			}
			ver := "16.0.0"
			sha := zipSHA
			plan := hellonewappsdk.InstallPlanResponse{
				Status:      hellonewappsdk.ExactMatch,
				AppSlug:     req.AppSlug,
				RawVersion:  &ver,
				Explanation: "Exact match",
				ExpiresAt:   time.Now().Add(10 * time.Minute),
				SelectedAsset: &hellonewappsdk.AssetInfo{
					Id:                  uuid.New(),
					Filename:            "rg.zip",
					PackageFormat:       "portable_zip",
					SizeBytes:           int64(len(zipBytes)),
					Sha256:              &sha,
					OfficialDownloadUrl: ts.URL + "/dl/rg.zip",
					SignatureStatus:     "unsigned",
					SecurityStatus:      hellonewappsdk.AssetInfoSecurityStatusVerifiedClean,
					LifecycleStatus:     "active",
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(plan)
		case "/dl/rg.zip":
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	goodBundle := filepath.Join(tmp, "good.json")
	_ = os.WriteFile(goodBundle, []byte(`{"schema_version":1,"name":"My Stack","created_at":"2026-12-27T00:00:00Z","target_hint":{"os":"linux","arch":"aarch64"},"apps":[{"slug":"ripgrep","name":"ripgrep"}]}`), 0o644)
	badBundle := filepath.Join(tmp, "bad.json")
	_ = os.WriteFile(badBundle, []byte(`{"schema_version":1,"name":"Mixed","created_at":"2026-12-27T00:00:00Z","apps":[{"slug":"ripgrep"},{"slug":"quarantined-app"}]}`), 0o644)

	execCLI := func(extra ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		args := append([]string{"--api", ts.URL, "--cache-dir", cacheDir, "--downloads-dir", dlDir, "--apps-dir", appsDir, "--json"}, extra...)
		code := Run("hna", args, &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	if code, out, errOut := execCLI("bundle", "plan", goodBundle); code != 0 || !strings.Contains(out, `"planned"`) {
		t.Fatalf("bundle plan failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := execCLI("bundle", "download", goodBundle, "--extract"); code != 0 || !strings.Contains(out, `"extracted_portable"`) {
		t.Fatalf("bundle download failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := execCLI("bundle", "plan", badBundle, "--os", "linux", "--arch", "aarch64"); code == 0 || !strings.Contains(out, "asset_quarantined") {
		t.Fatalf("bundle with quarantined app must fail closed: code=%d out=%s err=%s", code, out, errOut)
	}
}

func TestCLIDualBinaryNames(t *testing.T) {
	for _, name := range []string{"hellonewapp", "hna"} {
		var out, errBuf bytes.Buffer
		if code := Run(name, []string{"version"}, &out, &errBuf); code != 0 {
			t.Fatalf("%s version exited %d: %s", name, code, errBuf.String())
		}
		if !strings.HasPrefix(out.String(), name+" ") {
			t.Fatalf("expected version prefix %q, got %q", name+" ", out.String())
		}
		out.Reset()
		errBuf.Reset()
		if code := Run(name, []string{"--json", "version"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), `"binary": "`+name+`"`) {
			t.Fatalf("%s --json version unexpected: code=%d out=%s err=%s", name, code, out.String(), errBuf.String())
		}
	}
}

func TestSearchOfflineMalformedPubKeyFailsClosedAndInterspersedFlags(t *testing.T) {
	cacheDir := t.TempDir()
	var out, errBuf bytes.Buffer
	code := Run("hna", []string{"--cache-dir", cacheDir, "--snapshot-pubkey", "not-a-valid-key", "search", "--offline", "ripgrep"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit for malformed --snapshot-pubkey on search --offline, got out=%s", out.String())
	}

	// Interspersed flag order must still parse --os and --arch cleanly without ignoring them.
	out.Reset()
	errBuf.Reset()
	code = Run("hna", []string{"--cache-dir", cacheDir, "search", "--clean", "ripgrep", "--os", "linux", "--offline", "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected offline search with interspersed flags to succeed on empty cache, got code=%d err=%s", code, errBuf.String())
	}
}
