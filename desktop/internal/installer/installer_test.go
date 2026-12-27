package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func fileSHA(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestExtractPortableZipAndTarGzAndReceipts(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	appsDir := filepath.Join(tmp, "apps")
	store, err := OpenStore(filepath.Join(tmp, "receipts.bbolt"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Clean zip
	zipPath := filepath.Join(tmp, "rg.zip")
	zf, _ := os.Create(zipPath)
	zw := zip.NewWriter(zf)
	hdr := &zip.FileHeader{Name: "bin/rg", Method: zip.Deflate}
	hdr.SetMode(0o755)
	w, _ := zw.CreateHeader(hdr)
	_, _ = w.Write([]byte("fake-portable-bin"))
	_ = zw.Close()
	_ = zf.Close()

	sha := fileSHA(t, zipPath)
	rec, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "ripgrep", AppName: "ripgrep", Version: "16.0.0",
		OS: "linux", Arch: "aarch64", PackageFormat: "portable_zip",
		Filename: "rg.zip", ArchivePath: zipPath, ExpectedSHA256: sha,
		AppsDir: appsDir, SecurityStatus: "verified_clean",
	})
	if err != nil {
		t.Fatalf("ExtractPortable zip: %v", err)
	}
	if rec.Kind != KindExtractedPortable || rec.ExtractedFiles != 1 {
		t.Fatalf("unexpected receipt: %+v", rec)
	}
	if got, err := os.ReadFile(filepath.Join(rec.InstallDir, "bin", "rg")); err != nil || string(got) != "fake-portable-bin" {
		t.Fatalf("extracted file missing or wrong: %v %q", err, string(got))
	}

	// Clean tar.gz
	tgPath := filepath.Join(tmp, "fd.tar.gz")
	tf, _ := os.Create(tgPath)
	gw := gzip.NewWriter(tf)
	tw := tar.NewWriter(gw)
	body := []byte("fake-fd-bin")
	_ = tw.WriteHeader(&tar.Header{Name: "fd", Size: int64(len(body)), Mode: 0o755, Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gw.Close()
	_ = tf.Close()
	if _, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "fd-find", AppName: "fd", Version: "10.5.2",
		OS: "linux", Arch: "aarch64", PackageFormat: "tar_gz",
		Filename: "fd.tar.gz", ArchivePath: tgPath, ExpectedSHA256: fileSHA(t, tgPath),
		AppsDir: appsDir, SecurityStatus: "verified_clean",
	}); err != nil {
		t.Fatalf("ExtractPortable tar.gz: %v", err)
	}

	// TOCTOU tamper before extraction MUST fail closed.
	_ = os.WriteFile(zipPath, []byte("tampered"), 0o600)
	if _, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "ripgrep", Version: "16.0.1", PackageFormat: "portable_zip",
		Filename: "rg.zip", ArchivePath: zipPath, ExpectedSHA256: sha, AppsDir: appsDir,
	}); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch on TOCTOU tamper, got %v", err)
	}
	if len(store.List()) != 2 {
		t.Fatalf("expected 2 receipts persisted, got %d", len(store.List()))
	}
}

func TestExtractRejectsZipSlipAndSymlinkEscapeAndLeavesNoStaging(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	appsDir := filepath.Join(tmp, "apps")
	store, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}

	slipZip := filepath.Join(tmp, "slip.zip")
	f, _ := os.Create(slipZip)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../../evil.txt")
	_, _ = w.Write([]byte("boom"))
	_ = zw.Close()
	_ = f.Close()
	if _, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "badzip", Version: "1.0.0", PackageFormat: "portable_zip",
		Filename: "slip.zip", ArchivePath: slipZip, ExpectedSHA256: fileSHA(t, slipZip), AppsDir: appsDir,
	}); !errors.Is(err, ErrArchivePath) {
		t.Fatalf("expected ErrArchivePath for zip slip, got %v", err)
	}

	escTar := filepath.Join(tmp, "esc.tar.gz")
	tf, _ := os.Create(escTar)
	gw := gzip.NewWriter(tf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "sub/link", Typeflag: tar.TypeSymlink, Linkname: "../../../etc/passwd"})
	_ = tw.Close()
	_ = gw.Close()
	_ = tf.Close()
	if _, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "badtar", Version: "1.0.0", PackageFormat: "tar_gz",
		Filename: "esc.tar.gz", ArchivePath: escTar, ExpectedSHA256: fileSHA(t, escTar), AppsDir: appsDir,
	}); !errors.Is(err, ErrArchivePath) {
		t.Fatalf("expected ErrArchivePath for tar symlink escape, got %v", err)
	}

	// Ensure zero leftover .staging-* directories.
	for _, slug := range []string{"badzip", "badtar"} {
		entries, _ := os.ReadDir(filepath.Join(appsDir, slug))
		if len(entries) != 0 {
			t.Fatalf("expected zero staging residue for %s, got %v", slug, entries)
		}
	}
}

func TestSystemInstallerWritesDownloadedVerifiedOnly(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	debPath := filepath.Join(tmp, "app.deb")
	_ = os.WriteFile(debPath, []byte("deb-bytes"), 0o600)
	sha := fileSHA(t, debPath)

	store, err := OpenStore(filepath.Join(tmp, "r.bbolt"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.ExtractPortable(ctx, ExtractRequest{
		AppSlug: "debapp", Version: "1.0.0", PackageFormat: "deb",
		Filename: "app.deb", ArchivePath: debPath, ExpectedSHA256: sha, AppsDir: filepath.Join(tmp, "apps"),
	}); !errors.Is(err, ErrNotPortable) {
		t.Fatalf("expected ErrNotPortable for .deb, got %v", err)
	}

	rec, err := store.RecordVerifiedDownload(ctx, ExtractRequest{
		AppSlug: "debapp", AppName: "Deb App", Version: "1.0.0",
		OS: "linux", Arch: "aarch64", PackageFormat: "deb",
		Filename: "app.deb", ArchivePath: debPath, ExpectedSHA256: sha,
		SecurityStatus: "unscanned",
	})
	if err != nil {
		t.Fatalf("RecordVerifiedDownload: %v", err)
	}
	if rec.Kind != KindDownloadedVerified || rec.InstallDir != "" {
		t.Fatalf("system installer MUST record downloaded_verified without install_dir, got %+v", rec)
	}
}
