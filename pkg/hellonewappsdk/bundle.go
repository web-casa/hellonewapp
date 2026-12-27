package hellonewappsdk

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const BundleSchemaVersion = 1

var bundleSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)
var bundleArchRe = regexp.MustCompile(`^[a-z0-9_]{2,24}$`)

type BundleTargetHint struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

type BundleApp struct {
	Slug string `json:"slug"`
	Name string `json:"name,omitempty"`
}

// Bundle matches schema/bundle.schema.json for portable HelloNewAPP stack exports.
type Bundle struct {
	SchemaVersion int               `json:"schema_version"`
	Name          string            `json:"name"`
	CreatedAt     time.Time         `json:"created_at"`
	Source        string            `json:"source,omitempty"`
	TargetHint    *BundleTargetHint `json:"target_hint,omitempty"`
	Apps          []BundleApp       `json:"apps"`
}

// ParseBundle decodes and validates a hellonewapp-bundle.json document (capped at 512 KiB).
func ParseBundle(r io.Reader) (Bundle, error) {
	data, err := io.ReadAll(io.LimitReader(r, 512<<10+1))
	if err != nil {
		return Bundle{}, fmt.Errorf("read bundle: %w", err)
	}
	if len(data) > 512<<10 {
		return Bundle{}, fmt.Errorf("bundle exceeds 512 KiB limit")
	}
	var b Bundle
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return Bundle{}, fmt.Errorf("decode bundle: %w", err)
	}
	if err := b.Validate(); err != nil {
		return Bundle{}, err
	}
	return b, nil
}

// Validate checks schema version, bounds, target hint, and deduplicates invalid slugs.
func (b Bundle) Validate() error {
	if b.SchemaVersion != BundleSchemaVersion {
		return fmt.Errorf("unsupported bundle schema_version %d (want %d)", b.SchemaVersion, BundleSchemaVersion)
	}
	name := strings.TrimSpace(b.Name)
	if name == "" || len([]rune(name)) > 120 {
		return fmt.Errorf("bundle name must be 1..120 characters")
	}
	if b.CreatedAt.IsZero() {
		return fmt.Errorf("bundle created_at is required")
	}
	if len([]rune(b.Source)) > 200 {
		return fmt.Errorf("bundle source exceeds 200 characters")
	}
	if b.TargetHint != nil {
		switch b.TargetHint.OS {
		case "windows", "macos", "linux":
		default:
			return fmt.Errorf("invalid target_hint.os %q", b.TargetHint.OS)
		}
		if !bundleArchRe.MatchString(b.TargetHint.Arch) {
			return fmt.Errorf("invalid target_hint.arch %q", b.TargetHint.Arch)
		}
	}
	if len(b.Apps) == 0 || len(b.Apps) > 50 {
		return fmt.Errorf("bundle apps must contain 1..50 entries, got %d", len(b.Apps))
	}
	seen := make(map[string]bool, len(b.Apps))
	for i, a := range b.Apps {
		if !bundleSlugRe.MatchString(a.Slug) {
			return fmt.Errorf("bundle apps[%d].slug %q is invalid", i, a.Slug)
		}
		if seen[a.Slug] {
			return fmt.Errorf("bundle contains duplicate slug %q", a.Slug)
		}
		seen[a.Slug] = true
		if len([]rune(a.Name)) > 120 {
			return fmt.Errorf("bundle apps[%d].name exceeds 120 characters", i)
		}
	}
	return nil
}
