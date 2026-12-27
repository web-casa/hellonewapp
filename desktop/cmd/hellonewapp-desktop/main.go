// Command hellonewapp-desktop is the HelloNewAPP client. Its interface is MyGo
// Native, drawn on the GPU: builds use mygo_nowebview, so no WebView is linked.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	_ "image/png"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp" // desktop media variants are WebP or PNG (ADR 0002)

	"github.com/web-casa/hellonewapp/desktop/internal/catalogcache"
	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"
	"github.com/web-casa/hellonewapp/desktop/internal/ui"
)

const version = "0.4.0-phase4"

type smokeReport struct {
	Version          string  `json:"version"`
	OS               string  `json:"os"`
	Arch             string  `json:"arch"`
	WebViewAvailable bool    `json:"webview_available"`
	CatalogSource    string  `json:"catalog_source"`
	ItemCount        int     `json:"item_count"`
	FirstFrameMS     float64 `json:"first_frame_ms"`
	VmRSSKiB         int64   `json:"vm_rss_kib"`
	VmRSSMiB         float64 `json:"vm_rss_mib"`
	Status           string  `json:"status"`
}

func readVmRSSKiB() int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmRSS:" {
			v, _ := strconv.ParseInt(f[1], 10, 64)
			return v
		}
	}
	return 0
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func isLoopbackAPI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// paths are where the snapshot, downloads, extracted apps and preferences live.
// A smoke test keeps out of the user's own files.
func paths(smoke bool) (cache, dlDB, recDB, dlDir, appsDir, prefs string, cleanup func(), err error) {
	if smoke {
		dir, err := os.MkdirTemp("", "hellonewapp-smoke-")
		if err != nil {
			return "", "", "", "", "", "", nil, err
		}
		return filepath.Join(dir, "catalog.bbolt"),
			filepath.Join(dir, "downloads.bbolt"),
			filepath.Join(dir, "receipts.bbolt"),
			filepath.Join(dir, "downloads"),
			filepath.Join(dir, "apps"),
			"",
			func() { _ = os.RemoveAll(dir) },
			nil
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", "", "", "", "", "", nil, err
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", "", "", "", "", "", nil, err
	}
	homeDir, _ := os.UserHomeDir()
	downloads := filepath.Join(cacheDir, "hellonewapp", "downloads")
	if homeDir != "" {
		downloads = filepath.Join(homeDir, "Downloads", "HelloNewAPP")
	}
	return filepath.Join(cacheDir, "hellonewapp", "catalog.bbolt"),
		filepath.Join(cacheDir, "hellonewapp", "downloads.bbolt"),
		filepath.Join(cacheDir, "hellonewapp", "receipts.bbolt"),
		downloads,
		filepath.Join(configDir, "hellonewapp", "apps"),
		filepath.Join(configDir, "hellonewapp", "desktop.json"),
		func() {},
		nil
}

func main() {
	start := time.Now()
	smoke := flag.Bool("smoke-test", false, "render the first frames, emit JSON metrics, and quit cleanly")
	showVersion := flag.Bool("version", false, "print version and exit")
	api := flag.String("api", envOr("HELLONEWAPP_API_PUBLIC_URL", "https://hellonewapp.com"), "HelloNewAPP API base URL")
	snapPub := flag.String("snapshot-pubkey", envOr("HELLONEWAPP_SNAPSHOT_PUBLIC_KEY", ""), "optional pinned Ed25519 snapshot public key (base64 or hex)")
	flag.Parse()

	if *showVersion {
		fmt.Printf("hellonewapp-desktop %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	cachePath, dlDBPath, recDBPath, dlDir, appsDir, prefsPath, cleanup, err := paths(*smoke)
	if err != nil {
		log.Fatal(err)
	}
	defer cleanup()
	cache, err := catalogcache.Open(cachePath)
	if err != nil {
		// Another instance may hold it. Browsing works without a snapshot.
		log.Printf("catalog snapshot unavailable: %v", err)
	}
	defer cache.Close()

	dlMgr, err := downloader.NewManager(downloader.Options{
		DBPath:            dlDBPath,
		AllowLoopbackHTTP: isLoopbackAPI(*api),
	})
	if err != nil {
		log.Printf("downloader history unavailable: %v", err)
	} else {
		defer dlMgr.Close()
	}

	instStore, err := installer.OpenStore(recDBPath)
	if err != nil {
		log.Printf("install receipts store unavailable: %v", err)
	} else {
		defer instStore.Close()
	}

	backend, err := ui.NewBackend(*api, cache)
	if err != nil {
		log.Fatal(err)
	}
	if pub, err := ui.ParseSnapshotPublicKey(*snapPub); err != nil {
		log.Fatal(err)
	} else if len(pub) > 0 {
		backend.SetTrustedSnapshotKey(pub)
	}
	model := ui.NewModel(ui.Options{
		Backend: backend, PrefsPath: prefsPath,
		Downloader: dlMgr, Installer: instStore, DownloadsDir: dlDir, AppsDir: appsDir,
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Version: version,
		OnAppearance: func(a int) {
			mygo.Theme.SetSource([...]mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}[a])
		},
	})

	view := model.Root
	if *smoke {
		var seen bool // AfterFrame runs after every frame
		view = func() {
			model.Root()
			mygoui.AfterFrame(func() {
				if seen {
					return
				}
				seen = true
				firstFrame := float64(time.Since(start).Microseconds()) / 1000
				go func() {
					var source string
					var items int
					select {
					case <-model.Loaded():
						source, items = model.LoadedInfo()
					case <-time.After(15 * time.Second):
						source, items = "timeout", 0
					}
					report(firstFrame, source, items)
				}()
			})
		}
	}

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title: "HelloNewAPP", Width: 1240, Height: 820, MinWidth: 980, MinHeight: 640,
			Content: mygoui.View(view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func report(firstFrame float64, source string, items int) {
	rss := readVmRSSKiB()
	enc, _ := json.MarshalIndent(smokeReport{
		Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, WebViewAvailable: mygo.WebViewAvailable(),
		CatalogSource: source, ItemCount: items, FirstFrameMS: firstFrame,
		VmRSSKiB: rss, VmRSSMiB: float64(rss) / 1024, Status: "ok",
	}, "", "  ")
	fmt.Println(string(enc))
	mygo.RunOnMain(func() { mygo.App.Quit() })
}
