package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"

	s "github.com/egoist/mygo/style"
)

type detailKey struct {
	Slug, Locale string
	Revision     int
}

func (m *Model) app(slug string) {
	summary, known := m.catalog.Peek().app(slug)
	if summary.Partial {
		m.offlineApp(summary)
		return
	}
	detail := ui.NewAsync(func() detailKey { return detailKey{slug, m.locale.Get(), m.revision.Get()} }, func(ctx context.Context, k detailKey) (*hellonewappsdk.AppDetail, error) {
		return m.o.Backend.Detail(ctx, k.Slug, k.Locale)
	})
	scrollPage(func() {
		m.backButton()
		ui.Errored(func(err error, retry func()) {
			if known {
				m.appHeader(summary, nil)
			}
			emptyState(m.tr("This page didn’t load", "页面没有加载出来"), err.Error(), m.tr("Try again", "重试"), retry)
		}, func() {
			ui.Loading(func() { skeleton(6) }, func() {
				ui.Dynamic(func() {
					if d := detail.Get(); d != nil {
						m.appBody(d)
					}
				})
			})
		})
	})
}

// offlineApp shows what the snapshot kept, and says what it didn't.
func (m *Model) offlineApp(a App) {
	c := ui.Current()
	scrollPage(func() {
		m.backButton()
		m.appHeader(a, nil)
		ui.Column().Style(card, fill, s.Gap(6)).Children(func() {
			ui.Text(m.tr("Builds in the saved catalog", "已保存目录中的安装包")).Style(tHeading)
			ui.Text(targetText(a.Targets, m.catalog.Peek(), m.word(modeWords, "emulated"))).Style(tBody)
		})
		emptyState(m.tr("The rest needs a connection", "其余内容需要联网"), m.tr("Screenshots, evidence, scan records and downloads aren’t kept offline.", "截图、证据、扫描记录与下载不会离线保存。"), m.tr("Try again", "重试"), func() { m.load(c) })
	})
}

func (m *Model) appHeader(a App, targets []Target) {
	blocked := a.Security.Status == statusQuarantined
	ui.Row().Style(fill, s.Gap(22)).Children(func() {
		appIcon(a, 96)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Text(a.Name).Style(tDisplay, s.FontSize(28)).Role(ui.RoleHeading)
			ui.Text(a.Tagline).Style(s.FontSize(15), s.TextColor(cInk2))
			ui.Row().Style(s.Gap(10), s.Wrap(true), s.Margin(4, 0, 0, 0)).Children(func() {
				if a.Publisher != "" {
					ui.Text(m.tr("by ", "来自 ")+a.Publisher).Style(tSmall, s.AlignSelf(s.Center))
				}
				m.securityBadge(a.Security, true, true)
				if a.Fixture {
					m.fixtureBadge()
				}
			})
		})
		ui.Column().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			best, ok := m.bestTarget(targets)
			ask := func() {
				m.plan.Set(PlanKey{Slug: a.Slug, OS: best.OS, Arch: best.Arch, Emulated: best.Mode == "emulated"})
			}
			switch {
			case blocked:
				ui.Button(m.tr("Download blocked", "已禁止下载")).Style(getPill).Disabled(true)
				if ok {
					ui.Button(m.tr("See the policy response", "查看拦截响应")).Style(quiet).OnClick(ask)
				}
			case ok:
				ui.Button(fmt.Sprintf(m.tr("Get for %s %s", "获取 %s %s 版"), m.catalog.Peek().osName(best.OS), archName(best.Arch))).Style(getPill).OnClick(ask)
			}
			ui.Button(func() string {
				if m.isSaved(a.Slug) {
					return m.tr("Saved", "已收藏")
				}
				return m.tr("Save", "收藏")
			}).Style(quiet).OnClick(func() { m.toggleSaved(a.Slug) })
		})
	})
}

func (m *Model) appBody(d *hellonewappsdk.AppDetail) {
	a := m.o.Backend.appOf(d.Summary)
	var assets []hellonewappsdk.AssetInfo
	var rel *hellonewappsdk.ReleaseInfo
	for i := range d.Releases {
		if r := &d.Releases[i]; rel == nil || (r.Channel == "stable" && r.LifecycleStatus == "active" && rel.Channel != "stable") {
			rel = r
		}
	}
	var targets []Target
	if rel != nil {
		assets = rel.Assets
		for _, f := range assets {
			for _, t := range f.Targets {
				targets = append(targets, Target{t.OsCode, t.ArchCode, string(t.SupportMode)})
			}
		}
	}

	m.appHeader(a, targets)
	if a.Security.Status == statusQuarantined {
		ui.Row().Role(ui.RoleAlert).Style(fill, s.Gap(14), s.Align(s.Start), s.Padding(18), s.Radius(14), s.Background(cBadTint)).Children(func() {
			ui.Icon(icBlocked).Style(s.FontSize(22), s.TextColor(cBad))
			ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				ui.Text(m.tr("This app is quarantined", "该应用已被隔离")).Style(tStrong, s.TextColor(cBad))
				ui.Text(m.tr("Scanners flagged the file, so HelloNewAPP will not hand out a download plan for it. The API answers every request with 409 Conflict until a review clears it.", "扫描引擎判定文件有风险，HelloNewAPP 不会为它生成下载计划。在复核解除之前，接口对所有请求一律返回 409 Conflict。")).Style(tBody)
				ui.Text(a.Security.Note).Style(tMono)
			})
		})
	}
	m.facts(a)
	m.gallery(a, d.Media)
	m.about(a, d, rel)
	if rel != nil {
		m.builds(a, *rel)
	}
	ui.Box().Style(twoUp, s.Align(s.Start)).Children(func() {
		ui.Column().Style(s.Gap(16)).Children(func() {
			m.evidence(d)
			m.capabilities(d)
		})
		m.security(a, d, assets)
	})
	m.performance(a, d)
}

func (m *Model) facts(a App) {
	ui.Row().Style(fill, s.BorderWidth(1, 0, 1, 0), s.BorderColor(cLine), s.Align(s.Stretch)).Children(func() {
		for _, f := range [][2]string{
			{m.tr("Smallest installer", "最小安装包"), bytesText(a.SizeBytes)}, {m.tr("Cold start", "冷启动"), msText(a.ColdMS)},
			{m.tr("Idle memory", "空闲内存"), bytesText(a.MemoryBytes)}, {m.tr("Price", "价格"), m.wordOrNone(priceWords, a.Price)},
		} {
			ui.Column().Style(s.Grow(1), s.Gap(4), s.Padding(14, 12, 14, 0)).Children(func() {
				ui.Text(f[0]).Style(tSmall)
				if f[1] == "" {
					ui.Text(m.tr("Not recorded", "暂无记录")).Style(tBody, s.TextColor(cInk3))
				} else {
					ui.Text(f[1]).Style(tNumber, s.FontSize(18))
				}
			})
		}
		ui.Column().Style(s.Gap(8), s.Padding(14, 0)).Children(func() {
			ui.Text(m.tr("Builds", "安装包")).Style(tSmall)
			m.glyph(a.Targets, 8)
		})
	})
}

func (m *Model) gallery(a App, media []hellonewappsdk.MediaItem) {
	type picture struct{ URL, Theme, Alt, Source string }
	var all []picture
	for _, it := range media {
		if u := m.o.Backend.mediaURL(it); u != "" && it.MediaKind != "icon" {
			all = append(all, picture{u, string(it.Theme), it.Alt, string(it.SourceKind)})
		}
	}
	if len(all) == 0 {
		return
	}
	at, zoom := ui.NewSignal(0), ui.NewSignal(false)
	step := func(d int) { at.Update(func(i int) int { return (i + d + len(all)) % len(all) }) }
	title := map[string]string{"light": m.tr("Light", "浅色"), "dark": m.tr("Dark", "深色"), "any": m.tr("Default", "默认")}
	switcher := func() {
		if len(all) < 2 {
			return
		}
		ui.Row().Style(s.Gap(6)).Children(func() {
			for i, p := range all {
				label := title[p.Theme]
				if n := len(slices.DeleteFunc(slices.Clone(all[:i]), func(q picture) bool { return q.Theme != p.Theme })); n > 0 {
					label = fmt.Sprintf("%s %d", label, n+1)
				}
				here := func() bool { return at.Get() == i }
				ui.Button(label).Style(quiet, s.Padding(5, 12), s.When(here, s.Background(cInk), s.TextColor(cBg), s.Hover(s.Background(cInk)))).Checked(here).OnClick(func() { at.Set(i) })
			}
		})
	}
	ui.Column().Style(fill, s.Gap(10)).Children(func() {
		pressable(m.tr("Enlarge screenshot", "放大截图"), func() { zoom.Set(true) }, s.Of(fill, tile, s.Background(washOf(a.Accent)), s.Padding(28, 72), s.Cursor(s.CursorZoomIn)), func() {
			ui.DynamicOn(at.Get, func(i int) { shot(all[i].URL, all[i].Theme, all[i].Alt, 1920, s.Radius(10), shotLift) })
		})
		ui.Row().Style(fill, s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Text(func() string {
				p := all[at.Get()]
				src := map[string]string{"official": m.tr("From the developer", "开发者提供"), "pve_lab": m.tr("Captured in our lab", "实验室实拍"), "community": m.tr("From the community", "社区提供")}[p.Source]
				return strings.TrimSuffix(p.Alt+". "+src, ". ")
			}).Style(tSmall)
			switcher()
		})
	})
	ui.DialogBase(zoom, func(backdrop, panel ui.Element) {
		size := ui.Untrack(ui.Current().Size().Get)
		w := min(size.Width-64, (size.Height-150)*1.6)
		backdrop.Style(s.Background(s.RGBA(8, 10, 12, 0.6)))
		panel.Label(m.tr("Screenshots", "截图")).Style(s.Width(w), s.Gap(12))
		panel.OnKey(func(e ui.KeyEvent) bool {
			switch e.Key {
			case ui.KeyLeft:
				step(-1)
			case ui.KeyRight:
				step(1)
			default:
				return false
			}
			return true
		})
		ui.DynamicOn(at.Get, func(i int) { shot(all[i].URL, all[i].Theme, all[i].Alt, 2048, s.Radius(12), popShade) })
		ui.Row().Style(fill, s.Background(cSurface), s.Radius(12), s.Padding(8, 8, 8, 16), s.Gap(8)).Children(func() {
			ui.Text(func() string { return all[at.Get()].Alt }).Style(tBody, s.Grow(1), s.SingleLine(true))
			switcher()
			if len(all) > 1 {
				iconButton(icBack, m.tr("Previous", "上一张"), func() { step(-1) })
				iconButton(icNext, m.tr("Next", "下一张"), func() { step(1) })
			}
			iconButton(icClose, m.tr("Close", "关闭"), func() { zoom.Set(false) }).Focus()
		})
	})
}

func (m *Model) about(a App, d *hellonewappsdk.AppDetail, rel *hellonewappsdk.ReleaseInfo) {
	ui.Row().Style(fill, s.Gap(40), s.Align(s.Start)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(12)).Children(func() {
			ui.Text(m.tr("About", "简介")).Style(tTitle)
			ui.Text(plainMarkdown(d.DescriptionMd)).Style(s.FontSize(15), s.LineHeight(1.6), s.TextColor(cInk2))
			if d.EditorialReviewMd != "" {
				ui.Text(m.tr("Editor’s note", "编辑评语")).Style(tStrong, s.Margin(8, 0, 0, 0))
				ui.Text(plainMarkdown(d.EditorialReviewMd)).Style(tBody)
			}
		})
		ui.Column().Style(s.Width(290), s.NoShrink(true)).Children(func() {
			ui.Text(m.tr("Details", "详细信息")).Style(tStrong, ruleLow, s.Padding(0, 0, 8, 0))
			version := a.Version
			if rel != nil && version != "" {
				version += " (" + dateText(rel.ReleasedAt, m.locale.Peek()) + ")"
			}
			kv(m.tr("Version", "版本"), version)
			kv(m.tr("Built with", "技术栈"), a.Language+", "+a.Framework)
			kv(m.tr("License", "许可证"), a.License)
			kv(m.tr("Publisher", "发布者"), a.Publisher)
			// A quarantined app gets no outbound links.
			if a.Security.Status != statusQuarantined && strings.HasPrefix(d.HomepageUrl, "https://") {
				ui.Link(m.tr("Website", "官网"), d.HomepageUrl).Style(textLink, s.Margin(10, 0, 0, 0), s.AlignSelf(s.Start))
			}
		})
	})
}

func (m *Model) builds(a App, rel hellonewappsdk.ReleaseInfo) {
	cat := m.catalog.Peek()
	type line struct {
		f hellonewappsdk.AssetInfo
		t hellonewappsdk.AssetTargetInfo
	}
	var lines []line
	for _, f := range rel.Assets {
		for _, t := range f.Targets {
			lines = append(lines, line{f, t})
		}
	}
	rank := func(list []Named, code string) int {
		if i := slices.IndexFunc(list, func(n Named) bool { return n.Code == code }); i >= 0 {
			return i
		}
		return len(list)
	}
	slices.SortStableFunc(lines, func(x, y line) int {
		if d := rank(cat.OS, x.t.OsCode) - rank(cat.OS, y.t.OsCode); d != 0 {
			return d
		}
		return rank(cat.Arch, x.t.ArchCode) - rank(cat.Arch, y.t.ArchCode)
	})
	ui.Column().Style(fill, s.Gap(14)).Children(func() {
		sectionHead(m.tr("Downloads", "下载"), fmt.Sprintf(m.tr("Version %s, released %s", "版本 %s，发布于 %s"), rel.RawVersion, dateText(rel.ReleasedAt, m.locale.Peek())), nil)
		ui.Column().Style(card, fill, s.Padding(4, 18)).Children(func() {
			for i, l := range lines {
				look := s.Of(fill, s.Gap(14), s.Padding(10, 0))
				newOS := i == 0 || lines[i-1].t.OsCode != l.t.OsCode
				if newOS && i > 0 {
					look = s.Of(look, ruleTop)
				}
				ui.Row().Style(look).Children(func() {
					name := ""
					if newOS {
						name = cat.osName(l.t.OsCode)
					}
					ui.Text(name).Style(tStrong, s.Width(76), s.NoShrink(true))
					ui.Column().Style(s.Width(104), s.NoShrink(true)).Children(func() {
						ui.Text(archName(l.t.ArchCode)).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(cInk))
						switch l.t.SupportMode {
						case "native":
							ui.Text(l.t.Libc).Style(tSmall)
						case "emulated":
							ui.Text(m.word(modeWords, "emulated")).Style(tSmall, s.TextColor(cWarn), s.FontWeight(s.Medium))
						default:
							ui.Text(m.word(modeWords, string(l.t.SupportMode))).Style(tSmall)
						}
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(m.word(formatWords, l.f.PackageFormat)).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(cInk))
						ui.Text(l.f.Filename).Style(tMono, s.SingleLine(true)).Tooltip(l.f.Filename)
					})
					ui.Text(bytesText(l.f.SizeBytes)).Style(s.FontSize(13.5), s.TextColor(cInk), s.Width(64), s.TextAlign(s.End), s.NoShrink(true))
					ui.Text(m.word(signatureWords, l.f.SignatureStatus)).Style(tSmall, s.Width(124), s.NoShrink(true))
					ui.Box().Style(s.Width(142), s.NoShrink(true), s.Align(s.Start)).Children(func() {
						m.securityBadge(Security{Status: string(l.f.SecurityStatus)}, false, false).Style(s.AlignSelf(s.Start))
					})
					stop := l.f.SecurityStatus == statusQuarantined || l.f.LifecycleStatus != "active"
					label := m.tr("Get", "获取")
					if stop {
						label = m.tr("Blocked", "已拦截")
					}
					b := ui.Button(label).Label(label+" "+l.f.Filename).Style(quiet, s.Width(76), s.Justify(s.Center)).OnClick(func() {
						m.plan.Set(PlanKey{Slug: a.Slug, OS: l.t.OsCode, Arch: l.t.ArchCode, Format: l.f.PackageFormat, Emulated: l.t.SupportMode == "emulated"})
					})
					if stop {
						b.Style(s.TextColor(cBad))
					}
				})
			}
		})
	})
}

func (m *Model) evidence(d *hellonewappsdk.AppDetail) {
	ui.Column().Style(card, fill, s.Gap(12)).Children(func() {
		ui.Text(m.tr("Zero-WebView evidence", "零 WebView 证据")).Style(tHeading)
		if len(d.EvidenceClaims) == 0 {
			ui.Text(m.tr("No evidence has been recorded for this app yet.", "该应用暂无证据记录。")).Style(tBody)
		}
		for _, e := range d.EvidenceClaims {
			ink := cInk3
			switch e.Status {
			case "verified":
				ink = cGood
			case "failed":
				ink = cBad
			case "expired":
				ink = cWarn
			}
			ui.Column().Style(fill, ruleTop, s.Padding(12, 0, 0, 0), s.Gap(4)).Children(func() {
				ui.Row().Style(fill, s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(m.word(claimWords, e.ClaimType)).Style(tStrong)
					ui.Text(m.word(claimStatusWords, e.Status)).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(ink))
				})
				ui.Text(e.Summary).Style(tBody)
				ui.Text(strings.TrimSpace(fmt.Sprintf(m.tr("Checked by %s, %s", "%s 核查，%s"), e.VerifiedBy, dateText(val(e.VerifiedAt), m.locale.Peek())))).Style(tSmall)
			})
		}
	})
}

func (m *Model) capabilities(d *hellonewappsdk.AppDetail) {
	if len(d.Capabilities) == 0 {
		return
	}
	ui.Column().Style(card, fill, s.Gap(4)).Children(func() {
		ui.Text(m.tr("Capabilities", "能力")).Style(tHeading, s.Padding(0, 0, 6, 0))
		for _, k := range d.Capabilities {
			ui.Row().Style(fill, ruleTop, s.Padding(8, 0), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
				ui.Text(k.Name).Style(s.FontSize(13.5), s.TextColor(cInk))
				m.support(string(k.SupportLevel))
			})
		}
	})
}

// layerOf puts a scan record in one of the four security layers.
func layerOf(r hellonewappsdk.SecurityScanRecord) int {
	switch {
	case r.Provider == "signature" || r.Provider == "slsa":
		return 0
	case r.ScanMode == "cloud_upload":
		return 3
	case r.Provider == "clamav" || r.Provider == "yara_x" || r.ScanMode == "local_static":
		return 2
	}
	return 1
}

func (m *Model) security(a App, d *hellonewappsdk.AppDetail, assets []hellonewappsdk.AssetInfo) {
	type record struct {
		file string
		r    hellonewappsdk.SecurityScanRecord
	}
	var layers [4][]record
	scanned := 0
	var signatures []string
	for _, f := range assets {
		if len(val(f.SecurityScans)) > 0 {
			scanned++
		}
		for _, r := range val(f.SecurityScans) {
			layers[layerOf(r)] = append(layers[layerOf(r)], record{f.Filename, r})
		}
		if w := m.word(signatureWords, f.SignatureStatus); !slices.Contains(signatures, w) {
			signatures = append(signatures, w)
		}
	}
	words := [4][2]string{
		{m.tr("Signature and provenance", "签名与来源"), m.tr("Who signed the file, and whether the build is attested.", "文件由谁签名，构建过程是否有溯源证明。")},
		{m.tr("Hash lookup", "哈希查询"), m.tr("The hash checked against threat intelligence. Nothing is uploaded.", "用文件哈希查询威胁情报服务，不上传文件。")},
		{m.tr("Isolated local scan", "隔离环境本地扫描"), m.tr("ClamAV and YARA-X, run in our own sandbox.", "在自建沙箱中运行 ClamAV 与 YARA-X。")},
		{m.tr("Authorised cloud upload", "授权云端上传"), m.tr("Only for files whose license allows redistribution.", "仅限许可证允许再分发的文件。")},
	}
	ui.Column().Style(card, fill, s.Gap(12)).Children(func() {
		ui.Row().Style(fill, s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(m.tr("Security report", "安全报告")).Style(tHeading)
			m.securityBadge(a.Security, false, true)
		})
		ui.Text(fmt.Sprintf(m.tr("%d of %d files in this release have their own scan record.", "该版本 %[2]d 个文件中，%[1]d 个有独立扫描记录。"), scanned, len(assets))).Style(tSmall)
		for i, w := range words {
			ui.Column().Style(fill, ruleTop, s.Padding(12, 0, 0, 0), s.Gap(3)).Children(func() {
				ui.Text(w[0]).Style(tStrong)
				ui.Text(w[1]).Style(tSmall)
				if i == 0 && len(signatures) > 0 {
					ui.Text(strings.Join(signatures, ", ")).Style(tBody, s.TextColor(cInk))
				}
				for _, rec := range layers[i] {
					ink := cWarn
					switch rec.r.Verdict {
					case "clean":
						ink = cGood
					case "malicious":
						ink = cBad
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
						ui.Text(m.word(providerWords, rec.r.Provider)+":").Style(tBody, s.TextColor(cInk))
						ui.Text(m.word(verdictWords, rec.r.Verdict)).Style(tBody, s.TextColor(ink), s.FontWeight(s.Medium))
						if rec.r.EnginesTotal > 0 {
							ui.Text(fmt.Sprintf(m.tr("%d of %d engines flagged it", "%[2]d 个引擎中有 %[1]d 个报毒"), rec.r.MaliciousCount+rec.r.SuspiciousCount, rec.r.EnginesTotal)).Style(tBody)
						}
					})
					ui.Text(rec.file+", "+dateText(rec.r.ScannedAt, m.locale.Peek())).Style(tSmall, s.SingleLine(true))
				}
				if i > 0 && len(layers[i]) == 0 {
					t := m.tr("No record yet", "暂无记录")
					if i == 3 && d.RedistributionPolicy == "denied" {
						t = m.tr("Not permitted by this app’s license", "该应用的许可证不允许")
					}
					ui.Text(t).Style(tBody, s.TextColor(cInk3))
				}
			})
		}
		if a.Security.Status == statusHeuristic {
			ui.Column().Style(fill, s.Background(cWarnTint), s.Radius(10), s.Padding(12, 14), s.Gap(3)).Children(func() {
				ui.Text(m.word(statusMeaning, statusHeuristic)).Style(tBody, s.TextColor(cWarn), s.FontWeight(s.Medium))
				ui.Text(a.Security.Note).Style(tSmall, s.TextColor(cInk2))
			})
		}
		ui.Column().Style(fill, s.Background(cSunken), s.BorderWidth(1), s.BorderColor(cLine), s.Radius(10), s.Padding(12, 14), s.Gap(3)).Children(func() {
			ui.Text(m.tr("Disclaimer", "安全提示")).Style(tSmall, s.FontWeight(s.Medium), s.TextColor(cInk))
			ui.Text(m.tr(
				"This report is generated from automated signature checks, threat-intelligence hash lookups, and sandboxed static scans on the day tested. It is for reference only and cannot 100% guarantee software safety. Verify the official publisher and SHA-256 checksum before running.",
				"本报告基于检测当天的签名校验、哈希威胁情报与隔离沙箱静态扫描结果自动生成，仅供参考，无法 100% 保障软件安全程度。下载与运行前请自行核实开发者官方来源与 SHA-256 校验和。",
			)).Style(tSmall, s.TextColor(cInk2))
		})
	})
}

func (m *Model) performance(a App, d *hellonewappsdk.AppDetail) {
	if len(d.Benchmarks) == 0 {
		return
	}
	b := d.Benchmarks[0]
	ui.Column().Style(fill, s.Gap(14)).Children(func() {
		sectionHead(m.tr("Performance", "性能"), fmt.Sprintf(m.tr("Median of %d runs on %s.", "%[2]s，%[1]d 次运行取中位数。"), b.SampleCount, b.HardwareProfile), nil)
		ui.Box().Style(twoUp, s.Gap(40), s.Align(s.Start)).Children(func() {
			ui.Column().Style(ruleTop).Children(func() {
				kv(m.tr("Cold start", "冷启动"), m.missing(msText(val(b.ColdStartMedianMs))))
				kv(m.tr("Slowest 5%", "最慢 5%"), m.missing(msText(val(b.ColdStartP95Ms))))
				kv(m.tr("Idle memory", "空闲内存")+" ("+m.word(metricWords, b.MemoryMetricKind)+")", m.missing(bytesText(val(b.IdleMemoryBytes))))
				if b.IdleCpuPct != nil {
					kv(m.tr("Idle CPU", "空闲 CPU"), fmt.Sprintf("%.1f%%", *b.IdleCpuPct))
				}
			})
			if len(a.Replaces) > 0 {
				if sub, ok := m.catalog.Peek().subject(a.Replaces[0]); ok {
					ui.Column().Style(s.Gap(16)).Children(func() {
						m.footprint(a, sub)
						linkButton(fmt.Sprintf(m.tr("Alternatives to %s", "%s 的替代方案"), sub.Name), func() { m.open(Route{pageSubject, sub.Slug}) })
					})
				}
			}
		})
	})
}
