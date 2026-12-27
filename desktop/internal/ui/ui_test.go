package ui

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"

	"github.com/web-casa/hellonewapp/desktop/internal/catalogcache"
	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"
	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"
)

// fakeAPI answers with recorded responses of the development API. Pictures are
// refused: tests check words and state, not downloads.
type fakeAPI struct {
	*httptest.Server
	down     atomic.Bool
	lastList atomic.Value // the raw query of the last /v1/apps
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	send := func(w http.ResponseWriter, status int, name string) {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			http.NotFound(w, nil)
			return
		}
		ct := "application/json"
		if status >= 400 {
			ct = "application/problem+json"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = w.Write(b)
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		loc := r.URL.Query().Get("locale")
		if loc == "" {
			loc = "en"
		}
		switch p := r.URL.Path; {
		case p == "/v1/taxonomies":
			send(w, 200, "taxonomies.json")
		case p == "/v1/apps":
			f.lastList.Store(r.URL.RawQuery)
			if r.URL.Query().Get("q") == "nothing" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"items":[],"total_estimate":0,"cache_status":"miss"}`)
				return
			}
			send(w, 200, "apps."+loc+".json")
		case p == "/v1/alternatives":
			send(w, 200, "subjects."+loc+".json")
		case p == "/v1/alternatives/termius":
			send(w, 200, "alternatives.termius.json")
		case p == "/v1/install-plans":
			var req hellonewappsdk.InstallPlanRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.AppSlug == "quarantine-demo" {
				send(w, 409, "plan.409.json")
				return
			}
			send(w, 200, "plan.ok.json")
		case strings.HasPrefix(p, "/v1/apps/"):
			send(w, 200, "app."+strings.TrimPrefix(p, "/v1/apps/")+".json")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func newCache(t *testing.T) *catalogcache.Store {
	t.Helper()
	c, err := catalogcache.Open(filepath.Join(t.TempDir(), "c.bbolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func start(t *testing.T, api *fakeAPI, cache *catalogcache.Store) (*ui.Tester, *Model) {
	t.Helper()
	b, err := NewBackend(api.URL, cache)
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(Options{Backend: b, GOOS: "linux", GOARCH: "arm64", Version: "test"})
	tt := ui.NewTester(m.Root, 1240, 2600)
	t.Cleanup(tt.Close)
	waitFor(t, tt, "the catalog", func() bool { return m.revision.Peek() > 0 })
	return tt, m
}

// waitFor runs frames until ok; answers arrive from real goroutines.
func waitFor(t *testing.T, tt *ui.Tester, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(3 * time.Millisecond) {
		tt.Frame()
		if ok() {
			tt.Frame()
			return
		}
	}
	t.Fatalf("timed out waiting for %s; texts: %q", what, tt.Texts())
}

func waitText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	waitFor(t, tt, text, func() bool { return tt.HasText(text) })
}

func click(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatalf("click %q: %v", name, err)
	}
}

func TestDiscoverShowsLiveCatalog(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	for _, want := range []string{"Real desktop apps. No browser inside.", "PulseSSH (Sample)", "0/72 Clean", "2/72 Heuristic Reviewed", "Termius", "Sample data", "Linux ARM64", "Catalog up to date"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
	// The list endpoint reports quarantined status and scan counts directly.
	if a, _ := m.catalog.Peek().app("quarantine-demo"); a.Security.Status != statusQuarantined || a.Security.Hits != 12 {
		t.Errorf("quarantined app shown as %+v", a.Security)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

func TestEveryPageInBothLanguages(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	routes := map[Route][2]string{
		{Page: pageBrowse}: {"Native builds only", "仅原生架构"}, {Page: pageCLI}: {"Command-line tools", "命令行工具"},
		{Page: pageAlternatives}: {"Native alternatives", "原生替代方案"}, {pageSubject, "termius"}: {"Capability by capability", "逐项能力对照"},
		{pageApp, "velotype"}: {"Zero-WebView evidence", "零 WebView 证据"}, {Page: pageDownloads}: {"No files yet", "还没有文件"},
		{Page: pageLists}: {"Nothing saved yet", "还没有收藏"}, {Page: pageSettings}: {"Appearance", "外观"},
	}
	for i, l := range []string{"en", "zh"} {
		if l == "zh" {
			click(t, tt, "中文") // Settings is not necessarily last, so go there first
			waitFor(t, tt, "Chinese catalog", func() bool { return m.locale.Peek() == "zh" && !m.loading.Peek() })
		}
		for r, want := range routes {
			m.open(r)
			waitText(t, tt, want[i])
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("%v: untracked reads: %v", r, u)
			}
		}
		m.open(Route{Page: pageSettings})
		waitText(t, tt, "中文")
	}
}

func TestQuarantinedAppIsBlocked(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	m.openApp("quarantine-demo")
	waitText(t, tt, "This app is quarantined")
	if !tt.HasText("12/72 Quarantined") || !tt.HasText("Download blocked") || tt.HasText("Website") {
		t.Errorf("quarantine page is wrong: %q", tt.Texts())
	}
	_ = tt.Click("Download blocked")
	tt.Frame()
	if m.plan.Peek() != (PlanKey{}) {
		t.Fatal("the disabled button opened a plan")
	}
	click(t, tt, "See the policy response")
	waitText(t, tt, "Blocked by security policy")
	if !tt.HasText("asset_quarantined") || !tt.HasText("409") || tt.HasText("Keep in Downloads") {
		t.Errorf("the refusal is wrong: %q", tt.Texts())
	}
}

func TestPlanIsKeptInDownloads(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	m.openApp("velotype")
	waitText(t, tt, "Get for Linux ARM64")
	click(t, tt, "Get for Linux ARM64")
	waitText(t, tt, "Keep in Downloads")
	click(t, tt, "Keep in Downloads")
	waitFor(t, tt, "the dialog to close", func() bool { return m.plan.Peek() == PlanKey{} })
	m.open(Route{Page: pageDownloads})
	waitText(t, tt, "velotype_0.9.4_arm64.deb")
	if u := tt.OpenedURLs(); len(u) > 0 {
		t.Errorf("sample data opened %v", u)
	}
}

func TestCommandPalette(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	tt.Key(ui.Cmd, ui.KeyK)
	if !m.palette.Peek() {
		t.Fatal("Cmd/Ctrl+K did not open the palette")
	}
	tt.Type("typora") // Velotype replaces it
	tt.Frame()
	if !tt.HasText("Velotype") {
		t.Fatalf("typora does not find Velotype: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, "navigation", func() bool { return !m.palette.Peek() && m.route.Peek().Page != pageDiscover })
	tt.Key(ui.Alt, ui.KeyLeft)
	if m.route.Peek().Page != pageDiscover {
		t.Errorf("Alt+Left went to %v", m.route.Peek())
	}
}

func TestBrowseSendsFilters(t *testing.T) {
	api := newFakeAPI(t)
	tt, m := start(t, api, newCache(t))
	m.open(Route{Page: pageBrowse})
	m.os.Set("linux")
	m.arch.Set("riscv64")
	m.clean.Set(true)
	waitFor(t, tt, "the query", func() bool {
		q, _ := api.lastList.Load().(string)
		return strings.Contains(q, "arch=riscv64") && strings.Contains(q, "os=linux") && strings.Contains(q, "native_only=true") && strings.Contains(q, "verified_clean_only=true")
	})
	m.text.Set("nothing")
	waitText(t, tt, "Nothing matches those filters")
	click(t, tt, "Clear filters")
	waitText(t, tt, "Velotype")
	if m.os.Peek() != "" || m.text.Peek() != "" {
		t.Error("filters were not cleared")
	}
}

func TestOfflineFallsBackToSnapshot(t *testing.T) {
	api, cache := newFakeAPI(t), newCache(t)
	start(t, api, cache) // fills the snapshot
	api.down.Store(true)
	tt, m := start(t, api, cache)
	if m.catalog.Peek().Source != SourceSnapshot {
		t.Fatalf("source is %v", m.catalog.Peek().Source)
	}
	if !tt.HasText("Can’t reach HelloNewAPP") || !tt.HasText("Offline snapshot") || !tt.HasText("Velotype") {
		t.Errorf("offline page is wrong: %q", tt.Texts())
	}
	m.open(Route{Page: pageBrowse})
	m.os.Set("windows")
	m.arch.Set("aarch64")
	waitFor(t, tt, "native filter", func() bool { return tt.HasText("4 apps") && !tt.HasText("Zed") })
	m.native.Set(false)
	waitText(t, tt, "Zed")
	m.openApp("quarantine-demo")
	waitText(t, tt, "Quarantined")
	if !tt.HasText("The rest needs a connection") || !tt.HasText("Download blocked") {
		t.Errorf("offline quarantined page is wrong: %q", tt.Texts())
	}

	api.down.Store(false)
	click(t, tt, "Refresh catalog")
	waitFor(t, tt, "recovery", func() bool { return m.catalog.Peek().Source == SourceLive })
}

func TestOfflineWithNothingSaved(t *testing.T) {
	api := newFakeAPI(t)
	api.down.Store(true)
	tt, _ := start(t, api, nil)
	if !tt.HasText("There is no saved catalog on this computer yet") {
		t.Errorf("texts: %q", tt.Texts())
	}
}

func TestUnknownCapabilityIsNeverSupport(t *testing.T) {
	tt, m := start(t, newFakeAPI(t), newCache(t))
	m.must.Set([]string{"ssh_jump_host"}) // recorded as unknown for Ghostty
	m.open(Route{pageSubject, "termius"})
	waitText(t, tt, "Ruled out by your filters")
	if !tt.HasText("Jump Host / ProxyJump: Unknown") {
		t.Errorf("no reason given: %q", tt.Texts())
	}
}

func TestMediaNeverAVIF(t *testing.T) {
	b := &Backend{base: "http://api.test"}
	v := func(f, u string) hellonewappsdk.MediaVariant {
		return hellonewappsdk.MediaVariant{Format: hellonewappsdk.MediaVariantFormat(f), Url: u}
	}
	for name, c := range map[string]struct {
		in   hellonewappsdk.MediaItem
		want string
	}{
		"prefers webp":          {hellonewappsdk.MediaItem{DesktopVariants: []hellonewappsdk.MediaVariant{v("png", "https://x/a.png"), v("webp", "https://x/a.webp")}}, "https://x/a.webp"},
		"skips avif":            {hellonewappsdk.MediaItem{DesktopVariants: []hellonewappsdk.MediaVariant{v("avif", "https://x/a.avif"), v("png", "https://x/a.png")}}, "https://x/a.png"},
		"skips mislabelled":     {hellonewappsdk.MediaItem{DesktopVariants: []hellonewappsdk.MediaVariant{v("webp", "https://x/a.AVIF")}}, ""},
		"ignores web variants":  {hellonewappsdk.MediaItem{WebVariants: []hellonewappsdk.MediaVariant{v("png", "https://x/a.png")}}, ""},
		"follows the API's URL": {hellonewappsdk.MediaItem{DesktopVariants: []hellonewappsdk.MediaVariant{v("png", "http://127.0.0.1:18080/dev-media/icon/a.png")}}, "http://api.test/dev-media/icon/a.png"},
	} {
		if got := b.mediaURL(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestPreferencesPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "desktop.json")
	b, _ := NewBackend("http://127.0.0.1:1", nil)
	m := NewModel(Options{Backend: b, PrefsPath: path})
	m.toggleSaved("velotype")
	m.setAppearance(alwaysDark)
	again := NewModel(Options{Backend: b, PrefsPath: path})
	if again.appearance.Peek() != alwaysDark || len(again.saved.Peek()) != 1 {
		t.Errorf("lost preferences: %v %v", again.appearance.Peek(), again.saved.Peek())
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if NewModel(Options{Backend: b, PrefsPath: path}).locale.Peek() != "en" {
		t.Error("a damaged file should mean defaults")
	}
}

func TestDownloadAndVerifyAndExtractPortableUI(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "demo-portable.zip")
	zf, _ := os.Create(zipPath)
	zw := zip.NewWriter(zf)
	hdr := &zip.FileHeader{Name: "demo-tool", Method: zip.Deflate}
	hdr.SetMode(0o755)
	w, _ := zw.CreateHeader(hdr)
	_, _ = w.Write([]byte("portable-payload"))
	_ = zw.Close()
	_ = zf.Close()
	zipBytes, _ := os.ReadFile(zipPath)
	sum := sha256.Sum256(zipBytes)
	zipSHA := hex.EncodeToString(sum[:])

	var dlSrv *httptest.Server
	dlSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/taxonomies":
			b, _ := os.ReadFile(filepath.Join("testdata", "taxonomies.json"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		case "/v1/alternatives":
			b, _ := os.ReadFile(filepath.Join("testdata", "subjects.en.json"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		case "/v1/apps":
			b, _ := os.ReadFile(filepath.Join("testdata", "apps.en.json"))
			// Mark sample apps as non-fixture so "Download & verify" is enabled in the plan dialog.
			b = []byte(strings.ReplaceAll(string(b), `"is_fixture": true`, `"is_fixture": false`))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		case "/v1/apps/velotype":
			b, _ := os.ReadFile(filepath.Join("testdata", "app.velotype.json"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		case "/v1/install-plans":
			ver := "0.9.4"
			sha := zipSHA
			plan := hellonewappsdk.InstallPlanResponse{
				Status:      hellonewappsdk.ExactMatch,
				AppSlug:     "velotype",
				RawVersion:  &ver,
				Explanation: "Exact portable zip match.",
				ExpiresAt:   time.Now().Add(10 * time.Minute),
				SelectedAsset: &hellonewappsdk.AssetInfo{
					Id:                  uuid.New(),
					Filename:            "demo-portable.zip",
					PackageFormat:       "portable_zip",
					SizeBytes:           int64(len(zipBytes)),
					Sha256:              &sha,
					OfficialDownloadUrl: dlSrv.URL + "/files/demo-portable.zip",
					SignatureStatus:     "unsigned",
					SecurityStatus:      hellonewappsdk.AssetInfoSecurityStatusVerifiedClean,
					LifecycleStatus:     "active",
					Targets:             []hellonewappsdk.AssetTargetInfo{{OsCode: "linux", ArchCode: "aarch64", SupportMode: hellonewappsdk.AssetTargetInfoSupportModeNative}},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(plan)
		case "/files/demo-portable.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dlSrv.Close()

	dlMgr, err := downloader.NewManager(downloader.Options{DBPath: filepath.Join(tmp, "dl.bbolt"), AllowLoopbackHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer dlMgr.Close()
	instStore, err := installer.OpenStore(filepath.Join(tmp, "rec.bbolt"))
	if err != nil {
		t.Fatal(err)
	}
	defer instStore.Close()
	b, err := NewBackend(dlSrv.URL, newCache(t))
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(Options{
		Backend: b, Downloader: dlMgr, Installer: instStore,
		DownloadsDir: filepath.Join(tmp, "downloads"), AppsDir: filepath.Join(tmp, "apps"),
		GOOS: "linux", GOARCH: "arm64", Version: "test",
	})
	tt := ui.NewTester(m.Root, 1240, 2600)
	t.Cleanup(tt.Close)
	waitFor(t, tt, "catalog loaded", func() bool { return m.revision.Peek() > 0 })
	m.openApp("velotype")
	waitText(t, tt, "Get for Linux ARM64")
	click(t, tt, "Get for Linux ARM64")
	waitText(t, tt, "Download & verify")
	click(t, tt, "Download & verify")

	m.open(Route{Page: pageDownloads})
	waitText(t, tt, "Extract portable")
	click(t, tt, "Extract portable")
	waitText(t, tt, "Extracted (portable)")
	if got := instStore.FindBySlug("velotype"); len(got) < 1 {
		t.Fatalf("expected persisted receipt for velotype")
	}
}

func TestPlainMarkdownPreservesCode(t *testing.T) {
	in := "### Title\nUse **bold** and `a**b` here.\n```sh\n# keep comment\necho **raw**\n```\nAfter `# literal`."
	want := "Title\nUse bold and a**b here.\n# keep comment\necho **raw**\nAfter # literal."
	if got := plainMarkdown(in); got != want {
		t.Fatalf("plainMarkdown mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
