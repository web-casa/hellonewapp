package openbinsdk

import (
	"fmt"
	"net/url"
	"strings"
)

// DeepLink represents a parsed hellonewapp:// or legacy openbin:// URI.
type DeepLink struct {
	Scheme  string
	Action  string // install | app | bundle
	Slug    string
	OS      string
	Arch    string
	AssetID string
	URL     string
}

// ParseDeepLink parses both hellonewapp:// and legacy openbin:// deep links.
func ParseDeepLink(raw string) (DeepLink, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return DeepLink{}, fmt.Errorf("parse deep link: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "hellonewapp" && scheme != "openbin" {
		return DeepLink{}, fmt.Errorf("unsupported deep-link scheme %q (want hellonewapp or openbin)", u.Scheme)
	}
	action := strings.ToLower(u.Host)
	q := u.Query()
	dl := DeepLink{
		Scheme:  scheme,
		Action:  action,
		Slug:    strings.Trim(u.Path, "/"),
		OS:      q.Get("os"),
		Arch:    q.Get("arch"),
		AssetID: q.Get("asset_id"),
		URL:     q.Get("url"),
	}
	switch action {
	case "install", "app":
		if dl.Slug == "" || !bundleSlugRe.MatchString(dl.Slug) {
			return DeepLink{}, fmt.Errorf("invalid slug %q in %s://%s link", dl.Slug, scheme, action)
		}
	case "bundle":
		if dl.URL == "" {
			return DeepLink{}, fmt.Errorf("bundle deep link requires url query parameter")
		}
		bu, err := url.Parse(dl.URL)
		if err != nil || bu.Scheme != "https" || bu.Host == "" {
			return DeepLink{}, fmt.Errorf("bundle url must be a valid https:// URL")
		}
	default:
		return DeepLink{}, fmt.Errorf("unsupported deep-link action %q", action)
	}
	return dl, nil
}
