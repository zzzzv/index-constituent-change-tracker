// Command ict 抓取恒生指数系列的历史调整与港股行情，生成静态数据集，
// 也可以作为纯静态文件服务器。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

var version = "dev"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var err error
	switch args[0] {
	case "update":
		err = runUpdate(ctx, args[1:])
	case "build":
		err = runBuild(args[1:])
	case "serve":
		err = runServe(ctx, args[1:])
	case "verify":
		err = runVerify(args[1:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return
	case "help", "-h", "--help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `index-constituent-change-tracker

用法:
  ict update  [--data data] [--out DIR] [--since 2020-06-01] [--full] [--limit N]
              [--skip-events] [--skip-quotes] [--skip-funds] [--events-only] [--concurrency 3] [--interval 350]
              [--source auto|eastmoney|tencent|xueqiu]
  ict build   [--data data] [--out frontend/public/data] [--since 2020-06-01]
  ict serve   [--addr 127.0.0.1:8090] [--web DIR] [--data data] [--dataset DIR] [--since 2020-06-01]
  ict verify  [--data data]`)
}
