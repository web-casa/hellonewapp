package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/web-casa/hellonewapp/desktop/internal/downloader"
	"github.com/web-casa/hellonewapp/desktop/internal/installer"
	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"
)

type bundleItemResult struct {
	Slug       string `json:"slug"`
	Status     string `json:"status"`
	Version    string `json:"version,omitempty"`
	Filename   string `json:"filename,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	InstallDir string `json:"install_dir,omitempty"`
	DestPath   string `json:"dest_path,omitempty"`
	Error      string `json:"error,omitempty"`
}

func cmdBundle(ctx context.Context, cfg cliConfig, rest []string) int {
	if len(rest) < 2 || (rest[0] != "plan" && rest[0] != "download") {
		fmt.Fprintf(cfg.stderr, "usage: %s bundle <plan|download> <bundle.json> [--os X] [--arch Y] [--dir PATH] [--extract] [--json]\n", cfg.progName)
		return 2
	}
	action := rest[0]
	bundlePath := rest[1]

	defOS, defArch := hostTargetDefaults()
	fs := flag.NewFlagSet("bundle "+action, flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	osCode := fs.String("os", defOS, "target OS")
	archCode := fs.String("arch", defArch, "target CPU arch")
	dir := fs.String("dir", cfg.downloadsDir, "destination download directory")
	extract := fs.Bool("extract", false, "extract portable archives/binaries after SHA-256 verification")
	allowEmu := fs.Bool("allow-emulated", false, "allow emulated builds")
	jsonOut := fs.Bool("json", cfg.jsonOut, "emit JSON")
	if err := fs.Parse(rest[2:]); err != nil {
		return 2
	}

	f, err := os.Open(bundlePath)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: open bundle: %v\n", err)
		return 1
	}
	bundle, err := hellonewappsdk.ParseBundle(f)
	_ = f.Close()
	if err != nil {
		fmt.Fprintf(cfg.stderr, "error: invalid bundle: %v\n", err)
		return 1
	}

	var explicitOS, explicitArch bool
	fs.Visit(func(fl *flag.Flag) {
		if fl.Name == "os" {
			explicitOS = true
		}
		if fl.Name == "arch" {
			explicitArch = true
		}
	})
	targetOS, targetArch := *osCode, *archCode
	if bundle.TargetHint != nil {
		if !explicitOS {
			targetOS = bundle.TargetHint.OS
		}
		if !explicitArch {
			targetArch = bundle.TargetHint.Arch
		}
	}

	var dlMgr *downloader.Manager
	var instStore *installer.Store
	if action == "download" {
		dlMgr, err = downloader.NewManager(downloader.Options{
			DBPath:            filepath.Join(cfg.cacheDir, "downloads.bbolt"),
			AllowLoopbackHTTP: isLoopbackURL(cfg.apiURL),
		})
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: init downloader: %v\n", err)
			return 1
		}
		defer dlMgr.Close()
		instStore, err = installer.OpenStore(filepath.Join(cfg.cacheDir, "receipts.bbolt"))
		if err != nil {
			fmt.Fprintf(cfg.stderr, "error: open receipts store: %v\n", err)
			return 1
		}
		defer instStore.Close()
	}

	results := make([]bundleItemResult, 0, len(bundle.Apps))
	failed := false
	for _, app := range bundle.Apps {
		plan, prob, code, err := resolvePlan(ctx, cfg, app.Slug, targetOS, targetArch, "", "", *allowEmu)
		if err != nil {
			results = append(results, bundleItemResult{Slug: app.Slug, Status: "error", Error: err.Error()})
			failed = true
			continue
		}
		if prob != nil {
			errMsg := fmt.Sprintf("%d %s: %s", code, prob.Title, prob.Detail)
			if prob.Code != nil && *prob.Code != "" {
				errMsg = fmt.Sprintf("%d %s: %s", code, *prob.Code, prob.Detail)
			}
			results = append(results, bundleItemResult{Slug: app.Slug, Status: "blocked", Error: errMsg})
			failed = true
			continue
		}
		if plan.SelectedAsset == nil {
			results = append(results, bundleItemResult{
				Slug:   app.Slug,
				Status: string(plan.Status),
				Error:  fmt.Sprintf("%s (%d candidates)", plan.Explanation, len(plan.Candidates)),
			})
			failed = true
			continue
		}
		ast := plan.SelectedAsset
		sha := ""
		if ast.Sha256 != nil {
			sha = *ast.Sha256
		}
		ver := ""
		if plan.RawVersion != nil {
			ver = *plan.RawVersion
		}
		res := bundleItemResult{
			Slug:     app.Slug,
			Status:   "planned",
			Version:  ver,
			Filename: ast.Filename,
			SHA256:   sha,
		}
		if action == "download" {
			if sha == "" {
				res.Status = "error"
				res.Error = "missing catalog SHA-256 digest; refusing unverified download"
				failed = true
				results = append(results, res)
				continue
			}
			task, err := dlMgr.DownloadSync(ctx, downloader.Request{
				AppSlug:         app.Slug,
				AppName:         app.Slug,
				Version:         ver,
				OS:              targetOS,
				Arch:            targetArch,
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
				res.Status = "error"
				res.Error = err.Error()
				failed = true
				results = append(results, res)
				continue
			}
			res.DestPath = task.DestPath
			extReq := installer.ExtractRequest{
				AppSlug:         app.Slug,
				AppName:         app.Slug,
				Version:         ver,
				OS:              targetOS,
				Arch:            targetArch,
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
			} else {
				rec, err = instStore.RecordVerifiedDownload(ctx, extReq)
			}
			if err != nil {
				res.Status = "error"
				res.Error = err.Error()
				failed = true
				results = append(results, res)
				continue
			}
			res.Status = rec.Kind
			res.InstallDir = rec.InstallDir
		}
		results = append(results, res)
	}

	if *jsonOut {
		writeJSON(cfg.stdout, map[string]any{
			"bundle":  bundle.Name,
			"action":  action,
			"os":      targetOS,
			"arch":    targetArch,
			"ok":      !failed,
			"results": results,
		})
	} else {
		fmt.Fprintf(cfg.stdout, "bundle %q (%s for %s/%s):\n", bundle.Name, action, targetOS, targetArch)
		for _, r := range results {
			if r.Error != "" {
				fmt.Fprintf(cfg.stdout, "  FAIL  %-20s %s (%s)\n", r.Slug, r.Status, r.Error)
			} else {
				fmt.Fprintf(cfg.stdout, "  OK    %-20s %s %s\n", r.Slug, r.Status, r.Filename)
			}
		}
	}
	if failed {
		return 1
	}
	return 0
}
