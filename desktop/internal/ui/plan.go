package ui

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"

	s "github.com/egoist/mygo/style"
)

func isSafeOpenURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		if strings.EqualFold(h, "localhost") {
			return true
		}
		ip := net.ParseIP(h)
		return ip != nil && ip.IsLoopback()
	default:
		return false
	}
}

// planDialog works out which file fits a machine. The API decides; this only
// asks again when the question changes, and never downloads.
func (m *Model) planDialog() {
	ui.DialogFor(m.plan, func(k PlanKey, panel ui.Element) {
		a, _ := m.catalog.Peek().app(k.Slug)
		title := fmt.Sprintf(m.tr("Get %s", "获取 %s"), a.Name)
		panel.Label(title).Style(s.Width(540), s.Padding(22), s.Gap(16), s.Radius(18), s.Background(cSurface))
		os, arch, format, assetID, emulated := ui.NewSignal(k.OS), ui.NewSignal(k.Arch), ui.NewSignal(k.Format), ui.NewSignal(k.AssetID), ui.NewSignal(k.Emulated)
		// A format/asset belongs to one question; ask afresh when that changes.
		first := true
		ui.Watch(func() [3]any { return [3]any{os.Get(), arch.Get(), emulated.Get()} }, func(_, _ [3]any) {
			if !first {
				format.Set("")
				assetID.Set("")
			}
			first = false
		})
		answer := ui.NewAsync(func() PlanKey { return PlanKey{k.Slug, os.Get(), arch.Get(), format.Get(), assetID.Get(), emulated.Get()} }, m.o.Backend.Plan)

		ui.Row().Style(fill, s.Gap(14)).Children(func() {
			appIcon(a, 44)
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(title).Style(tTitle, s.FontSize(18))
				ui.Text(m.tr("Verifies SHA-256 against the catalog. Portable builds extract on demand; installers launch only when you ask.", "下载后按目录 SHA-256 校验；便携版按需解压，系统安装包仅在你点击后启动。")).Style(tSmall)
			})
			iconButton(icClose, m.tr("Close", "关闭"), func() { m.plan.Set(PlanKey{}) }).Style(s.AlignSelf(s.Start))
		})
		ui.Row().Style(fill, s.Gap(10), s.Wrap(true)).Children(func() {
			m.exactPicker(os, m.catalog.Peek().OS, m.tr("System", "系统"))
			m.exactPicker(arch, m.catalog.Peek().Arch, "CPU")
			ui.Switch(emulated, m.tr("Allow emulated builds", "允许模拟运行的版本"))
		})
		ui.Column().Style(fill, s.MinHeight(170)).Children(func() {
			ui.Errored(func(err error, retry func()) {
				emptyState(m.tr("The plan could not be resolved", "无法生成计划"), err.Error(), m.tr("Try again", "重试"), retry)
			}, func() {
				ui.Loading(func() { skeleton(2) }, func() {
					ui.Dynamic(func() {
						switch r := answer.Get(); {
						case r.Problem != nil:
							m.refused(*r.Problem)
						case r.Plan == nil:
						case r.Plan.SelectedAsset != nil:
							m.ready(a, *r.Plan)
						default:
							m.pickFormat(*r.Plan, format, assetID)
						}
					})
				})
			})
		})
	})
}

func (m *Model) exactPicker(sel *ui.Signal[string], list []Named, label string) {
	codes, name := names(list)
	ui.SelectNamed(sel, codes[1:], name).Label(label).Style(quiet, s.MinWidth(130))
}

func (m *Model) pickFormat(p hellonewappsdk.InstallPlanResponse, format, assetID *ui.Signal[string]) {
	ui.Column().Style(fill, s.Gap(8)).Children(func() {
		ui.Text(m.tr("More than one safe format fits. Pick one:", "有多种安全格式可用，请选择：")).Style(tStrong)
		for _, f := range p.Candidates {
			kind := m.word(formatWords, f.PackageFormat)
			pressable(kind, func() {
				format.Set(f.PackageFormat)
				assetID.Set(f.Id.String())
			}, s.Of(fill, s.Radius(10), s.BorderWidth(1), s.BorderColor(cLineStrong), s.Hover(s.Background(cSunken))), func() {
				ui.Row().Style(fill, s.Gap(12), s.Padding(10, 14)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(kind).Style(tStrong)
						ui.Text(f.Filename).Style(tMono, s.SingleLine(true))
					})
					ui.Text(bytesText(f.SizeBytes)).Style(tBody)
				})
			})
		}
	})
}

func (m *Model) ready(a App, p hellonewappsdk.InstallPlanResponse) {
	c := ui.Current()
	f := *p.SelectedAsset
	kept := SavedPlan{App: a, File: f.Filename, Format: f.PackageFormat, Version: val(p.RawVersion), SHA: val(f.Sha256), URL: f.OfficialDownloadUrl, SecurityStatus: string(f.SecurityStatus), Signature: f.SignatureStatus, Size: f.SizeBytes}
	if len(f.Targets) > 0 {
		kept.OS, kept.Arch, kept.Emulated = f.Targets[0].OsCode, f.Targets[0].ArchCode, f.Targets[0].SupportMode == "emulated"
	}
	ui.Column().Style(fill, s.Gap(10), s.Padding(16), s.Radius(12), s.BorderWidth(1), s.BorderColor(cLine)).Children(func() {
		ui.Text(m.tr("Your file", "你的文件")).Style(tSmall)
		ui.Text(f.Filename).Style(tMono, s.FontSize(13.5), s.TextColor(cInk))
		ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
			for _, t := range []string{m.word(formatWords, f.PackageFormat), bytesText(f.SizeBytes), m.word(signatureWords, f.SignatureStatus)} {
				ui.Text(t).Style(tBody)
			}
			if kept.Emulated {
				ui.Text(m.word(modeWords, "emulated")).Style(tBody, s.TextColor(cWarn), s.FontWeight(s.Medium))
			}
			m.securityBadge(Security{Status: string(f.SecurityStatus)}, false, false)
		})
		if kept.SHA != "" {
			ui.Text("SHA-256 "+kept.SHA).Style(tMono, s.FontSize(11), s.Background(cSunken), s.Radius(8), s.Padding(8, 10), fill)
		}
		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			canDownload := !a.Fixture && kept.SHA != "" && m.o.Downloader != nil
			if canDownload {
				ui.Button(m.tr("Download & verify", "下载并校验")).Style(getPill).OnClick(func() {
					m.enqueueDownload(c, kept)
				})
			}
			keepStyle := getPill
			if canDownload {
				keepStyle = quiet
			}
			ui.Button(m.tr("Keep in Downloads", "加入下载列表")).Style(keepStyle).OnClick(func() {
				m.plans.Update(func(l []SavedPlan) []SavedPlan {
					for _, x := range l {
						if x.App.Slug == a.Slug && x.File == kept.File {
							return l
						}
					}
					return append([]SavedPlan{kept}, l...)
				})
				m.plan.Set(PlanKey{})
				c.Toast(m.tr("Kept in Downloads", "已加入下载列表"))
			})
			if !a.Fixture && isSafeOpenURL(f.OfficialDownloadUrl) {
				ui.Button(m.tr("Open the developer’s download", "打开开发者下载页")).Style(quiet).OnClick(func() { c.OpenURL(f.OfficialDownloadUrl) })
			}
			if kept.SHA != "" {
				ui.Button(m.tr("Copy SHA-256", "复制 SHA-256")).Style(quiet).OnClick(func() {
					c.WriteClipboard(kept.SHA)
					c.Toast(m.tr("Copied", "已复制"))
				})
			}
		})
		if a.Fixture {
			ui.Text(m.tr("Sample data, so the developer’s link isn’t live.", "示例数据，开发者链接不可用。")).Style(tSmall)
		}
		ui.Text(m.tr(
			"For reference only: automated scan results cannot 100% guarantee software safety. Verify the official publisher and SHA-256 checksum before running.",
			"安全提示：扫描结果仅供参考，无法 100% 保障软件安全程度；运行前请核实开发者官方来源与 SHA-256 校验和。",
		)).Style(tSmall, s.Background(cSunken), s.Radius(8), s.Padding(8, 10), s.TextColor(cInk2), fill)
	})
}

func (m *Model) refused(p hellonewappsdk.ProblemDetails) {
	title, body, ink, tint, ic := m.tr("No matching build", "没有匹配的安装包"), m.tr("There is no safe native build for this system and CPU. Try another CPU, or allow emulated builds.", "该系统与 CPU 暂无安全的原生版本。可换个 CPU，或允许模拟运行的版本。"), cInk, cSunken, icUnknown
	if val(p.Code) == "asset_quarantined" {
		title, body, ink, tint, ic = m.tr("Blocked by security policy", "已被安全策略拦截"), m.tr("The matching file is quarantined or withdrawn, so no download plan was issued.", "匹配的文件已被隔离或撤回，因此没有生成下载计划。"), cBad, cBadTint, icBlocked
	}
	ui.Column().Role(ui.RoleAlert).Style(fill, s.Gap(8), s.Padding(16), s.Radius(12), s.Background(tint)).Children(func() {
		ui.Row().Style(s.Gap(8), s.TextColor(ink)).Children(func() {
			ui.Icon(ic).Style(s.FontSize(18))
			ui.Text(title).Style(tStrong, s.TextColor(ink))
		})
		ui.Text(body).Style(tBody)
		ui.Text(fmt.Sprintf("%d %s\n%s: %s", p.Status, p.Title, val(p.Code), p.Detail)).Style(tMono)
	})
}
