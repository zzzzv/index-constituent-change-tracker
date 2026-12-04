package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"index-tracker/internal/dataset"
	"index-tracker/internal/events"
	"index-tracker/internal/model"
	"index-tracker/internal/source/hsi"
	"index-tracker/internal/store"
	"index-tracker/internal/web"
)

func runServe(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:8090", "监听地址")
	webDir := flags.String("web", "", "前端目录；留空使用可执行文件内嵌的页面")
	dataDir := flags.String("data", "data", "数据目录，启动时据此生成前端数据集")
	datasetDir := flags.String("dataset", "", "已生成的数据集目录；留空则在临时目录现场生成")
	since := flags.String("since", "2020-06-01", "数据集起始日期")
	if err := flags.Parse(args); err != nil {
		return err
	}
	start, err := model.ParseDate(*since)
	if err != nil {
		return err
	}

	handler, cleanup, err := newSiteHandler(*webDir, *datasetDir, *dataDir, start)
	if err != nil {
		return err
	}
	defer cleanup()

	server := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	slog.Info("静态站点已启动", "addr", *addr, "assets", handler.assetsLabel, "dataset", handler.datasetDir)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// siteHandler 把页面与数据集分开：页面可以来自磁盘或内嵌，/data/* 永远读磁盘目录。
type siteHandler struct {
	assets      fs.FS
	assetsLabel string
	datasetDir  string
}

func newSiteHandler(webDir, datasetDir, dataDir string, start model.Date) (*siteHandler, func(), error) {
	cleanup := func() {}

	h := &siteHandler{}
	if webDir == "" {
		sub, ok := web.Dist()
		if !ok {
			return nil, cleanup, errors.New("可执行文件里没有内嵌页面：请用 --web 指定前端目录，或先构建前端再打包")
		}
		h.assets = sub
		h.assetsLabel = "embedded"
	} else {
		abs, err := filepath.Abs(webDir)
		if err != nil {
			return nil, cleanup, err
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			return nil, cleanup, errors.New("前端目录不存在：" + abs + "，请先构建前端")
		}
		h.assets = os.DirFS(abs)
		h.assetsLabel = abs
	}

	if datasetDir != "" {
		abs, err := filepath.Abs(datasetDir)
		if err != nil {
			return nil, cleanup, err
		}
		h.datasetDir = abs
		return h, cleanup, nil
	}

	// 没有预生成目录时现场生成，避免在 data/ 下再放一套派生数据。
	tmp, err := os.MkdirTemp("", "ict-site-")
	if err != nil {
		return nil, cleanup, err
	}
	if err := renderDataset(dataDir, tmp, start); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, cleanup, err
	}
	h.datasetDir = tmp
	return h, func() { _ = os.RemoveAll(tmp) }, nil
}

// renderDataset 从 data/ 的行情与事件生成浏览器用的列式数据集。
func renderDataset(dataDir, outDir string, start model.Date) error {
	mgr := events.New(filepath.Join(dataDir, "events"), filepath.Join(dataDir, "cache", "events"), hsi.New())
	files, err := mgr.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(dataDir)
	if err != nil {
		return err
	}
	_, err = dataset.Build(st, files, dataset.Options{Start: start, OutDir: outDir, DataDir: dataDir})
	return err
}

func (h *siteHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		h.index(w)
		return
	}
	if rest, ok := strings.CutPrefix(name, "data/"); ok {
		h.serveDataset(w, r, rest)
		return
	}
	if info, err := fs.Stat(h.assets, name); err == nil && !info.IsDir() {
		h.serveAsset(w, r, name)
		return
	}
	// 页面走 hash 路由，未知路径一律回 index.html。
	h.index(w)
}

func (h *siteHandler) serveDataset(w http.ResponseWriter, r *http.Request, rel string) {
	if rel == "" {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(h.datasetDir, filepath.FromSlash(rel))
	if info, err := os.Stat(full); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, full)
}

func (h *siteHandler) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	data, err := fs.ReadFile(h.assets, name)
	if err != nil {
		h.index(w)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (h *siteHandler) index(w http.ResponseWriter) {
	raw, err := fs.ReadFile(h.assets, "index.html")
	if err != nil {
		http.Error(w, "index.html 不存在", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(raw)
}
