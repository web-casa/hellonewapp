package internal_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

type listedPkg struct {
	ImportPath string   `json:"ImportPath"`
	Deps       []string `json:"Deps"`
}

// TestNoServerDepsInPublicRepo guards the open-source client & SDK against
// accidentally importing server drivers or private modules.
func TestNoServerDepsInPublicRepo(t *testing.T) {
	forbidden := []string{
		"github.com/web-casa/openbin/internal/",
		"github.com/jackc/pgx",
		"github.com/valkey-io/valkey-go",
		"github.com/pressly/goose",
		"github.com/go-chi/chi",
		"modernc.org/sqlite",
	}

	targets := [][]string{
		{"list", "-json", "github.com/web-casa/openbin/pkg/openbinsdk/..."},
		{"list", "-json", "github.com/web-casa/openbin/desktop/cmd/openbin"},
		{"list", "-json", "github.com/web-casa/openbin/desktop/internal/catalogcache/..."},
		{"list", "-json", "github.com/web-casa/openbin/desktop/internal/downloader/..."},
		{"list", "-json", "github.com/web-casa/openbin/desktop/internal/installer/..."},
		{"list", "-tags=mygo_nowebview,mygo_noinspector", "-json", "github.com/web-casa/openbin/desktop/internal/ui/..."},
		{"list", "-tags=mygo_nowebview,mygo_noinspector", "-json", "github.com/web-casa/openbin/desktop/cmd/openbin-desktop"},
	}
	for _, args := range targets {
		cmd := exec.Command("go", args...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go %v failed: %v", args, err)
		}
		dec := json.NewDecoder(bytes.NewReader(out))
		for dec.More() {
			var p listedPkg
			if err := dec.Decode(&p); err != nil {
				t.Fatalf("decode go list json for %v: %v", args, err)
			}
			for _, dep := range p.Deps {
				for _, bad := range forbidden {
					if strings.HasPrefix(dep, bad) {
						t.Errorf("forbidden dependency: %s depends on %s", p.ImportPath, dep)
					}
				}
			}
		}
	}
}
