package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"
)

// Route is a place in the app. Slug names the app or subject of a detail page.
type Route struct{ Page, Slug string }

const (
	pageDiscover     = "discover"
	pageBrowse       = "browse"
	pageAlternatives = "alternatives"
	pageCLI          = "cli"
	pageDownloads    = "downloads"
	pageLists        = "lists"
	pageSettings     = "settings"
	pageApp          = "app"
	pageSubject      = "subject"
)

// Appearance is the light or dark choice; the zero value follows the system.
const (
	followSystem = iota
	alwaysLight
	alwaysDark
)

// SavedPlan is a file the user worked out and kept. Nothing was downloaded.
type SavedPlan struct {
	App                                 App
	File, Format, Version, SHA, URL     string
	OS, Arch, SecurityStatus, Signature string
	Size                                int64
	Emulated                            bool
}

type prefs struct {
	Locale     string   `json:"locale,omitempty"`
	Appearance int      `json:"appearance,omitempty"`
	Saved      []string `json:"saved,omitempty"`
}

// Options configure a Model.
type Options struct {
	Backend *Backend
	// PrefsPath is where language, appearance and saved apps are kept; empty keeps nothing.
	PrefsPath string
	// Downloader and Installer are optional (nil-safe in tests).
	Downloader   *downloader.Manager
	Installer    *installer.Store
	DownloadsDir string
	AppsDir      string
	// GOOS and GOARCH are the machine's, to suggest builds that run on it.
	GOOS, GOARCH string
	Version      string
	// OnAppearance hears the choice, to match the window's frame. May be nil.
	OnAppearance func(appearance int)
}

// Model is the app's state, shared by its views.
type Model struct {
	o          Options
	locale     *ui.Signal[string]
	appearance *ui.Signal[int]
	route      *ui.Signal[Route]
	history    *ui.Signal[[]Route]
	palette    *ui.Signal[bool]

	catalog *ui.Signal[Catalog]
	// revision counts catalogs, so views can key on one without comparing it.
	revision *ui.Signal[int]
	loading  *ui.Signal[bool]
	cancel   context.CancelFunc

	// Browse filters outlive the page, so going back finds them as they were.
	text, os, arch  *ui.Signal[string]
	kind            *ui.Signal[int]
	native, clean   *ui.Signal[bool]
	altOS, altArch  *ui.Signal[string]
	altNative       *ui.Signal[bool]
	must            *ui.Signal[[]string]
	plan            *ui.Signal[PlanKey]
	saved           *ui.Signal[[]string]
	plans           *ui.Signal[[]SavedPlan]
	tasks           *ui.Signal[[]downloader.Task]
	receipts        *ui.Signal[[]installer.InstallReceipt]
	localeWasChosen bool

	loadedOnce   sync.Once
	loadedCh     chan struct{}
	loadedSource atomic.Value
	loadedItems  atomic.Int64
}

// NewModel makes the state, reading saved preferences if there are any.
func NewModel(o Options) *Model {
	var p prefs
	if o.PrefsPath != "" {
		if raw, err := os.ReadFile(o.PrefsPath); err == nil {
			_ = json.Unmarshal(raw, &p) // a damaged file means defaults
		}
	}
	var initTasks []downloader.Task
	if o.Downloader != nil {
		initTasks = o.Downloader.List()
	}
	var initReceipts []installer.InstallReceipt
	if o.Installer != nil {
		initReceipts = o.Installer.List()
	}
	m := &Model{
		o:          o,
		locale:     ui.NewSignal("en"),
		appearance: ui.NewSignal(followSystem),
		route:      ui.NewSignal(Route{Page: pageDiscover}),
		history:    ui.NewSignalFunc[[]Route](nil, nil),
		palette:    ui.NewSignal(false),
		catalog:    ui.NewSignalFunc(Catalog{}, nil),
		revision:   ui.NewSignal(0),
		loading:    ui.NewSignal(true),
		text:       ui.NewSignal(""), os: ui.NewSignal(""), arch: ui.NewSignal(""),
		kind: ui.NewSignal(0), native: ui.NewSignal(true), clean: ui.NewSignal(false),
		altOS: ui.NewSignal(""), altArch: ui.NewSignal(""), altNative: ui.NewSignal(true),
		must:     ui.NewSignalFunc[[]string](nil, slices.Equal),
		plan:     ui.NewSignal(PlanKey{}),
		saved:    ui.NewSignalFunc(p.Saved, slices.Equal),
		plans:    ui.NewSignalFunc[[]SavedPlan](nil, nil),
		tasks:    ui.NewSignalFunc(initTasks, nil),
		receipts: ui.NewSignalFunc(initReceipts, nil),

		loadedCh: make(chan struct{}),
	}
	if p.Locale == "en" || p.Locale == "zh" {
		m.locale.Set(p.Locale)
		m.localeWasChosen = true
	}
	if p.Appearance >= followSystem && p.Appearance <= alwaysDark {
		m.appearance.Set(p.Appearance)
	}
	return m
}

func (m *Model) save() {
	if m.o.PrefsPath == "" {
		return
	}
	p := prefs{Appearance: m.appearance.Peek(), Saved: m.saved.Peek()}
	if m.localeWasChosen {
		p.Locale = m.locale.Peek()
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(m.o.PrefsPath), 0o700) != nil {
		return
	}
	// Write beside the file, then swap, so a crash can't leave half of one.
	tmp := m.o.PrefsPath + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, m.o.PrefsPath)
	}
}

// tr picks the text for the language in use. Views are made again when the
// language changes, so reading it once is enough.
func (m *Model) tr(en, zh string) string {
	if m.locale.Peek() == "zh" {
		return zh
	}
	return en
}

func (m *Model) setLocale(c *ui.Context, l string) {
	if l == m.locale.Peek() {
		return
	}
	m.localeWasChosen = true
	m.locale.Set(l)
	m.save()
	m.load(c)
}

func (m *Model) setAppearance(a int) {
	m.appearance.Set(a)
	m.save()
}

// load fetches the catalog off the main thread. What is on screen stays until
// the answer lands; a newer load replaces one still running.
func (m *Model) load(c *ui.Context) {
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.cancel = cancel
	m.loading.Set(true)
	locale := m.locale.Peek()
	go func() {
		defer cancel()
		got := m.o.Backend.Catalog(ctx, locale)
		superseded := ctx.Err() == context.Canceled
		c.Post(func() {
			if superseded || locale != m.locale.Peek() {
				return
			}
			m.catalog.Set(got)
			m.revision.Update(func(n int) int { return n + 1 })
			m.loading.Set(false)
			m.loadedOnce.Do(func() {
				m.loadedSource.Store(got.Source.String())
				m.loadedItems.Store(int64(len(got.Apps)))
				close(m.loadedCh)
			})
		})
	}()
}

func (m *Model) open(r Route) {
	cur := m.route.Peek()
	if r == cur {
		return
	}
	m.history.Update(func(h []Route) []Route {
		h = append(slices.Clone(h), cur)
		return h[max(0, len(h)-50):]
	})
	m.route.Set(r)
}

func (m *Model) back() {
	h := m.history.Peek()
	if len(h) == 0 {
		return
	}
	m.route.Set(h[len(h)-1])
	m.history.Set(slices.Clone(h[:len(h)-1]))
}

func (m *Model) openApp(slug string) { m.open(Route{pageApp, slug}) }

func (m *Model) toggleSaved(slug string) {
	m.saved.Update(func(l []string) []string {
		if i := slices.Index(l, slug); i >= 0 {
			return slices.Delete(slices.Clone(l), i, i+1)
		}
		return append(slices.Clone(l), slug)
	})
	m.save()
}

func (m *Model) isSaved(slug string) bool { return slices.Contains(m.saved.Get(), slug) }

// query is the browse filter as it stands, tracked.
func (m *Model) query() Query {
	return Query{Locale: m.locale.Get(), Text: strings.TrimSpace(m.text.Get()), OS: m.os.Get(), Arch: m.arch.Get(),
		Type: [...]string{"", "gui", "cli"}[m.kind.Get()], Native: m.native.Get(), CleanOnly: m.clean.Get(), Revision: m.revision.Get()}
}

func (m *Model) clearFilters() {
	m.text.Set("")
	m.os.Set("")
	m.arch.Set("")
	m.kind.Set(0)
	m.native.Set(true)
	m.clean.Set(false)
}

// machine is this computer as the catalog's codes say it.
func (m *Model) machine() (osCode, archCode string) {
	osCode = m.o.GOOS
	if osCode == "darwin" {
		osCode = "macos"
	}
	archCode = m.o.GOARCH
	if a, ok := m.catalog.Peek().ArchAliases[archCode]; ok {
		archCode = a
	}
	return osCode, archCode
}

// bestTarget is the build to offer first: this machine's, or the first native one.
func (m *Model) bestTarget(ts []Target) (Target, bool) {
	osCode, archCode := m.machine()
	best := -1
	for i, t := range ts {
		if t.native() && t.OS == osCode && t.Arch == archCode {
			return t, true
		}
		if best < 0 && t.native() {
			best = i
		}
	}
	if best >= 0 {
		return ts[best], true
	}
	if len(ts) > 0 {
		return ts[0], true
	}
	return Target{}, false
}

// Loaded closes once the first catalog load settles (live or snapshot fallback).
func (m *Model) Loaded() <-chan struct{} { return m.loadedCh }

// LoadedInfo returns the source and item count recorded when Loaded closed.
func (m *Model) LoadedInfo() (source string, items int) {
	if s, ok := m.loadedSource.Load().(string); ok {
		source = s
	}
	return source, int(m.loadedItems.Load())
}

func (m *Model) syncDownloads() {
	if m.o.Downloader != nil {
		m.tasks.Set(m.o.Downloader.List())
	}
	if m.o.Installer != nil {
		m.receipts.Set(m.o.Installer.List())
	}
}

func (m *Model) enqueueDownload(c *ui.Context, kept SavedPlan) {
	if m.o.Downloader == nil {
		return
	}
	destDir := m.o.DownloadsDir
	if destDir == "" {
		destDir = filepath.Join(os.TempDir(), "hellonewapp-downloads")
	}
	_, err := m.o.Downloader.Enqueue(downloader.Request{
		AppSlug:         kept.App.Slug,
		AppName:         kept.App.Name,
		Version:         kept.Version,
		OS:              kept.OS,
		Arch:            kept.Arch,
		PackageFormat:   kept.Format,
		Filename:        kept.File,
		URL:             kept.URL,
		ExpectedSHA256:  kept.SHA,
		ExpectedSize:    kept.Size,
		SignatureStatus: kept.Signature,
		SecurityStatus:  kept.SecurityStatus,
		DestDir:         destDir,
	})
	if err != nil {
		c.Toast(err.Error())
		return
	}
	m.syncDownloads()
	m.plan.Set(PlanKey{})
	c.Toast(m.tr("Download started", "已开始下载"))
}

func (m *Model) extractTask(c *ui.Context, t downloader.Task) {
	if m.o.Installer == nil {
		return
	}
	appsDir := m.o.AppsDir
	if appsDir == "" {
		appsDir = filepath.Join(os.TempDir(), "hellonewapp-apps")
	}
	go func() {
		rec, err := m.o.Installer.ExtractPortable(context.Background(), installer.ExtractRequest{
			AppSlug:         t.AppSlug,
			AppName:         t.AppName,
			Version:         t.Version,
			OS:              t.OS,
			Arch:            t.Arch,
			PackageFormat:   t.PackageFormat,
			Filename:        t.Filename,
			ArchivePath:     t.DestPath,
			ExpectedSHA256:  t.ExpectedSHA256,
			AppsDir:         appsDir,
			SecurityStatus:  t.SecurityStatus,
			UpstreamSigStat: t.SignatureStatus,
		})
		c.Post(func() {
			if err != nil {
				c.Toast(err.Error())
				return
			}
			m.receipts.Set(m.o.Installer.List())
			c.Toast(m.tr("Extracted to ", "已解压至 ") + rec.InstallDir)
		})
	}()
}
