package catalogcache

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreSaveReloadAndFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.bbolt")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	meta := SnapshotMeta{
		SchemaVersion: 1,
		Revision:      5,
		ETag:          `"rev-5"`,
		GeneratedAt:   time.Now().UTC(),
		ExpiresAt:     time.Now().UTC().Add(time.Hour),
	}
	items := []CachedApp{
		{
			Slug:       "velotype",
			Name:       "Velotype",
			Tagline:    "Native Markdown editor",
			AppType:    "gui",
			Categories: []string{"markdown"},
			Targets:    []TargetEntry{{OS: "windows", Arch: "aarch64", SupportMode: "native"}},
		},
		{
			Slug:       "zed",
			Name:       "Zed",
			Tagline:    "Native code editor",
			AppType:    "gui",
			Categories: []string{"editors"},
			Targets:    []TargetEntry{{OS: "windows", Arch: "aarch64", SupportMode: "emulated"}},
		},
	}
	if err := st.SaveSnapshot(meta, items); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Refuse revision rollback.
	if err := st.SaveSnapshot(SnapshotMeta{Revision: 4}, items); err == nil {
		t.Fatal("expected rollback rejection")
	}

	// Native-only filter must exclude emulated entries.
	got := st.Filter(FilterQuery{OS: "windows", Arch: "aarch64", NativeOnly: true})
	if len(got) != 1 || got[0].Slug != "velotype" {
		t.Fatalf("expected only velotype for native windows/aarch64, got %+v", got)
	}

	// Re-open to verify persistence.
	_ = st.Close()
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	m, stale, err := st2.Meta()
	if err != nil || stale || m.Revision != 5 {
		t.Fatalf("unexpected reloaded meta: %+v stale=%v err=%v", m, stale, err)
	}
}
