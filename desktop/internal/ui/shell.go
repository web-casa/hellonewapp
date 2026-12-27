package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"

	s "github.com/egoist/mygo/style"
)

// viewKey is what a page is made from; a change of any part makes it again.
type viewKey struct {
	Route    Route
	Revision int
}

// Root is the window's view.
func (m *Model) Root() {
	c := ui.Current()
	if !m.localeWasChosen && strings.HasPrefix(ui.Untrack(c.Locale), "zh") {
		m.locale.Set("zh")
	}
	ui.Watch(m.appearance.Get, func(a, _ int) {
		switch a {
		case alwaysLight:
			c.SetTheme(lightTheme)
		case alwaysDark:
			c.SetTheme(darkTheme)
		default:
			c.SetTheme(nil)
			c.SetThemes(lightTheme, darkTheme)
		}
		if m.o.OnAppearance != nil {
			m.o.OnAppearance(a)
		}
	})
	m.load(c)
	if m.o.Downloader != nil {
		m.o.Downloader.SetCallbacks(func(_ downloader.Task) {
			c.Post(func() { m.tasks.Set(m.o.Downloader.List()) })
		}, func(t downloader.Task) {
			if m.o.Installer != nil {
				go func() {
					_, _ = m.o.Installer.RecordVerifiedDownload(context.Background(), installer.ExtractRequest{
						AppSlug:         t.AppSlug,
						AppName:         t.AppName,
						Version:         t.Version,
						OS:              t.OS,
						Arch:            t.Arch,
						PackageFormat:   t.PackageFormat,
						Filename:        t.Filename,
						ArchivePath:     t.DestPath,
						ExpectedSHA256:  t.ExpectedSHA256,
						SecurityStatus:  t.SecurityStatus,
						UpstreamSigStat: t.SignatureStatus,
					})
					c.Post(func() {
						m.tasks.Set(m.o.Downloader.List())
						m.receipts.Set(m.o.Installer.List())
						c.Toast(m.tr("Verified: ", "已校验：") + t.Filename)
					})
				}()
				return
			}
			c.Post(func() {
				m.tasks.Set(m.o.Downloader.List())
				c.Toast(m.tr("Verified: ", "已校验：") + t.Filename)
			})
		})
	}

	pal := command.NewState()
	m.palette = pal.Open
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { pal.Open.Set(!pal.Open.Peek()) })
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { m.open(Route{Page: pageSettings}) })
	ui.Shortcut(ui.Cmd, ui.KeyR, func() { m.load(c) })
	ui.Shortcut(ui.Alt, ui.KeyLeft, m.back)
	ui.Shortcut(ui.Cmd, ui.KeyBracketLeft, m.back)
	for i, k := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6} {
		page := sidebarPages[i]
		ui.Shortcut(ui.Cmd, k, func() { m.open(Route{Page: page}) })
	}

	ui.DynamicOn(m.locale.Get, func(string) {
		ui.Row().Style(fill, s.Height(s.Fill), s.Align(s.Stretch), s.Background(cBg)).Children(func() {
			m.sidebar(c)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
				m.offlineBanner(c)
				ui.DynamicOn(func() viewKey { return viewKey{m.route.Get(), m.revision.Get()} }, func(k viewKey) { m.page(k) })
			})
		})
		m.commandPalette(c, pal)
		m.planDialog()
	})
}

var sidebarPages = []string{pageDiscover, pageBrowse, pageAlternatives, pageCLI, pageDownloads, pageLists, pageSettings}

func (m *Model) pageName(p string) string {
	switch p {
	case pageDiscover:
		return m.tr("Discover", "发现")
	case pageBrowse:
		return m.tr("Browse", "浏览")
	case pageAlternatives:
		return m.tr("Alternatives", "替代方案")
	case pageCLI:
		return m.tr("CLI Zone", "命令行专区")
	case pageDownloads:
		return m.tr("Downloads", "下载")
	case pageLists:
		return m.tr("Lists", "收藏")
	}
	return m.tr("Settings", "设置")
}

func pageIcon(p string) *ui.SVG {
	switch p {
	case pageDiscover:
		return icDiscover
	case pageBrowse:
		return icBrowse
	case pageAlternatives:
		return icSwap
	case pageCLI:
		return icTerminal
	case pageDownloads:
		return icDownload
	case pageLists:
		return icBookmark
	}
	return icSettings
}

func (m *Model) sidebar(c *ui.Context) {
	ui.Column().Style(s.Width(216), s.NoShrink(true), s.Height(s.Fill), s.Padding(18, 12, 14, 12), s.Gap(4), s.BorderWidth(0, 1, 0, 0), s.BorderColor(cLine)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Padding(0, 8, 14, 8)).Children(func() {
			brandMark()
			ui.Text("HelloNewAPP").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(cInk))
		})
		search := m.tr("Search", "搜索")
		pressable(search, func() { m.palette.Set(true) }, s.Of(fill, s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLineStrong), s.Radius(10), s.Margin(0, 0, 12, 0)), func() {
			ui.Row().Style(fill, s.Gap(8), s.Padding(8, 10), s.TextColor(cInk3)).Children(func() {
				ui.Icon(icSearch).Style(s.FontSize(15))
				ui.Text(search).Style(s.Grow(1), s.FontSize(13.5))
				ui.Text(ui.ShortcutText(ui.Cmd, ui.KeyK)).Style(s.FontSize(12))
			})
		})
		for i, p := range sidebarPages {
			if i == 4 {
				ui.Text(m.tr("Library", "我的")).Style(tSmall, s.FontWeight(s.Medium), s.Padding(14, 10, 4, 10))
			}
			m.sidebarItem(p)
		}
		spacer()
		m.connection(c)
	})
}

func (m *Model) sidebarItem(p string) {
	name := m.pageName(p)
	here := func() bool {
		r := m.route.Get()
		return r.Page == p || (r.Page == pageSubject && p == pageAlternatives) || (r.Page == pageApp && p == pageBrowse)
	}
	pressable(name, func() { m.open(Route{Page: p}) }, s.Of(fill, s.Radius(9), s.Hover(s.Background(cSunken))), func() {
		ui.Row().Style(fill, s.Gap(10), s.Padding(8, 10), s.TextColor(cInk2), s.When(here, s.TextColor(cInk))).Children(func() {
			ui.Icon(pageIcon(p)).Style(s.FontSize(16))
			ui.Text(name).Style(s.Grow(1), s.FontSize(14), s.FontWeight(s.Medium))
			count := func() int {
				switch p {
				case pageDownloads:
					return len(m.tasks.Get()) + len(m.plans.Get())
				case pageLists:
					return len(m.saved.Get())
				}
				return 0
			}
			ui.Show(func() bool { return count() > 0 }, func() {
				ui.Text(func() string { return fmt.Sprint(count()) }).Style(tSmall)
			})
		})
	}).Style(s.When(here, s.Background(cSunken))).Checked(here)
}

// connection says where the catalog came from, and lets the user ask again.
func (m *Model) connection(c *ui.Context) {
	ui.Row().Style(fill, s.Gap(8), s.Padding(6, 4, 0, 10)).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(func() s.Color {
			if m.catalog.Get().Source == SourceLive {
				return cGood
			}
			return cWarn
		}))
		ui.Text(func() string {
			switch cat := m.catalog.Get(); {
			case m.loading.Get():
				return m.tr("Updating", "更新中")
			case cat.Source == SourceLive:
				return m.tr("Catalog up to date", "目录已更新")
			case cat.Source == SourceSnapshot:
				return m.tr("Offline snapshot", "离线快照")
			}
			return m.tr("Offline", "离线")
		}).Style(tSmall, s.Grow(1), s.SingleLine(true))
		ui.Button("").Label(m.tr("Refresh catalog", "刷新目录")).Tooltip(m.tr("Refresh catalog", "刷新目录")).Disabled(m.loading).OnClick(func() { m.load(c) }).
			Style(s.Background(s.Transparent), s.BorderWidth(0), s.Shadow([]s.BoxShadow{}), s.Width(28), s.Height(28), s.Padding(0), s.TextColor(cInk3), s.Hover(s.Background(cSunken))).
			Children(func() { ui.Icon(icRefresh).Style(s.FontSize(14)) })
	})
}

func (m *Model) offlineBanner(c *ui.Context) {
	ui.Show(func() bool { return !m.loading.Get() && m.catalog.Get().Source == SourceSnapshot }, func() {
		ui.Row().Role(ui.RoleStatus).Style(fill, s.NoShrink(true), s.Padding(10, 32), s.Gap(12), s.Background(cWarnTint)).Children(func() {
			at := m.catalog.Peek().At.Local()
			ui.Text(fmt.Sprintf(m.tr("Can’t reach HelloNewAPP. Showing the catalog saved on %s at %s; downloads and details need a connection.", "无法连接 HelloNewAPP。当前显示 %s %s 保存的目录，下载与详情需要联网。"), dateText(at, m.locale.Peek()), at.Format("15:04"))).Style(s.FontSize(13), s.TextColor(cInk), s.Grow(1))
			linkButton(m.tr("Try again", "重试"), func() { m.load(c) })
		})
	})
}

func brandMark() {
	ui.Box().Style(s.Width(20), s.Height(20), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		for y := range 3 {
			for x := range 3 {
				ink := cInk
				if x == 1 && y == 1 {
					ink = cAccent
				} else if x == 2 && y == 0 {
					ink = cLineStrong
				}
				p.Fill(ui.Rect{X: r.X + float32(x)*7, Y: r.Y + float32(y)*7, W: 6, H: 6}, ink, 1.7)
			}
		}
	})
}

// page makes the view of a route.
func (m *Model) page(k viewKey) {
	cat := m.catalog.Peek()
	if k.Revision == 0 {
		ui.Column().Style(page).Children(func() { skeleton(6) })
		return
	}
	// Settings and saved files are local; everything else needs a catalog.
	local := k.Route.Page == pageSettings || k.Route.Page == pageDownloads
	if cat.Source == SourceNone && !local {
		c := ui.Current()
		ui.Column().Style(page).Children(func() {
			emptyState(m.tr("Can’t reach HelloNewAPP", "无法连接 HelloNewAPP"), m.tr("There is no saved catalog on this computer yet. Check your connection and try again.", "这台电脑上还没有保存的目录，请检查网络后重试。"), m.tr("Try again", "重试"), func() { m.load(c) })
		})
		return
	}
	switch k.Route.Page {
	case pageBrowse:
		m.browse(false)
	case pageCLI:
		m.browse(true)
	case pageAlternatives:
		m.alternatives()
	case pageSubject:
		m.subject(k.Route.Slug)
	case pageApp:
		m.app(k.Route.Slug)
	case pageDownloads:
		m.downloads()
	case pageLists:
		m.lists()
	case pageSettings:
		m.settings()
	default:
		m.discover()
	}
}

func scrollPage(content func()) {
	ui.ScrollView().Style(s.Grow(1), fill).Children(func() {
		ui.Column().Style(fill, s.Align(s.Center)).Children(func() {
			ui.Column().Style(page, s.MaxWidth(1120)).Children(content)
		})
	})
}

func (m *Model) pageTitle(title, lede string) {
	ui.Column().Style(fill, s.Gap(6)).Children(func() {
		ui.Text(title).Style(tDisplay).Role(ui.RoleHeading)
		if lede != "" {
			ui.Text(lede).Style(s.FontSize(15), s.LineHeight(1.5), s.TextColor(cInk2), s.MaxWidth(620))
		}
	})
}

func (m *Model) backButton() {
	ui.Show(func() bool { return len(m.history.Get()) > 0 }, func() {
		iconButton(icBack, m.tr("Back", "返回"), m.back).Style(s.AlignSelf(s.Start))
	})
}

func (m *Model) commandPalette(c *ui.Context, pal *command.State) {
	pal.Label = m.tr("Search HelloNewAPP", "搜索 HelloNewAPP")
	pal.Placeholder = m.tr("Search apps, alternatives, actions…", "搜索应用、替代方案、操作…")
	pal.EmptyText = m.tr("No matches", "没有结果")
	pal.Width, pal.Height = 620, 380
	items := ui.NewMemoFunc(func() []command.Item {
		cat := m.catalog.Get()
		var out []command.Item
		for _, a := range cat.Apps {
			// What an app replaces is a keyword: typing "typora" finds Velotype.
			out = append(out, command.Item{ID: "app:" + a.Slug, Title: a.Name, Detail: m.badgeText(a.Security, false), Keywords: strings.Join(append(append([]string{a.Slug, a.Language}, a.Replaces...), a.Categories...), " ")})
		}
		for _, x := range cat.Subjects {
			out = append(out, command.Item{ID: "subject:" + x.Slug, Title: fmt.Sprintf(m.tr("Alternatives to %s", "%s 的替代方案"), x.Name), Detail: m.countAlternatives(x.Count), Keywords: x.Slug + " replace 替代"})
		}
		for i, p := range sidebarPages {
			it := command.Item{ID: "page:" + p, Title: m.pageName(p), Detail: m.tr("Go to", "前往"), Keywords: p}
			if i < 6 {
				it.Shortcut = command.Shortcut{Mods: ui.Cmd, Key: ui.Key1 + ui.Key(i)}
			}
			out = append(out, it)
		}
		return append(out,
			command.Item{ID: "do:theme", Title: m.tr("Switch light / dark", "切换浅色 / 深色"), Keywords: "theme appearance 主题"},
			command.Item{ID: "do:language", Title: m.tr("切换到中文", "Switch to English"), Keywords: "language chinese english 语言"},
			command.Item{ID: "do:refresh", Title: m.tr("Refresh catalog", "刷新目录"), Keywords: "reload 更新", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyR}},
		)
	}, nil)
	command.Palette(pal, items, func(id string) {
		kind, arg, _ := strings.Cut(id, ":")
		switch kind {
		case "app":
			m.openApp(arg)
		case "subject":
			m.open(Route{pageSubject, arg})
		case "page":
			m.open(Route{Page: arg})
		}
		switch id {
		case "do:theme":
			if ui.Untrack(c.Theme).Dark {
				m.setAppearance(alwaysLight)
			} else {
				m.setAppearance(alwaysDark)
			}
		case "do:language":
			m.setLocale(c, m.tr("zh", "en"))
		case "do:refresh":
			m.load(c)
	if m.o.Downloader != nil {
		m.o.Downloader.SetCallbacks(func(_ downloader.Task) {
			c.Post(func() { m.tasks.Set(m.o.Downloader.List()) })
		}, func(t downloader.Task) {
			if m.o.Installer != nil {
				go func() {
					_, _ = m.o.Installer.RecordVerifiedDownload(context.Background(), installer.ExtractRequest{
						AppSlug:         t.AppSlug,
						AppName:         t.AppName,
						Version:         t.Version,
						OS:              t.OS,
						Arch:            t.Arch,
						PackageFormat:   t.PackageFormat,
						Filename:        t.Filename,
						ArchivePath:     t.DestPath,
						ExpectedSHA256:  t.ExpectedSHA256,
						SecurityStatus:  t.SecurityStatus,
						UpstreamSigStat: t.SignatureStatus,
					})
					c.Post(func() {
						m.tasks.Set(m.o.Downloader.List())
						m.receipts.Set(m.o.Installer.List())
						c.Toast(m.tr("Verified: ", "已校验：") + t.Filename)
					})
				}()
				return
			}
			c.Post(func() {
				m.tasks.Set(m.o.Downloader.List())
				c.Toast(m.tr("Verified: ", "已校验：") + t.Filename)
			})
		})
	}
		}
	})
}
