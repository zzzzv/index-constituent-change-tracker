// Package web 内嵌前端构建产物，供下载版 ict.exe 单文件直接起站。
//
// dist 目录由构建过程复制（前端 pnpm build 之后），不进仓库；
// 未复制时 dist 里只有占位文件，Dist 返回 false，serve 会提示改用 --web。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// Dist 返回内嵌的前端目录；没有 index.html 时返回 false。
func Dist() (fs.FS, bool) {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
