// Package installer handles read-only signature checks, TOCTOU-checked safe
// portable archive extraction, explicit user-action OS launcher hooks, and
// InstallReceipt persistence in pure Go (zero internal/ imports).
package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"go.etcd.io/bbolt"
)

const (
	KindExtractedPortable  = "extracted_portable"
	KindDownloadedVerified = "downloaded_verified"

	MaxEntries       = 8192
	MaxExpandedBytes = int64(2) << 30 // 2 GiB
	MaxPathDepth     = 20
)

var (
	bucketReceipts = []byte("receipts")

	ErrNotPortable      = errors.New("installer: package format is a system installer, not a portable archive/binary")
	ErrChecksumMismatch = errors.New("installer: TOCTOU SHA-256 verification failed before extraction")
	ErrArchiveLimit     = errors.New("installer: archive exceeded safety limits")
	ErrArchivePath      = errors.New("installer: archive entry attempted path traversal or symlink/hardlink escape")
	ErrQuarantinedAsset = errors.New("installer: refusing quarantined asset")
)

// InstallReceipt honestly distinguishes safe portable extraction from verified
// downloads of system installers (never claims "installed" from launching an installer).
type InstallReceipt struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"` // extracted_portable | downloaded_verified
	AppSlug         string    `json:"app_slug"`
	AppName         string    `json:"app_name"`
	Version         string    `json:"version"`
	OS              string    `json:"os"`
	Arch            string    `json:"arch"`
	PackageFormat   string    `json:"package_format"`
	Filename        string    `json:"filename"`
	DownloadPath    string    `json:"download_path"`
	InstallDir      string    `json:"install_dir,omitempty"`
	VerifiedSHA256  string    `json:"verified_sha256"`
	SizeBytes       int64     `json:"size_bytes"`
	ExtractedFiles  int       `json:"extracted_files,omitempty"`
	SignatureStatus string    `json:"signature_status"`
	SignatureDetail string    `json:"signature_detail"`
	SecurityStatus  string    `json:"security_status"`
	RecordedAt      time.Time `json:"recorded_at"`
}

// ExtractRequest describes a verified portable extraction into AppsDir/<slug>/<version>/.
type ExtractRequest struct {
	AppSlug         string
	AppName         string
	Version         string
	OS              string
	Arch            string
	PackageFormat   string
	Filename        string
	ArchivePath     string
	ExpectedSHA256  string
	AppsDir         string
	SecurityStatus  string
	UpstreamSigStat string
}

// IsPortableFormat reports whether pkgFormat can be safely extracted by HelloNewAPP.
func IsPortableFormat(pkgFormat string) bool {
	switch strings.ToLower(strings.TrimSpace(pkgFormat)) {
	case "portable_zip", "tar_gz", "tar_xz", "binary":
		return true
	default:
		return false
	}
}

// Store persists InstallReceipts in local bbolt.
type Store struct {
	db     *bbolt.DB
	mu     sync.Mutex
	runner func(name string, args ...string) error
}

func OpenStore(dbPath string) (*Store, error) {
	if dbPath == "" {
		return &Store{runner: defaultStartCmd}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}
	db, err := bbolt.Open(dbPath, 0o600, &bbolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	err = db.Update(func(tx *bbolt.Tx) error {
		_, e := tx.CreateBucketIfNotExists(bucketReceipts)
		return e
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, runner: defaultStartCmd}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) SaveReceipt(r InstallReceipt) error {
	if r.ID == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		r.ID = hex.EncodeToString(b[:])
	}
	if r.RecordedAt.IsZero() {
		r.RecordedAt = time.Now().UTC()
	}
	if s == nil || s.db == nil {
		return nil
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucketReceipts)
		if err != nil {
			return err
		}
		return b.Put([]byte(r.ID), raw)
	})
}

func (s *Store) List() []InstallReceipt {
	if s == nil || s.db == nil {
		return nil
	}
	var out []InstallReceipt
	_ = s.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket(bucketReceipts)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			var r InstallReceipt
			if json.Unmarshal(v, &r) == nil {
				out = append(out, r)
			}
			return nil
		})
	})
	slices.SortFunc(out, func(a, b InstallReceipt) int { return b.RecordedAt.Compare(a.RecordedAt) })
	return out
}

func (s *Store) FindBySlug(slug string) []InstallReceipt {
	all := s.List()
	var out []InstallReceipt
	for _, r := range all {
		if r.AppSlug == slug {
			out = append(out, r)
		}
	}
	return out
}

// RecordVerifiedDownload records a SHA-256-verified system installer download without claiming it is installed.
func (s *Store) RecordVerifiedDownload(ctx context.Context, req ExtractRequest) (InstallReceipt, error) {
	if strings.EqualFold(strings.TrimSpace(req.SecurityStatus), "quarantined") {
		return InstallReceipt{}, ErrQuarantinedAsset
	}
	actualSHA, size, err := hashFile(req.ArchivePath)
	if err != nil {
		return InstallReceipt{}, err
	}
	wantSHA := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if wantSHA == "" || actualSHA != wantSHA {
		return InstallReceipt{}, fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, wantSHA, actualSHA)
	}
	sigStat, sigDetail := VerifySignatureReadOnly(ctx, req.ArchivePath, req.PackageFormat, req.UpstreamSigStat)
	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	rec := InstallReceipt{
		ID:              hex.EncodeToString(idBuf[:]),
		Kind:            KindDownloadedVerified,
		AppSlug:         req.AppSlug,
		AppName:         req.AppName,
		Version:         req.Version,
		OS:              req.OS,
		Arch:            req.Arch,
		PackageFormat:   req.PackageFormat,
		Filename:        req.Filename,
		DownloadPath:    req.ArchivePath,
		VerifiedSHA256:  actualSHA,
		SizeBytes:       size,
		SignatureStatus: sigStat,
		SignatureDetail: sigDetail,
		SecurityStatus:  req.SecurityStatus,
		RecordedAt:      time.Now().UTC(),
	}
	if err := s.SaveReceipt(rec); err != nil {
		return InstallReceipt{}, err
	}
	return rec, nil
}

// VerifySignatureReadOnly runs host read-only signature verification tools if present.
// It NEVER executes the downloaded target binary.
func VerifySignatureReadOnly(ctx context.Context, filePath, pkgFormat, upstreamStatus string) (status, detail string) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	lo := strings.ToLower(pkgFormat)
	if runtime.GOOS == "darwin" && (lo == "dmg" || lo == "pkg" || lo == "app_tar") {
		if bin, err := exec.LookPath("codesign"); err == nil {
			out, err := exec.CommandContext(cctx, bin, "--verify", "--deep", "--strict", filePath).CombinedOutput()
			if err == nil {
				return "verified_codesign", "macOS codesign verification succeeded (read-only)."
			}
			return "signature_check_failed", strings.TrimSpace(string(out))
		}
	}
	if lo == "exe" || lo == "msi" || lo == "msix" {
		if bin, err := exec.LookPath("osslsigncode"); err == nil {
			out, err := exec.CommandContext(cctx, bin, "verify", "-in", filePath).CombinedOutput()
			if err == nil {
				return "verified_authenticode", "Authenticode signature verified via osslsigncode (read-only)."
			}
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return "signature_check_failed", msg
		}
	}
	note := "Host signature verifier unavailable; SHA-256 verified against catalog."
	if upstreamStatus != "" && upstreamStatus != "unknown" {
		note = fmt.Sprintf("Host signature verifier unavailable (catalog reports %s); SHA-256 verified.", upstreamStatus)
	}
	return "not_checked_on_host", note
}

func safeSegment(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "." || s == ".." || strings.ContainsRune(s, '\x00') || strings.ContainsAny(s, "/\\") || strings.HasPrefix(s, ".") {
		return "", fmt.Errorf("%w: invalid path segment %q", ErrArchivePath, raw)
	}
	return s, nil
}

// ExtractPortable re-hashes ArchivePath (TOCTOU protection), extracts it safely into a
// staging dir, atomically swaps into AppsDir/<slug>/<version>/, and saves an extracted_portable receipt.
func (s *Store) ExtractPortable(ctx context.Context, req ExtractRequest) (InstallReceipt, error) {
	if strings.EqualFold(strings.TrimSpace(req.SecurityStatus), "quarantined") {
		return InstallReceipt{}, ErrQuarantinedAsset
	}
	if !IsPortableFormat(req.PackageFormat) {
		return InstallReceipt{}, fmt.Errorf("%w: %s", ErrNotPortable, req.PackageFormat)
	}
	slug, err := safeSegment(req.AppSlug)
	if err != nil {
		return InstallReceipt{}, err
	}
	ver := req.Version
	if strings.TrimSpace(ver) == "" {
		ver = "current"
	}
	ver, err = safeSegment(ver)
	if err != nil {
		return InstallReceipt{}, err
	}

	// TOCTOU protection: re-hash archive immediately before extracting.
	actualSHA, size, err := hashFile(req.ArchivePath)
	if err != nil {
		return InstallReceipt{}, err
	}
	wantSHA := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if wantSHA == "" || actualSHA != wantSHA {
		return InstallReceipt{}, fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, wantSHA, actualSHA)
	}

	sigStat, sigDetail := VerifySignatureReadOnly(ctx, req.ArchivePath, req.PackageFormat, req.UpstreamSigStat)
	appBaseDir := filepath.Join(req.AppsDir, slug)
	if err := os.MkdirAll(appBaseDir, 0o750); err != nil {
		return InstallReceipt{}, err
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	stagingDir := filepath.Join(appBaseDir, ".staging-"+hex.EncodeToString(rnd[:]))
	if err := os.MkdirAll(stagingDir, 0o750); err != nil {
		return InstallReceipt{}, err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	var extractedCount int
	switch strings.ToLower(req.PackageFormat) {
	case "portable_zip":
		extractedCount, err = extractSafeZip(req.ArchivePath, stagingDir)
	case "tar_gz":
		extractedCount, err = extractSafeTarGz(req.ArchivePath, stagingDir)
	case "tar_xz":
		extractedCount, err = extractSafeTarXz(ctx, req.ArchivePath, stagingDir)
	case "binary":
		cleanName, nerr := safeSegment(req.Filename)
		if nerr != nil {
			return InstallReceipt{}, nerr
		}
		err = copyExecutable(req.ArchivePath, filepath.Join(stagingDir, cleanName))
		extractedCount = 1
	default:
		return InstallReceipt{}, fmt.Errorf("%w: %s", ErrNotPortable, req.PackageFormat)
	}
	if err != nil {
		return InstallReceipt{}, err
	}

	targetDir := filepath.Join(appBaseDir, ver)
	var backupDir string
	if _, statErr := os.Stat(targetDir); statErr == nil {
		backupDir = filepath.Join(appBaseDir, ".old-"+hex.EncodeToString(rnd[:]))
		if err := os.Rename(targetDir, backupDir); err != nil {
			return InstallReceipt{}, err
		}
	}
	if err := os.Rename(stagingDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return InstallReceipt{}, err
	}
	cleanupStaging = false
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}

	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	rec := InstallReceipt{
		ID:              hex.EncodeToString(idBuf[:]),
		Kind:            KindExtractedPortable,
		AppSlug:         req.AppSlug,
		AppName:         req.AppName,
		Version:         ver,
		OS:              req.OS,
		Arch:            req.Arch,
		PackageFormat:   req.PackageFormat,
		Filename:        req.Filename,
		DownloadPath:    req.ArchivePath,
		InstallDir:      targetDir,
		VerifiedSHA256:  actualSHA,
		SizeBytes:       size,
		ExtractedFiles:  extractedCount,
		SignatureStatus: sigStat,
		SignatureDetail: sigDetail,
		SecurityStatus:  req.SecurityStatus,
		RecordedAt:      time.Now().UTC(),
	}
	if err := s.SaveReceipt(rec); err != nil {
		return InstallReceipt{}, err
	}
	return rec, nil
}

func defaultStartCmd(name string, args ...string) error {
	return exec.Command(name, args...).Start()
}

// RevealInFolder opens the OS file manager highlighting or showing targetPath's directory.
func (s *Store) RevealInFolder(targetPath string) error {
	clean := filepath.Clean(targetPath)
	s.mu.Lock()
	run := s.runner
	s.mu.Unlock()
	if run == nil {
		run = defaultStartCmd
	}
	switch runtime.GOOS {
	case "darwin":
		return run("open", "-R", clean)
	case "windows":
		return run("explorer", "/select,"+clean)
	default:
		dir := clean
		if info, err := os.Stat(clean); err == nil && !info.IsDir() {
			dir = filepath.Dir(clean)
		}
		return run("xdg-open", dir)
	}
}

// LaunchSystemInstaller asks the OS to open installerPath on explicit user action (never silent sudo).
func (s *Store) LaunchSystemInstaller(installerPath string) error {
	clean := filepath.Clean(installerPath)
	s.mu.Lock()
	run := s.runner
	s.mu.Unlock()
	if run == nil {
		run = defaultStartCmd
	}
	switch runtime.GOOS {
	case "darwin":
		return run("open", clean)
	case "windows":
		return run("explorer", clean)
	default:
		return run("xdg-open", clean)
	}
}

func hashFile(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func validateArchivePath(entryName string) (string, error) {
	if entryName == "" {
		return "", fmt.Errorf("%w: empty entry name", ErrArchivePath)
	}
	if strings.ContainsRune(entryName, '\x00') {
		return "", fmt.Errorf("%w: null byte in %q", ErrArchivePath, entryName)
	}
	norm := strings.ReplaceAll(entryName, "\\", "/")
	if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return "", fmt.Errorf("%w: absolute path %q", ErrArchivePath, entryName)
	}
	for _, p := range strings.Split(norm, "/") {
		if p == ".." {
			return "", fmt.Errorf("%w: traversal segment in %q", ErrArchivePath, entryName)
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." {
		return ".", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: escaped root %q", ErrArchivePath, entryName)
	}
	if depth := len(strings.Split(cleaned, "/")); depth > MaxPathDepth {
		return "", fmt.Errorf("%w: path depth %d exceeds %d", ErrArchiveLimit, depth, MaxPathDepth)
	}
	return cleaned, nil
}

func validateLinkTarget(entryClean, linkTarget string) error {
	if linkTarget == "" {
		return nil
	}
	norm := strings.ReplaceAll(linkTarget, "\\", "/")
	if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return fmt.Errorf("%w: absolute link target %q", ErrArchivePath, linkTarget)
	}
	joined := path.Clean(path.Join(path.Dir(entryClean), norm))
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return fmt.Errorf("%w: link %q -> %q escapes root", ErrArchivePath, entryClean, linkTarget)
	}
	return nil
}

func safeFilePerm(mode os.FileMode) os.FileMode {
	if mode&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

func extractSafeZip(archivePath, destDir string) (int, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	if len(zr.File) > MaxEntries {
		return 0, fmt.Errorf("%w: zip has %d entries (max %d)", ErrArchiveLimit, len(zr.File), MaxEntries)
	}
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	var total int64
	var count int
	for _, zf := range zr.File {
		rel, err := validateArchivePath(zf.Name)
		if err != nil {
			return 0, err
		}
		if rel == "." {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			rc, err := zf.Open()
			if err != nil {
				return 0, err
			}
			linkBytes, _ := io.ReadAll(io.LimitReader(rc, 4096))
			rc.Close()
			if err := validateLinkTarget(rel, string(linkBytes)); err != nil {
				return 0, err
			}
			continue // Never materialize symlinks into extracted portable dirs.
		}
		if zf.FileInfo().IsDir() {
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return 0, err
			}
			continue
		}
		if dir := path.Dir(rel); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return 0, err
			}
		}
		rc, err := zf.Open()
		if err != nil {
			return 0, err
		}
		out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, safeFilePerm(zf.Mode()))
		if err != nil {
			rc.Close()
			return 0, err
		}
		remaining := MaxExpandedBytes - total + 1
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining))
		out.Close()
		rc.Close()
		if copyErr != nil {
			return 0, copyErr
		}
		total += n
		if total > MaxExpandedBytes {
			return 0, fmt.Errorf("%w: zip exceeded %d expanded bytes", ErrArchiveLimit, MaxExpandedBytes)
		}
		count++
	}
	return count, nil
}

func extractSafeTarGz(archivePath, destDir string) (int, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	return extractSafeTar(gz, destDir)
}

func extractSafeTarXz(ctx context.Context, archivePath, destDir string) (int, error) {
	xzBin, err := exec.LookPath("xz")
	if err != nil {
		return 0, fmt.Errorf("xz unavailable for .tar.xz extraction: %w", err)
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	xzCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(xzCtx, xzBin, "-d", "-c")
	cmd.Stdin = f
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return 0, err
	}
	count, tarErr := extractSafeTar(stdout, destDir)
	if tarErr != nil {
		cancel()
	}
	_ = stdout.Close()
	waitErr := cmd.Wait()
	cancel()
	if tarErr != nil {
		return 0, tarErr
	}
	if waitErr != nil {
		return 0, waitErr
	}
	return count, nil
}

func extractSafeTar(r io.Reader, destDir string) (int, error) {
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	tr := tar.NewReader(r)

	var entries int
	var total int64
	var count int
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		entries++
		if entries > MaxEntries {
			return 0, fmt.Errorf("%w: tar exceeded %d entries", ErrArchiveLimit, MaxEntries)
		}
		rel, err := validateArchivePath(hdr.Name)
		if err != nil {
			return 0, err
		}
		if rel == "." {
			continue
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			if err := validateLinkTarget(rel, hdr.Linkname); err != nil {
				return 0, err
			}
			continue // Never materialize symlinks/hardlinks.
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return 0, err
			}
		case tar.TypeReg:
			if dir := path.Dir(rel); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return 0, err
				}
			}
			out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, safeFilePerm(os.FileMode(hdr.Mode)))
			if err != nil {
				return 0, err
			}
			remaining := MaxExpandedBytes - total + 1
			n, copyErr := io.Copy(out, io.LimitReader(tr, remaining))
			out.Close()
			if copyErr != nil {
				return 0, copyErr
			}
			total += n
			if total > MaxExpandedBytes {
				return 0, fmt.Errorf("%w: tar exceeded %d expanded bytes", ErrArchiveLimit, MaxExpandedBytes)
			}
			count++
		}
	}
	return count, nil
}
