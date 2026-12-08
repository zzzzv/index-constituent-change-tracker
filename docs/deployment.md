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
data/                    源数据（不进 git，存在 R2 私有桶；本地运行或 CI 拉下来才有）
  events/<CODE>.json     解析后的调整事件
  quotes/history.msgpack 2020-06 起的行情面板，按代码与数据源分桶
  quotes/daily/YYYY-MM-DD.json  每日增量切片，每条带源名
  funds/registry.json    挂钩基金注册表
  meta.json              最近一次更新的时间与 asOf
  cache/                 下载的原始 PDF / XLSX / pdftotext 文本（用完即弃）
site-data/               ict build 的产物，传到 R2 公开桶后即丢弃（不入库）
docs/                    数据源、口径、部署说明
```

## 首次运行

`data/` 不在仓库里，全新克隆时是空的，有两条路拿到源数据：

```bash
# 从 R2 拉一份现成的源数据（推荐；需要 aws-cli 与 R2 的 Access Key）
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... AWS_DEFAULT_REGION=auto
aws s3 sync s3://ict-source/data/ data/ \
  --endpoint-url https://<ACCOUNT_ID>.r2.cloudflarestorage.com \
  --exclude "cache/*"
```

或者从站点数据集只补事件，再由官网抓行情（最少下载，适合先看页面）：

```bash
cd backend
go run ./cmd/ict update --data ../data --seed-url https://data.example.com/
# 也可以用环境变量 ICT_SEED_URL，省掉 --seed-url
```

站点数据集里带有 `events/<CODE>.json`（`ict build` 生成），本地缺哪个指数的事件文件就从
`<base>/events/<CODE>.json` 下载补齐，已有文件不会被覆盖；远端 404 视为尚未发布，跳过。
补完事件后照常走官网增量更新与行情抓取。

或者从零全量回补（约 5-10 分钟，会重新抓一遍行情与公告）：

```bash
# 1) 安装前端依赖
cd frontend && pnpm install --frozen-lockfile && cd ..

# 2) 全量回补行情 + 解析公告，写入 data/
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

线上（GitHub Pages）用 `VITE_DATA_BASE` 把数据基址指到 R2 公开桶的地址（`https://pub-<hash>.r2.dev/` 或自定义域名 `https://data.example.com/`），读的是 data 工作流推送的数据集；本地开发与 `ict serve` 不设置这个变量，仍走相对路径。想本地验证远端数据，可以 `VITE_DATA_BASE=... pnpm dev`。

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

## 数据托管（Cloudflare R2）

仓库里不存任何数据文件：源数据放在私有的 R2 桶，浏览器用的数据集放在公开的 R2 桶。两者都在同一个 Cloudflare 账户下，免费额度为 10 GB 存储 + 每月 100 万次 Class A / 1000 万次 Class B 操作，**出口流量免费**。本项目约 20 MB 源数据 + 3.5 MB 数据集，每天全量重写也远在额度内。

| 桶 | 内容 | 访问方式 |
| --- | --- | --- |
| `ict-source` | `data/` 整棵树（`events`/`quotes`/`funds`/`meta.json`），CI 每次拉下来、算完推回去 | 私有，只走 S3 API + API Token |
| `ict-site-data` | `ict build` 的产物，站点直接读取 | 公开，绑自定义域名 |

### Cloudflare 侧准备

1. 开通 R2（首次启用按 Cloudflare 要求可能要添加支付方式，免费额度内不计费）。
2. 建两个桶：`ict-source`（保持私有）、`ict-site-data`（开启公开访问）。
3. 给 `ict-site-data` 开启公开访问，有两种方式：
   - **先用 `r2.dev`（没有域名时够用）**：桶 → Settings → Public Development URL → Enable，得到一个 `https://pub-<hash>.r2.dev/`。注意它只面向非生产流量、有速率限制，也不支持缓存规则/WAF。
   - **自定义域名（推荐长期用）**：桶 → Settings → Custom Domains → Add，例如 `data.example.com`（域名需托管在同一 Cloudflare 账户），能配缓存规则、可达性也更可控。换成域名后只需要改 `DATA_BASE_URL` 再重跑一次 `pages`，代码不用动。
4. 给 `ict-site-data` 配 CORS（站点与数据不同源，浏览器要读 msgpack）：

   ```json
   [
     {
       "AllowedOrigins": ["https://zzzzv.github.io"],
       "AllowedMethods": ["GET"],
       "MaxAgeSeconds": 86400
     }
   ]
   ```

   `AllowedOrigins` 里按需加上自己的站点域名；公开数据也可以直接写 `*`。
5. 建 API Token：R2 → Manage R2 API Tokens → Object Read & Write，只授这两个桶，记下 Access Key ID / Secret Access Key。
6. 记下 S3 endpoint：`https://<ACCOUNT_ID>.r2.cloudflarestorage.com`。
7. （可选但推荐，仅在绑了自定义域名时可用）加一条 Cache Rule：把 `.msgpack` 也纳入边缘缓存。Cloudflare 默认只缓存 `.json` 这类扩展名，`.msgpack` 每次都会回源 R2——不加规则也能用，只是 Class B 操作和首字节更慢。Edge TTL 用"遵循源站"，因为对象上已经带了 `Cache-Control: max-age=300`。

### 仓库配置

| 类型 | 名称 | 值 |
| --- | --- | --- |
| Secret | `R2_ACCESS_KEY_ID` | API Token 的 Access Key ID |
| Secret | `R2_SECRET_ACCESS_KEY` | API Token 的 Secret Access Key |
| Variable | `R2_ENDPOINT` | `https://<ACCOUNT_ID>.r2.cloudflarestorage.com` |
| Variable | `R2_SOURCE_BUCKET` | `ict-source` |
| Variable | `R2_DATA_BUCKET` | `ict-site-data` |
| Variable | `DATA_BASE_URL` | `https://pub-<hash>.r2.dev/` 或自定义域名 `https://data.example.com/`（**结尾必须带 `/`**） |

### 首次迁移

1. 配好上面的 Secrets / Variables。
2. 手动运行一次 `data` 工作流：桶里还没有源数据时，它会用仓库里现有的 `data/` 当种子写进 `ict-source`，同时把数据集写进 `ict-site-data`。
3. 确认 `DATA_BASE_URL` 拼上 `manifest.json` 能打开（例如 `https://pub-<hash>.r2.dev/manifest.json`）、浏览器控制台无 CORS 报错。
4. 把 `data/` 从 git 索引里摘掉（本地文件保留）：

   ```bash
   git rm -r --cached data
   git commit -m "chore(data): 源数据迁出仓库"
   ```

   现在 `.gitignore` 里已经有 `data/`，之后 `data/` 只存在于 R2 与本地工作区。
5. 删掉旧的 `data-dist` 分支：`git push origin --delete data-dist`。

## GitHub Pages

页面发布与数据更新拆成两个工作流：数据在 R2 里，页面只在代码变更时重建。

### `data.yml`：更新数据并发布数据集

- 触发：工作日 UTC 09:40（香港 17:40）定时、手动 `workflow_dispatch`。
- 权限：`contents: read`（不再写仓库，凭证走 R2 的 Secrets/Variables）。
- 步骤：检查 R2 配置 → Go + poppler → 后端测试 → 从 `ict-source` 拉源数据 → `ict update` → `ict verify` → 回写源数据 → `ict build --out site-data` → 同步到 `ict-site-data`。
- 回写源数据与重建数据集都只在 `ict update` 成功时执行：失败的那次直接丢弃，桶里始终是"上一次完整成功"的状态，不会把半截数据带进下一次增量。
- 同步都用 `aws s3 sync --delete`：源数据侧删除已消失的事件文件，数据集侧删除已下线的指数文件。
- `--exclude "cache/*"` 保证原始 PDF/XLSX 缓存不进桶（CI 里本来用完即弃）。

### `pages.yml`：只发布页面

- 触发：push 到 `main`（前端代码变更）、手动 `workflow_dispatch`。
- 权限：`contents: read`、`pages: write`、`id-token: write`。
- 步骤：检查 `DATA_BASE_URL` → pnpm → `pnpm test` → `pnpm build`（注入 `VITE_DATA_BASE` 指向 R2 自定义域名）→ `upload-pages-artifact` → `deploy-pages`。
- 不执行 `ict build`，页面产物里也不含数据集：数据每天变化时只更新 R2，不需要重新构建或部署站点。
- 数据与页面完全解耦，data 工作流不会触发 pages；新数据上线只需确认 R2 里的对象已更新（Cloudflare 边缘缓存 5 分钟）。

仓库 Settings → Pages → Source 选择 **GitHub Actions**。线上地址：<https://zzzzv.github.io/index-constituent-change-tracker/>。

页面使用 hash 路由（`/#/index/HSI`），所以刷新与子路径部署都不需要服务器 rewrite 规则。

## 下载版（GitHub Releases）

`release.yml` 在推送 `v*` tag（或手动指定 tag）时运行，只产出一个资产：`ict.exe`。

1. `pnpm build` 构建前端（不带数据）；
2. 把 `frontend/dist` 复制到 `backend/internal/web/dist`，编译时通过 `go:embed` 打进二进制；
3. 交叉编译 `GOOS=windows GOARCH=amd64`，用 `-ldflags -X main.version=<tag>` 写入版本。

用户拿到的是一个自包含的 exe：页面来自内嵌资源，数据由 `ict.exe update` 抓取到 `data/`，`ict.exe serve` 时现场把 `/data/*` 所需的文件生成到临时目录。

## 数据存放策略

- 源数据只存在 R2 私有桶 `ict-source/data/`，`main` 里没有 `data/`。
- 每次 `update` 成功后整体同步回桶，`--delete` 同步删除：桶内始终等于"上一次完整成功的抓取结果"。
- `ict update` 失败时不回写，下一次 CI 从桶里拉到的是干净状态，不会接着半截数据做增量。
- 全量回补写 `data/quotes/history.msgpack`（约 19 MB），日常 `update` 只新增 `data/quotes/daily/YYYY-MM-DD.json`（十几到几十 KB）；同步是增量的，只是 `history.msgpack` 变了才会重传。
- 新增/修改的公告事件写 `data/events/`；原始 PDF/XLSX 只在 `data/cache/events/` 缓存，用完即弃，不传桶。
- 挂钩基金注册表 `data/funds/registry.json` 只在内容变化时重写（基金概况 30 天轮换、港股产品变动）。
- 如果某个代码在下次运行时才抓取成功，`update` 会检测到新代码并重写 `history.msgpack`，保证面板完整。
- 补历史（首次用某个源、或换源后回补）时写入的日期早于 `HistoryMax`，`update` 会自动改走重写 `history.msgpack`，不会因为只写切片而丢数据。
- 旧的单序列数据会读成 `legacy` 桶；等某个真实源把同样长（或更长）的历史补齐后，`legacy` 在下次重写时自动丢弃。所以升级后的第一次 `update` 会为每个代码回补所选源的全量历史（约 5-10 分钟），之后恢复每日增量。
- 代价：`data/events/*.json` 不再有 git diff 可查。需要留档就自己定期备份桶里的内容（`aws s3 sync s3://ict-source/data/events/ ./backup/events/`）。
- 公开桶里的 `events/<CODE>.json` 是 `ict build` 从 `data/events/` 复制的只读副本，供站点与「首次运行」的种子下载使用；**不要只传到公开桶**，下次 `data.yml` 的 `--delete` 同步会按源数据重建。需要长期生效就把 JSON 放进私有桶 `ict-source/data/events/`（或本地 `data/events/` 后跑一次 data 工作流）。
- 手动补历史事件的流程：把 `931573.json` / `931637.json` 放到 `data/events/`（本地）或 `s3://ict-source/data/events/`（直接上桶）→ 跑 `ict verify` → `ict build` 重新发布 `events/*.json`。

## 排错

| 现象 | 处理 |
| --- | --- |
| `没有行情数据，先运行 update` | 先执行全量回补，或从 R2 拉一份源数据到 `data/` |
| `pdftotext: command not found` | 安装 poppler-utils；`update --skip-events` 可跳过公告解析 |
| 行情大量 `EOF` | 多为代理/限流；稍后重跑，已成功代码会跳过；客户端对 HSI/HSCEI/HSTECH 与个股会自动降级到腾讯/雪球；HSIII/HSHCI 只支持东财与雪球 |
| 页面白屏、数据 404 | 确认 `ict build` 成功（`data/` 里的行情与事件完整），或 `serve` 加 `--dataset` 指向一个已生成目录 |
| data 工作流报“缺少仓库变量 / Secret” | 按“仓库配置”那张表把 6 项补齐；`R2_ENDPOINT` 形如 `https://<ACCOUNT_ID>.r2.cloudflarestorage.com` |
| 线上数据 404 | 确认公开桶里有 `manifest.json`、`DATA_BASE_URL` 指向自定义域名且结尾带 `/`；`R2_DATA_BUCKET` 写错时数据集会传到别处 |
| 线上数据能打开但页面报 CORS | 公开桶要配 CORS 策略，`AllowedOrigins` 含站点域名；改完策略后 purge 一次该域名缓存 |
| 数据在 Cloudflare 边缘最多晚 5 分钟 | 这是 `Cache-Control: max-age=300` 的效果；浏览器端 `fetch` 带 `no-cache`，只是多一次 304 校验 |
| Pages 子路径 404 | 检查构建是否用了 `base: './'`，以及数据是否通过 `document.baseURI` 解析 |

## 版本与缓存

`ict version` 输出编译时的 `version` 变量（默认 `dev`）。GitHub Actions 可用 `-ldflags "-X main.version=<sha>"` 注入。静态资源带 hash，数据文件通过 `no-cache` + 每次构建覆盖来更新。
