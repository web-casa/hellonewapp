package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestFailClosedValidation(t *testing.T) {
	m, err := NewManager(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	dir := t.TempDir()
	// Missing digest
	if _, err := m.Enqueue(Request{URL: "https://example.com/a.zip", Filename: "a.zip", DestDir: dir}); !errors.Is(err, ErrMissingDigest) {
		t.Fatalf("expected ErrMissingDigest, got %v", err)
	}
	// Non-loopback HTTP blocked
	sha := sha256Hex([]byte("x"))
	if _, err := m.Enqueue(Request{URL: "http://example.com/a.zip", Filename: "a.zip", ExpectedSHA256: sha, DestDir: dir}); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected ErrBlockedURL for non-loopback http, got %v", err)
	}
	// Unsafe filename
	if _, err := m.Enqueue(Request{URL: "https://example.com/a.zip", Filename: "../evil.zip", ExpectedSHA256: sha, DestDir: dir}); !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("expected ErrInvalidFilename, got %v", err)
	}
}

func TestTamperedChecksumDeletesPartFile(t *testing.T) {
	goodData := bytes.Repeat([]byte("A"), 4096)
	badData := bytes.Repeat([]byte("B"), 4096)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(badData)
	}))
	defer ts.Close()

	dir := t.TempDir()
	m, err := NewManager(Options{AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	task, err := m.DownloadSync(context.Background(), Request{
		AppSlug:        "demo",
		Filename:       "demo.tar.gz",
		URL:            ts.URL + "/demo.tar.gz",
		ExpectedSHA256: sha256Hex(goodData),
		ExpectedSize:   int64(len(goodData)),
		DestDir:        dir,
	}, nil)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	if _, statErr := os.Stat(task.PartPath); !os.IsNotExist(statErr) {
		t.Fatalf(".hellonewapp.part file MUST be deleted on checksum mismatch")
	}
	if _, statErr := os.Stat(task.PartPath + ".meta"); !os.IsNotExist(statErr) {
		t.Fatalf(".hellonewapp.part.meta file MUST be deleted on checksum mismatch")
	}
	if _, statErr := os.Stat(task.DestPath); !os.IsNotExist(statErr) {
		t.Fatalf("destination file MUST NOT exist on checksum mismatch")
	}
}

func TestRangeResume206AndRestart200(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1024) // 16 KiB
	wantSHA := sha256Hex(payload)

	// 1. 206 Partial Content resume
	var sawRange atomic.Bool
	var firstCut atomic.Bool
	firstCut.Store(true)
	ts206 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"etag-1"`)
		if rng := r.Header.Get("Range"); rng != "" {
			sawRange.Store(true)
			offStr := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
			off, _ := strconv.Atoi(offStr)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[off:])
			return
		}
		if firstCut.CompareAndSwap(true, false) {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:4096])
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			// Simulate abrupt TCP disconnect mid-stream.
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			return
		}
		_, _ = w.Write(payload)
	}))
	defer ts206.Close()

	dir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "dl.bbolt")
	m, err := NewManager(Options{DBPath: dbPath, AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	req := Request{
		AppSlug:        "rg",
		Filename:       "rg.tar.gz",
		URL:            ts206.URL + "/rg.tar.gz",
		ExpectedSHA256: wantSHA,
		ExpectedSize:   int64(len(payload)),
		DestDir:        dir,
	}
	if _, err := m.DownloadSync(context.Background(), req, nil); err == nil {
		t.Fatal("expected mid-stream disconnect error on first attempt")
	}
	if _, err := os.Stat(filepath.Join(dir, "rg.tar.gz.hellonewapp.part")); err != nil {
		t.Fatalf("expected .part file preserved after disconnect: %v", err)
	}
	final, err := m.DownloadSync(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if !sawRange.Load() || final.State != StateCompleted || final.DownloadedBytes != int64(len(payload)) {
		t.Fatalf("unexpected resume result: sawRange=%v task=%+v", sawRange.Load(), final)
	}

	// 2. Server ignores Range and replies 200 OK -> must truncate and restart cleanly.
	ts200 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer ts200.Close()
	dir2 := t.TempDir()
	partPath := filepath.Join(dir2, "app.zip.hellonewapp.part")
	_ = os.WriteFile(partPath, []byte("stale-partial-bytes"), 0o600)
	_ = os.WriteFile(partPath+".meta", []byte(`{"url":"`+ts200.URL+`/app.zip","expected_sha256":"`+wantSHA+`","expected_size":`+strconv.Itoa(len(payload))+`}`), 0o600)

	t2, err := m.DownloadSync(context.Background(), Request{
		AppSlug:        "app",
		Filename:       "app.zip",
		URL:            ts200.URL + "/app.zip",
		ExpectedSHA256: wantSHA,
		ExpectedSize:   int64(len(payload)),
		DestDir:        dir2,
	}, nil)
	if err != nil || t2.State != StateCompleted {
		t.Fatalf("200 restart failed: task=%+v err=%v", t2, err)
	}
	gotBytes, _ := os.ReadFile(t2.DestPath)
	if !bytes.Equal(gotBytes, payload) {
		t.Fatal("200 restart corrupted output bytes")
	}
}

func TestPausePreservesAndCancelDeletesPart(t *testing.T) {
	payload := bytes.Repeat([]byte("P"), 8192)
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload[:1024])
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			_, _ = w.Write(payload[1024:])
		case <-r.Context().Done():
		}
	}))
	defer ts.Close()
	defer close(release)

	dir := t.TempDir()
	m, err := NewManager(Options{AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	task, err := m.Enqueue(Request{
		AppSlug:        "slow",
		Filename:       "slow.bin",
		URL:            ts.URL + "/slow.bin",
		ExpectedSHA256: sha256Hex(payload),
		ExpectedSize:   int64(len(payload)),
		DestDir:        dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	time.Sleep(40 * time.Millisecond)

	if err := m.Pause(task.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := m.Get(task.ID); cur.State == StatePaused {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cur, _ := m.Get(task.ID); cur.State != StatePaused {
		t.Fatalf("expected paused state, got %s", cur.State)
	}
	if _, err := os.Stat(task.PartPath); err != nil {
		t.Fatalf("Pause must preserve .part file: %v", err)
	}

	if err := m.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(task.PartPath); !os.IsNotExist(err) {
		t.Fatal("Cancel must delete .part file")
	}
	if _, err := os.Stat(task.PartPath + ".meta"); !os.IsNotExist(err) {
		t.Fatal("Cancel must delete .part.meta file")
	}
}

func TestQuarantinedRejectedAndCleanPartFilesSafe(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(Options{AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	_, err = m.Enqueue(Request{
		AppSlug:        "bad",
		Filename:       "bad.bin",
		URL:            "https://example.com/bad.bin",
		ExpectedSHA256: sha256Hex([]byte("x")),
		SecurityStatus: "quarantined",
		DestDir:        dir,
	})
	if !errors.Is(err, ErrQuarantinedAsset) {
		t.Fatalf("expected ErrQuarantinedAsset, got %v", err)
	}

	if err := CleanPartFiles(dir, "../../escape.bin"); !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("expected ErrInvalidFilename for traversal filename, got %v", err)
	}
	part := filepath.Join(dir, "safe.bin.hellonewapp.part")
	meta := part + ".meta"
	_ = os.WriteFile(part, []byte("p"), 0o600)
	_ = os.WriteFile(meta, []byte("m"), 0o600)
	if err := CleanPartFiles(dir, "safe.bin"); err != nil {
		t.Fatalf("CleanPartFiles valid failed: %v", err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal("expected .part deleted")
	}
	if _, err := os.Stat(meta); !os.IsNotExist(err) {
		t.Fatal("expected .part.meta deleted")
	}
}
