package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	s "github.com/egoist/mygo/style"
)

// pressable is a button with none of a button's look: cards and rows that open
// something, with the keyboard and accessibility of a real button.
func pressable(label string, onClick func(), look s.Attr, content func()) ui.Element {
	return ui.Button("").Label(label).OnClick(onClick).Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Padding(0), s.Gap(0),
		s.Background(s.Transparent), s.BorderWidth(0), s.Shadow([]s.BoxShadow{}), s.MinHeight(0), s.FontWeight(s.Regular),
		s.Hover(), s.Pressed(), s.Cursor(s.CursorPointer), look,
	).Children(content)
}

func linkButton(label string, onClick func()) ui.Element {
	return pressable(label, onClick, s.Of(s.AlignSelf(s.Start), s.Radius(6)), func() {
		ui.Text(label).Style(textLink, s.GroupHover(s.Underline(true)), s.NoWrap(true))
	}).Group()
}

func iconButton(ic *ui.SVG, label string, onClick func()) ui.Element {
	return ui.Button("").Label(label).Tooltip(label).OnClick(onClick).
		Style(quiet, s.Width(34), s.Height(34), s.Padding(0), s.Align(s.Center), s.Justify(s.Center)).
		Children(func() { ui.Icon(ic).Style(s.FontSize(16)) })
}

func spacer() { ui.Box().Style(s.Grow(1)) }

// appIcon shows an app's icon on its accent, or its initial when there is none.
func appIcon(a App, size float32) ui.Element {
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size*0.225), s.Overflow(s.Clip), s.Background(accentOf(a.Accent)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		if a.IconURL == "" {
			ui.Text(initial(a.Name)).Style(s.FontSize(size*0.44), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#ffffff")))
			return
		}
		netimage.Image(a.IconURL, netimage.Options{MaxSide: int(size * 3), Placeholder: accentOf(a.Accent)}).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

func initial(name string) string {
	for _, r := range name {
		return string(r)
	}
	return "?"
}

// shot is a screenshot on a plate of the theme it was captured in.
func shot(url, theme, alt string, maxSide int, look ...s.Attr) ui.Element {
	plate := cPlateLight
	if theme == "dark" {
		plate = cPlateDark
	}
	return ui.Box().Label(alt).Role(ui.RoleImage).Style(s.Of(fill, s.AspectRatio(1.6), s.Background(plate), s.Overflow(s.Clip)), s.Of(look...)).Children(func() {
		if url != "" {
			netimage.Image(url, netimage.Options{MaxSide: maxSide, Placeholder: plate}).Style(s.Width(s.Fill), s.Height(s.Fill))
		}
	})
}

// glyph is the build glyph: a row per system, a column per CPU. Filled is
// native, a ring is emulated, faint is no build.
func (m *Model) glyph(ts []Target, size float32) ui.Element {
	c := m.catalog.Peek()
	gap := size * 0.4
	w := float32(len(c.CoveredArch))*(size+gap) - gap
	h := float32(len(c.CoveredOS))*(size+gap) - gap
	text := targetText(ts, c, m.word(modeWords, "emulated"))
	if text == "" {
		text = m.tr("No matching build", "没有匹配的安装包")
	}
	return ui.Box().Role(ui.RoleImage).Label(text).Tooltip(text).Style(s.Width(max(w, 0)), s.Height(max(h, 0)), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		for y, os := range c.CoveredOS {
			for x, arch := range c.CoveredArch {
				cell := ui.Rect{X: r.X + float32(x)*(size+gap), Y: r.Y + float32(y)*(size+gap), W: size, H: size}
				switch cellOf(ts, os, arch) {
				case "native":
					p.Fill(cell, cInk, size*0.28)
				case "":
					p.Fill(cell, cLine, size*0.28)
				default:
					p.Border(cell, cWarn, 1.5, size*0.28)
				}
			}
		}
	})
}

// securityBadge always pairs an icon with words; colour is never the only cue.
func (m *Model) securityBadge(sec Security, withSignature, pill bool) ui.Element {
	ic, ink, tint := icUnknown, cInk3, cSunken
	switch sec.Status {
	case statusClean:
		ic, ink, tint = icClean, cGood, cGoodTint
	case statusHeuristic:
		ic, ink, tint = icHeuristic, cWarn, cWarnTint
	case statusQuarantined:
		ic, ink, tint = icBlocked, cBad, cBadTint
	}
	e := ui.Row().Style(s.Gap(5), s.NoShrink(true), s.TextColor(ink), s.AlignSelf(s.Center)).Tooltip(m.word(statusMeaning, sec.Status)).Children(func() {
		ui.Icon(ic).Style(s.FontSize(14))
		ui.Text(m.badgeText(sec, withSignature)).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.NoWrap(true))
	})
	if pill {
		e.Style(s.Background(tint), s.Radius(999), s.Padding(3, 10, 3, 8))
	}
	return e
}

func (m *Model) fixtureBadge() ui.Element {
	return ui.Text(m.tr("Sample data", "示例数据")).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(cInk3), s.NoWrap(true), s.NoShrink(true),
		s.BorderWidth(1), s.BorderColor(cLineStrong), s.BorderStyle(s.Dashed), s.Radius(5), s.Padding(1, 6), s.AlignSelf(s.Center)).
		Tooltip(m.tr("Development sample data. Versions, scans and benchmarks are illustrative.", "开发示例数据，版本、扫描与性能数字仅作演示。"))
}

func (m *Model) support(level string) ui.Element {
	mark, ink := "?", cInk3
	switch level {
	case "present":
		mark, ink = "●", cInk
	case "partial":
		mark, ink = "◐", cInk
	case "absent":
		mark = "○"
	}
	return ui.Row().Style(s.Gap(7), s.TextColor(ink)).Children(func() {
		ui.Text(mark).Style(s.Width(14), s.FontSize(12), s.TextAlign(s.Center))
		ui.Text(m.word(supportWords, level)).Style(s.FontSize(13.5), s.NoWrap(true))
	})
}

type bar struct {
	Name   string
	Value  int64
	Strong bool
}

// bars compares sizes on one scale: the app emphasised, the rest neutral, every
// value printed beside its bar.
func bars(title string, rows ...bar) {
	var top int64 = 1
	for _, r := range rows {
		top = max(top, r.Value)
	}
	ui.Column().Style(fill, s.Gap(8)).Children(func() {
		ui.Text(title).Style(tSmall, s.FontWeight(s.Medium))
		for _, r := range rows {
			ink, tone := cInk2, cLineStrong
			weight := s.Regular
			if r.Strong {
				ink, tone, weight = cInk, cAccentFill, s.Semibold
			}
			ui.Row().Style(fill, s.Gap(10)).Children(func() {
				ui.Text(r.Name).Style(s.Width(142), s.NoShrink(true), s.SingleLine(true), s.FontSize(13), s.FontWeight(weight), s.TextColor(ink))
				ui.Row().Style(s.Grow(1), s.Gap(8)).Children(func() {
					ui.Box().Style(s.Width(s.Percent(max(1, 76*float32(r.Value)/float32(top)))), s.Height(14), s.Radius(0, 4, 4, 0), s.Background(tone))
					ui.Text(bytesText(r.Value)).Style(s.FontSize(13), s.FontWeight(weight), s.TextColor(ink), s.NoWrap(true))
				})
			})
		}
	})
}

func sectionHead(title, sub string, action func()) {
	ui.Row().Style(fill, s.Justify(s.SpaceBetween), s.Align(s.End), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Gap(3), s.Grow(1)).Children(func() {
			ui.Text(title).Style(tTitle).Role(ui.RoleHeading)
			if sub != "" {
				ui.Text(sub).Style(tBody)
			}
		})
		if action != nil {
			action()
		}
	})
}

func emptyState(title, body, action string, onClick func()) {
	ui.Column().Style(fill, s.Align(s.Center), s.Gap(6), s.Padding(48, 24), s.Radius(16), s.BorderWidth(1), s.BorderStyle(s.Dashed), s.BorderColor(cLineStrong)).Children(func() {
		ui.Text(title).Style(tHeading, s.TextAlign(s.Center))
		if body != "" {
			ui.Text(body).Style(tBody, s.TextAlign(s.Center), s.MaxWidth(420))
		}
		if action != "" {
			ui.Button(action).OnClick(onClick).Style(quiet, s.Margin(10, 0, 0, 0))
		}
	})
}

func skeleton(rows int) {
	ui.Column().Style(fill, s.Gap(14)).Children(func() {
		for range rows {
			ui.Box().Style(fill, s.Height(64), s.Radius(12), s.Background(cSunken))
		}
	})
}

// kv is one line of a facts table.
func kv(name, value string) {
	if value == "" {
		return
	}
	ui.Row().Style(fill, ruleLow, s.Padding(9, 0), s.Gap(16), s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(name).Style(s.FontSize(13.5), s.TextColor(cInk3))
		ui.Text(value).Style(s.FontSize(13.5), s.TextColor(cInk), s.TextAlign(s.End), s.MinWidth(0))
	})
}

// appCard is the picture-led card of the front page.
func (m *Model) appCard(a App, large bool) {
	iconSize, pad := float32(48), float32(20)
	if large {
		iconSize, pad = 64, 28
	}
	pressable(a.Name, func() { m.openApp(a.Slug) }, s.Of(tile, s.Background(washOf(a.Accent)), s.Grow(1), s.MinWidth(0)), func() {
		ui.Column().Style(fill, s.Grow(1), s.Padding(pad, pad, 0, pad), s.Gap(14)).Children(func() {
			ui.Row().Style(fill, s.Gap(14), s.Align(s.Start)).Children(func() {
				appIcon(a, iconSize)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Text(m.tr("Editor’s pick", "编辑精选")).Style(tSmall, s.TextColor(cInk2))
						if a.Fixture {
							m.fixtureBadge()
						}
					})
					ui.Text(a.Name).Style(tTitle, s.SingleLine(true))
					ui.Text(a.Tagline).Style(tBody, s.MaxLines(2))
				})
			})
			ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
				m.securityBadge(a.Security, false, true)
				ui.Text(systemsText(a.Targets, m.catalog.Peek(), m.word(modeWords, "emulated"))).Style(tSmall, s.TextColor(cInk2), s.AlignSelf(s.Center))
				if large {
					m.glyph(a.Targets, 7)
				}
			})
			if a.ShotURL != "" {
				spacer()
				// The picture runs off the bottom edge of the tile.
				h := float32(150)
				if large {
					h = 250
				}
				ui.Box().Style(fill, s.Height(h), s.Radius(10, 10, 0, 0), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
					shot(a.ShotURL, a.ShotTheme, a.Name, 1400, s.NoShrink(true))
				})
			}
		})
	})
}

// appRow is a dense list row. In a virtual list the caller gives it its height.
func (m *Model) appRow(a App) {
	pressable(a.Name, func() { m.openApp(a.Slug) }, s.Of(fill, ruleLow, s.Radius(0), s.Hover(s.Background(cSunken))), func() {
		ui.Row().Style(fill, s.Height(83), s.Gap(14), s.Padding(0, 10)).Children(func() {
			appIcon(a, 48)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text(a.Name).Style(tStrong, s.SingleLine(true))
					if a.Fixture {
						m.fixtureBadge()
					}
				})
				ui.Text(a.Tagline).Style(s.FontSize(13.5), s.TextColor(cInk2), s.SingleLine(true))
				ui.Row().Style(s.Gap(12)).Children(func() {
					m.securityBadge(a.Security, false, false)
					for _, t := range []string{bytesText(a.SizeBytes), m.wordOrNone(priceWords, a.Price)} {
						if t != "" {
							ui.Text(t).Style(tSmall, s.NoWrap(true))
						}
					}
				})
			})
			ui.Text(systemsText(a.Targets, m.catalog.Peek(), m.word(modeWords, "emulated"))).Style(tSmall, s.NoWrap(true))
			m.glyph(a.Targets, 7)
		})
	})
}

func (m *Model) wordOrNone(table map[string][2]string, code string) string {
	if code == "" {
		return ""
	}
	return m.word(table, code)
}

func (m *Model) appRows(apps []App) {
	ui.Column().Style(fill, ruleTop).Children(func() {
		for _, a := range apps {
			m.appRow(a)
		}
	})
}

func (m *Model) missing(v string) string {
	if v == "" {
		return m.tr("Not measured", "未测量")
	}
	return v
}

func percent(ratio float32) string { return fmt.Sprintf("%.0f%%", ratio*100) }
