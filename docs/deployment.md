# 部署与源码运行

用源码跑（而不是下载 `ict.exe`）时的完整流程，以及 Pages / Release 两个发布链路。

## 环境依赖

Go 1.26+、Node 24、pnpm 10（CI 与本地保持一致），以及 `pdftotext`（poppler-utils，用于解析恒生公告 PDF）。

## 目录结构

```
backend/                 Go：update / build / verify / serve
  cmd/ict/               命令行入口
  internal/source/       行情（东方财富 / 腾讯 / 雪球）、恒生公告（PDF/XLSX）解析
  internal/store/        data/quotes 下的 history.msgpack + 每日增量切片
  internal/funds/        挂钩基金注册表（天天基金 / etnet）
  internal/dataset/      日历对齐、拆股修正、列式 MessagePack、manifest、funds.json
  internal/events/       事件发现、合并、审计文件
  internal/web/          内嵌前端产物（下载版单文件 exe）
frontend/                Vue 3 + Vite + Tailwind + ECharts
  src/data/              msgpack 解码与加载
  src/lib/               冻结指数成份、成分表现、格式化（纯函数）
  src/views/             概览 / 指数分析 / 口径说明
data/
  events/<CODE>.json     解析后的调整事件（提交，可审计）
  quotes/history.msgpack 2020-06 起的行情面板，按代码与数据源分桶（提交）
  quotes/daily/YYYY-MM-DD.json  每日增量切片，每条带源名（提交）
  funds/registry.json    挂钩基金注册表（提交）
  meta.json              最近一次更新的时间与 asOf（提交）
  cache/                 下载的原始 PDF / XLSX / pdftotext 文本（不入库）
site-data/               ict build 的产物，推送到 data-dist 分支后即丢弃（不入库）
docs/                    数据源、口径、部署说明
```

## 首次运行

```bash
# 1) 安装前端依赖
cd frontend && pnpm install --frozen-lockfile && cd ..

# 2) 全量回补行情 + 解析公告，写入 data/（约 5-10 分钟）
cd backend
go run ./cmd/ict update --data ../data --full --since 2020-06-01
cd ..

# 3) 校验事件
cd backend && go run ./cmd/ict verify --data ../data && cd ..

# 4) 用仓库数据生成前端数据集，再构建前端
cd backend && go run ./cmd/ict build --data ../data --out ../frontend/public/data && cd ..
cd frontend && pnpm build && cd ..

# 5) 本地起站
cd backend && go run ./cmd/ict serve --web ../frontend/dist --data ../data --addr 127.0.0.1:8090
```

打开 <http://127.0.0.1:8090>。`serve` 不指定 `--dataset` 时会在临时目录现场生成数据集，因此 `data/` 下只有一套源数据。装了 [Task](https://taskfile.dev/) 的话，对应 `task backfill`、`task verify`、`task build`、`task serve`。需要局域网内其他设备访问时，把监听地址改成 `0.0.0.0`：`task serve ADDR=0.0.0.0:8090`。

## 前端开发（热更新）

```bash
# 数据集（写 frontend/public/data）
cd backend && go run ./cmd/ict build --data ../data --out ../frontend/public/data && cd ..
cd frontend
pnpm dev        # http://127.0.0.1:5173
```

`vite.config.ts` 使用 `base: './'`，页面默认通过 `new URL('data/...', document.baseURI)` 取数据。Vite 把 `frontend/public/data` 当作 `public/` 提供 `/data/*`，不需要后端 API；`data/` 下只保留源数据（事件、行情、meta），没有第二套派生数据。数据变了要重新跑一次 `ict build`。

线上（GitHub Pages）用 `VITE_DATA_BASE` 把数据基址指到 `https://raw.githubusercontent.com/<owner>/<repo>/data-dist/`，读的是 data 工作流推送的数据集分支；本地开发与 `ict serve` 不设置这个变量，仍走相对路径。想本地验证远端数据，可以 `VITE_DATA_BASE=... pnpm dev`。

## 更新数据

```bash
cd backend && go run ./cmd/ict update
```

`update` 每次都会：

1. 拉取恒生媒体中心公告清单，解析新增的旗舰 PDF 与主题 XLSX，写回 `data/events/`；
2. 对所有历史成分股与 5 个指数补尾部行情，把新日期的增量写到 `data/quotes/daily/`；
3. 增量刷新 `data/funds/registry.json`（新基金、到期概况、港股 ETF）；
4. 刷新 `data/meta.json` 的时间与 asOf。

`update` 默认只维护数据；需要同时产出前端数据集时加 `--out ../frontend/public/data`（在 `backend/` 下运行时）。
`--skip-funds` 可跳过第 3 步（例如只想补行情时）。

原始公告 PDF / XLSX 与 pdftotext 文本缓存在 `data/cache/events/`，不随仓库提交。

只想更新事件、不碰行情时用 `--events-only`，它不会抓行情。`update` 启动时先用最近 20 天的 HSI 日线探测各行情源，可用的源按 东财 → 腾讯 → 雪球 顺序备用（`--source eastmoney|tencent|xueqiu` 可强制单个源）。每只股票优先用上次成功的源续抓，换源时新源会自己补一段完整历史——不同源的后复权基准不同，绝不会写进同一条序列。东财被限流或 WAF 拦截时，`--interval 800` 可以放慢请求；已存在的代码会从最后日期续抓，重跑即可补齐失败的代码。

## 构建与本地起站

```bash
cd frontend && pnpm build && cd ..
cd backend && go run ./cmd/ict serve --web ../frontend/dist --data ../data --addr 127.0.0.1:8090
```

`serve` 只做三件事：静态文件、SPA 回退、缓存头。`assets/` 为一年 immutable，`index.html` 与 `data/` 为 `no-cache`；请求不存在的 `data/*` 返回 404，避免把 HTML 当成数据返回。

`--web` 留空时使用编译进二进制的内嵌页面；`--dataset` 留空时在临时目录用 `--data` 指向的源数据现场生成，退出即清理，因此不需要预生成目录。Vite 自己不碰数据：`dist/data` 只是 `public/` 的拷贝（来自 `ict build`），而 `serve` 的 `/data/*` 始终读数据集目录。

## GitHub Pages

页面发布与数据更新拆成两个工作流：数据走 `data-dist` 分支，页面只在代码变更时重建。

### `data.yml`：更新数据并发布数据集分支

- 触发：工作日 UTC 09:40（香港 17:40）定时、手动 `workflow_dispatch`。
- 权限：`contents: write`。
- 步骤：Go + poppler → 后端测试 → `ict update` → `ict verify` → 提交 `data/events`、`data/quotes`、`data/funds`、`data/meta.json` → `ict build --out site-data` → 把 `site-data/` 以单次提交 force-push 到 `data-dist` 分支。
- `ict update` 与 `ict verify` 都是 `continue-on-error`，抓取失败时仍提交已完成的部分；没有 diff 时不产生提交。数据集只在 `ict update` 成功时重建，否则保留上一版。
- `data-dist` 分支每次只保留一个提交，靠 force-push 覆盖，避免每天的 3-4 MB 数据集把仓库历史撑大；它不参与任何构建，只作为 raw 文件的容器。

### `pages.yml`：只发布页面

- 触发：push 到 `main`（前端代码变更）、手动 `workflow_dispatch`。
- 权限：`contents: read`、`pages: write`、`id-token: write`。
- 步骤：pnpm → `pnpm test` → `pnpm build`（注入 `VITE_DATA_BASE` 指向本仓库 `data-dist` 分支的 raw 地址）→ `upload-pages-artifact` → `deploy-pages`。
- 不再执行 `ict build`，页面产物里也不含数据集：数据每天变化时只更新 `data-dist` 分支，不需要重新构建或部署站点。
- 注意 data 工作流用 `GITHUB_TOKEN` 推送，不会触发 `pages`，这正好符合"数据不重建页面"；要让新数据上线，只需确认 `data-dist` 分支已更新（raw 有约 5 分钟 CDN 缓存）。

仓库 Settings → Pages → Source 选择 **GitHub Actions**。线上地址：<https://zzzzv.github.io/index-constituent-change-tracker/>。

页面使用 hash 路由（`/#/index/HSI`），所以刷新与子路径部署都不需要服务器 rewrite 规则。

## 下载版（GitHub Releases）

`release.yml` 在推送 `v*` tag（或手动指定 tag）时运行，只产出一个资产：`ict.exe`。

1. `pnpm build` 构建前端（不带数据）；
2. 把 `frontend/dist` 复制到 `backend/internal/web/dist`，编译时通过 `go:embed` 打进二进制；
3. 交叉编译 `GOOS=windows GOARCH=amd64`，用 `-ldflags -X main.version=<tag>` 写入版本。

用户拿到的是一个自包含的 exe：页面来自内嵌资源，数据由 `ict.exe update` 抓取到 `data/`，`ict.exe serve` 时现场把 `/data/*` 所需的文件生成到临时目录。

## 数据提交策略

- 全量回补写 `data/quotes/history.msgpack`（约数 MB），一次性提交。
- 日常 `update` 只新增 `data/quotes/daily/YYYY-MM-DD.json`（十几到几十 KB），避免每天重写大文件。
- 新增/修改的公告事件写 `data/events/`；原始 PDF/XLSX 只在本地 `data/cache/events/` 缓存，**不入库**，data 工作流也不会提交它。
- 挂钩基金注册表 `data/funds/registry.json` 只在内容变化时重写（基金概况 30 天轮换、港股产品变动），日常不会每天产生 diff。
- 如果某个代码在下次运行时才抓取成功，`update` 会检测到新代码并重写 `history.msgpack`，保证面板完整。
- 补历史（首次用某个源、或换源后回补）时写入的日期早于 `HistoryMax`，`update` 会自动改走重写 `history.msgpack`，不会因为只写切片而丢数据。
- 旧的单序列数据会读成 `legacy` 桶；等某个真实源把同样长（或更长）的历史补齐后，`legacy` 在下次重写时自动丢弃。所以升级后的第一次 `update` 会为每个代码回补所选源的全量历史（约 5-10 分钟），之后恢复每日增量。
- 浏览器用的数据集不进 `main`：它被推到 `data-dist` 分支（每次一个提交、force-push 覆盖），站点按 raw 地址读取，`main` 的历史不会因为每日数据集而膨胀。

## 排错

| 现象 | 处理 |
| --- | --- |
| `没有行情数据，先运行 update` | 先执行全量回补，或检查 `data/quotes/history.msgpack` 是否存在 |
| `pdftotext: command not found` | 安装 poppler-utils；`update --skip-events` 可跳过公告解析 |
| 行情大量 `EOF` | 多为代理/限流；稍后重跑，已成功代码会跳过；客户端对 HSI/HSCEI/HSTECH 与个股会自动降级到腾讯/雪球；HSIII/HSHCI 只支持东财与雪球 |
| 页面白屏、数据 404 | 确认 `ict build` 成功（`data/` 里的行情与事件完整），或 `serve` 加 `--dataset` 指向一个已生成目录 |
| 线上数据 404 | 检查 `data-dist` 分支是否存在、`manifest.json` 是否在分支根目录；首次部署前先手动跑一次 data 工作流 |
| 线上数据延迟或加载失败 | raw.githubusercontent 有约 5 分钟 CDN 缓存；国内网络对 raw 域名不稳定时会直接请求失败，`ict.exe serve` 的本地版不受影响 |
| Pages 子路径 404 | 检查构建是否用了 `base: './'`，以及数据是否通过 `document.baseURI` 解析 |

## 版本与缓存

`ict version` 输出编译时的 `version` 变量（默认 `dev`）。GitHub Actions 可用 `-ldflags "-X main.version=<sha>"` 注入。静态资源带 hash，数据文件通过 `no-cache` + 每次构建覆盖来更新。
