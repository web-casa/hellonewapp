package hellonewappsdk

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

var deepLinkTokenRe = regexp.MustCompile(`^[a-z0-9_.-]{1,32}$`)

// DeepLink represents a parsed hellonewapp:// URI.
type DeepLink struct {
	Scheme  string
	Action  string // install | app | bundle
	Slug    string
	Apps    []string
	OS      string
	Arch    string
	AssetID string
	URL     string
}

func isAllowedBundleHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "hellonewapp.com" || strings.HasSuffix(h, ".hellonewapp.com")
}

// ParseDeepLink parses hellonewapp:// deep links.
func ParseDeepLink(raw string) (DeepLink, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return DeepLink{}, fmt.Errorf("parse deep link: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "hellonewapp" {
		return DeepLink{}, fmt.Errorf("unsupported deep-link scheme %q (want hellonewapp)", u.Scheme)
	}
	action := strings.ToLower(u.Host)
	q := u.Query()
	dl := DeepLink{
		Scheme:  scheme,
		Action:  action,
		Slug:    strings.Trim(u.Path, "/"),
		OS:      strings.TrimSpace(q.Get("os")),
		Arch:    strings.TrimSpace(q.Get("arch")),
		AssetID: strings.TrimSpace(q.Get("asset_id")),
		URL:     strings.TrimSpace(q.Get("url")),
	}
	if dl.OS != "" && !deepLinkTokenRe.MatchString(dl.OS) {
		return DeepLink{}, fmt.Errorf("invalid os %q in deep link", dl.OS)
	}
	if dl.Arch != "" && !deepLinkTokenRe.MatchString(dl.Arch) {
		return DeepLink{}, fmt.Errorf("invalid arch %q in deep link", dl.Arch)
	}
	if dl.AssetID != "" {
		if _, err := uuid.Parse(dl.AssetID); err != nil {
			return DeepLink{}, fmt.Errorf("invalid asset_id %q in deep link", dl.AssetID)
		}
	}
	switch action {
	case "install", "app":
		if dl.Slug == "" || !bundleSlugRe.MatchString(dl.Slug) {
			return DeepLink{}, fmt.Errorf("invalid slug %q in %s://%s link", dl.Slug, scheme, action)
		}
	case "bundle":
		rawApps := strings.TrimSpace(q.Get("apps"))
		if rawApps != "" {
			seen := map[string]bool{}
			for part := range strings.SplitSeq(rawApps, ",") {
				slug := strings.TrimSpace(part)
				if slug == "" {
					continue
				}
				if !bundleSlugRe.MatchString(slug) {
					return DeepLink{}, fmt.Errorf("invalid slug %q in bundle deep link", slug)
				}
				if !seen[slug] {
					seen[slug] = true
					dl.Apps = append(dl.Apps, slug)
				}
			}
			if len(dl.Apps) == 0 || len(dl.Apps) > 50 {
				return DeepLink{}, fmt.Errorf("bundle apps must contain 1..50 valid slugs")
			}
			return dl, nil
		}
		if dl.URL == "" {
			return DeepLink{}, fmt.Errorf("bundle deep link requires url or apps query parameter")
		}
		bu, err := url.Parse(dl.URL)
		if err != nil || bu.Scheme != "https" || bu.Host == "" || bu.User != nil {
			return DeepLink{}, fmt.Errorf("bundle url must be a valid https:// URL without userinfo")
		}
		if !isAllowedBundleHost(bu.Hostname()) {
			return DeepLink{}, fmt.Errorf("bundle url host %q is not permitted", bu.Hostname())
		}
	default:
		return DeepLink{}, fmt.Errorf("unsupported deep-link action %q", action)
	}
	return dl, nil
}
