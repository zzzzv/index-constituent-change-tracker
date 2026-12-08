package events

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"index-tracker/internal/model"
)

func seedPayload(code string) []byte {
	raw, _ := json.Marshal(model.EventsFile{
		Code: code,
		Events: []model.Event{{
			ID:            fmt.Sprintf("%s-20261214-semi-annual", code),
			IndexCode:     code,
			Kind:          model.KindSemiAnnual,
			EffectiveDate: 20261214,
			Added:         []model.Member{{Code: "01797", Name: "东方甄选"}},
			Removed:       []model.Member{{Code: "00285", Name: "比亚迪电子"}},
			Source:        "https://www.csindex.com.cn/",
		}},
	})
	return raw
}

func newSeedManager(t *testing.T) *Manager {
	t.Helper()
	return New(t.TempDir(), t.TempDir(), nil)
}

func TestSeedRemoteFillsMissingFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/events/"), ".json")
		if code == r.URL.Path {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(seedPayload(code))
	}))
	defer srv.Close()

	mgr := newSeedManager(t)
	seeded, problems := mgr.SeedRemote(context.Background(), srv.URL)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if len(seeded) != len(model.Indices) {
		t.Fatalf("seeded = %v, want all %d indices", seeded, len(model.Indices))
	}
	files, err := mgr.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file, ok := files["931573"]; !ok || len(file.Events) != 1 {
		t.Fatalf("931573 events = %+v", file)
	}
}

func TestSeedRemoteKeepsExistingFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{`))
	}))
	defer srv.Close()

	mgr := newSeedManager(t)
	local := model.EventsFile{
		Code: "931573",
		Events: []model.Event{{
			ID:            "931573-20260615-semi-annual",
			IndexCode:     "931573",
			Kind:          model.KindSemiAnnual,
			EffectiveDate: 20260615,
		}},
	}
	if err := mgr.Save(map[string]*model.EventsFile{"931573": &local}); err != nil {
		t.Fatal(err)
	}

	seeded, _ := mgr.SeedRemote(context.Background(), srv.URL)
	for _, code := range seeded {
		if code == "931573" {
			t.Fatal("existing file must not be overwritten")
		}
	}
	raw, err := os.ReadFile(filepath.Join(mgr.Dir, "931573.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got model.EventsFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 1 || got.Events[0].EffectiveDate != 20260615 {
		t.Fatalf("local file changed: %+v", got)
	}
}

func TestSeedRemoteRejectsMismatchedCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(seedPayload("999999"))
	}))
	defer srv.Close()

	mgr := newSeedManager(t)
	seeded, problems := mgr.SeedRemote(context.Background(), srv.URL)
	if len(seeded) != 0 {
		t.Fatalf("seeded = %v, want none", seeded)
	}
	if len(problems) != len(model.Indices) {
		t.Fatalf("problems = %v, want one per index", problems)
	}
	if _, err := os.Stat(filepath.Join(mgr.Dir, "931573.json")); !os.IsNotExist(err) {
		t.Fatalf("mismatched file must not be written, stat err = %v", err)
	}
}

func TestSeedRemoteMissingFileIsSkipped(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	mgr := newSeedManager(t)
	seeded, problems := mgr.SeedRemote(context.Background(), srv.URL)
	if len(seeded) != 0 || len(problems) != 0 {
		t.Fatalf("seeded = %v, problems = %v, want both empty", seeded, problems)
	}
}

func TestSeedRemoteEmptyBaseDoesNothing(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()

	mgr := newSeedManager(t)
	seeded, problems := mgr.SeedRemote(context.Background(), "  ")
	if called || len(seeded) != 0 || len(problems) != 0 {
		t.Fatalf("called=%v seeded=%v problems=%v", called, seeded, problems)
	}
}

func TestValidateSeedRejectsUnknownKind(t *testing.T) {
	file := model.EventsFile{
		Code: "931573",
		Events: []model.Event{{
			ID:            "931573-20261214-mystery",
			IndexCode:     "931573",
			Kind:          "mystery",
			EffectiveDate: 20261214,
		}},
	}
	if err := validateSeed(&file, "931573"); err == nil {
		t.Fatal("unknown kind should be rejected")
	}
}
