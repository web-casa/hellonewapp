package main

import (
	"encoding/json"
	"flag"
	"fmt"
	_ "image/png"
	"log"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "github.com/egoist/mygo/ui/netimage" // verify netimage compiles & links cleanly under mygo_nowebview
	_ "golang.org/x/image/webp"           // enable pure-Go WebP decoding for desktop media variants (ADR 0002)
)

const version = "0.1.0-phase0"

type fixtureApp struct {
	ID        int
	Slug      string
	NameEN    string
	NameZH    string
	TaglineEN string
	TaglineZH string
	Category  string
	Stack     string
	ArchLabel string
	SizeLabel string
	Security  string
	IsFixture bool
}

type smokeReport struct {
	Version          string  `json:"version"`
	OS               string  `json:"os"`
	Arch             string  `json:"arch"`
	WebViewAvailable bool    `json:"webview_available"`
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
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, err := strconv.ParseInt(fields[1], 10, 64)
				if err == nil {
					return v
				}
			}
		}
	}
	return 0
}

func buildFixtures(count int) []fixtureApp {
	seeds := []fixtureApp{
		{Slug: "velotype", NameEN: "Velotype", NameZH: "Velotype", TaglineEN: "WYSIWYG Markdown editor without Electron", TaglineZH: "无 Electron 的原生所见即所得 Markdown 编辑器", Category: "Markdown", Stack: "Rust / GPUI", ArchLabel: "Win/Mac/Linux · x64+ARM64", SizeLabel: "11.4 MB", Security: "0/72 Clean", IsFixture: true},
		{Slug: "termius-alt-ssh", NameEN: "PulseSSH", NameZH: "PulseSSH", TaglineEN: "Lightweight native SSH & SFTP client", TaglineZH: "轻量原生 SSH 与 SFTP 客户端", Category: "SSH", Stack: "Go / MyGo Native", ArchLabel: "Win/Mac/Linux · x64+ARM64", SizeLabel: "9.8 MB", Security: "0/72 Clean", IsFixture: true},
		{Slug: "mygo-gpg", NameEN: "mygo-gpg", NameZH: "mygo-gpg", TaglineEN: "Post-quantum OpenPGP vault & signer", TaglineZH: "后量子 OpenPGP 保险库与签名工具", Category: "Security", Stack: "Go / MyGo Native", ArchLabel: "Win/Mac/Linux · x64+ARM64", SizeLabel: "12.1 MB", Security: "2/72 Heuristic Reviewed", IsFixture: true},
		{Slug: "zed-native", NameEN: "Zed", NameZH: "Zed", TaglineEN: "GPU-accelerated native code editor", TaglineZH: "GPU 加速原生代码编辑器", Category: "Editor", Stack: "Rust / GPUI", ArchLabel: "Mac/Linux · x64+ARM64", SizeLabel: "44.0 MB", Security: "0/72 Clean", IsFixture: true},
		{Slug: "ghostty-term", NameEN: "Ghostty", NameZH: "Ghostty", TaglineEN: "Fast native terminal emulator", TaglineZH: "高速原生终端模拟器", Category: "Terminal", Stack: "Zig / SwiftUI / GTK4", ArchLabel: "Mac/Linux · x64+ARM64", SizeLabel: "18.2 MB", Security: "0/72 Clean", IsFixture: true},
		{Slug: "ripgrep-cli", NameEN: "ripgrep (CLI)", NameZH: "ripgrep (CLI)", TaglineEN: "Line-oriented regex search tool", TaglineZH: "极速正则文本搜索工具", Category: "CLI", Stack: "Rust / CLI", ArchLabel: "Win/Mac/Linux/LoongArch", SizeLabel: "3.2 MB", Security: "0/72 Clean", IsFixture: true},
	}
	out := make([]fixtureApp, 0, count)
	for i := range count {
		base := seeds[i%len(seeds)]
		base.ID = i + 1
		if i >= len(seeds) {
			base.Slug = fmt.Sprintf("%s-fixture-%03d", base.Slug, i+1)
			base.NameEN = fmt.Sprintf("%s [Fixture #%03d]", base.NameEN, i+1)
			base.NameZH = fmt.Sprintf("%s [测试样本 #%03d]", base.NameZH, i+1)
		}
		out = append(out, base)
	}
	return out
}

func main() {
	start := time.Now()
	smoke := flag.Bool("smoke-test", false, "render initial frame, emit JSON metrics, and quit cleanly")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("openbin-desktop %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	fixtures := buildFixtures(320)

	rootStyle := s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12))
	headerStyle := s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12))
	titleStyle := s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	badgeStyle := s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	cardStyle := s.Of(s.Width(s.Fill), s.Padding(12), s.Gap(4), s.Radius(10))
	cardTitleStyle := s.Of(s.FontSize(15), s.FontWeight(s.Semibold))
	mutedStyle := s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	listWrapStyle := s.Of(s.Width(s.Fill), s.Grow(1))

	view := func() {
		query := ui.NewSignal("")
		locale := ui.NewSignal("en")
		dark := ui.NewSignal(false)
		selected := ui.NewSignal(0)

		filtered := func() []fixtureApp {
			q := strings.TrimSpace(strings.ToLower(query.Get()))
			if q == "" {
				return fixtures
			}
			var next []fixtureApp
			for _, a := range fixtures {
				hay := strings.ToLower(a.NameEN + " " + a.NameZH + " " + a.TaglineEN + " " + a.TaglineZH + " " + a.Category + " " + a.Stack + " " + a.ArchLabel)
				if strings.Contains(hay, q) {
					next = append(next, a)
				}
			}
			return next
		}

		ui.Column().Style(rootStyle).Children(func() {
			ui.Row().Style(headerStyle).Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text("OpenBin.Store — Phase 0 Native PoC (FIXTURE DATA)").Style(titleStyle)
					ui.Textf("WebViewAvailable=%v · %s/%s · Zero WebView build", mygo.WebViewAvailable(), runtime.GOOS, runtime.GOARCH).Style(badgeStyle)
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("EN / 中文").OnClick(func() {
						if locale.Get() == "en" {
							locale.Set("zh")
						} else {
							locale.Set("en")
						}
					})
					ui.Button("Light / Dark").OnClick(func() {
						next := !dark.Get()
						dark.Set(next)
						if next {
							mygo.Theme.SetSource(mygo.ThemeDark)
						} else {
							mygo.Theme.SetSource(mygo.ThemeLight)
						}
					})
				})
			})

			ui.SearchField(query).
				Label("Search native apps").
				Placeholder("Search Typora / Velotype / SSH / ARM64 (fixture)...")

			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween))).Children(func() {
				ui.Textf("%d items loaded (virtualized list, mock fixtures)", len(fixtures)).Style(mutedStyle)
				ui.Textf("Locale: %s", locale.Get()).Style(mutedStyle)
			})

			ui.Column().Style(listWrapStyle).Children(func() {
				ui.List(filtered, func(a fixtureApp) int { return a.ID }, func(a fixtureApp, r ui.ListRow) {
					ui.Row().Style(cardStyle).Children(func() {
						ui.Column().Style(s.Of(s.Grow(1), s.Gap(2))).Children(func() {
							ui.Text(func() string {
								if locale.Get() == "zh" {
									return a.NameZH
								}
								return a.NameEN
							}()).Style(cardTitleStyle)
							ui.Text(func() string {
								if locale.Get() == "zh" {
									return a.TaglineZH
								}
								return a.TaglineEN
							}()).Style(mutedStyle)
						})
						ui.Column().Style(s.Of(s.Align(s.End), s.Gap(2))).Children(func() {
							ui.Text(a.Stack).Style(badgeStyle)
							ui.Text(a.ArchLabel + " · " + a.SizeLabel + " · " + a.Security).Style(badgeStyle)
						})
					})
				}).Select(selected).RowLabel(func(a fixtureApp) string { return a.NameEN })
			})
		})

		if *smoke {
			ui.AfterFrame(func() {
				elapsed := float64(time.Since(start).Microseconds()) / 1000.0
				rss := readVmRSSKiB()
				rep := smokeReport{
					Version:          version,
					OS:               runtime.GOOS,
					Arch:             runtime.GOARCH,
					WebViewAvailable: mygo.WebViewAvailable(),
					ItemCount:        len(fixtures),
					FirstFrameMS:     elapsed,
					VmRSSKiB:         rss,
					VmRSSMiB:         float64(rss) / 1024.0,
					Status:           "ok",
				}
				enc, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Println(string(enc))
				mygo.App.Quit()
			})
		}
	}

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "OpenBin.Store (Phase 0 PoC)",
			Width:   1040,
			Height:  720,
			Content: ui.View(view),
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
