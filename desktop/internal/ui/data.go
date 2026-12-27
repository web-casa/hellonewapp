// Package ui is the HelloNewAPP desktop interface: MyGo Native views drawn on
// the GPU, with no WebView anywhere. It reads the public API through
// pkg/hellonewappsdk and falls back to the last catalog snapshot when offline.
package ui

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/web-casa/hellonewapp/desktop/internal/catalogcache"
	"github.com/web-casa/hellonewapp/pkg/hellonewappsdk"
)

const (
	statusClean       = "verified_clean"
	statusHeuristic   = "heuristic_reviewed"
	statusUnscanned   = "unscanned"
	statusQuarantined = "quarantined"
)

// Source says where the data on screen came from.
type Source int

const (
	SourceNone Source = iota
	SourceLive
	SourceSnapshot
)

func (s Source) String() string {
	return [...]string{"none", "live", "snapshot"}[s]
}

// Target is one system and CPU an app ships for.
type Target struct{ OS, Arch, Mode string }

func (t Target) native() bool {
	return t.Mode == "native" || t.Mode == "universal" || t.Mode == "neutral"
}

// Security is a scan verdict. Engines is 0 when no count is on record.
type Security struct {
	Status        string
	Hits, Engines int
	Signature     string
	Note          string
}

// App is what lists and cards show.
type App struct {
	Slug, Name, Tagline, Publisher string
	Type, Language, Framework      string
	License, Price, Version        string
	SizeBytes, MemoryBytes         int64
	ColdMS                         float32
	Categories, Replaces           []string
	Targets                        []Target
	Security                       Security
	IconURL, ShotURL, ShotTheme    string
	Accent                         string
	Featured, Fixture              bool
	// Partial marks an app read from the snapshot, which keeps only a summary.
	Partial bool
}

// Subject is a mainstream app people want to replace.
type Subject struct {
	Slug, Name, Category, Stack, Summary string
	InstallerBytes, MemoryBytes          int64
	Count                                int
}

// Named is a taxonomy code with the name to show for it.
type Named struct{ Code, Name string }

// Capability is a feature alternatives are compared on.
type Capability struct{ Code, Category, EN, ZH string }

// Catalog is everything the shell needs at once.
type Catalog struct {
	Apps     []App
	Subjects []Subject
	OS, Arch []Named
	// Covered lists the codes that have a target profile: the build glyph's axes.
	CoveredOS, CoveredArch []string
	ArchAliases            map[string]string
	Capabilities           []Capability
	Source                 Source
	At                     time.Time
	Err                    string
}

func (c Catalog) app(slug string) (App, bool) {
	i := slices.IndexFunc(c.Apps, func(a App) bool { return a.Slug == slug })
	if i < 0 {
		return App{}, false
	}
	return c.Apps[i], true
}

func (c Catalog) subject(slug string) (Subject, bool) {
	i := slices.IndexFunc(c.Subjects, func(s Subject) bool { return s.Slug == slug })
	if i < 0 {
		return Subject{}, false
	}
	return c.Subjects[i], true
}

func (c Catalog) osName(code string) string {
	for _, o := range c.OS {
		if o.Code == code {
			return o.Name
		}
	}
	return code
}

// Query is a browse filter. It is comparable, so it can key a fetch.
type Query struct {
	Locale, Text, OS, Arch, Type string
	Native, CleanOnly            bool
	Revision                     int
}

// Results is the answer to a Query.
type Results struct {
	Apps   []App
	Total  int
	Source Source
}

// Backend reads the API, keeping a snapshot of the catalog for offline use.
type Backend struct {
	base       string
	client     *hellonewappsdk.ClientWithResponses
	cache      *catalogcache.Store // nil when it could not be opened
	trustedPub ed25519.PublicKey
}

// ParseSnapshotPublicKey parses a base64 or hex-encoded 32-byte Ed25519 public key.
func ParseSnapshotPublicKey(raw string) (ed25519.PublicKey, error) {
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
	return nil, fmt.Errorf("invalid Ed25519 snapshot public key (expected base64 or hex 32 bytes)")
}

// SetTrustedSnapshotKey pins an Ed25519 public key for verifying /v1/catalog/snapshot.
func (b *Backend) SetTrustedSnapshotKey(pub ed25519.PublicKey) {
	b.trustedPub = pub
	if b.cache != nil && len(pub) > 0 {
		_ = b.cache.EnforceTrustedKey(pub)
	}
}

// NewBackend talks to the API at base. cache may be nil.
func NewBackend(base string, cache *catalogcache.Store) (*Backend, error) {
	base = strings.TrimRight(base, "/")
	if u, err := url.Parse(base); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid API URL %q", base)
	}
	c, err := hellonewappsdk.NewClientWithResponses(base, hellonewappsdk.WithHTTPClient(&http.Client{Timeout: 8 * time.Second}))
	if err != nil {
		return nil, err
	}
	return &Backend{base: base, client: c, cache: cache}, nil
}

func ptr[T any](v T) *T { return &v }

func val[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func unexpected(status int) error { return fmt.Errorf("the API answered %d", status) }

// Catalog loads the catalog from the Ed25519-signed snapshot endpoint first
// (falling back to multi-endpoint fetch when the server returns 404/503, and to
// the local snapshot when unreachable). It never fails: Source and Err say what happened.
func (b *Backend) Catalog(ctx context.Context, locale string) Catalog {
	c, fallback, err := b.fetchSignedSnapshot(ctx, locale)
	if err == nil {
		return c
	}
	if !fallback {
		// Signature/rollback/key mismatch failure: fail closed to last verified snapshot.
		off := b.snapshot()
		off.Err = err.Error()
		return off
	}
	c, err = b.fetchCatalog(ctx, locale)
	if err == nil {
		b.saveSnapshot(c)
		return c
	}
	off := b.snapshot()
	off.Err = err.Error()
	return off
}

type decodedSnapshotPayload struct {
	Taxonomies hellonewappsdk.TaxonomiesResponse   `json:"taxonomies"`
	Subjects   []hellonewappsdk.ReplacementSubject `json:"subjects"`
	Apps       []hellonewappsdk.AppSummary         `json:"apps"`
}

func (b *Backend) catalogFromSignedPayload(payload catalogcache.SignedPayload, source Source, partial bool) (Catalog, error) {
	var dec decodedSnapshotPayload
	raw, err := json.Marshal(struct {
		Taxonomies json.RawMessage `json:"taxonomies"`
		Subjects   json.RawMessage `json:"subjects"`
		Apps       json.RawMessage `json:"apps"`
	}{payload.Taxonomies, payload.Subjects, payload.Apps})
	if err != nil {
		return Catalog{}, err
	}
	if err := json.Unmarshal(raw, &dec); err != nil {
		return Catalog{}, err
	}
	c := Catalog{Source: source, At: payload.GeneratedAt, ArchAliases: map[string]string{}}
	for _, o := range dec.Taxonomies.OperatingSystems {
		if o.IsActive {
			c.OS = append(c.OS, Named{o.Code, o.DisplayName})
		}
	}
	for _, a := range dec.Taxonomies.CpuArchitectures {
		if a.IsActive {
			c.Arch = append(c.Arch, Named{a.Code, archName(a.Code)})
		}
		for _, n := range a.Aliases {
			c.ArchAliases[n] = a.Code
		}
	}
	osSeen, archSeen := map[string]bool{}, map[string]bool{}
	for _, p := range dec.Taxonomies.TargetProfiles {
		osSeen[p.OsCode], archSeen[p.ArchCode] = true, true
	}
	c.CoveredOS, c.CoveredArch = covered(c.OS, osSeen), covered(c.Arch, archSeen)
	for _, k := range dec.Taxonomies.Capabilities {
		c.Capabilities = append(c.Capabilities, Capability{k.Code, k.CategorySlug, k.NameEn, k.NameZh})
	}
	for _, s := range dec.Subjects {
		c.Subjects = append(c.Subjects, subjectOf(s))
	}
	c.Apps = b.summaries(dec.Apps)
	if partial {
		for i := range c.Apps {
			c.Apps[i].Partial = true
		}
	}
	return c, nil
}

func (b *Backend) cachedAppsOf(apps []App) []catalogcache.CachedApp {
	items := make([]catalogcache.CachedApp, 0, len(apps))
	for _, a := range apps {
		e := catalogcache.CachedApp{Slug: a.Slug, Name: a.Name, Tagline: a.Tagline, AppType: a.Type, Categories: a.Categories, LatestVersion: a.Version, Security: a.Security.Status, IconURL: a.IconURL}
		for _, t := range a.Targets {
			e.Targets = append(e.Targets, catalogcache.TargetEntry{OS: t.OS, Arch: t.Arch, SupportMode: t.Mode})
		}
		items = append(items, e)
	}
	return items
}

func (b *Backend) fetchSignedSnapshot(ctx context.Context, locale string) (Catalog, bool, error) {
	params := &hellonewappsdk.GetCatalogSnapshotParams{Locale: ptr(hellonewappsdk.GetCatalogSnapshotParamsLocale(locale))}
	if b.cache != nil {
		if meta, _, err := b.cache.Meta(); err == nil && meta.Signed && meta.ETag != "" && (meta.Locale == "" || meta.Locale == locale) {
			params.IfNoneMatch = &meta.ETag
		}
	}
	resp, err := b.client.GetCatalogSnapshotWithResponse(ctx, params)
	if err != nil {
		return Catalog{}, true, err
	}
	switch resp.StatusCode() {
	case http.StatusNotFound, http.StatusServiceUnavailable:
		return Catalog{}, true, unexpected(resp.StatusCode())
	case http.StatusNotModified:
		if b.cache != nil {
			if payload, _, err := b.cache.LoadVerifiedSignedSnapshot(b.trustedPub); err == nil {
				c, decErr := b.catalogFromSignedPayload(payload, SourceLive, false)
				if decErr == nil {
					return c, false, nil
				}
			}
		}
		// Cached copy failed verification or missing; retry once without If-None-Match.
		resp, err = b.client.GetCatalogSnapshotWithResponse(ctx, &hellonewappsdk.GetCatalogSnapshotParams{Locale: ptr(hellonewappsdk.GetCatalogSnapshotParamsLocale(locale))})
		if err != nil {
			return Catalog{}, true, err
		}
		if resp.StatusCode() != http.StatusOK || resp.JSON200 == nil {
			return Catalog{}, true, unexpected(resp.StatusCode())
		}
	case http.StatusOK:
		if resp.JSON200 == nil {
			return Catalog{}, true, unexpected(resp.StatusCode())
		}
	default:
		return Catalog{}, true, unexpected(resp.StatusCode())
	}

	env := resp.JSON200
	var decoded catalogcache.SignedPayload
	if err := json.Unmarshal([]byte(env.PayloadJson), &decoded); err != nil {
		return Catalog{}, false, fmt.Errorf("invalid snapshot payload: %w", err)
	}
	c, err := b.catalogFromSignedPayload(decoded, SourceLive, false)
	if err != nil {
		return Catalog{}, false, err
	}
	if b.cache != nil {
		if _, err := b.cache.VerifyAndSaveSignedSnapshot(
			env.PayloadJson,
			env.Signature,
			env.PublicKey,
			b.trustedPub,
			env.KeyId,
			env.Etag,
			b.cachedAppsOf(c.Apps),
		); err != nil {
			return Catalog{}, false, err
		}
	} else {
		// Verify signature even when local cache is disabled/unavailable.
		pub := b.trustedPub
		if len(pub) == 0 {
			rawPub, err := base64.StdEncoding.DecodeString(env.PublicKey)
			if err != nil || len(rawPub) != ed25519.PublicKeySize {
				return Catalog{}, false, catalogcache.ErrInvalidSignature
			}
			pub = ed25519.PublicKey(rawPub)
		}
		sig, err := base64.StdEncoding.DecodeString(env.Signature)
		if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, []byte(env.PayloadJson), sig) {
			return Catalog{}, false, catalogcache.ErrInvalidSignature
		}
	}
	return c, false, nil
}

func (b *Backend) fetchCatalog(ctx context.Context, locale string) (Catalog, error) {
	c := Catalog{Source: SourceLive, At: time.Now(), ArchAliases: map[string]string{}}
	tax, err := b.client.GetTaxonomiesWithResponse(ctx)
	if err != nil {
		return c, err
	}
	if tax.JSON200 == nil {
		return c, unexpected(tax.StatusCode())
	}
	for _, o := range tax.JSON200.OperatingSystems {
		if o.IsActive {
			c.OS = append(c.OS, Named{o.Code, o.DisplayName})
		}
	}
	for _, a := range tax.JSON200.CpuArchitectures {
		if a.IsActive {
			c.Arch = append(c.Arch, Named{a.Code, archName(a.Code)})
		}
		for _, n := range a.Aliases {
			c.ArchAliases[n] = a.Code
		}
	}
	osSeen, archSeen := map[string]bool{}, map[string]bool{}
	for _, p := range tax.JSON200.TargetProfiles {
		osSeen[p.OsCode], archSeen[p.ArchCode] = true, true
	}
	c.CoveredOS, c.CoveredArch = covered(c.OS, osSeen), covered(c.Arch, archSeen)
	for _, k := range tax.JSON200.Capabilities {
		c.Capabilities = append(c.Capabilities, Capability{k.Code, k.CategorySlug, k.NameEn, k.NameZh})
	}

	subs, err := b.client.ListReplacementSubjectsWithResponse(ctx, &hellonewappsdk.ListReplacementSubjectsParams{Locale: ptr(hellonewappsdk.ListReplacementSubjectsParamsLocale(locale))})
	if err != nil {
		return c, err
	}
	if subs.JSON200 == nil {
		return c, unexpected(subs.StatusCode())
	}
	for _, s := range subs.JSON200.Items {
		c.Subjects = append(c.Subjects, subjectOf(s))
	}

	var cursor *string
	for range 50 { // 5,000 apps; a guard against a cursor that never ends
		page, err := b.client.ListAppsWithResponse(ctx, &hellonewappsdk.ListAppsParams{Locale: ptr(hellonewappsdk.ListAppsParamsLocale(locale)), Limit: ptr(100), Cursor: cursor})
		if err != nil {
			return c, err
		}
		if page.JSON200 == nil {
			return c, unexpected(page.StatusCode())
		}
		c.Apps = append(c.Apps, b.summaries(page.JSON200.Items)...)
		if cursor = page.JSON200.NextCursor; cursor == nil {
			break
		}
	}
	return c, nil
}

func covered(all []Named, seen map[string]bool) []string {
	var out []string
	for _, n := range all {
		if seen[n.Code] {
			out = append(out, n.Code)
		}
	}
	return out
}

func subjectOf(s hellonewappsdk.ReplacementSubject) Subject {
	return Subject{s.Slug, s.DisplayName, s.CategorySlug, s.TypicalStack, s.Summary, val(s.TypicalInstallerBytes), val(s.TypicalIdleMemoryBytes), s.AlternativeCount}
}

// summaries converts a page of apps directly from the API's aggregated summary.
func (b *Backend) summaries(items []hellonewappsdk.AppSummary) []App {
	out := make([]App, 0, len(items))
	for _, it := range items {
		out = append(out, b.appOf(it))
	}
	return out
}

func (b *Backend) appOf(s hellonewappsdk.AppSummary) App {
	a := App{
		Slug: s.Slug, Name: s.Name, Tagline: s.Tagline, Publisher: val(s.PublisherName),
		Type: string(s.AppType), Language: s.PrimaryLanguage, Framework: s.GuiFramework,
		License: s.SpdxLicense, Price: s.PriceModel, Version: val(s.LatestVersion),
		SizeBytes: val(s.MinInstallerBytes), MemoryBytes: val(s.IdleMemoryBytes), ColdMS: val(s.ColdStartMedianMs),
		Categories: s.Categories, Replaces: val(s.ReplacesSlugs), Security: summarySecurity(s.SecuritySummary),
		Accent: s.AccentColor, Featured: s.IsFeatured, Fixture: s.IsFixture,
	}
	for _, t := range s.SupportedTargets {
		a.Targets = append(a.Targets, Target{t.OsCode, t.ArchCode, string(t.SupportMode)})
	}
	if s.Icon != nil {
		a.IconURL = b.mediaURL(*s.Icon)
	}
	if s.HeroScreenshot != nil {
		a.ShotURL, a.ShotTheme = b.mediaURL(*s.HeroScreenshot), string(s.HeroScreenshot.Theme)
	}
	return a
}

// mediaURL picks the picture to show. ADR 0002: only desktop_variants, only WebP
// or PNG. This build has no AVIF decoder, so an AVIF URL is never returned.
// Prefers the widest variant <= 1280px (falling back to the widest available).
func (b *Backend) mediaURL(m hellonewappsdk.MediaItem) string {
	for _, format := range []hellonewappsdk.MediaVariantFormat{"webp", "png"} {
		var best *hellonewappsdk.MediaVariant
		for i := range m.DesktopVariants {
			v := &m.DesktopVariants[i]
			if v.Format != format || strings.HasSuffix(strings.ToLower(v.Url), ".avif") {
				continue
			}
			if best == nil {
				best = v
				continue
			}
			bestOK := best.Width <= 1280
			candOK := v.Width <= 1280
			if candOK && !bestOK {
				best = v
			} else if candOK == bestOK && v.Width > best.Width {
				best = v
			}
		}
		if best != nil {
			u := best.Url
			// Development fixtures and local derived media carry the API's loopback address; follow --api.
			for _, prefix := range []string{
				"http://127.0.0.1:18080/dev-media/",
				"http://localhost:18080/dev-media/",
				"http://127.0.0.1:18080/media/",
				"http://localhost:18080/media/",
			} {
				if strings.HasPrefix(u, prefix) {
					origin := "http://127.0.0.1:18080"
					if strings.HasPrefix(prefix, "http://localhost:18080") {
						origin = "http://localhost:18080"
					}
					return b.base + strings.TrimPrefix(u, origin)
				}
			}
			return u
		}
	}
	return ""
}

func summarySecurity(s hellonewappsdk.SecuritySummary) Security {
	return Security{string(s.Status), s.MaliciousCount + s.SuspiciousCount, s.EnginesTotal, val(s.SignatureStatus), s.Note}
}

// Search answers a query from the API, or from the snapshot's index when offline.
func (b *Backend) Search(ctx context.Context, q Query) Results {
	p := &hellonewappsdk.ListAppsParams{Locale: ptr(hellonewappsdk.ListAppsParamsLocale(q.Locale)), NativeOnly: &q.Native, Limit: ptr(100)}
	if t := strings.TrimSpace(q.Text); t != "" {
		p.Q = &t
	}
	if q.OS != "" {
		p.Os = &q.OS
	}
	if q.Arch != "" {
		p.Arch = &q.Arch
	}
	if q.Type != "" {
		p.AppType = ptr(hellonewappsdk.ListAppsParamsAppType(q.Type))
	}
	if q.CleanOnly {
		p.VerifiedCleanOnly = ptr(true)
	}
	var out Results
	for range 50 {
		r, err := b.client.ListAppsWithResponse(ctx, p)
		if err != nil || r.JSON200 == nil {
			return b.searchSnapshot(q)
		}
		out.Apps = append(out.Apps, b.summaries(r.JSON200.Items)...)
		out.Total, out.Source = r.JSON200.TotalEstimate, SourceLive
		if p.Cursor = r.JSON200.NextCursor; p.Cursor == nil {
			break
		}
	}
	return out
}

func (b *Backend) searchSnapshot(q Query) Results {
	if b.cache == nil {
		return Results{}
	}
	out := Results{Source: SourceSnapshot}
	for _, a := range b.cache.Filter(catalogcache.FilterQuery{Query: q.Text, OS: q.OS, Arch: q.Arch, NativeOnly: q.Native, AppType: q.Type}) {
		if !q.CleanOnly || a.Security == statusClean {
			out.Apps = append(out.Apps, cachedApp(a))
		}
	}
	out.Total = len(out.Apps)
	return out
}

// Detail reads one app. There is no offline copy of details.
func (b *Backend) Detail(ctx context.Context, slug, locale string) (*hellonewappsdk.AppDetail, error) {
	r, err := b.client.GetAppWithResponse(ctx, slug, &hellonewappsdk.GetAppParams{Locale: ptr(hellonewappsdk.GetAppParamsLocale(locale))})
	if err != nil {
		return nil, err
	}
	if r.JSON200 == nil {
		return nil, unexpected(r.StatusCode())
	}
	return r.JSON200, nil
}

// Alternatives reads every vetted candidate; the view filters them itself so it
// can say why one was ruled out.
func (b *Backend) Alternatives(ctx context.Context, subject, locale string) (*hellonewappsdk.AlternativesResponse, error) {
	r, err := b.client.GetAlternativesWithResponse(ctx, subject, &hellonewappsdk.GetAlternativesParams{Locale: ptr(hellonewappsdk.GetAlternativesParamsLocale(locale)), NativeOnly: ptr(false)})
	if err != nil {
		return nil, err
	}
	if r.JSON200 == nil {
		return nil, unexpected(r.StatusCode())
	}
	return r.JSON200, nil
}

// PlanKey asks for the file that fits a machine.
type PlanKey struct {
	Slug, OS, Arch, Format, AssetID string
	Emulated                        bool
}

// PlanResult holds the plan, or the refusal the API gave.
type PlanResult struct {
	Plan    *hellonewappsdk.InstallPlanResponse
	Problem *hellonewappsdk.ProblemDetails
}

// Plan asks the API which file to get. It downloads nothing. When the API can't
// be reached there is no plan: the client never guesses one.
func (b *Backend) Plan(ctx context.Context, k PlanKey) (PlanResult, error) {
	req := hellonewappsdk.InstallPlanRequest{AppSlug: k.Slug, Os: k.OS, Arch: k.Arch, AllowEmulated: &k.Emulated}
	if k.Format != "" {
		req.PreferredFormat = &k.Format
	}
	if k.AssetID != "" {
		if id, err := uuid.Parse(k.AssetID); err == nil {
			req.AssetId = &id
		}
	}
	r, err := b.client.ResolveInstallPlanWithResponse(ctx, req)
	if err != nil {
		return PlanResult{}, err
	}
	switch {
	case r.JSON200 != nil:
		return PlanResult{Plan: r.JSON200}, nil
	case r.ApplicationproblemJSON409 != nil:
		return PlanResult{Problem: r.ApplicationproblemJSON409}, nil
	}
	return PlanResult{}, unexpected(r.StatusCode())
}

func (b *Backend) saveSnapshot(c Catalog) {
	if b.cache == nil {
		return
	}
	// The snapshot is a convenience: failing to write it must not break browsing.
	_ = b.cache.SaveSnapshot(catalogcache.SnapshotMeta{SchemaVersion: 1, Revision: c.At.UnixMilli(), GeneratedAt: c.At, ExpiresAt: c.At.Add(24 * time.Hour)}, b.cachedAppsOf(c.Apps))
}

func (b *Backend) snapshot() Catalog {
	c := Catalog{ArchAliases: map[string]string{"amd64": "x86_64", "arm64": "aarch64", "loong64": "loongarch64"}}
	if b.cache == nil {
		return c
	}
	if payload, _, err := b.cache.LoadVerifiedSignedSnapshot(b.trustedPub); err == nil {
		if signedCat, decErr := b.catalogFromSignedPayload(payload, SourceSnapshot, true); decErr == nil {
			return signedCat
		}
	}
	meta, _, err := b.cache.Meta()
	if errors.Is(err, catalogcache.ErrEmptyCache) || meta.Signed {
		return c
	}
	c.Source, c.At = SourceSnapshot, meta.GeneratedAt
	osSeen, archSeen := map[string]bool{}, map[string]bool{}
	for _, a := range b.cache.Filter(catalogcache.FilterQuery{}) {
		c.Apps = append(c.Apps, cachedApp(a))
		for _, t := range a.Targets {
			osSeen[t.OS], archSeen[t.Arch] = true, true
		}
	}
	// The vocabulary itself isn't cached, so offer only what the apps mention.
	for _, code := range sortedCodes(osSeen, []string{"windows", "macos", "linux"}) {
		c.OS = append(c.OS, Named{code, osNames[code]})
		c.CoveredOS = append(c.CoveredOS, code)
	}
	for _, code := range sortedCodes(archSeen, archOrder) {
		c.Arch = append(c.Arch, Named{code, archName(code)})
		c.CoveredArch = append(c.CoveredArch, code)
	}
	return c
}

func cachedApp(a catalogcache.CachedApp) App {
	out := App{Slug: a.Slug, Name: a.Name, Tagline: a.Tagline, Type: a.AppType, Categories: a.Categories, Version: a.LatestVersion, Security: Security{Status: a.Security}, IconURL: a.IconURL, Partial: true}
	for _, t := range a.Targets {
		out.Targets = append(out.Targets, Target{t.OS, t.Arch, t.SupportMode})
	}
	return out
}

func sortedCodes(seen map[string]bool, order []string) []string {
	var out []string
	for code := range seen {
		out = append(out, code)
	}
	rank := func(c string) int {
		if i := slices.Index(order, c); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortFunc(out, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return out
}
