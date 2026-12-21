# 数据与口径

## 目录

```
data/
  events/<CODE>.json        解析后的调整事件
  events/_sources.json      已处理的公告 URL
  quotes/history.msgpack    按「代码 → 数据源」分桶的全量行情面板
  quotes/daily/YYYY-MM-DD.json  每日增量切片（含源）
  funds/registry.json       挂钩基金注册表
  meta.json                 最近一次构建时间、asOf、warnings
  cache/events/             原始 PDF / XLSX / pdftotext 文本（用完即弃）
```

仓库里不存任何数据文件：解析后的 `events/`、`quotes/`、`funds/` 与 `meta.json` 只在 Cloudflare R2 的私有桶里，原始公告缓存用完即弃。前端数据集由 `ict build` 生成到 `frontend/public/data`（`ict serve` 时则在临时目录现场生成），线上的那一份同步到 R2 公开桶，由站点按自定义域名直接读取。详见 [部署与源码运行](deployment.md#数据托管cloudflare-r2)。

## 事件文件

`data/events/<CODE>.json`：

```json
{
  "code": "HSI",
  "events": [
    {
      "id": "HSI-20260907-quarterly",
      "indexCode": "HSI",
      "kind": "quarterly",
      "announceDate": 20260821,
      "calcDate": 20260819,
      "effectiveDate": 20260907,
      "added": [{ "code": "01801", "name": "XXX", "weight": 0.91 }],
      "removed": [],
      "before": {
        "asOf": 20260819,
        "weights": { "00700": 8.12, "00005": 7.03 },
        "names": { "00700": "TENCENT", "00005": "HSBC HOLDINGS" }
      },
      "after": {
        "asOf": 20260819,
        "weights": { "00700": 8.05, "00005": 6.98 },
        "names": { "00700": "TENCENT", "00005": "HSBC HOLDINGS" }
      },
      "source": "https://www.hsi.com.hk/..."
    }
  ]
}
```

- 权重单位是百分数（`8.12` 表示 8.12%），Before/After 各自接近 100。
- `kind`：`quarterly`（恒生旗舰 PDF）、`thematic`（恒生主题 XLSX）、`semi-annual`（中证 6/12 月定期调样）或 `adhoc`（中证临时调整，含快速纳入与退市剔除）。
- 中证历史调样（2020-06 起）来自官网「成分进出记录」导出表，按调整日期合并成事件；`announceDate` / `calcDate` 未公布，留 0。指数发布日的全量纳入不计为事件。
- `weightOnly` 为 true 表示本次没有成分变化，只有权重重估。
- 主题指数没有 `before` / `after`，只有 `added` / `removed`；`effectiveInferred` 表示生效日由公告日推导。
- `calcDate` 是官方计算日；`effectiveDate` 是调整生效日。两者之间权重会随价格漂移。

## 静态数据集

### manifest.json

```json
{
  "schema": 1,
  "generatedAt": "2026-12-04T13:00:00Z",
  "asOf": 20261204,
  "start": 20210104,
  "calendar": "calendar.msgpack",
  "stocks": "stocks.msgpack",
  "funds": "funds.json",
  "indices": [
    { "code": "HSI", "name": "恒生指数", "family": "恒生指数系列", "file": "index/HSI.msgpack", "hasWeights": true, "eventCount": 24, "fundCount": 28, "firstEvent": 20210315, "lastEvent": 20261207 }
  ],
  "warnings": []
}
```

### calendar.msgpack

```
{ "v": 1, "dates": <bin int32 little-endian, yyyymmdd> }
```

交易日历是各指数日线的并集，从 `--since`（默认 2020-06-01）开始。

### stocks.msgpack

```
{
  "v": 1,
  "codes": ["00005", ...],
  "names": ["HSBC HOLDINGS", ...],
  "series": [
    {
      "start": 123,             // 在 calendar 中的起始下标
      "lastReal": 1600,         // 最后一个真实成交日的下标；之后为前值填充
      "price": <bin float32>,   // 拆股修正、不含股息，长度 = calendar.length - start
      "total": <bin float32>    // 后复权（含股息）
    }
  ]
}
```

序列已按日历对齐：停牌/未上市前的缺失用前值填充，`start` 之前没有数据。`lastReal` 落后最后下标超过 5 个交易日时，页面会标记“行情中止”（短期停牌或抓取滞后不算）。

### index/<CODE>.msgpack

```
{
  "v": 1,
  "code": "HSI",
  "name": "恒生指数",
  "bars": { "start": 0, "close": <bin float32> },
  "events": [ ...与事件文件同结构... ]
}
```

指数文件里的事件是经过过滤的：只保留 `effectiveDate >= start` 的事件；若某只成分在行情里完全缺失，会从 Before/After 权重中剔除并写入 `manifest.warnings`。

### funds/registry.json

```json
{
  "v": 1,
  "updatedAt": "2026-12-04T16:10:08Z",
  "funds": {
    "513180": {
      "code": "513180",
      "name": "恒生科技ETF华夏",
      "market": "sh",
      "kind": "ETF",
      "index": "HSTECH",
      "indexName": "恒生科技指数",
      "company": "华夏基金",
      "size": 382.85,
      "since": 20210518,
      "fetched": 20261205
    },
    "02800": {
      "code": "02800",
      "name": "TRACKER FUND",
      "market": "hk",
      "kind": "ETF",
      "index": "HSI",
      "indexName": "恒生指数",
      "currency": "HKD",
      "counters": 2
    }
  }
}
```

- `market`：`hk` 港股、`sh` / `sz` 内地场内、`of` 场外；`kind` 为 ETF / LOF / 联接 / 增强 / 指数。
- `index` 是基金概况里的跟踪指数代码；不在 `model.Indices` 里的记录也会留在表里作为缓存，但不会进入前端数据集。
- `size` 是最新报告期净资产（亿元）；港股 ETF 没有该字段。`fetched` 是内地基金概况的抓取日期，超过 30 天会重抓。
- 港股同一产品的 HKD/RMB/USD 柜台合并为一条，`counters` 记录柜台数。

### funds.json

```json
{
  "v": 1,
  "asOf": 20261204,
  "updatedAt": "2026-12-04T16:10:08Z",
  "indices": {
    "HSTECH": [
      { "code": "513180", "name": "恒生科技ETF华夏", "market": "sh", "kind": "ETF", "index": "HSTECH", "size": 382.85 }
    ]
  }
}
```

只包含跟踪已支持指数的记录，按 `size` 降序；没有规模时排在后面。该文件由 `ict build` 从 `data/funds/registry.json` 生成，不访问网络。

### events/<CODE>.json

`ict build` 会把源数据里的 `data/events/<CODE>.json` 原样复制到数据集目录，站点因此可以直接提供
`<data-base>/events/931573.json`。它不是前端渲染用的接口（事件已随 `index/<CODE>.msgpack` 下发），
而是给全新克隆的本地工作区做种子：`ict update --seed-url <data-base>/` 会为本地缺失的指数下载这些文件，
已存在的文件不会被覆盖，远端 404 视为尚未发布。格式与源文件一致，见上文「事件文件」。

## 收益口径

### 价格 vs 含股息

- 指数是**价格指数**，冻结指数成份与基准都使用 `price`（不含股息）。
- 个股 `price` 由原始收盘价按拆股因子修正：`price_t = raw_t × splitFactor_t`。
- `total` 是后复权收盘（东财 `fqt=2`、腾讯 `hfq`、雪球 `type=after`），包含现金分红与拆股，用于“含股息”切换。

### 行情按源分桶

同一只股票的行情按数据源分开保存（`history.msgpack` 的 `series` 是 `代码 → 源 → 序列`），日切片里每根 bar 也带源名。原因是三个源的后复权基准互不相同：东财 `fqt=2` 的数值可能是腾讯 `hfq` 的 1.7–3.4 倍，两条基准拼在同一条序列里会让 `ratio_t = adj_t / raw_t` 假跳变，进而被误判成拆股。

构建数据集时，每个代码只挑**一条**完整的源序列（日期最新优先，其次 bar 数，再其次最近成功抓取的源），绝不跨源拼接。`ict update` 优先用该代码上次成功的源续抓；该源不可用时才换源，并会为新源补齐它自己的整段历史。

### 拆股识别

对每个交易日计算 `ratio_t = adj_t / raw_t`。当

```
|ln(ratio_t / ratio_{t-1})| >= ln(1.15)
```

视为复权口径变化。再看两边谁在动：

- 原始价几乎不动（`|ln(raw_t / raw_{t-1})| < ln(1.10)`）而后复权跳变：是数据源换了复权基准（雪球 `type=after` 在个别股本变动日会把新因子只套在断点之后），把断点之后的复权值折回旧基准（`adjScale *= 1 / f`），**不**放大原始价；
- 否则视为真实拆股/合股（或拆股叠加当日行情）：`splitFactor *= ratio_t / ratio_{t-1}`。

比率变化小于阈值时当作现金分红忽略。这样 `price` 在拆股日不会出现假跳空，`total` 在数据源换基准时也不会出现一天数倍的假涨幅。

### 冻结指数成份

设 C = `calcDate`，B = 生效日前最后一个交易日。

1. 用 Before 权重从 C 漂移到 B：

   ```
   w_i(B) = w_i(C) × P_i(B) / P_i(C) / Σ_j w_j(C) × P_j(B) / P_j(C)
   ```

   缺少 C 或 B 价格的成分剔除，并记录 warning。

2. B 之后不再平衡：

   ```
   R_h(t) = Σ_i w_i(t-1) × r_i(t)
   w_i(t) = w_i(t-1) × (1 + r_i(t)) / (1 + R_h(t))
   H_t = H_{t-1} × (1 + R_h(t))
   ```

3. 基准 `A_t = Index_t / Index_B`，`H_B = A_B = 100`。

指标：累计收益、累计超额、年化超额（样本 ≥ 20 日）、日超额收益年化波动（跟踪误差）、双方最大回撤。退市成分按最后价格持有，收益按 0 计。

### 事件成分表现

- B 日收盘归一化为 100。
- 调入组使用 After 权重，调出组使用 Before 权重，组内归一；没有完整权重时等权。
- 组合按固定权重买入持有，不再平衡。
- 期限按交易日：1 周 5、1 月 21、3 月 63、6 月 126、1 年 252；“至今”为最后一日。
- 个股 `excessSince = sinceReturn - indexSince`；最大回撤基于归一化序列。

## 已知限制

- 覆盖 2021 年起的季度检讨；更早历史未纳入。
- HSIII / HSHCI 无完整官方权重，不提供冻结指数成份。
- 检讨之间的临时调整（快速纳入、退市、私有化、配股）不建模。
- 现金分红在价格口径中忽略，可能造成每年约 2–3% 的口径差。
- 官方权重是计算日口径，漂移假设“计算日到 B 之间没有成分变化”，与实际可能有细微差异。
