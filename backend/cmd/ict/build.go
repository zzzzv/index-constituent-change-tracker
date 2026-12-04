package main

import (
	"flag"
	"log/slog"
	"path/filepath"

	"index-tracker/internal/dataset"
	"index-tracker/internal/events"
	"index-tracker/internal/model"
	"index-tracker/internal/source/hsi"
	"index-tracker/internal/store"
)

// runBuild 只用仓库里已有的 data/ 生成前端静态数据集，不访问网络。
// 供 CI 的 Pages 发布和本地预览使用：行情与事件由独立的 data 工作流更新。
func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	dataDir := fs.String("data", "data", "数据目录")
	outDir := fs.String("out", "frontend/public/data", "静态数据集输出目录")
	since := fs.String("since", "2020-06-01", "数据集起始日期")
	if err := fs.Parse(args); err != nil {
		return err
	}

	start, err := model.ParseDate(*since)
	if err != nil {
		return err
	}
	mgr := events.New(filepath.Join(*dataDir, "events"), filepath.Join(*dataDir, "cache", "events"), hsi.New())
	files, err := mgr.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		return err
	}

	manifest, err := dataset.Build(st, files, dataset.Options{
		Start:   start,
		OutDir:  *outDir,
		DataDir: *dataDir,
	})
	if err != nil {
		return err
	}
	slog.Info("数据集已生成",
		"out", *outDir, "asOf", manifest.AsOf, "indices", len(manifest.Indices),
		"warnings", len(manifest.Warnings))
	for _, w := range manifest.Warnings {
		slog.Warn(w)
	}
	return nil
}
