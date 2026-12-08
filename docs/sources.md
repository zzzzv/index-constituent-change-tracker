# 数据源

## 1. 东方财富 K 线

`GET https://push2his.eastmoney.com/api/qt/stock/kline/get`

| 参数 | 值 | 说明 |
| --- | --- | --- |
| `secid` | `100.HSI` / `100.HSCEI` / `124.HSTECH` / `124.HSIII` / `124.HSHCI` | 指数；个股为 `116.<5 位代码>` |
| `klt` | `101` | 日线 |
| `fqt` | `0` 不复权 / `2` 后复权 | 个股两条序列都要 |
| `beg` / `end` | `yyyymmdd` | `end` 取当天或 `20500101` |
| `lmt` | `10000` | 单次上限足够 |
| `ut` | `f057cbcbce2a86e2866ab8877db1d059` | 网页端公开常量 |
| `fields1` | `f1,f2,f3,f4,f5,f6` | 元数据 |
| `fields2` | `f51,f52,f53,...` | 日期、开、收、高、低、量、额；代码只取 `f51` 日期与 `f53` 收盘 |

返回 `data.klines` 是逗号分隔字符串数组；`data` 为 `null` 表示该区间无数据（停牌、退市或代码不存在），按空结果处理。

指数 secid 的市场编号来自东财列表接口（`fs=m:124,m:125,m:305`）：HSI/HSCEI 用 `100`，HSTECH/HSIII/HSHCI 用 `124`。个股统一 `116`。

### 限速与重试

`internal/ratelimit` 按主机串行放行，最小间隔：

- `push2his.eastmoney.com`：350 ms，±25% 抖动；
- 其他主机：400 ms。

客户端最多同时打开 3 个连接；收到 429/403 时冷却 60 秒，并对单次请求做 4 次指数退避重试（1s、2s、4s、8s）。实际运行中约 1.4 秒/代码（原始 + 复权两次请求）。

### 已知现象

- 部分退市代码会直接断开连接（`EOF`），客户端记为抓取失败并继续；下次 `update` 会重试，已成功的代码不会重抓。
- 本地若使用 HTTP 代理，长时间批量请求可能触发代理侧的连接问题；失败后重跑即可。
- 接口为公开非官方接口，参数可能变化；耦合点都在 `internal/source/` 下的 `eastmoney` / `tencent` / `xueqiu` 三个包。

## 1b. 腾讯行情（后备）

`update` 启动时会用最近 20 天的 HSI 日线探测各源，可用的源按 东财 → 腾讯 → 雪球 → 中证官网 顺序保留（`--source` 可强制指定单个源）；某个源对同一代码请求失败时顺延到下一个源：

- 原始日线：`GET https://web.ifzq.gtimg.cn/appstock/app/fqkline/get?param=hk09988,day,2020-06-01,2026-12-04,1000,`
- 后复权日线：`.../hkfqkline/get?param=hk09988,day,...,1000,hfq`，返回键为 `hfqday`
- 指数：`hkHSI`、`hkHSCEI`、`hkHSTECH`；腾讯不提供 `HSIII`/`HSHCI`
- 单页最多约 1000 根，客户端以 `end = 首页最早日期 - 1` 向前翻页，最多 8 页
- 名称从 `data.<symbol>.qt.<symbol>[1]` 取；代码在 `series.source` 里记为 `tencent`

## 1c. 雪球行情（第二后备）

东财、腾讯的接口都可能被 WAF 拦截（表现为连接级 `EOF` 或返回 501 反爬页），此时用雪球：

1. 先 `GET https://xueqiu.com/`（跟随跳转）拿到 `xq_a_token` 等 cookie，再带 cookie 请求接口；token 失效时返回 `error_code=400016`，客户端会重新取一次 cookie 后重试。
2. 日线：`GET https://stock.xueqiu.com/v5/stock/chart/kline.json?symbol=<SYM>&begin=<ms>&period=day&type=<normal|after>&count=-1200&indicator=kline`
   - `symbol`：个股用 5 位代码（`00700`），指数用 `HK` + 代码（`HKHSI`、`HKHSCEI`、`HKHSTECH`、`HKHSIII`、`HKHSHCI`），5 个指数都支持。
   - `type`：`normal` 不复权，`after` 后复权；没有前复权需求，不用 `before`。
   - `begin` 是**排他上界**（毫秒时间戳），负 `count` 表示从该时刻往前取；单页最多约 1200 根，客户端以“本页最早日期”为新上界向前翻页。
   - 时间戳是香港时间零点，客户端统一按 `Asia/Hong Kong` 换算成 `yyyymmdd`。
3. 名称：`GET https://stock.xueqiu.com/v5/stock/quote.json?symbol=<SYM>&extend=detail` 的 `data.quote.name`；只在代码还没有名称时调用一次。
4. 代码在 `series.source` 里记为 `xueqiu`。雪球接口按 cookie 限流，默认 350 ms 间隔、单连接；收到 429/403 冷却 60 秒。

## 1d. 中证指数官网（中证系列）

`GET https://www.csindex.com.cn/csindex-home/perf/index-perf?indexCode=931637&startDate=20200601&endDate=20261207`

- `data` 是按日期升序的数组，取 `tradeDate`（`yyyymmdd`）与 `close` 两项；`data` 为空表示区间内没有行情。
- 只服务 `中证指数系列`（`931573` / `931637`），走 `internal/source/csindex`，限速 500 ms/请求，失败按 1s、2s 退避重试 3 次。
- `update` 用第一个中证指数的最近 20 天日线探测该源；`--source csindex` 可强制只用它。中证指数不配东财 `SecID`，因此东财/腾讯/雪球都不会抓这两个代码。
- 中证官网数据与东财 `2.<code>` 的收盘一致，可用来手工核对。

### 样本与调样事件

中证不提供历史样本接口，只公布当前样本和“拟生效样本”两份 xls：

- 当前样本：`https://oss-ch.csindex.com.cn/static/html/csindex/public/uploads/file/autofile/cons/<code>cons.xls`
- 拟生效样本：先查 `https://www.csindex.com.cn/csindex-home/indexInfo/index-nicons?indexCode=<code>&fileLang=1`，
  返回 `data.拟生效文件[0].filePath`（没有该字段说明本轮没有调样），再下载对应 `cons.xls`。

`internal/events/csi.go` 用两份名单做差集，生成 `kind: semi-annual` 的事件，生效日取拟生效文件里的日期。
中证没有逐指数的公告日期，所以这类事件的 `announceDate` / `calcDate` 为 0（页面显示 “—”）。
名单在生效日前可能变动，事件会按同 ID 覆盖；生效后不再改动。

由于官方不保留历史名单，过去已经生效的调样无法回溯；事件只能从下一次调样开始积累。

2020-06 起的定期调样与临时调整已一次性导入：数据来自中证官网导出的「成分进出记录」表
（逐行给出调整日期、证券代码、纳入/剔除），按日期合并成事件写入 `data/events/<code>.json`。
6 / 12 月记 `semi-annual`，其余日期记 `adhoc`（临时调整：快速纳入、退市剔除、编制方案修订重选）。
指数发布日（如 `931637` 的 2021-01-11）的全量纳入不算调样，未写入事件。

## 2. 恒生指数公司媒体中心

公告清单：

`GET https://www.hsi.com.hk/content/wpb/hsil/en_hk/media-room.model.json`

每条含 `title`、`publishDate`、`url`。按标题筛选：

- **旗舰检讨**：标题包含 `Hang Seng Indexes announces index review results` 的 PDF（2021-02 起每季一篇）。正文给出各指数生效日；附录是 HSI / HSCEI / HSTECH 的完整成分表、FAF、调整前后权重、行业组。
- **主题指数**：标题包含 `Index Review Results for Benchmark and Thematic Indexes` 的 XLSX（2021 起每季一份，2026 年起分 1/2、2/2）。`Review Result` 表按 `Index Code` 列给出 HSIII / HSHCI 的 `Add/Del`、股票代码与公司名。

PDF 下载后用 `pdftotext -table` 转文本（失败回退 `-layout`），缓存为同名 `.txt`。文本与原始 PDF/XLSX 都缓存在 `data/cache/events/`（不入库），便于复核。解析失败只写 warning，不阻塞行情。

### PDF 解析要点

- `Appendix N` 分块对应不同指数；表头含 `Stock Code`、`Company Name`、`FAF`、`Before`、`After`。
- 权重和校验：Before / After 各应在 100±2 内；调入必须在 After 且不在 Before，调出反之。
- 计算日来自正文 “Assuming the rebalancing had taken place on 19 August 2026”。
- 生效日来自 “... will take effect on 7 September 2026”；主题指数复用同一公告日旗舰 PDF 的生效日，找不到时按公告后第三个周一推导并标记 `effectiveInferred`。

### XLSX 解析要点

- 2024 年起是单表 `Review Result`，列头为 `Index Code` / `Index Name` / `Add/Del` / `Stock Code` / `Company`。
- 更早版本按指数分多个 sheet，明细在 `Additions` / `Removals` 小节下，代码形如 `700`、`1797.HK`。
- 股票代码统一规范成 5 位；`Nil` 等占位行会被丢弃。

## 3. 数据持久化

- 首次全量：`data/quotes/history.msgpack`。
- 日常增量：`data/quotes/daily/YYYY-MM-DD.json`，每个文件是当日所有代码的收盘/后复权收盘。
- 事件：`data/events/<CODE>.json` 与 `data/events/_sources.json`（已处理公告 URL，避免重复下载）。
- 挂钩基金：`data/funds/registry.json`（见第 4 节）。

这些文件由 GitHub Actions 抓取后写入 Cloudflare R2 私有桶保存，仓库里不留副本。下载的原始 PDF / XLSX / 文本只缓存在 `data/cache/events/` 供复核，用完即弃；前端数据集由 `ict build` 生成到 `frontend/public/data`，属于生成物，线上那一份同步到 R2 公开桶供站点直接读取。

## 4. 挂钩基金

### 内地基金：天天基金

1. 全量基金列表：`GET https://fund.eastmoney.com/js/fundcode_search.js`
   返回 `var r = [["000001","HXCZHH","华夏成长混合","混合型-灵活","HUAXIACHENGZHANGHUNHE"], ...]`，
   只取代码、简称、类型。两万多只基金里先筛：
   - 类型以 `指数型` 开头；
   - 简称包含 `恒生` / `恒指` / `H股` / `国企` / `港股通科技` / `港股通互联网`（约 300 只，排除 `恒生前海` 这家公司发行的非指数产品）。
2. 单只基金概况：`GET https://fundmobapi.eastmoney.com/FundMApi/FundDetailInformation.ashx?FCODE=<code>`
   返回 `INDEXCODE` / `INDEXNAME`（跟踪标的）、`FTYPE`、`ENDNAV`（净资产）、`ESTABDATE`、`JJGS`（管理人）。
   `INDEXCODE` 与本站的指数代码完全一致（`HSI` / `HSCEI` / `HSTECH` / `HSIII` / `HSHCI` / `931573` / `931637`），
   因此归类不依赖基金名称，名称只用于减少请求量。
3. 概况按基金缓存 30 天（`fetched` 字段），只有新基金或过期记录才重新请求；列表每次 `update` 都刷新。

### 港股 ETF：etnet

`GET https://www.etnet.com.hk/www/eng/etf/etf_search.php?underlying=<英文指数名>`

页面是服务端渲染的表格，行内依次是代码、名称、`Underlying Asset`、币种、规模等。解析后按
`Underlying Asset` 与目标英文名精确匹配，同一产品的 HKD/RMB/USD 柜台按名称合并（保留 HKD 柜台）。
英文名与指数的对应关系写在 `internal/funds/funds.go` 的 `hkUnderlying`。

- `Hang Seng Index`：02800 / 03037 / 03115 等 3 个产品
- `Hang Seng China Enterprises Index`：02828
- `Hang Seng TECH Index`：03033 / 03032 / 03067 / 03088 / 02837 / 03423 等 6 个产品
- `Hang Seng Internet & Information Technology Index`（HSIII）与 `Hang Seng Healthcare Index`（HSHCI）
  没有港股上市 ETF，etnet 会把无效的 `underlying` 回落到全表，精确匹配后为 0 条。

### 限速

- `fundmobapi.eastmoney.com`：150 ms/请求，3 个并发；列表接口 400 ms。
- `www.etnet.com.hk`：900 ms/请求，单连接。
- 单只基金概况失败时沿用旧缓存并在 `update` 输出 warning，不阻塞行情与事件更新。
