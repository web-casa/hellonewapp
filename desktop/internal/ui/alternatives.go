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

func (m *Model) alternatives() {
	scrollPage(func() {
		m.pageTitle(m.tr("Native alternatives", "原生替代方案"), m.tr("Pick the app you want to leave behind. We show what each replacement does, what it doesn’t, and what we haven’t verified.", "选一款想换掉的软件。每个替代能做什么、不能做什么、哪些还没核验，都会写明。"))
		if len(m.catalog.Peek().Subjects) == 0 {
			emptyState(m.tr("Alternatives need a connection", "替代方案需要联网"), "", "", nil)
			return
		}
		m.subjectGrid()
	})
}

func levelOf(c hellonewappsdk.AlternativeCandidate, code string) string {
	for _, k := range c.Capabilities {
		if k.CapabilityCode == code {
			return string(k.SupportLevel)
		}
	}
	return "unknown"
}

// ruledOut says why a candidate fails the filters, or "" when it passes.
// Unknown support never counts as support.
func (m *Model) ruledOut(c hellonewappsdk.AlternativeCandidate, os, arch string, native bool, must []string, name func(string) string) string {
	if os != "" || arch != "" {
		if !slices.ContainsFunc(c.App.SupportedTargets, func(t hellonewappsdk.TargetBadge) bool {
			ok := Target{t.OsCode, t.ArchCode, string(t.SupportMode)}
			return (os == "" || ok.OS == os) && (arch == "" || ok.Arch == arch) && (!native || ok.native())
		}) {
			return m.tr("No matching build", "没有匹配的安装包")
		}
	}
	var why []string
	for _, code := range must {
		if l := levelOf(c, code); l != "present" && l != "partial" {
			why = append(why, name(code)+": "+m.word(supportWords, l))
		}
	}
	return strings.Join(why, ", ")
}

func (m *Model) subject(slug string) {
	cat := m.catalog.Peek()
	sub, ok := cat.subject(slug)
	if !ok {
		scrollPage(func() {
			m.backButton()
			emptyState(m.tr("We don’t track that app yet", "暂未收录该软件"), "", "", nil)
		})
		return
	}
	caps := slices.DeleteFunc(slices.Clone(cat.Capabilities), func(k Capability) bool { return k.Category != sub.Category })
	name := func(code string) string {
		for _, k := range caps {
			if k.Code == code {
				return m.tr(k.EN, k.ZH)
			}
		}
		return code
	}
	// Must-haves belong to one category; drop those another subject left behind.
	if keep := slices.DeleteFunc(slices.Clone(m.must.Peek()), func(c string) bool { return name(c) == c }); len(keep) != len(m.must.Peek()) {
		ui.Current().Post(func() { m.must.Set(keep) })
	}
	answer := ui.NewAsync(func() detailKey { return detailKey{slug, m.locale.Get(), m.revision.Get()} }, func(ctx context.Context, k detailKey) (*hellonewappsdk.AlternativesResponse, error) {
		return m.o.Backend.Alternatives(ctx, k.Slug, k.Locale)
	})
	scrollPage(func() {
		m.backButton()
		m.pageTitle(fmt.Sprintf(m.tr("Native alternatives to %s", "%s 的原生替代"), sub.Name), sub.Summary)
		ui.Errored(func(err error, retry func()) {
			emptyState(m.tr("This page didn’t load", "页面没有加载出来"), err.Error(), m.tr("Try again", "重试"), retry)
		}, func() {
			ui.Loading(func() { skeleton(4) }, func() {
				ui.Show(func() bool { r := answer.Get(); return r != nil && len(r.Candidates) > 0 }, func() {
					m.subjectFilters(caps)
					ui.Dynamic(func() { m.candidates(sub, answer.Get().Candidates, caps, name) })
				}, func() {
					emptyState(fmt.Sprintf(m.tr("We haven’t vetted a native replacement for %s yet", "还没有核验过 %s 的原生替代"), sub.Name), "", "", nil)
				})
			})
		})
	})
}

func (m *Model) subjectFilters(caps []Capability) {
	ui.Column().Style(card, fill, s.Gap(14)).Children(func() {
		ui.Row().Style(fill, s.Gap(12), s.Wrap(true)).Children(func() {
			m.targetPickers(m.altOS, m.altArch)
			ui.Switch(m.altNative, m.tr("Native builds only", "仅原生架构"))
		})
		if len(caps) == 0 {
			return
		}
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Text(m.tr("Must have (partial support counts, unknown never does)", "必须具备（部分支持算满足，未知不算）")).Style(tSmall)
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				for _, k := range caps {
					on := func() bool { return slices.Contains(m.must.Get(), k.Code) }
					ui.Button(m.tr(k.EN, k.ZH)).Style(quiet, s.Padding(5, 12), s.FontSize(13), s.When(on, s.Background(cInk), s.TextColor(cBg), s.Hover(s.Background(cInk)))).Checked(on).OnClick(func() {
						m.must.Update(func(l []string) []string {
							if i := slices.Index(l, k.Code); i >= 0 {
								return slices.Delete(slices.Clone(l), i, i+1)
							}
							return append(slices.Clone(l), k.Code)
						})
					})
				}
			})
		})
	})
}

func (m *Model) candidates(sub Subject, all []hellonewappsdk.AlternativeCandidate, caps []Capability, name func(string) string) {
	os, arch, native, must := m.altOS.Get(), m.altArch.Get(), m.altNative.Get(), m.must.Get()
	type out struct {
		c   hellonewappsdk.AlternativeCandidate
		why string
	}
	var in []hellonewappsdk.AlternativeCandidate
	var excluded []out
	for _, c := range all {
		if why := m.ruledOut(c, os, arch, native, must, name); why != "" {
			excluded = append(excluded, out{c, why})
		} else {
			in = append(in, c)
		}
	}
	if len(in) == 0 {
		emptyState(m.tr("No alternative fits yet", "暂时没有符合的替代"), m.tr("Remove a must-have or change the CPU to see more.", "减少一项必须能力，或更换 CPU 再看看。"), m.tr("Clear filters", "清除筛选"), func() {
			m.altOS.Set("")
			m.altArch.Set("")
			m.altNative.Set(true)
			m.must.Set(nil)
		})
	}
	for _, c := range in {
		m.candidate(sub, c)
	}
	if len(excluded) > 0 {
		ui.Column().Style(fill, s.Gap(10)).Children(func() {
			ui.Text(m.tr("Ruled out by your filters", "被筛选条件排除")).Style(tHeading)
			ui.Column().Style(fill, ruleTop).Children(func() {
				for _, x := range excluded {
					a := m.o.Backend.appOf(x.c.App)
					ui.Row().Style(fill, ruleLow, s.Padding(10, 0), s.Gap(12)).Children(func() {
						appIcon(a, 28)
						linkButton(a.Name, func() { m.openApp(a.Slug) }).Style(s.AlignSelf(s.Center))
						ui.Text(x.why).Style(tBody, s.Grow(1))
					})
				}
			})
		})
	}
	if len(caps) > 0 {
		m.matrix(all, caps)
	}
}

func (m *Model) candidate(sub Subject, c hellonewappsdk.AlternativeCandidate) {
	a := m.o.Backend.appOf(c.App)
	ui.Column().Style(card, fill, s.Radius(20), s.Padding(22), s.Gap(18)).Children(func() {
		ui.Row().Style(fill, s.Gap(16), s.Align(s.Start)).Children(func() {
			appIcon(a, 56)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text(a.Name).Style(tTitle)
					if a.Fixture {
						m.fixtureBadge()
					}
				})
				ui.Text(c.FitSummary).Style(tBody)
				if c.Tradeoff != "" {
					ui.Text(m.tr("Trade-off: ", "取舍：")+c.Tradeoff).Style(tBody, s.TextColor(cInk3))
				}
			})
			ui.Column().Style(s.Align(s.End), s.NoShrink(true)).Children(func() {
				ui.Text(fmt.Sprintf("%d/100", c.FitScore)).Style(tNumber, s.FontSize(24))
				ui.Text(m.tr("Fit", "匹配度")).Style(tSmall)
				if slices.ContainsFunc(c.Capabilities, func(k hellonewappsdk.CapabilityClaim) bool { return k.SupportLevel != "unknown" }) {
					ui.Text(fmt.Sprintf(m.tr("Covers %s of what we verified", "已核验能力覆盖 %s"), percent(c.KnownCoverageRatio))).Style(tSmall)
				}
			})
		})
		ui.Box().Style(twoUp, s.Gap(28)).Children(func() {
			if a.SizeBytes > 0 && sub.InstallerBytes > 0 {
				bars(m.tr("Smallest installer", "最小安装包"), bar{a.Name, a.SizeBytes, true}, bar{sub.Name, sub.InstallerBytes, false})
			}
			if a.MemoryBytes > 0 && sub.MemoryBytes > 0 {
				bars(m.tr("Idle memory", "空闲内存"), bar{a.Name, a.MemoryBytes, true}, bar{sub.Name, sub.MemoryBytes, false})
			}
		})
		ui.Row().Style(fill, ruleTop, s.Padding(14, 0, 0, 0), s.Gap(14)).Children(func() {
			m.securityBadge(a.Security, false, true)
			m.glyph(a.Targets, 7)
			ui.Text(targetText(a.Targets, m.catalog.Peek(), m.word(modeWords, "emulated"))).Style(tSmall, s.Grow(1), s.MinWidth(0))
			ui.Button(m.tr("View app", "查看应用")).Label(m.tr("View app", "查看应用") + " " + a.Name).Style(quiet).OnClick(func() { m.openApp(a.Slug) })
		})
	})
}

func (m *Model) matrix(all []hellonewappsdk.AlternativeCandidate, caps []Capability) {
	ui.Column().Style(fill, s.Gap(14)).Children(func() {
		sectionHead(m.tr("Capability by capability", "逐项能力对照"), "", nil)
		ui.Column().Style(card, fill, s.Padding(4, 18)).Children(func() {
			line := func(first bool, head func(), cell func(hellonewappsdk.AlternativeCandidate)) {
				look := s.Of(fill, s.Padding(10, 0), s.Gap(12), s.Columns(s.Tracks(append([]s.Track{s.Fr(1.4)}, slices.Repeat([]s.Track{s.Fr(1)}, len(all))...)...)))
				if !first {
					look = s.Of(look, ruleTop)
				}
				ui.Box().Style(look).Children(func() {
					head()
					for _, c := range all {
						cell(c)
					}
				})
			}
			line(true, func() { ui.Text(m.tr("Capability", "能力")).Style(tSmall) }, func(c hellonewappsdk.AlternativeCandidate) { ui.Text(c.App.Name).Style(tStrong) })
			for _, k := range caps {
				line(false, func() { ui.Text(m.tr(k.EN, k.ZH)).Style(s.FontSize(13.5), s.TextColor(cInk)) }, func(c hellonewappsdk.AlternativeCandidate) { m.support(levelOf(c, k.Code)) })
			}
		})
	})
}
