package cli

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/web-casa/hellonewapp/desktop/internal/catalogcache"
	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"
	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"
)

const version = "0.5.0-w5"

type cliConfig struct {
	progName     string
	apiURL       string
	cacheDir     string
	downloadsDir string
	appsDir      string
	pubKeyRaw    string
	jsonOut      bool
	stdout       io.Writer
	stderr       io.Writer
}

// Run executes the HelloNewAPP CLI using progName (e.g. "hellonewapp" or "hna").
func Run(progName string, argv []string, stdout, stderr io.Writer) int {
	if strings.TrimSpace(progName) == "" {
		progName = "hellonewapp"
	}
	defCache, defDL, defApps := defaultDirs()
	fs := flag.NewFlagSet(progName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{progName: progName, stdout: stdout, stderr: stderr}
	fs.StringVar(&cfg.apiURL, "api", envOr("HELLONEWAPP_API_PUBLIC_URL", "https://hellonewapp.com"), "HelloNewAPP API base URL")
	fs.StringVar(&cfg.cacheDir, "cache-dir", envOr("HELLONEWAPP_CACHE_DIR", defCache), "catalog cache directory")
	fs.StringVar(&cfg.downloadsDir, "downloads-dir", envOr("HELLONEWAPP_DOWNLOADS_DIR", defDL), "default download directory")
	fs.StringVar(&cfg.appsDir, "apps-dir", envOr("HELLONEWAPP_APPS_DIR", defApps), "portable apps extraction directory")
	fs.StringVar(&cfg.pubKeyRaw, "snapshot-pubkey", envOr("HELLONEWAPP_SNAPSHOT_PUBLIC_KEY", ""), "optional pinned Ed25519 snapshot public key (base64 or hex)")
	fs.BoolVar(&cfg.jsonOut, "json", false, "emit structured JSON output")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	args := fs.Args()
	if len(args) == 0 || args[0] == "version" {
		if cfg.jsonOut {
			writeJSON(stdout, map[string]string{"binary": progName, "version": version, "os": runtime.GOOS, "arch": runtime.GOARCH})
		} else {
			fmt.Fprintf(stdout, "%s %s (%s/%s)\n", progName, version, runtime.GOOS, runtime.GOARCH)
		}
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	switch args[0] {
	case "health":
		return cmdHealth(ctx, cfg)
	case "search":
		return cmdSearch(ctx, cfg, args[1:])
	case "info":
		return cmdInfo(ctx, cfg, args[1:])
	case "alternatives":
		return cmdAlternatives(ctx, cfg, args[1:])
	case "plan":
		return cmdPlan(ctx, cfg, args[1:])
	case "download":
		return cmdDownload(ctx, cfg, args[1:])
	case "bundle":
		return cmdBundle(ctx, cfg, args[1:])
	case "receipts":
		return cmdReceipts(cfg, args[1:])
	case "cache":
		return cmdCache(ctx, cfg, args[1:])
	default:
		fmt.Fprintf(stderr, "unknown command %q (available: version, health, search, info, alternatives, plan, download, bundle, receipts, cache)\n", args[0])
		return 2
	}
}

func newSDKClient(apiURL string, timeout time.Duration) (*hellonewappsdk.ClientWithResponses, error) {
	return hellonewappsdk.NewClientWithResponses(strings.TrimRight(apiURL, "/"), hellonewappsdk.WithHTTPClient(&http.Client{Timeout: timeout}))
}

func cmdHealth(ctx context.Context, cfg cliConfig) int {
	client, err := newSDKClient(cfg.apiURL, 10*time.Second)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: invalid API URL: %v\n", err)
		return 1
	}
	resp, err := client.GetHealthWithResponse(ctx)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if resp.JSON200 == nil {
		fmt.Fprintf(cfg.stderr, "error: unexpected HTTP %d\n", resp.StatusCode())
		return 1
	}
	if cfg.jsonOut {
		writeJSON(cfg.stdout, resp.JSON200)
	} else {
		fmt.Fprintf(cfg.stdout, "status=%s service=%s version=%s postgres=%s valkey=%s\n",
			resp.JSON200.Status, resp.JSON200.Service, resp.JSON200.Version, resp.JSON200.Postgres, resp.JSON200.Valkey)
	}
	return 0
}

func cmdSearch(ctx context.Context, cfg cliConfig, rest []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	osCode := fs.String("os", "", "OS filter (windows|macos|linux)")
	archCode := fs.String("arch", "", "CPU arch filter (x86_64|aarch64|riscv64|loongarch64|...)")
	appType := fs.String("type", "", "app type (gui|cli)")
	category := fs.String("category", "", "category slug")
	cleanOnly := fs.Bool("clean", false, "verified_clean builds only")
	nativeOnly := fs.Bool("native-only", true, "native/universal/neutral targets only")
	offline := fs.Bool("offline", false, "search verified local snapshot cache only")
	locale := fs.String("locale", "en", "locale (en|zh)")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	// Allow interspersed positional query and flags in any order.
	var positionals []string
	var flagArgs []string
	valueFlags := map[string]bool{
		"-os": true, "--os": true,
		"-arch": true, "--arch": true,
		"-type": true, "--type": true,
		"-category": true, "--category": true,
		"-locale": true, "--locale": true,
	}
	boolFlags := map[string]bool{
		"-clean": true, "--clean": true,
		"-native-only": true, "--native-only": true,
		"-offline": true, "--offline": true,
		"-json": true, "--json": true,
	}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			positionals = append(positionals, rest[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name, _, hasEq := strings.Cut(a, "=")
			if hasEq && (valueFlags[name] || boolFlags[name]) {
				flagArgs = append(flagArgs, a)
				continue
			}
			if valueFlags[a] && i+1 < len(rest) {
				flagArgs = append(flagArgs, a, rest[i+1])
				i++
				continue
			}
			flagArgs = append(flagArgs, a)
			continue
		}
		positionals = append(positionals, a)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	q := strings.Join(positionals, " ")

	if !*offline {
		client, err := newSDKClient(cfg.apiURL, 10*time.Second)
		if err == nil {
			loc := hellonewappsdk.ListAppsParamsLocale(*locale)
			p := &hellonewappsdk.ListAppsParams{
				Locale:     &loc,
				NativeOnly: nativeOnly,
				Limit:      ptrInt(50),
			}
			if q != "" {
				p.Q = &q
			}
			if *osCode != "" {
				p.Os = osCode
			}
			if *archCode != "" {
				p.Arch = archCode
			}
			if *appType != "" {
				t := hellonewappsdk.ListAppsParamsAppType(*appType)
				p.AppType = &t
			}
			if *category != "" {
				p.Category = category
			}
			if *cleanOnly {
				p.VerifiedCleanOnly = cleanOnly
			}
			resp, err := client.ListAppsWithResponse(ctx, p)
			if err == nil && resp.JSON200 != nil {
				if *jsonOut {
					writeJSON(cfg.stdout, resp.JSON200)
				} else {
					for _, it := range resp.JSON200.Items {
						ver := ""
						if it.LatestVersion != nil {
							ver = *it.LatestVersion
						}
						fmt.Fprintf(cfg.stdout, "%-18s %-4s %-14s %-16s %s\n", it.Slug, it.AppType, ver, it.SecuritySummary.Status, it.Tagline)
					}
					fmt.Fprintf(cfg.stdout, "(%d apps, source=live)\n", resp.JSON200.TotalEstimate)
				}
				return 0
			}
		}
	}

	// Offline / fallback path: verified local catalog snapshot.
	cachePath := filepath.Join(cfg.cacheDir, "catalog.bbolt")
	st, err := catalogcache.Open(cachePath)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: offline snapshot unavailable (%s): %v\n", cachePath, err)
		return 1
	}
	defer st.Close()
	pub, err := parsePubKey(cfg.pubKeyRaw)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if len(pub) > 0 {
		if _, _, err := st.LoadVerifiedSignedSnapshot(pub); err != nil {
			_ = st.EnforceTrustedKey(pub)
			fmt.Fprintf(cfg.stderr, "error: signed snapshot verification failed: %v\n", err)
			return 1
		}
	}
	if meta, _, err := st.Meta(); err == nil && meta.Locale != "" && *locale != "" && meta.Locale != *locale {
		fmt.Fprintf(cfg.stderr, "warning: offline snapshot locale is %q (requested %q)\n", meta.Locale, *locale)
	}
	items := st.Filter(catalogcache.FilterQuery{
		Query:      q,
		OS:         *osCode,
		Arch:       *archCode,
		NativeOnly: *nativeOnly,
		AppType:    *appType,
		Category:   *category,
	})
	if *cleanOnly {
		var filtered []catalogcache.CachedApp
		for _, a := range items {
			if a.Security == "verified_clean" {
				filtered = append(filtered, a)
			}
		}
		items = filtered
	}
	if *jsonOut {
		writeJSON(cfg.stdout, map[string]any{"source": "snapshot", "total": len(items), "items": items})
	} else {
		for _, a := range items {
			fmt.Fprintf(cfg.stdout, "%-18s %-4s %-14s %-16s %s\n", a.Slug, a.AppType, a.LatestVersion, a.Security, a.Tagline)
		}
		fmt.Fprintf(cfg.stdout, "(%d apps, source=snapshot)\n", len(items))
	}
	return 0
}

func cmdInfo(ctx context.Context, cfg cliConfig, rest []string) int {
	if len(rest) < 1 {
		fmt.Fprintf(cfg.stderr, "usage: %s info <slug> [--locale en|zh]\n", cfg.progName)
		return 2
	}
	slug := rest[0]
	fs := flag.NewFlagSet("info", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	locale := fs.String("locale", "en", "locale (en|zh)")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	if err := fs.Parse(rest[1:]); err != nil {
		return 2
	}
	client, err := newSDKClient(cfg.apiURL, 10*time.Second)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	loc := hellonewappsdk.GetAppParamsLocale(*locale)
	resp, err := client.GetAppWithResponse(ctx, slug, &hellonewappsdk.GetAppParams{Locale: &loc})
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if resp.JSON200 == nil {
		if resp.ApplicationproblemJSON404 != nil {
			writeJSON(cfg.stderr, resp.ApplicationproblemJSON404)
		} else {
			fmt.Fprintf(cfg.stderr, "error: HTTP %d\n", resp.StatusCode())
		}
		return 1
	}
	if *jsonOut {
		writeJSON(cfg.stdout, resp.JSON200)
	} else {
		s := resp.JSON200.Summary
		ver := ""
		if s.LatestVersion != nil {
			ver = *s.LatestVersion
		}
		fmt.Fprintf(cfg.stdout, "%s (%s) — %s\nType: %s | Lang: %s | UI: %s | License: %s | Latest: %s\nWebView: %s | Security: %s (%s)\n",
			s.Name, s.Slug, s.Tagline, s.AppType, s.PrimaryLanguage, s.GuiFramework, s.SpdxLicense, ver,
			s.WebviewPolicyStatus, s.SecuritySummary.Status, s.SecuritySummary.Note)
	}
	return 0
}

func cmdAlternatives(ctx context.Context, cfg cliConfig, rest []string) int {
	if len(rest) < 1 {
		fmt.Fprintf(cfg.stderr, "usage: %s alternatives <subject> [--os X] [--arch Y] [--require cap1,cap2]\n", cfg.progName)
		return 2
	}
	subj := rest[0]
	fs := flag.NewFlagSet("alternatives", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	osCode := fs.String("os", "", "OS filter")
	archCode := fs.String("arch", "", "CPU arch filter")
	reqCaps := fs.String("require", "", "comma-separated required capability codes")
	locale := fs.String("locale", "en", "locale (en|zh)")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	if err := fs.Parse(rest[1:]); err != nil {
		return 2
	}
	client, err := newSDKClient(cfg.apiURL, 10*time.Second)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	loc := hellonewappsdk.GetAlternativesParamsLocale(*locale)
	p := &hellonewappsdk.GetAlternativesParams{Locale: &loc}
	if *osCode != "" {
		p.Os = osCode
	}
	if *archCode != "" {
		p.Arch = archCode
	}
	if *reqCaps != "" {
		p.RequireCapabilities = reqCaps
	}
	resp, err := client.GetAlternativesWithResponse(ctx, subj, p)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if resp.JSON200 == nil {
		if resp.ApplicationproblemJSON404 != nil {
			writeJSON(cfg.stderr, resp.ApplicationproblemJSON404)
		} else {
			fmt.Fprintf(cfg.stderr, "error: HTTP %d\n", resp.StatusCode())
		}
		return 1
	}
	if *jsonOut {
		writeJSON(cfg.stdout, resp.JSON200)
	} else {
		fmt.Fprintf(cfg.stdout, "Alternatives to %s (%d matches):\n", resp.JSON200.Subject.DisplayName, len(resp.JSON200.Candidates))
		for _, c := range resp.JSON200.Candidates {
			fmt.Fprintf(cfg.stdout, "  %-18s fit=%d  %s\n", c.App.Slug, c.FitScore, c.FitSummary)
		}
	}
	return 0
}

func resolvePlan(ctx context.Context, cfg cliConfig, slug, osCode, archCode, format, assetIDStr string, allowEmulated bool) (*hellonewappsdk.InstallPlanResponse, *hellonewappsdk.ProblemDetails, int, error) {
	client, err := newSDKClient(cfg.apiURL, 15*time.Second)
	if err != nil {
		return nil, nil, 0, err
	}
	req := hellonewappsdk.InstallPlanRequest{
		AppSlug:       slug,
		Os:            osCode,
		Arch:          archCode,
		AllowEmulated: &allowEmulated,
	}
	if format != "" {
		req.PreferredFormat = &format
	}
	if assetIDStr != "" {
		id, err := uuid.Parse(assetIDStr)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("invalid --asset-id: %w", err)
		}
		req.AssetId = &id
	}
	resp, err := client.ResolveInstallPlanWithResponse(ctx, req)
	if err != nil {
		return nil, nil, 0, err
	}
	if resp.JSON200 != nil {
		return resp.JSON200, nil, resp.StatusCode(), nil
	}
	if resp.ApplicationproblemJSON409 != nil {
		return nil, resp.ApplicationproblemJSON409, resp.StatusCode(), nil
	}
	if resp.ApplicationproblemJSON404 != nil {
		return nil, resp.ApplicationproblemJSON404, resp.StatusCode(), nil
	}
	if resp.ApplicationproblemJSON400 != nil {
		return nil, resp.ApplicationproblemJSON400, resp.StatusCode(), nil
	}
	return nil, nil, resp.StatusCode(), fmt.Errorf("unexpected HTTP %d", resp.StatusCode())
}

func hostTargetDefaults() (osCode, archCode string) {
	osCode = runtime.GOOS
	if osCode == "darwin" {
		osCode = "macos"
	}
	switch runtime.GOARCH {
	case "amd64":
		archCode = "x86_64"
	case "arm64":
		archCode = "aarch64"
	case "loong64":
		archCode = "loongarch64"
	default:
		archCode = runtime.GOARCH
	}
	return osCode, archCode
}

func cmdPlan(ctx context.Context, cfg cliConfig, rest []string) int {
	if len(rest) < 1 {
		fmt.Fprintf(cfg.stderr, "usage: %s plan <slug> [--os X] [--arch Y] [--format F] [--asset-id UUID] [--allow-emulated]\n", cfg.progName)
		return 2
	}
	slug := rest[0]
	defOS, defArch := hostTargetDefaults()
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	osCode := fs.String("os", defOS, "target OS")
	archCode := fs.String("arch", defArch, "target CPU arch")
	format := fs.String("format", "", "preferred package format")
	assetID := fs.String("asset-id", "", "exact asset UUID")
	allowEmu := fs.Bool("allow-emulated", false, "allow emulated builds")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	if err := fs.Parse(rest[1:]); err != nil {
		return 2
	}
	plan, prob, code, err := resolvePlan(ctx, cfg, slug, *osCode, *archCode, *format, *assetID, *allowEmu)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if prob != nil {
		if *jsonOut {
			writeJSON(cfg.stdout, prob)
		} else {
			fmt.Fprintf(cfg.stderr, "blocked (%d %s): %s\n", code, prob.Title, prob.Detail)
		}
		return 1
	}
	if *jsonOut {
		writeJSON(cfg.stdout, plan)
		return 0
	}
	if plan.SelectedAsset != nil {
		a := plan.SelectedAsset
		sha := "<missing>"
		if a.Sha256 != nil {
			sha = *a.Sha256
		}
		fmt.Fprintf(cfg.stdout, "exact_match: %s (%s, %d bytes)\nSHA-256: %s\nSecurity: %s | URL: %s\n",
			a.Filename, a.PackageFormat, a.SizeBytes, sha, a.SecurityStatus, a.OfficialDownloadUrl)
		return 0
	}
	fmt.Fprintf(cfg.stdout, "%s: %s\n", plan.Status, plan.Explanation)
	for _, c := range plan.Candidates {
		fmt.Fprintf(cfg.stdout, "  - id=%s format=%s file=%s size=%d\n", c.Id, c.PackageFormat, c.Filename, c.SizeBytes)
	}
	return 0
}

func cmdDownload(ctx context.Context, cfg cliConfig, rest []string) int {
	if len(rest) < 1 {
		fmt.Fprintf(cfg.stderr, "usage: %s download <slug> [--os X] [--arch Y] [--format F] [--asset-id UUID] [--dir PATH] [--resume=true] [--extract]\n", cfg.progName)
		return 2
	}
	slug := rest[0]
	defOS, defArch := hostTargetDefaults()
	fs := flag.NewFlagSet("download", flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	osCode := fs.String("os", defOS, "target OS")
	archCode := fs.String("arch", defArch, "target CPU arch")
	format := fs.String("format", "", "preferred package format")
	assetID := fs.String("asset-id", "", "exact asset UUID")
	dir := fs.String("dir", cfg.downloadsDir, "destination download directory")
	resume := fs.Bool("resume", true, "resume existing .hellonewapp.part file if metadata matches")
	extract := fs.Bool("extract", false, "extract portable archive/binary into apps dir after SHA-256 verification")
	allowEmu := fs.Bool("allow-emulated", false, "allow emulated builds")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	if err := fs.Parse(rest[1:]); err != nil {
		return 2
	}

	plan, prob, code, err := resolvePlan(ctx, cfg, slug, *osCode, *archCode, *format, *assetID, *allowEmu)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: %v\n", err)
		return 1
	}
	if prob != nil {
		if *jsonOut {
			writeJSON(cfg.stdout, prob)
		} else {
			fmt.Fprintf(cfg.stderr, "blocked (%d %s): %s\n", code, prob.Title, prob.Detail)
		}
		return 1
	}
	if plan.SelectedAsset == nil {
		fmt.Fprintf(cfg.stderr, "error: %s — pick an asset with --format or --asset-id\n", plan.Explanation)
		for _, c := range plan.Candidates {
			fmt.Fprintf(cfg.stderr, "  id=%s format=%s file=%s\n", c.Id, c.PackageFormat, c.Filename)
		}
		return 1
	}
	ast := plan.SelectedAsset
	sha := ""
	if ast.Sha256 != nil {
		sha = *ast.Sha256
	}
	if sha == "" {
		fmt.Fprintf(cfg.stderr, "error: asset %s has no catalog SHA-256 digest; refusing unverified download\n", ast.Filename)
		return 1
	}
	ver := ""
	if plan.RawVersion != nil {
		ver = *plan.RawVersion
	}
	if !*resume {
		if err := downloader.CleanPartFiles(*dir, ast.Filename); err != nil {
			fmt.Fprintf(cfg.stderr, "error: %v\n", err)
			return 1
		}
	}

	dlMgr, err := downloader.NewManager(downloader.Options{
		DBPath:            filepath.Join(cfg.cacheDir, "downloads.bbolt"),
		AllowLoopbackHTTP: isLoopbackURL(cfg.apiURL),
	})
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: init downloader: %v\n", err)
		return 1
	}
	defer dlMgr.Close()

	task, err := dlMgr.DownloadSync(ctx, downloader.Request{
		AppSlug:         slug,
		AppName:         slug,
		Version:         ver,
		OS:              *osCode,
		Arch:            *archCode,
		PackageFormat:   ast.PackageFormat,
		Filename:        ast.Filename,
		URL:             ast.OfficialDownloadUrl,
		ExpectedSHA256:  sha,
		ExpectedSize:    ast.SizeBytes,
		SignatureStatus: ast.SignatureStatus,
		SecurityStatus:  string(ast.SecurityStatus),
		DestDir:         *dir,
	}, nil)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: download failed: %v\n", err)
		return 1
	}

	instStore, err := installer.OpenStore(filepath.Join(cfg.cacheDir, "receipts.bbolt"))
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: open receipts store: %v\n", err)
		return 1
	}
	defer instStore.Close()

	extReq := installer.ExtractRequest{
		AppSlug:         slug,
		AppName:         slug,
		Version:         ver,
		OS:              *osCode,
		Arch:            *archCode,
		PackageFormat:   ast.PackageFormat,
		Filename:        ast.Filename,
		ArchivePath:     task.DestPath,
		ExpectedSHA256:  sha,
		AppsDir:         cfg.appsDir,
		SecurityStatus:  string(ast.SecurityStatus),
		UpstreamSigStat: ast.SignatureStatus,
	}
	var rec installer.InstallReceipt
	if *extract && installer.IsPortableFormat(ast.PackageFormat) {
		rec, err = instStore.ExtractPortable(ctx, extReq)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: portable extraction failed: %v\n", err)
			return 1
		}
	} else {
		rec, err = instStore.RecordVerifiedDownload(ctx, extReq)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: record receipt failed: %v\n", err)
			return 1
		}
	}

	if *jsonOut {
		writeJSON(cfg.stdout, map[string]any{"task": task, "receipt": rec})
	} else {
		fmt.Fprintf(cfg.stdout, "verified: %s (%d bytes, sha256=%s)\nreceipt: kind=%s sig=%s",
			task.DestPath, task.TotalBytes, rec.VerifiedSHA256, rec.Kind, rec.SignatureStatus)
		if rec.InstallDir != "" {
			fmt.Fprintf(cfg.stdout, " dir=%s files=%d", rec.InstallDir, rec.ExtractedFiles)
		}
		fmt.Fprintln(cfg.stdout)
	}
	return 0
}

func cmdReceipts(cfg cliConfig, rest []string) int {
	sub := "list"
	if len(rest) > 0 {
		sub = rest[0]
	}
	store, err := installer.OpenStore(filepath.Join(cfg.cacheDir, "receipts.bbolt"))
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: open receipts: %v\n", err)
		return 1
	}
	defer store.Close()

	switch sub {
	case "list":
		items := store.List()
		if cfg.jsonOut {
			writeJSON(cfg.stdout, items)
			return 0
		}
		if len(items) == 0 {
			fmt.Fprintln(cfg.stdout, "no receipts recorded yet")
			return 0
		}
		for _, r := range items {
			loc := r.DownloadPath
			if r.InstallDir != "" {
				loc = r.InstallDir
			}
			fmt.Fprintf(cfg.stdout, "%-16s %-10s %-20s %s\n", r.AppSlug, r.Version, r.Kind, loc)
		}
		return 0
	case "show":
		if len(rest) < 2 {
			fmt.Fprintf(cfg.stderr, "usage: %s receipts show <slug>\n", cfg.progName)
			return 2
		}
		items := store.FindBySlug(rest[1])
		if len(items) == 0 {
			fmt.Fprintf(cfg.stderr, "no receipts found for %q\n", rest[1])
			return 1
		}
		writeJSON(cfg.stdout, items)
		return 0
	default:
		fmt.Fprintf(cfg.stderr, "unknown receipts subcommand %q (list|show)\n", sub)
		return 2
	}
}

func cmdCache(ctx context.Context, cfg cliConfig, rest []string) int {
	sub := "status"
	if len(rest) > 0 {
		sub = rest[0]
	}
	cachePath := filepath.Join(cfg.cacheDir, "catalog.bbolt")
	st, err := catalogcache.Open(cachePath)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: open cache: %v\n", err)
		return 1
	}
	defer st.Close()

	switch sub {
	case "status":
		meta, stale, err := st.Meta()
		if err != nil {
			if cfg.jsonOut {
				writeJSON(cfg.stdout, map[string]any{"status": "empty", "path": cachePath})
			} else {
				fmt.Fprintf(cfg.stdout, "cache empty (%s)\n", cachePath)
			}
			return 0
		}
		items := st.Filter(catalogcache.FilterQuery{})
		if cfg.jsonOut {
			writeJSON(cfg.stdout, map[string]any{"meta": meta, "stale": stale, "app_count": len(items), "path": cachePath})
		} else {
			fmt.Fprintf(cfg.stdout, "path=%s signed=%v key_id=%s rev=%d apps=%d stale=%v etag=%s\n",
				cachePath, meta.Signed, meta.KeyID, meta.Revision, len(items), stale, meta.ETag)
		}
		return 0
	case "sync":
		fs := flag.NewFlagSet("cache sync", flag.ContinueOnError)
		fs.SetOutput(cfg.stderr)
		locale := fs.String("locale", "en", "locale (en|zh)")
		jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
		if err := fs.Parse(rest[1:]); err != nil {
			return 2
		}
		pub, err := parsePubKey(cfg.pubKeyRaw)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: %v\n", err)
			return 1
		}
		client, err := newSDKClient(cfg.apiURL, 20*time.Second)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: %v\n", err)
			return 1
		}
		loc := hellonewappsdk.GetCatalogSnapshotParamsLocale(*locale)
		params := &hellonewappsdk.GetCatalogSnapshotParams{Locale: &loc}
		if meta, _, err := st.Meta(); err == nil && meta.Signed && meta.ETag != "" && (meta.Locale == "" || meta.Locale == *locale) {
			params.IfNoneMatch = &meta.ETag
		}
		resp, err := client.GetCatalogSnapshotWithResponse(ctx, params)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: fetch snapshot: %v\n", err)
			return 1
		}
		if resp.StatusCode() == http.StatusNotModified {
			meta, _, _ := st.Meta()
			if *jsonOut {
				writeJSON(cfg.stdout, map[string]any{"status": "not_modified", "meta": meta})
			} else {
				fmt.Fprintf(cfg.stdout, "snapshot up to date (rev=%d etag=%s)\n", meta.Revision, meta.ETag)
			}
			return 0
		}
		if resp.StatusCode() != http.StatusOK || resp.JSON200 == nil {
			fmt.Fprintf(cfg.stderr, "error: snapshot HTTP %d\n", resp.StatusCode())
			return 1
		}
		env := resp.JSON200
		var dec struct {
			Apps []hellonewappsdk.AppSummary `json:"apps"`
		}
		if err := json.Unmarshal([]byte(env.PayloadJson), &dec); err != nil {
			fmt.Fprintf(cfg.stderr, "error: decode snapshot payload: %v\n", err)
			return 1
		}
		cached := make([]catalogcache.CachedApp, 0, len(dec.Apps))
		for _, a := range dec.Apps {
			ca := catalogcache.CachedApp{
				Slug: a.Slug, Name: a.Name, Tagline: a.Tagline, AppType: string(a.AppType),
				Categories: a.Categories, Security: string(a.SecuritySummary.Status),
			}
			if a.LatestVersion != nil {
				ca.LatestVersion = *a.LatestVersion
			}
			for _, t := range a.SupportedTargets {
				ca.Targets = append(ca.Targets, catalogcache.TargetEntry{OS: t.OsCode, Arch: t.ArchCode, SupportMode: string(t.SupportMode)})
			}
			cached = append(cached, ca)
		}
		payload, err := st.VerifyAndSaveSignedSnapshot(env.PayloadJson, env.Signature, env.PublicKey, pub, env.KeyId, env.Etag, cached)
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: verify snapshot: %v\n", err)
			return 1
		}
		if *jsonOut {
			writeJSON(cfg.stdout, map[string]any{"status": "synced", "key_id": env.KeyId, "revision": payload.Revision, "app_count": len(cached), "etag": env.Etag})
		} else {
			fmt.Fprintf(cfg.stdout, "synced signed snapshot: key_id=%s rev=%d apps=%d etag=%s\n", env.KeyId, payload.Revision, len(cached), env.Etag)
		}
		return 0
	default:
		fmt.Fprintf(cfg.stderr, "unknown cache subcommand %q (sync|status)\n", sub)
		return 2
	}
}

func defaultDirs() (cacheDir, dlDir, appsDir string) {
	uc, err := os.UserCacheDir()
	if err != nil {
		uc = filepath.Join(os.TempDir(), "hellonewapp-cache")
	}
	ucfg, err := os.UserConfigDir()
	if err != nil {
		ucfg = uc
	}
	home, _ := os.UserHomeDir()
	dlDir = filepath.Join(uc, "hellonewapp", "downloads")
	if home != "" {
		dlDir = filepath.Join(home, "Downloads", "HelloNewAPP")
	}
	return filepath.Join(uc, "hellonewapp"), dlDir, filepath.Join(ucfg, "hellonewapp", "apps")
}

func parsePubKey(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	return nil, fmt.Errorf("invalid Ed25519 snapshot public key")
}

func isLoopbackURL(raw string) bool {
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

func ptrInt(v int) *int { return &v }

func writeJSON(w io.Writer, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	_, _ = fmt.Fprintln(w, string(b))
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
