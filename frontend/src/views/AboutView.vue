<script setup lang="ts">
const sections = [
  {
    title: '数据来源',
    items: [
      '指数与个股日线：东方财富公开 kline 接口为主，腾讯、雪球为后备；中证港股通指数改用中证指数公司官网的 index-perf 接口。',
      '季度检讨：恒生指数公司媒体中心的旗舰公告 PDF，含 HSI、HSCEI、HSTECH 的完整成分表、FAF 与调整前后权重。',
      '主题指数：同一公告日的《Index Review Results for Benchmark and Thematic Indexes》XLSX，提供 HSIII、HSHCI 的调入调出。',
      '原始 PDF/XLSX/文本缓存在 data/cache/events/（不入库），解析结果为 data/events/<CODE>.json，可直接审计。',
    ],
  },
  {
    title: '事件口径',
    items: [
      '官方 Before / After 权重是检讨计算日口径（公告中“Assuming the rebalancing had taken place on …”），不是生效日权重。',
      '冻结指数成份会用个股价格收益把权重从计算日漂移到生效日前最后一个交易日 B，再归一化。',
      '主题指数公告未给出生效日时，按“公告日后的第三个周一”推导，并在事件上标记 effectiveInferred。',
      '只有权重重估、没有成分变化的季度检讨也会保留，页面上标为“仅权重重估”。',
    ],
  },
  {
    title: '冻结指数成份公式',
    items: [
      '漂移：wᵢ(B) = wᵢ(C) · Pᵢ(B) / Pᵢ(C)，再除以权重和；C 为计算日，P 为拆股修正后的收盘价。',
      '模拟：Rₕ(t) = Σ wᵢ(t−1) · rᵢ(t)，wᵢ(t) = wᵢ(t−1)(1+rᵢ(t)) / (1+Rₕ(t))，B 之后不再平衡。',
      '基准：A(t) = Index(t) / Index(B)，模拟与基准都从 100 起，使用不含股息的价格收益。',
      '指标：累计/年化超额、日超额收益年化波动（跟踪误差）、双方最大回撤；样本少于 20 个交易日不年化。',
      '退市或长期停牌的成分按最后价格持有、后续收益按 0 计，并在持仓表中标记“行情中止”。',
    ],
  },
  {
    title: '成分表现',
    items: [
      '以 B 日收盘归一化为 100；调入组用 After 权重、调出组用 Before 权重，组内归一；没有完整权重时只提供等权。',
      '期限按交易日计：1 周 5 日、1 月 21 日、3 月 63 日、6 月 126 日、1 年 252 日；“至今”取数据最后一日。',
      '默认价格口径，与价格指数可比；切换“含股息”使用后复权序列，个股收益会高于指数口径。',
      '组合按固定权重买入后不再平衡；个股最大回撤按同一归一化序列计算。',
    ],
  },
  {
    title: '已知限制',
    items: [
      '覆盖从 2021 年开始；更早的检讨公告未纳入。',
      '中证港股通科技（931573）、港股通互联网（931637）接入官方日线与挂钩基金；调样事件按官网“拟生效样本”自动生成，2020-06 起的定期调样与临时调整已从官网「成分进出记录」一次性导入。',
      'HSIII、HSHCI 没有完整官方权重，因此不提供冻结指数成份，只做等权成分表现。',
      '恒生检讨之间的临时调整（快速纳入、退市、私有化、配股导致的权重变化）未建模；中证的临时调整已按官网记录纳入。',
      '拆分/合股通过 adj/raw 比率的跳变识别（阈值 15%）；现金分红在价格口径中忽略，可能带来每年约 2–3% 的口径差。',
      '东方财富、腾讯、雪球都是公开非官方接口，若限流或改版需要换源；数据更新以仓库内每日切片为准。',
    ],
  },
]

const commands = [
  { label: '全量回补行情（只写 data/）', code: 'go run ./cmd/ict update --data ../data --full --since 2020-06-01' },
  { label: '只用仓库内数据生成前端数据集（不联网）', code: './ict.exe build --data data --out frontend/public/data' },
  { label: '校验事件与行情连续性', code: './ict.exe verify --data data' },
  { label: '构建前端', code: 'pnpm install --frozen-lockfile && pnpm build' },
]
</script>

<template>
  <div class="space-y-5">
    <section class="card p-6 sm:p-8">
      <p class="label text-brand">Methodology</p>
      <h1 class="mt-2 text-[24px] font-semibold tracking-tight">口径与限制</h1>
      <p class="mt-2 max-w-3xl text-[13.5px] leading-relaxed text-ink-soft">
        这是一个本地研究工具，不是交易系统。所有计算都在浏览器里完成，数据来自公开渠道，
        目的只是把“成分调整”这件事拆成可复算的两条线：冻结成份后的指数走势，以及事件成分的后续表现。
      </p>
    </section>

    <div class="grid gap-4 lg:grid-cols-2">
      <section v-for="section in sections" :key="section.title" class="card p-5">
        <h2 class="text-[15px] font-semibold">{{ section.title }}</h2>
        <ul class="mt-2.5 space-y-2">
          <li
            v-for="item in section.items"
            :key="item"
            class="flex gap-2 text-[12.5px] leading-relaxed text-ink-soft"
          >
            <span class="mt-[7px] h-1 w-1 shrink-0 rounded-full bg-brand/60" />
            <span>{{ item }}</span>
          </li>
        </ul>
      </section>
    </div>

    <section class="card p-5">
      <h2 class="text-[15px] font-semibold">复现</h2>
      <p class="mt-1 text-[12.5px] text-ink-soft">
        仓库根目录执行；需要 Go 1.26+、Node 20+，以及用于解析 PDF 的 poppler（pdftotext）。
      </p>
      <div class="mt-3 space-y-2">
        <div v-for="command in commands" :key="command.code" class="rounded-lg bg-canvas px-3 py-2.5">
          <p class="text-[11px] font-medium text-ink-mute">{{ command.label }}</p>
          <code class="mt-1 block overflow-x-auto whitespace-pre font-mono text-[12px] text-ink">{{ command.code }}</code>
        </div>
      </div>
    </section>

    <section class="card p-5">
      <h2 class="text-[15px] font-semibold">上线方式</h2>
      <p class="mt-1 text-[12.5px] leading-relaxed text-ink-soft">
        三个 GitHub Actions 各自独立：<span class="font-medium text-ink">data</span> 每个交易日抓取行情与公告，只提交
        <code class="rounded bg-canvas px-1 py-0.5 font-mono">data/events</code> 与 <code class="rounded bg-canvas px-1 py-0.5 font-mono">data/quotes</code>；<span class="font-medium text-ink">pages</span>
        读取仓库里的数据生成数据集并发布到 GitHub Pages（不访问行情接口）；<span class="font-medium text-ink">release</span>
        在打 tag 时构建一个内嵌页面的单个 exe（不含数据）。页面使用 hash 路由与相对路径，因此项目子路径、本地
        <code class="rounded bg-canvas px-1 py-0.5 font-mono">ict serve</code>
        根路径都能直接打开。
      </p>
    </section>
  </div>
</template>
