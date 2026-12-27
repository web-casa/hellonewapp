package ui

import (
	"fmt"
	"strings"
)

// word finds a code's text; an unknown code is shown as it is, never hidden.
func (m *Model) word(table map[string][2]string, code string) string {
	if w, ok := table[code]; ok {
		return m.tr(w[0], w[1])
	}
	return strings.ReplaceAll(code, "_", " ")
}

var (
	statusWords = map[string][2]string{
		statusClean: {"Clean", "未检出"}, statusHeuristic: {"Heuristic Reviewed", "启发式已核验"},
		statusUnscanned: {"Unscanned", "未扫描"}, statusQuarantined: {"Quarantined", "已隔离"},
	}
	statusMeaning = map[string][2]string{
		statusClean:       {"No engine flagged the file when we checked.", "检查时没有引擎报毒。"},
		statusHeuristic:   {"A few engines guessed at a risk. We reviewed the source and found no known malware.", "少数引擎给出启发式猜测，已人工核对源码，未发现已知恶意软件。"},
		statusUnscanned:   {"We have no scan on record. Treat it as unknown.", "没有扫描记录，请视为未知。"},
		statusQuarantined: {"Flagged as malicious. Downloads are blocked.", "被判定为恶意，已禁止下载。"},
	}
	signatureWords = map[string][2]string{
		"apple_notarized": {"Apple notarized", "Apple 公证"}, "authenticode_signed": {"Authenticode signed", "Authenticode 签名"},
		"gpg_verified": {"GPG verified", "GPG 已验证"}, "slsa_attested": {"SLSA attested", "SLSA 溯源"},
		"unsigned": {"Unsigned", "未签名"}, "unknown": {"Unknown", "未知"},
	}
	verdictWords = map[string][2]string{
		"clean": {"Clean", "未检出"}, "low_risk_heuristic": {"Low-risk heuristic", "低风险启发式"}, "suspicious": {"Suspicious", "可疑"},
		"malicious": {"Malicious", "恶意"}, "unknown": {"Unknown", "未知"}, "error": {"Scan error", "扫描出错"},
	}
	providerWords = map[string][2]string{
		"virustotal": {"VirusTotal", "VirusTotal"}, "metadefender": {"MetaDefender", "MetaDefender"}, "malwarebazaar": {"MalwareBazaar", "MalwareBazaar"},
		"clamav": {"ClamAV", "ClamAV"}, "yara_x": {"YARA-X", "YARA-X"}, "signature": {"Signature", "签名"}, "slsa": {"SLSA", "SLSA"},
	}
	claimWords = map[string][2]string{
		"no_webview_source": {"Source review", "源码审查"}, "no_webview_binary": {"Binary inspection", "二进制检查"}, "no_webview_runtime": {"Runtime trace", "运行时跟踪"},
		"arch_native_boot": {"Native boot test", "原生启动测试"}, "license_audit": {"License audit", "许可证审查"},
	}
	claimStatusWords = map[string][2]string{"verified": {"Verified", "已核验"}, "pending": {"Pending", "待核验"}, "failed": {"Failed", "未通过"}, "expired": {"Expired", "已过期"}}
	priceWords       = map[string][2]string{"free": {"Free", "免费"}, "freemium": {"Free, paid extras", "免费，部分功能付费"}, "paid_once": {"One-time purchase", "一次性购买"}, "subscription": {"Subscription", "订阅"}}
	modeWords        = map[string][2]string{"native": {"Native", "原生"}, "universal": {"Universal", "通用二进制"}, "neutral": {"Any CPU", "架构无关"}, "emulated": {"Emulated", "模拟运行"}, "unknown": {"Unknown", "未知"}}
	supportWords     = map[string][2]string{"present": {"Yes", "支持"}, "partial": {"Partial", "部分"}, "absent": {"No", "不支持"}, "unknown": {"Unknown", "未知"}}
	formatWords      = map[string][2]string{
		"msi": {"MSI", "MSI"}, "msix": {"MSIX", "MSIX"}, "exe": {"EXE", "EXE"}, "portable_zip": {"Portable ZIP", "便携 ZIP"}, "dmg": {"DMG", "DMG"}, "pkg": {"PKG", "PKG"},
		"app_tar": {"App archive", "应用归档"}, "deb": {"DEB", "DEB"}, "rpm": {"RPM", "RPM"}, "appimage": {"AppImage", "AppImage"}, "flatpak": {"Flatpak", "Flatpak"},
		"tar_gz": {"tar.gz", "tar.gz"}, "tar_xz": {"tar.xz", "tar.xz"}, "binary": {"Binary", "二进制"},
	}
	metricWords = map[string][2]string{"linux_pss": {"Linux PSS", "Linux PSS"}, "windows_private_working_set": {"Windows private working set", "Windows 私有工作集"}, "macos_physical_footprint": {"macOS physical footprint", "macOS 物理占用"}}
)

// badgeText is the whole badge, "0/72 Clean" as the API has it. The count shows
// only when a scan is on record.
func (m *Model) badgeText(sec Security, withSignature bool) string {
	t := m.word(statusWords, sec.Status)
	if sec.Engines > 0 {
		t = fmt.Sprintf("%d/%d %s", sec.Hits, sec.Engines, t)
	}
	if withSignature && sec.Signature != "" && sec.Signature != "unknown" {
		t += " · " + m.word(signatureWords, sec.Signature)
	}
	return t
}

func (m *Model) countApps(n int) string {
	if n == 1 {
		return m.tr("1 app", "1 款应用")
	}
	return fmt.Sprintf(m.tr("%d apps", "%d 款应用"), n)
}

func (m *Model) countAlternatives(n int) string {
	switch n {
	case 0:
		return m.tr("No vetted match yet", "暂无已核验的替代")
	case 1:
		return m.tr("1 native alternative", "1 款原生替代")
	}
	return fmt.Sprintf(m.tr("%d native alternatives", "%d 款原生替代"), n)
}
