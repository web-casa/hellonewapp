package ui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"

	s "github.com/egoist/mygo/style"
)

func (m *Model) discover() {
	cat := m.catalog.Peek()
	var picks, latest, here []App
	for _, a := range cat.Apps {
		if a.Featured && len(picks) < 3 {
			picks = append(picks, a)
		} else {
			latest = append(latest, a)
		}
	}
	// Lead with a pick that replaces something, so the comparison beside it fits.
	if i := slices.IndexFunc(picks, func(a App) bool { return len(a.Replaces) > 0 }); i > 0 {
		picks[0], picks[i] = picks[i], picks[0]
	}
	osCode, archCode := m.machine()
	for _, a := range cat.Apps {
		if a.Type == "gui" && cellOf(a.Targets, osCode, archCode) == "native" && a.Security.Status != statusQuarantined {
			here = append(here, a)
		}
	}
	scrollPage(func() {
		m.pageTitle(m.tr("Real desktop apps. No browser inside.", "真正的桌面软件，里面没有浏览器。"), m.tr("Checked for embedded WebViews, listed by CPU, with scan results as they are.", "逐一核查是否内嵌 WebView，按 CPU 列出安装包，扫描结果原样展示。"))
		if len(picks) > 0 {
			ui.Column().Style(fill, s.Gap(16)).Children(func() {
				m.appCard(picks[0], true)
				ui.Box().Style(fill, s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(16)).Children(func() {
					m.weightTile(picks[0])
					m.coverageTile()
					for _, a := range picks[1:] {
						m.appCard(a, false)
					}
				})
			})
		}
		if len(cat.Subjects) > 0 {
			ui.Column().Style(fill, s.Gap(14)).Children(func() {
				sectionHead(m.tr("Replace an Electron app", "替换 Electron 软件"), m.tr("Pick what you use today.", "从你正在用的开始。"), nil)
				m.subjectGrid()
			})
		}
		if len(here) > 0 {
			ui.Column().Style(fill, s.Gap(14)).Children(func() {
				sectionHead(m.tr("Runs natively on this computer", "在这台电脑上原生运行"), cat.osName(osCode)+" "+archName(archCode), nil)
				m.appRows(here[:min(6, len(here))])
			})
		}
		if len(latest) > 0 {
			ui.Column().Style(fill, s.Gap(14)).Children(func() {
				title := m.tr("Recently added", "最新收录")
				if len(picks) == 0 {
					title = m.tr("Apps", "应用") // the snapshot doesn't keep dates or picks
				}
				sectionHead(title, "", func() { linkButton(m.tr("View all", "查看全部"), func() { m.open(Route{Page: pageBrowse}) }) })
				m.appRows(latest[:min(8, len(latest))])
			})
		}
	})
}

func (m *Model) weightTile(a App) {
	if len(a.Replaces) == 0 {
		return
	}
	sub, ok := m.catalog.Peek().subject(a.Replaces[0])
	if !ok {
		return
	}
	ui.Column().Style(card, s.Radius(20), s.Padding(24), s.Gap(20)).Children(func() {
		ui.Text(m.tr("What dropping the browser saves", "去掉浏览器能省多少")).Style(tHeading)
		m.footprint(a, sub)
	})
}

// footprint compares an app with what it replaces, and says where both come from.
func (m *Model) footprint(a App, sub Subject) {
	if a.SizeBytes > 0 && sub.InstallerBytes > 0 {
		bars(m.tr("Smallest installer", "最小安装包"), bar{sub.Name, sub.InstallerBytes, false}, bar{a.Name, a.SizeBytes, true})
	}
	if a.MemoryBytes > 0 && sub.MemoryBytes > 0 {
		bars(m.tr("Idle memory", "空闲内存"), bar{sub.Name, sub.MemoryBytes, false}, bar{a.Name, a.MemoryBytes, true})
	}
	ui.Text(fmt.Sprintf(m.tr("%s figures are typical values; %s memory is from our benchmark record.", "%s 为典型值；%s 的内存来自我们的实测记录。"), sub.Name, a.Name)).Style(tSmall)
}

func (m *Model) coverageTile() {
	cat := m.catalog.Peek()
	ui.Column().Style(card, s.Radius(20), s.Padding(24), s.Gap(14)).Children(func() {
		ui.Column().Style(s.Gap(3)).Children(func() {
			ui.Text(m.tr("Builds by system and CPU", "各系统与架构的收录数")).Style(tHeading)
			ui.Text(m.tr("Apps with a native build. Select one to browse.", "有原生安装包的应用数，点击即可浏览。")).Style(tSmall)
		})
		n := len(cat.CoveredArch)
		ui.Box().Style(fill, s.Columns(s.Tracks(append([]s.Track{s.Fixed(66)}, slices.Repeat([]s.Track{s.Fr(1)}, n)...)...)), s.Gap(5), s.Align(s.Center)).Children(func() {
			ui.Box()
			for _, a := range cat.CoveredArch {
				ui.Text(archName(a)).Style(tSmall, s.TextAlign(s.Center), s.NoWrap(true), s.FontSize(11.5))
			}
			for _, o := range cat.CoveredOS {
				ui.Text(cat.osName(o)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(cInk2))
				for _, a := range cat.CoveredArch {
					count := 0
					for _, app := range cat.Apps {
						if cellOf(app.Targets, o, a) == "native" {
							count++
						}
					}
					bg, ink := cInk, cBg
					if count == 0 {
						bg, ink = cSunken, cInk3
					}
					cell := pressable(fmt.Sprintf("%s %s: %s", cat.osName(o), archName(a), m.countApps(count)), func() {
						m.clearFilters()
						m.os.Set(o)
						m.arch.Set(a)
						m.open(Route{Page: pageBrowse})
					}, s.Of(fill, s.Height(46), s.Radius(8), s.Background(bg), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Opacity(0.85)), s.Disabled(s.Opacity(1))), func() {
						ui.Text(fmt.Sprint(count)).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(ink))
					})
					cell.Disabled(count == 0)
				}
			}
		})
	})
}

func (m *Model) subjectGrid() {
	ui.Box().Style(twoUp).Children(func() {
		for _, x := range m.catalog.Peek().Subjects {
			pressable(x.Name, func() { m.open(Route{pageSubject, x.Slug}) }, s.Of(card, s.Padding(18, 20), s.Hover(s.BorderColor(cLineStrong))), func() {
				ui.Row().Style(fill, s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Gap(2), s.Grow(1)).Children(func() {
						ui.Text(x.Name).Style(tHeading)
						ui.Text(x.Stack + ", " + bytesText(x.InstallerBytes) + " " + m.tr("typical installer", "典型安装包")).Style(tSmall)
					})
					ink := cInk
					if x.Count == 0 {
						ink = cInk3
					}
					ui.Text(m.countAlternatives(x.Count)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(ink), s.NoWrap(true))
				})
			})
		}
	})
}

func names(list []Named) (codes []string, name func(string) string) {
	codes = []string{""}
	byCode := map[string]string{}
	for _, n := range list {
		codes = append(codes, n.Code)
		byCode[n.Code] = n.Name
	}
	return codes, func(c string) string { return byCode[c] }
}

// targetPickers are the system and CPU filters, made from the taxonomy.
func (m *Model) targetPickers(os, arch *ui.Signal[string]) {
	cat := m.catalog.Peek()
	pick := func(sel *ui.Signal[string], list []Named, label, any string) {
		codes, name := names(list)
		ui.SelectNamed(sel, codes, func(c string) string {
			if c == "" {
				return any
			}
			return name(c)
		}).Label(label).Style(quiet, s.MinWidth(128))
	}
	pick(os, cat.OS, m.tr("System", "系统"), m.tr("Any system", "全部系统"))
	pick(arch, cat.Arch, "CPU", m.tr("Any CPU", "全部 CPU"))
}

// browse is the catalog as a virtual list. cli shows command-line tools only.
func (m *Model) browse(cli bool) {
	key := func() Query {
		q := m.query()
		if cli {
			q.Type = "cli"
		}
		return q
	}
	results := ui.NewAsync(key, func(ctx context.Context, q Query) (Results, error) {
		if q.Text != "" { // let typing settle; a newer key cancels this one
			select {
			case <-ctx.Done():
				return Results{}, ctx.Err()
			case <-time.After(140 * time.Millisecond):
			}
		}
		return m.o.Backend.Search(ctx, q), nil
	})
	ui.Column().Style(fill, s.Grow(1), s.MinHeight(0), s.Padding(28, 32, 0, 32), s.Gap(16)).Children(func() {
		if cli {
			m.pageTitle(m.tr("Command-line tools", "命令行工具"), m.tr("Single binaries for the terminal, kept apart from the desktop apps.", "终端里的单文件工具，与桌面应用分开陈列。"))
		} else {
			m.pageTitle(m.tr("Browse", "浏览"), "")
		}
		ui.Row().Style(fill, s.Gap(10), s.Wrap(true)).Children(func() {
			ui.SearchField(m.text).Placeholder(m.tr("Search apps", "搜索应用")).Label(m.tr("Search apps", "搜索应用")).Style(s.Width(230))
			m.targetPickers(m.os, m.arch)
			if !cli {
				ui.Segmented(m.kind, m.tr("All", "全部"), m.tr("Desktop", "桌面"), m.tr("CLI", "命令行")).Label(m.tr("Type", "类型"))
			}
		})
		ui.Row().Style(fill, s.Gap(20), s.Wrap(true)).Children(func() {
			ui.Switch(m.native, m.tr("Native builds only", "仅原生架构")).Tooltip(m.tr("Hides builds that only run through emulation. Applies once you pick a system or CPU.", "隐藏只能模拟运行的安装包，选择系统或 CPU 后生效。"))
			ui.Switch(m.clean, m.tr("Clean scans only", "仅扫描未检出"))
			spacer()
			ui.Text(func() string { return m.countApps(results.Get().Total) }).Style(tSmall).Role(ui.RoleStatus)
		})
		ui.Loading(func() { skeleton(5) }, func() {
			ui.Show(func() bool { return len(results.Get().Apps) == 0 }, func() {
				emptyState(m.tr("Nothing matches those filters", "没有符合条件的应用"), m.tr("Try another CPU, allow emulated builds, or clear the filters.", "换个 CPU、允许模拟运行，或清除筛选。"), m.tr("Clear filters", "清除筛选"), m.clearFilters)
			}, func() {
				ui.List(func() []App { return results.Get().Apps }, func(a App) string { return a.Slug }, func(a App, _ ui.ListRow) { m.appRow(a) }).
					RowHeight(84).RowLabel(func(a App) string { return a.Name }).Label(m.tr("Apps", "应用")).
					Style(fill, s.Grow(1), s.MinHeight(0), ruleTop)
			})
		})
	})
}

func (m *Model) downloads() {
	scrollPage(func() {
		m.pageTitle(m.tr("Downloads", "下载"), m.tr("Verified downloads, extracted portable builds, and saved install plans. System installers only launch when you click them.", "已校验的下载、已解压的便携版以及保存的下载计划。系统安装包仅在你手动点击后启动。"))
		ui.Dynamic(func() {
			tasks := m.tasks.Get()
			receipts := m.receipts.Get()
			plans := m.plans.Get()
			if len(tasks) == 0 && len(receipts) == 0 && len(plans) == 0 {
				emptyState(m.tr("No files yet", "还没有文件"), m.tr("Choose Get on any app and keep or download the file it finds.", "在任意应用中点击“获取”，保存或下载找到的文件即可。"), m.tr("Browse apps", "浏览应用"), func() { m.open(Route{Page: pageBrowse}) })
				return
			}
			c := ui.Current()
			if len(tasks) > 0 {
				ui.Column().Style(fill, s.Gap(8)).Children(func() {
					ui.Text(m.tr("Transfers", "传输任务")).Style(tHeading)
					ui.Column().Style(fill, ruleTop).Children(func() {
						for _, t := range tasks {
							taskCopy := t
							ui.Column().Style(fill, ruleLow, s.Padding(14, 0), s.Gap(8)).Children(func() {
								ui.Row().Style(fill, s.Gap(12), s.Align(s.Center)).Children(func() {
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Text(taskCopy.Filename).Style(tStrong, s.SingleLine(true))
										sub := fmt.Sprintf("%s · %s / %s", string(taskCopy.State), bytesText(taskCopy.DownloadedBytes), bytesText(taskCopy.TotalBytes))
										if taskCopy.SpeedBps > 0 && taskCopy.State == downloader.StateDownloading {
											sub += fmt.Sprintf(" · %s/s", bytesText(taskCopy.SpeedBps))
										}
										if taskCopy.Error != "" {
											sub += " · " + taskCopy.Error
										}
										ui.Text(sub).Style(tSmall)
									})
									m.securityBadge(Security{Status: taskCopy.SecurityStatus}, false, false)
									switch taskCopy.State {
									case downloader.StateDownloading, downloader.StateQueued:
										ui.Button(m.tr("Pause", "暂停")).Style(quiet).OnClick(func() {
											_ = m.o.Downloader.Pause(taskCopy.ID)
										})
										ui.Button(m.tr("Cancel", "取消")).Style(quiet).OnClick(func() {
											_ = m.o.Downloader.Cancel(taskCopy.ID)
										})
									case downloader.StatePaused, downloader.StateFailed, downloader.StateCancelled:
										ui.Button(m.tr("Resume", "继续")).Style(quiet).OnClick(func() {
											_ = m.o.Downloader.Resume(taskCopy.ID)
										})
										iconButton(icClose, m.tr("Remove", "移除")+" "+taskCopy.Filename, func() {
											m.o.Downloader.Remove(taskCopy.ID)
											m.syncDownloads()
										})
									case downloader.StateCompleted:
										if installer.IsPortableFormat(taskCopy.PackageFormat) && m.o.Installer != nil {
											ui.Button(m.tr("Extract portable", "解压便携版")).Style(getPill).OnClick(func() {
												m.extractTask(c, taskCopy)
											})
										} else if m.o.Installer != nil {
											ui.Button(m.tr("Run installer", "启动安装器")).Style(quiet).OnClick(func() {
												_ = m.o.Installer.LaunchSystemInstaller(taskCopy.DestPath)
											})
										}
										if m.o.Installer != nil {
											ui.Button(m.tr("Show in folder", "打开所在目录")).Style(quiet).OnClick(func() {
												_ = m.o.Installer.RevealInFolder(taskCopy.DestPath)
											})
										}
									}
								})
								if taskCopy.TotalBytes > 0 && taskCopy.State != downloader.StateCompleted {
									pct := float32(taskCopy.DownloadedBytes) / float32(taskCopy.TotalBytes) * 100
									if pct < 2 && taskCopy.DownloadedBytes > 0 {
										pct = 2
									}
									if pct > 100 {
										pct = 100
									}
									ui.Box().Style(fill, s.Height(6), s.Radius(3), s.Background(cSunken), s.Overflow(s.Clip)).Children(func() {
										ui.Box().Style(s.Width(s.Percent(pct)), s.Height(6), s.Radius(3), s.Background(cAccentFill))
									})
								}
							})
						}
					})
				})
			}
			if len(receipts) > 0 {
				ui.Column().Style(fill, s.Gap(8)).Children(func() {
					ui.Text(m.tr("Verified records", "校验记录")).Style(tHeading)
					ui.Column().Style(fill, ruleTop).Children(func() {
						for _, r := range receipts {
							rec := r
							kindLabel := m.tr("Downloaded & verified (run installer manually)", "已下载并校验（需手动安装）")
							targetPath := rec.DownloadPath
							if rec.Kind == installer.KindExtractedPortable {
								kindLabel = m.tr("Extracted (portable)", "已解压便携版")
								targetPath = rec.InstallDir
							}
							ui.Row().Style(fill, ruleLow, s.Padding(12, 0), s.Gap(12), s.Align(s.Center)).Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(fmt.Sprintf("%s %s · %s", rec.AppName, rec.Version, kindLabel)).Style(tStrong, s.SingleLine(true))
									ui.Text(fmt.Sprintf("%s · SHA-256 %s… · %s", rec.Filename, rec.VerifiedSHA256[:min(12, len(rec.VerifiedSHA256))], rec.SignatureStatus)).Style(tSmall)
								})
								if m.o.Installer != nil {
									ui.Button(m.tr("Show in folder", "打开所在目录")).Style(quiet).OnClick(func() {
										_ = m.o.Installer.RevealInFolder(targetPath)
									})
									if rec.Kind == installer.KindDownloadedVerified {
										ui.Button(m.tr("Run installer", "启动安装器")).Style(quiet).OnClick(func() {
											_ = m.o.Installer.LaunchSystemInstaller(rec.DownloadPath)
										})
									}
								}
							})
						}
					})
				})
			}
			if len(plans) > 0 {
				ui.Column().Style(fill, s.Gap(8)).Children(func() {
					if len(tasks) > 0 || len(receipts) > 0 {
						ui.Text(m.tr("Saved plans", "已保存计划")).Style(tHeading)
					}
					ui.Column().Style(fill, ruleTop).Children(func() {
						for i, p := range plans {
							ui.Row().Style(fill, ruleLow, s.Padding(14, 0), s.Gap(14)).Children(func() {
								appIcon(p.App, 44)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(p.File).Style(tStrong, s.SingleLine(true))
									line := fmt.Sprintf("%s %s, %s, %s, %s", m.catalog.Peek().osName(p.OS), archName(p.Arch), m.word(formatWords, p.Format), bytesText(p.Size), m.word(signatureWords, p.Signature))
									if p.Emulated {
										line += ", " + m.word(modeWords, "emulated")
									}
									ui.Text(line).Style(tSmall)
								})
								m.securityBadge(Security{Status: p.SecurityStatus}, false, false)
								if p.SHA != "" {
									ui.Button(m.tr("Copy SHA-256", "复制 SHA-256")).Style(quiet).OnClick(func() {
										c.WriteClipboard(p.SHA)
										c.Toast(m.tr("Copied", "已复制"))
									})
								}
								iconButton(icClose, m.tr("Remove", "移除")+" "+p.File, func() {
									m.plans.Update(func(l []SavedPlan) []SavedPlan { return slices.Delete(slices.Clone(l), i, i+1) })
								})
							})
						}
					})
				})
			}
		})
	})
}

func (m *Model) lists() {
	scrollPage(func() {
		m.pageTitle(m.tr("Lists", "收藏"), m.tr("Apps you’ve saved on this computer.", "保存在这台电脑上的应用。"))
		ui.Dynamic(func() {
			var apps []App
			for _, slug := range m.saved.Get() {
				if a, ok := m.catalog.Peek().app(slug); ok {
					apps = append(apps, a)
				}
			}
			if len(apps) == 0 {
				emptyState(m.tr("Nothing saved yet", "还没有收藏"), m.tr("Choose Save on an app’s page to keep it here.", "在应用页面点击“收藏”，就会出现在这里。"), m.tr("Browse apps", "浏览应用"), func() { m.open(Route{Page: pageBrowse}) })
				return
			}
			m.appRows(apps)
		})
	})
}

func (m *Model) settings() {
	c := ui.Current()
	language := ui.NewSignal(0)
	if m.locale.Peek() == "zh" {
		language.Set(1)
	}
	ui.Watch(language.Get, func(i, _ int) { m.setLocale(c, [...]string{"en", "zh"}[i]) })
	appearance := ui.NewSignal(m.appearance.Peek())
	ui.Watch(appearance.Get, func(a, _ int) {
		if a != m.appearance.Peek() {
			m.setAppearance(a)
		}
	})
	row := func(name, help string, control func()) {
		ui.Row().Style(fill, ruleLow, s.Padding(16, 0), s.Gap(20)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(name).Style(tStrong)
				if help != "" {
					ui.Text(help).Style(tSmall)
				}
			})
			control()
		})
	}
	scrollPage(func() {
		m.pageTitle(m.tr("Settings", "设置"), "")
		ui.Column().Style(fill, ruleTop).Children(func() {
			row(m.tr("Language", "语言"), "", func() { ui.Segmented(language, "English", "中文").Label(m.tr("Language", "语言")) })
			row(m.tr("Appearance", "外观"), "", func() {
				ui.Segmented(appearance, m.tr("System", "跟随系统"), m.tr("Light", "浅色"), m.tr("Dark", "深色")).Label(m.tr("Appearance", "外观"))
			})
			row(m.tr("Catalog", "目录"), m.o.Backend.base, func() {
				ui.Button(m.tr("Refresh", "刷新")).Style(quiet).Disabled(m.loading).OnClick(func() { m.load(c) })
			})
			row(m.tr("Interface", "界面"), m.tr("Drawn natively on the GPU. This app contains no WebView.", "由 GPU 原生绘制，本应用不含 WebView。"), func() {})
			row(m.tr("Version", "版本"), "", func() { ui.Text(m.o.Version + " (" + m.o.GOOS + "/" + m.o.GOARCH + ")").Style(tBody) })
		})
	})
}
