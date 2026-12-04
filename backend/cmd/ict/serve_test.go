package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSiteHandlerServesAssetsAndDataset(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "index"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"manifest.json":     `{"schema":1}`,
		"index/HSI.msgpack": "msgpack",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	h := &siteHandler{
		assets: fstest.MapFS{
			"index.html":    &fstest.MapFile{Data: []byte("<html>ok</html>")},
			"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
		},
		assetsLabel: "test",
		datasetDir:  dir,
	}

	cases := []struct {
		url   string
		code  int
		body  string
		cache string
	}{
		{"/", http.StatusOK, "<html>ok</html>", "no-cache"},
		{"/index/HSI", http.StatusOK, "<html>ok</html>", "no-cache"},
		{"/assets/app.js", http.StatusOK, "console.log(1)", "public, max-age=31536000, immutable"},
		{"/data/manifest.json", http.StatusOK, `{"schema":1}`, "no-cache"},
		{"/data/index/HSI.msgpack", http.StatusOK, "msgpack", "no-cache"},
		{"/data/missing.json", http.StatusNotFound, "", ""},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.url, nil))
		if rec.Code != c.code {
			t.Fatalf("%s 状态码 = %d, 期望 %d", c.url, rec.Code, c.code)
		}
		if c.body != "" && !strings.Contains(rec.Body.String(), c.body) {
			t.Fatalf("%s 响应体 = %q, 期望包含 %q", c.url, rec.Body.String(), c.body)
		}
		if c.cache != "" && rec.Header().Get("Cache-Control") != c.cache {
			t.Fatalf("%s Cache-Control = %q, 期望 %q", c.url, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
}

func TestSiteHandlerDoesNotEscapeDatasetDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &siteHandler{
		assets:     fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")}},
		datasetDir: dir,
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/data/../../etc/passwd", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html>ok</html>") {
		t.Fatalf("越界路径应回退到 index.html，得到 %d %q", rec.Code, rec.Body.String())
	}
}
