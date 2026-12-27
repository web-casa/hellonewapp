// Package downloader implements a pure-Go, resumable, SHA-256-verified file
// downloader with bbolt history persistence for the HelloNewAPP desktop and CLI clients.
// It contains zero server or private platform imports.
package downloader

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.etcd.io/bbolt"
)

const (
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StatePaused      State = "paused"
	StateVerifying   State = "verifying"
	StateCompleted   State = "completed"
	StateFailed      State = "failed"
	StateCancelled   State = "cancelled"

	defaultMaxRedirects = 5
	progressInterval    = 120 * time.Millisecond
)

var (
	bucketDownloads = []byte("downloads")
	sha256HexRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)

	ErrMissingDigest    = errors.New("downloader: expected SHA-256 digest is required (fail-closed)")
	ErrBlockedURL       = errors.New("downloader: only https:// URLs are permitted (loopback HTTP opt-in only)")
	ErrInvalidFilename  = errors.New("downloader: unsafe or empty target filename")
	ErrChecksumMismatch = errors.New("downloader: downloaded file SHA-256 or size mismatch")
	ErrTooManyRedirects = errors.New("downloader: exceeded redirect limit")
	ErrBadContentRange  = errors.New("downloader: server returned unexpected Content-Range for resume")
	ErrQuarantinedAsset = errors.New("downloader: refusing quarantined asset")
)

type State string

// Request describes a single verified download job.
type Request struct {
	AppSlug         string `json:"app_slug"`
	AppName         string `json:"app_name"`
	Version         string `json:"version"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	PackageFormat   string `json:"package_format"`
	Filename        string `json:"filename"`
	URL             string `json:"url"`
	ExpectedSHA256  string `json:"expected_sha256"`
	ExpectedSize    int64  `json:"expected_size"`
	SignatureStatus string `json:"signature_status,omitempty"`
	SecurityStatus  string `json:"security_status,omitempty"`
	DestDir         string `json:"dest_dir"`
}

// Task is an immutable snapshot of a download job's state and progress.
type Task struct {
	ID              string    `json:"id"`
	AppSlug         string    `json:"app_slug"`
	AppName         string    `json:"app_name"`
	Version         string    `json:"version"`
	OS              string    `json:"os"`
	Arch            string    `json:"arch"`
	PackageFormat   string    `json:"package_format"`
	Filename        string    `json:"filename"`
	DestDir         string    `json:"dest_dir"`
	DestPath        string    `json:"dest_path"`
	PartPath        string    `json:"part_path"`
	URL             string    `json:"url"`
	ExpectedSHA256  string    `json:"expected_sha256"`
	ExpectedSize    int64     `json:"expected_size"`
	SignatureStatus string    `json:"signature_status,omitempty"`
	SecurityStatus  string    `json:"security_status,omitempty"`
	DownloadedBytes int64     `json:"downloaded_bytes"`
	TotalBytes      int64     `json:"total_bytes"`
	SpeedBps        int64     `json:"speed_bps"`
	State           State     `json:"state"`
	Error           string    `json:"error,omitempty"`
	ETag            string    `json:"etag,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type partMeta struct {
	URL            string `json:"url"`
	ETag           string `json:"etag,omitempty"`
	ExpectedSHA256 string `json:"expected_sha256"`
	ExpectedSize   int64  `json:"expected_size"`
}

// Options configures a download Manager.
type Options struct {
	// DBPath stores download history in bbolt; empty disables persistence.
	DBPath string
	// AllowLoopbackHTTP permits http:// solely to 127.0.0.1 / ::1 / localhost (dev/tests).
	AllowLoopbackHTTP bool
	// HTTPClient overrides the underlying client (primarily for tests).
	HTTPClient *http.Client
	// OnChange receives throttled snapshots on progress and state transitions.
	OnChange func(Task)
	// OnComplete receives tasks once SHA-256 verification succeeds.
	OnComplete func(Task)
}

type activeRun struct {
	cancel context.CancelFunc
	pause  bool
	done   chan struct{}
}

// Manager coordinates concurrent resumable downloads and persists task history.
type Manager struct {
	db                *bbolt.DB
	client            *http.Client
	allowLoopbackHTTP bool

	mu         sync.Mutex
	tasks      map[string]*Task
	order      []string
	active     map[string]*activeRun
	onChange   func(Task)
	onComplete func(Task)
}

func NewManager(opts Options) (*Manager, error) {
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout: 0, // Per-request cancel controls long downloads; dial/TLS timeouts still apply.
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				ForceAttemptHTTP2:     true,
			},
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	} else {
		cp := *hc
		cp.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
		hc = &cp
	}

	m := &Manager{
		client:            hc,
		allowLoopbackHTTP: opts.AllowLoopbackHTTP,
		tasks:             map[string]*Task{},
		active:            map[string]*activeRun{},
		onChange:          opts.OnChange,
		onComplete:        opts.OnComplete,
	}

	if opts.DBPath != "" {
		if err := os.MkdirAll(filepath.Dir(opts.DBPath), 0o700); err != nil {
			return nil, err
		}
		db, err := bbolt.Open(opts.DBPath, 0o600, &bbolt.Options{Timeout: 2 * time.Second})
		if err != nil {
			return nil, err
		}
		m.db = db
		if err := m.load(); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return m, nil
}

func (m *Manager) SetCallbacks(onChange, onComplete func(Task)) {
	m.mu.Lock()
	m.onChange = onChange
	m.onComplete = onComplete
	m.mu.Unlock()
}

func (m *Manager) Close() error {
	m.mu.Lock()
	for _, run := range m.active {
		run.pause = true
		run.cancel()
	}
	db := m.db
	m.db = nil
	m.mu.Unlock()
	if db != nil {
		return db.Close()
	}
	return nil
}

func (m *Manager) load() error {
	return m.db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucketDownloads)
		if err != nil {
			return err
		}
		var loaded []*Task
		err = b.ForEach(func(_, v []byte) error {
			var t Task
			if err := json.Unmarshal(v, &t); err != nil {
				return nil
			}
			// Recover interrupted jobs honestly as paused so users can resume.
			if t.State == StateQueued || t.State == StateDownloading || t.State == StateVerifying {
				t.State = StatePaused
				t.SpeedBps = 0
				t.UpdatedAt = time.Now().UTC()
				if raw, err := json.Marshal(t); err == nil {
					_ = b.Put([]byte(t.ID), raw)
				}
			}
			loaded = append(loaded, &t)
			return nil
		})
		if err != nil {
			return err
		}
		slices.SortFunc(loaded, func(a, b *Task) int { return b.CreatedAt.Compare(a.CreatedAt) })
		for _, t := range loaded {
			m.tasks[t.ID] = t
			m.order = append(m.order, t.ID)
		}
		return nil
	})
}

func (m *Manager) persist(t Task) {
	m.mu.Lock()
	db := m.db
	m.mu.Unlock()
	if db == nil {
		return
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return
	}
	_ = db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucketDownloads)
		if err != nil {
			return err
		}
		return b.Put([]byte(t.ID), raw)
	})
}

func (m *Manager) deletePersisted(id string) {
	m.mu.Lock()
	db := m.db
	m.mu.Unlock()
	if db == nil {
		return
	}
	_ = db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket(bucketDownloads)
		if b == nil {
			return nil
		}
		return b.Delete([]byte(id))
	})
}

func (m *Manager) emit(t Task) {
	m.mu.Lock()
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb(t)
	}
}

func (m *Manager) emitComplete(t Task) {
	m.mu.Lock()
	cb := m.onComplete
	m.mu.Unlock()
	if cb != nil {
		cb(t)
	}
}

// List returns snapshots of all tasks ordered newest first.
func (m *Manager) List() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			out = append(out, *t)
		}
	}
	return out
}

func (m *Manager) Get(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

func sanitizeFilename(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') || strings.ContainsAny(raw, "/\\") {
		return "", ErrInvalidFilename
	}
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return "", ErrInvalidFilename
	}
	if filepath.Base(name) != name {
		return "", ErrInvalidFilename
	}
	return name, nil
}

func validateDownloadURL(raw string, allowLoopbackHTTP bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%w: invalid URL", ErrBlockedURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: userinfo forbidden", ErrBlockedURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return u, nil
	}
	if scheme == "http" && allowLoopbackHTTP && isLoopbackHost(u.Hostname()) {
		return u, nil
	}
	return nil, fmt.Errorf("%w: got %q", ErrBlockedURL, raw)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func validateRequest(req Request, allowLoopbackHTTP bool) (cleanName, sha, destDir string, err error) {
	if strings.EqualFold(strings.TrimSpace(req.SecurityStatus), "quarantined") {
		return "", "", "", ErrQuarantinedAsset
	}
	sha = strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if !sha256HexRe.MatchString(sha) {
		return "", "", "", ErrMissingDigest
	}
	if _, err := validateDownloadURL(req.URL, allowLoopbackHTTP); err != nil {
		return "", "", "", err
	}
	cleanName, err = sanitizeFilename(req.Filename)
	if err != nil {
		return "", "", "", err
	}
	destDir = strings.TrimSpace(req.DestDir)
	if destDir == "" {
		return "", "", "", errors.New("downloader: dest_dir is required")
	}
	absDir, err := filepath.Abs(destDir)
	if err != nil {
		return "", "", "", err
	}
	return cleanName, sha, absDir, nil
}

// CleanPartFiles safely validates filename and removes any partial download files inside destDir.
func CleanPartFiles(destDir, filename string) error {
	cleanName, err := sanitizeFilename(filename)
	if err != nil {
		return err
	}
	absDir, err := filepath.Abs(strings.TrimSpace(destDir))
	if err != nil {
		return err
	}
	partPath := filepath.Join(absDir, cleanName+".hellonewapp.part")
	_ = os.Remove(partPath)
	_ = os.Remove(partPath + ".meta")
	return nil
}

// Enqueue registers a download task and starts it immediately in the background.
func (m *Manager) Enqueue(req Request) (Task, error) {
	name, sha, destDir, err := validateRequest(req, m.allowLoopbackHTTP)
	if err != nil {
		return Task{}, err
	}
	destPath := filepath.Join(destDir, name)
	partPath := destPath + ".hellonewapp.part"

	m.mu.Lock()
	for _, existing := range m.tasks {
		if existing.URL == req.URL && existing.DestPath == destPath && existing.ExpectedSHA256 == sha {
			if existing.State == StateDownloading || existing.State == StateQueued || existing.State == StateVerifying || existing.State == StateCompleted {
				cp := *existing
				m.mu.Unlock()
				return cp, nil
			}
			if existing.State == StatePaused || existing.State == StateFailed || existing.State == StateCancelled {
				id := existing.ID
				m.mu.Unlock()
				if err := m.Resume(id); err != nil {
					return Task{}, err
				}
				t, _ := m.Get(id)
				return t, nil
			}
		}
	}

	now := time.Now().UTC()
	t := &Task{
		ID:              newID(),
		AppSlug:         req.AppSlug,
		AppName:         req.AppName,
		Version:         req.Version,
		OS:              req.OS,
		Arch:            req.Arch,
		PackageFormat:   req.PackageFormat,
		Filename:        name,
		DestDir:         destDir,
		DestPath:        destPath,
		PartPath:        partPath,
		URL:             req.URL,
		ExpectedSHA256:  sha,
		ExpectedSize:    req.ExpectedSize,
		SignatureStatus: req.SignatureStatus,
		SecurityStatus:  req.SecurityStatus,
		TotalBytes:      req.ExpectedSize,
		State:           StateQueued,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	m.tasks[t.ID] = t
	m.order = append([]string{t.ID}, m.order...)
	snap := *t
	m.mu.Unlock()

	m.persist(snap)
	m.emit(snap)
	m.startTask(t.ID)
	return snap, nil
}

// DownloadSync performs a blocking resumable, SHA-256-verified download (used by CLI).
func (m *Manager) DownloadSync(ctx context.Context, req Request, onProgress func(Task)) (Task, error) {
	name, sha, destDir, err := validateRequest(req, m.allowLoopbackHTTP)
	if err != nil {
		return Task{}, err
	}
	destPath := filepath.Join(destDir, name)
	now := time.Now().UTC()
	t := &Task{
		ID:              newID(),
		AppSlug:         req.AppSlug,
		AppName:         req.AppName,
		Version:         req.Version,
		OS:              req.OS,
		Arch:            req.Arch,
		PackageFormat:   req.PackageFormat,
		Filename:        name,
		DestDir:         destDir,
		DestPath:        destPath,
		PartPath:        destPath + ".hellonewapp.part",
		URL:             req.URL,
		ExpectedSHA256:  sha,
		ExpectedSize:    req.ExpectedSize,
		SignatureStatus: req.SignatureStatus,
		SecurityStatus:  req.SecurityStatus,
		TotalBytes:      req.ExpectedSize,
		State:           StateDownloading,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	finalTask, err := m.runTransfer(ctx, t, func(snap Task) {
		if onProgress != nil {
			onProgress(snap)
		}
		m.emit(snap)
	})
	if err != nil {
		return finalTask, err
	}
	return finalTask, nil
}

func (m *Manager) startTask(id string) {
	ctx, cancel := context.WithCancel(context.Background())
	run := &activeRun{cancel: cancel, done: make(chan struct{})}
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		cancel()
		return
	}
	if prev, running := m.active[id]; running {
		prev.cancel()
	}
	m.active[id] = run
	t.State = StateDownloading
	t.Error = ""
	t.UpdatedAt = time.Now().UTC()
	snap := *t
	m.mu.Unlock()

	m.persist(snap)
	m.emit(snap)

	go func() {
		defer close(run.done)
		defer cancel()
		final, err := m.runTransfer(ctx, &snap, func(upd Task) {
			m.mu.Lock()
			if cur, ok := m.tasks[id]; ok {
				*cur = upd
			}
			m.mu.Unlock()
			m.emit(upd)
		})

		m.mu.Lock()
		wasPaused := run.pause
		delete(m.active, id)
		cur, exists := m.tasks[id]
		if exists {
			if err != nil {
				if wasPaused && errors.Is(err, context.Canceled) {
					final.State = StatePaused
					final.Error = ""
				} else if errors.Is(err, context.Canceled) && cur.State == StateCancelled {
					final.State = StateCancelled
					final.Error = ""
				} else {
					final.State = StateFailed
					final.Error = err.Error()
				}
			}
			final.SpeedBps = 0
			final.UpdatedAt = time.Now().UTC()
			*cur = final
			snap = *cur
		}
		m.mu.Unlock()

		if exists {
			m.persist(snap)
			m.emit(snap)
			if err == nil && snap.State == StateCompleted {
				m.emitComplete(snap)
			}
		}
	}()
}

// Pause stops an active download while preserving .hellonewapp.part and .part.meta for resumption.
func (m *Manager) Pause(id string) error {
	m.mu.Lock()
	run, running := m.active[id]
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return os.ErrNotExist
	}
	if running {
		run.pause = true
		run.cancel()
		m.mu.Unlock()
		return nil
	}
	if t.State == StateQueued || t.State == StateDownloading {
		t.State = StatePaused
		t.SpeedBps = 0
		t.UpdatedAt = time.Now().UTC()
		snap := *t
		m.mu.Unlock()
		m.persist(snap)
		m.emit(snap)
		return nil
	}
	m.mu.Unlock()
	return nil
}

// Resume restarts a paused or failed download using Range/If-Range when .part metadata matches.
func (m *Manager) Resume(id string) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return os.ErrNotExist
	}
	if _, running := m.active[id]; running {
		m.mu.Unlock()
		return nil
	}
	if t.State == StateCompleted {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	m.startTask(id)
	return nil
}

// Cancel stops a download and deletes its .hellonewapp.part and .part.meta files.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	run, running := m.active[id]
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return os.ErrNotExist
	}
	partPath := t.PartPath
	t.State = StateCancelled
	t.SpeedBps = 0
	t.Error = ""
	t.UpdatedAt = time.Now().UTC()
	snap := *t
	if running {
		run.pause = false
		run.cancel()
	}
	m.mu.Unlock()
	if running && run.done != nil {
		select {
		case <-run.done:
		case <-time.After(2 * time.Second):
		}
	}

	_ = os.Remove(partPath)
	_ = os.Remove(partPath + ".meta")
	m.persist(snap)
	m.emit(snap)
	return nil
}

// Remove deletes a task record from history (and removes partial files if not completed).
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	run, running := m.active[id]
	t, ok := m.tasks[id]
	var partPath string
	var cleanupPart bool
	if ok {
		partPath = t.PartPath
		cleanupPart = t.State != StateCompleted
		if running {
			run.cancel()
		}
		delete(m.tasks, id)
		m.order = slices.DeleteFunc(m.order, func(x string) bool { return x == id })
	}
	m.mu.Unlock()
	if running && run.done != nil {
		select {
		case <-run.done:
		case <-time.After(2 * time.Second):
		}
	}
	if cleanupPart && partPath != "" {
		_ = os.Remove(partPath)
		_ = os.Remove(partPath + ".meta")
	}
	m.deletePersisted(id)
}

func (m *Manager) doWithRedirects(ctx context.Context, rawURL string, extraHeaders map[string]string) (*http.Response, error) {
	cur := rawURL
	for hop := 0; hop <= defaultMaxRedirects; hop++ {
		u, err := validateDownloadURL(cur, m.allowLoopbackHTTP)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "HelloNewAPP-Client/0.5 (+https://hellonewapp.com)")
		for k, v := range extraHeaders {
			if strings.EqualFold(k, "Authorization") && hop > 0 {
				orig, _ := url.Parse(rawURL)
				if orig == nil || !strings.EqualFold(orig.Host, u.Host) {
					continue
				}
			}
			req.Header.Set(k, v)
		}
		resp, err := m.client.Do(req)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			loc := resp.Header.Get("Location")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if loc == "" {
				return nil, fmt.Errorf("%w: redirect missing Location", ErrBlockedURL)
			}
			next, err := u.Parse(loc)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid redirect location", ErrBlockedURL)
			}
			cur = next.String()
			continue
		default:
			return resp, nil
		}
	}
	return nil, fmt.Errorf("%w: exceeded %d hops", ErrTooManyRedirects, defaultMaxRedirects)
}

func parseContentRangeStart(header string) (int64, int64, bool) {
	// Expected format: "bytes START-END/TOTAL" or "bytes START-END/*"
	rest, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes ")
	if !ok {
		return 0, 0, false
	}
	rng, totalStr, ok := strings.Cut(rest, "/")
	if !ok {
		return 0, 0, false
	}
	startStr, _, ok := strings.Cut(rng, "-")
	if !ok {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false
	}
	var total int64
	if totalStr != "*" {
		if tv, err := strconv.ParseInt(strings.TrimSpace(totalStr), 10, 64); err == nil && tv > 0 {
			total = tv
		}
	}
	return start, total, true
}

func (m *Manager) runTransfer(ctx context.Context, t *Task, emit func(Task)) (Task, error) {
	if err := os.MkdirAll(t.DestDir, 0o750); err != nil {
		return *t, err
	}
	partPath := t.PartPath
	metaPath := partPath + ".meta"

	// Check if an existing partial file matches this URL and expected SHA-256.
	var offset int64
	var savedETag string
	if info, err := os.Stat(partPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		if mb, err := os.ReadFile(metaPath); err == nil {
			var pm partMeta
			if json.Unmarshal(mb, &pm) == nil && pm.URL == t.URL && pm.ExpectedSHA256 == t.ExpectedSHA256 &&
				(t.ExpectedSize <= 0 || info.Size() <= t.ExpectedSize) {
				offset = info.Size()
				savedETag = pm.ETag
			} else {
				_ = os.Remove(partPath)
				_ = os.Remove(metaPath)
			}
		} else {
			_ = os.Remove(partPath)
		}
	}

	headers := map[string]string{}
	if offset > 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-", offset)
		if savedETag != "" {
			headers["If-Range"] = savedETag
		}
	}

	resp, err := m.doWithRedirects(ctx, t.URL, headers)
	if err != nil {
		return *t, err
	}
	defer resp.Body.Close()

	needDownload := true
	var out *os.File
	etag := resp.Header.Get("ETag")
	if etag == "" {
		etag = savedETag
	}

	switch resp.StatusCode {
	case http.StatusRequestedRangeNotSatisfiable:
		if offset == 0 {
			return *t, fmt.Errorf("download HTTP 416 with no partial file")
		}
		needDownload = false
		t.DownloadedBytes = offset
	case http.StatusPartialContent:
		if offset == 0 {
			return *t, ErrBadContentRange
		}
		start, total, ok := parseContentRangeStart(resp.Header.Get("Content-Range"))
		if !ok || start != offset {
			return *t, fmt.Errorf("%w: got %q for offset %d", ErrBadContentRange, resp.Header.Get("Content-Range"), offset)
		}
		if total > 0 {
			t.TotalBytes = total
		}
		out, err = os.OpenFile(partPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return *t, err
		}
		t.DownloadedBytes = offset
	case http.StatusOK:
		offset = 0
		if resp.ContentLength > 0 {
			t.TotalBytes = resp.ContentLength
		}
		out, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return *t, err
		}
		t.DownloadedBytes = 0
		etag = resp.Header.Get("ETag")
	default:
		return *t, fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	t.ETag = etag
	t.State = StateDownloading
	t.UpdatedAt = time.Now().UTC()
	if metaBytes, err := json.Marshal(partMeta{
		URL:            t.URL,
		ETag:           etag,
		ExpectedSHA256: t.ExpectedSHA256,
		ExpectedSize:   t.ExpectedSize,
	}); err == nil {
		_ = os.WriteFile(metaPath, metaBytes, 0o600)
	}
	emit(*t)

	if needDownload {
		defer func() {
			if out != nil {
				_ = out.Close()
			}
		}()
		var written atomic.Int64
		written.Store(t.DownloadedBytes)
		buf := make([]byte, 32*1024)
		lastTick := time.Now()
		lastBytes := t.DownloadedBytes
		for {
			if err := ctx.Err(); err != nil {
				t.DownloadedBytes = written.Load()
				return *t, err
			}
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := out.Write(buf[:n]); werr != nil {
					return *t, werr
				}
				cur := written.Add(int64(n))
				now := time.Now()
				if now.Sub(lastTick) >= progressInterval {
					dt := now.Sub(lastTick).Seconds()
					if dt > 0 {
						t.SpeedBps = int64(float64(cur-lastBytes) / dt)
					}
					t.DownloadedBytes = cur
					t.UpdatedAt = now.UTC()
					emit(*t)
					lastTick = now
					lastBytes = cur
				}
			}
			if errors.Is(readErr, io.EOF) {
				t.DownloadedBytes = written.Load()
				break
			}
			if readErr != nil {
				t.DownloadedBytes = written.Load()
				return *t, readErr
			}
		}
		if err := out.Close(); err != nil {
			out = nil
			return *t, err
		}
		out = nil
	}

	// Verify full-file SHA-256 and exact size fail-closed before renaming into DestPath.
	t.State = StateVerifying
	t.SpeedBps = 0
	t.UpdatedAt = time.Now().UTC()
	emit(*t)

	actualSHA, actualSize, err := HashFile(partPath)
	if err != nil {
		return *t, err
	}
	if t.ExpectedSize > 0 && actualSize != t.ExpectedSize {
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		return *t, fmt.Errorf("%w: expected %d bytes, got %d", ErrChecksumMismatch, t.ExpectedSize, actualSize)
	}
	if actualSHA != t.ExpectedSHA256 {
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		return *t, fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, t.ExpectedSHA256, actualSHA)
	}

	if err := os.Rename(partPath, t.DestPath); err != nil {
		return *t, err
	}
	_ = os.Remove(metaPath)
	t.DownloadedBytes = actualSize
	t.TotalBytes = actualSize
	t.State = StateCompleted
	t.Error = ""
	t.UpdatedAt = time.Now().UTC()
	emit(*t)
	return *t, nil
}

// HashFile returns lowercase hex SHA-256 and byte length of filePath.
func HashFile(filePath string) (string, int64, error) {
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
