package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"index-tracker/internal/dataset"
	"index-tracker/internal/events"
	"index-tracker/internal/funds"
	"index-tracker/internal/model"
	"index-tracker/internal/source/csindex"
	"index-tracker/internal/source/eastmoney"
	"index-tracker/internal/source/hsi"
	"index-tracker/internal/source/tencent"
	"index-tracker/internal/source/xueqiu"
	"index-tracker/internal/store"
)

func runUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	dataDir := fs.String("data", "data", "数据目录")
	outDir := fs.String("out", "", "额外生成静态数据集的目录；留空只更新数据")
	since := fs.String("since", "2020-06-01", "行情起始日期（首次回补 / --full）")
	full := fs.Bool("full", false, "忽略已有数据，从 since 全量回补并重写 history.msgpack")
	limit := fs.Int("limit", 0, "只抓取前 N 个代码，用于调试")
	skipEvents := fs.Bool("skip-events", false, "不访问恒生官网")
	skipQuotes := fs.Bool("skip-quotes", false, "不抓取行情（只用已有数据重建数据集）")
	skipFunds := fs.Bool("skip-funds", false, "不抓取挂钩基金（天天基金 / etnet）")
	eventsOnly := fs.Bool("events-only", false, "只更新事件，不抓行情也不生成数据集")
	concurrency := fs.Int("concurrency", 3, "连接数上限")
	interval := fs.Int("interval", 0, "行情请求最小间隔（毫秒），0 用各源默认值")
	until := fs.String("until", "", "行情截止日期（默认今天；指定后可让 asOf 停在该日）")
	source := fs.String("source", "auto", "行情源：auto | eastmoney | tencent | xueqiu | csindex")
	seedURL := fs.String("seed-url", os.Getenv("ICT_SEED_URL"), "事件种子地址（站点数据基址，形如 https://data.example.com/）；本地缺事件文件时先从这里补齐")
	if err := fs.Parse(args); err != nil {
		return err
	}

	start, err := model.ParseDate(*since)
	if err != nil {
		return err
	}
	end := model.Date(0)
	if *until != "" {
		end, err = model.ParseDate(*until)
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		return err
	}

	var warnings []string
	dwell := time.Duration(*interval) * time.Millisecond
	csiClient := csindex.New()
	csiClient.SetInterval(dwell)

	mgr := events.New(filepath.Join(*dataDir, "events"), filepath.Join(*dataDir, "cache", "events"), hsi.New())
	eventFiles, err := mgr.Load()
	if err != nil {
		return err
	}
	// 首次运行（本地没有事件文件）时先从站点数据集取历史，再由官网增量补新。
	if *seedURL != "" {
		seeded, problems := mgr.SeedRemote(ctx, *seedURL)
		warnings = append(warnings, problems...)
		if len(seeded) > 0 {
			slog.Info("已从站点补齐事件", "codes", seeded, "url", *seedURL)
			eventFiles, err = mgr.Load()
			if err != nil {
				return err
			}
		}
	}
	if !*skipEvents {
		changed, err := mgr.Update(ctx)
		if err != nil {
			return err
		}
		csiChanged, err := mgr.UpdateCSI(ctx, csiClient)
		if err != nil {
			warnings = append(warnings, "中证调样事件刷新失败: "+err.Error())
		}
		warnings = append(warnings, mgr.Warnings...)
		if changed || csiChanged {
			eventFiles, err = mgr.Load()
			if err != nil {
				return err
			}
		}
	}
	if *eventsOnly {
		slog.Info("事件已更新", "indices", len(eventFiles), "warnings", len(warnings))
		for _, w := range warnings {
			slog.Warn(w)
		}
		return nil
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		return err
	}

	if !*skipQuotes {
		codes := universe(eventFiles)
		slog.Info("准备抓取行情", "codes", len(codes), "since", start.String(), "full", *full)

		eastClient := eastmoney.New(*concurrency)
		eastClient.SetInterval(dwell)
		txClient := tencent.New()
		txClient.SetInterval(dwell)
		xqClient := xueqiu.New()
		xqClient.SetInterval(dwell)

		all := []quoteSource{
			&eastSource{c: eastClient},
			&tencentSource{c: txClient},
			&xueqiuSource{c: xqClient},
			&csiSource{c: csiClient},
		}
		sources, err := pickSources(ctx, all, *source)
		if err != nil {
			return err
		}
		slog.Info("可用行情源", "sources", sourceNames(sources))

		newCodes, err := fetchQuotes(ctx, st, sources, codes, start, end, *full, *limit)
		if err != nil {
			return err
		}
		if err := st.Save(*full, newCodes > 0); err != nil {
			return err
		}
		slog.Info("行情已保存", "newCodes", newCodes)
	}

	if !*skipFunds {
		fundWarnings, err := funds.Update(ctx, *dataDir)
		warnings = append(warnings, fundWarnings...)
		if err != nil {
			return err
		}
		slog.Info("挂钩基金已刷新")
	}

	asOf := st.HistoryMax
	if *outDir != "" {
		manifest, err := dataset.Build(st, eventFiles, dataset.Options{
			Start:    start,
			OutDir:   *outDir,
			DataDir:  *dataDir,
			Warnings: warnings,
		})
		if err != nil {
			return err
		}
		asOf = model.Date(manifest.AsOf)
		slog.Info("数据集已生成",
			"out", *outDir, "asOf", manifest.AsOf, "indices", len(manifest.Indices),
			"warnings", len(manifest.Warnings))
		for _, w := range manifest.Warnings {
			slog.Warn(w)
		}
	}
	if err := writeMeta(*dataDir, asOf, warnings); err != nil {
		return err
	}
	return nil
}

// universe 返回需要行情的全部代码：5 个指数 + 事件涉及的全部成分。
func universe(eventFiles map[string]*model.EventsFile) []string {
	set := map[string]bool{}
	for _, def := range model.Indices {
		set[def.Code] = true
	}
	for _, file := range eventFiles {
		for _, ev := range file.Events {
			for _, m := range ev.Added {
				set[m.Code] = true
			}
			for _, m := range ev.Removed {
				set[m.Code] = true
			}
			if ev.Before != nil {
				for code := range ev.Before.Weights {
					set[code] = true
				}
			}
			if ev.After != nil {
				for code := range ev.After.Weights {
					set[code] = true
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for code := range set {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

type quoteJob struct {
	code  string
	index bool
}

type quoteResult struct {
	Name string
	Bars []model.Bar
}

// quoteSource 是一个行情源；index 为 true 表示 code 是指数代码。
type quoteSource interface {
	Name() string
	Supports(code string, index bool) bool
	Probe(ctx context.Context) error
	Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error)
}

// nameLookup 是能单独查名称的源（雪球的 kline 接口不返回名称）。
type nameLookup interface {
	LookupName(ctx context.Context, code string, index bool) (string, error)
}

type eastSource struct{ c *eastmoney.Client }

func (s *eastSource) Name() string { return "eastmoney" }

// Supports：个股与有东财 secid 的指数；中证指数走官网行情，不在这里抓。
func (s *eastSource) Supports(code string, index bool) bool {
	if !index {
		return true
	}
	def, ok := model.IndexByCode(code)
	return ok && def.SecID != ""
}

func (s *eastSource) Probe(ctx context.Context) error { return probeIndex(ctx, s, "HSI") }

func (s *eastSource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	target := eastmoney.StockSecID(code)
	if index {
		def, ok := model.IndexByCode(code)
		if !ok {
			return quoteResult{}, fmt.Errorf("未知指数 %s", code)
		}
		target = def.SecID
	}
	fqt := 0
	if adjusted {
		fqt = 2
	}
	res, err := s.c.Kline(ctx, target, fqt, begin, end)
	if err != nil {
		return quoteResult{}, err
	}
	return quoteResult{Name: res.Name, Bars: res.Bars}, nil
}

type tencentSource struct{ c *tencent.Client }

func (s *tencentSource) Name() string { return "tencent" }

func (s *tencentSource) Supports(code string, index bool) bool {
	return !index || tencentIndexSupported(code)
}

// 腾讯的指数 K 线响应里 qt 是对象，和个股不同，用 hkHSI 探测会解析失败并误判整个源不可用；
// 改用一个成交活跃的个股（00700 腾讯控股）探活，指数仍由其他源或各自的 Supports 处理。
func (s *tencentSource) Probe(ctx context.Context) error { return probeStock(ctx, s, "00700") }

func (s *tencentSource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	res, err := s.c.Kline(ctx, "hk"+code, adjusted, begin, end)
	if err != nil {
		return quoteResult{}, err
	}
	return quoteResult{Name: res.Name, Bars: res.Bars}, nil
}

type xueqiuSource struct{ c *xueqiu.Client }

func (s *xueqiuSource) Name() string { return "xueqiu" }

// Supports：个股与恒生指数（雪球用 HK + 代码）；中证指数雪球没有对应符号。
func (s *xueqiuSource) Supports(code string, index bool) bool {
	if !index {
		return true
	}
	def, ok := model.IndexByCode(code)
	return ok && def.Family == model.FamilyHSI
}

func (s *xueqiuSource) Probe(ctx context.Context) error { return probeIndex(ctx, s, "HSI") }

func (s *xueqiuSource) Symbol(code string, index bool) string {
	if index {
		return "HK" + code
	}
	return code
}

func (s *xueqiuSource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	res, err := s.c.Kline(ctx, s.Symbol(code, index), adjusted, begin, end)
	if err != nil {
		return quoteResult{}, err
	}
	return quoteResult{Bars: res.Bars}, nil
}

func (s *xueqiuSource) LookupName(ctx context.Context, code string, index bool) (string, error) {
	return s.c.Name(ctx, s.Symbol(code, index))
}

// csiSource 抓中证指数公司官网行情，只服务 FamilyCSI 的指数。
type csiSource struct{ c *csindex.Client }

func (s *csiSource) Name() string { return "csindex" }

func (s *csiSource) Supports(code string, index bool) bool {
	def, ok := model.IndexByCode(code)
	return index && ok && def.Family == model.FamilyCSI
}

func (s *csiSource) Probe(ctx context.Context) error {
	code := ""
	for _, def := range model.Indices {
		if def.Family == model.FamilyCSI {
			code = def.Code
			break
		}
	}
	if code == "" {
		return fmt.Errorf("没有配置中证指数")
	}
	return probeIndex(ctx, s, code)
}

func (s *csiSource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	if adjusted {
		return quoteResult{}, fmt.Errorf("%s 是指数，没有复权序列", code)
	}
	res, err := s.c.Kline(ctx, code, begin, end)
	if err != nil {
		return quoteResult{}, err
	}
	return quoteResult{Name: res.Name, Bars: res.Bars}, nil
}

// pickSources 探测各源可用性；prefer=auto 时保留全部可用源，否则只用指定源。
func pickSources(ctx context.Context, all []quoteSource, prefer string) ([]quoteSource, error) {
	if prefer != "" && prefer != "auto" {
		for _, s := range all {
			if s.Name() != prefer {
				continue
			}
			if err := s.Probe(ctx); err != nil {
				return nil, fmt.Errorf("行情源 %s 不可用: %w", prefer, err)
			}
			return []quoteSource{s}, nil
		}
		return nil, fmt.Errorf("未知行情源 %q（可选 auto/eastmoney/tencent/xueqiu/csindex）", prefer)
	}

	var out []quoteSource
	var problems []string
	for _, s := range all {
		if err := s.Probe(ctx); err != nil {
			slog.Warn("行情源不可用，已跳过", "source", s.Name(), "error", err)
			problems = append(problems, fmt.Sprintf("%s: %v", s.Name(), err))
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有可用的行情源（%s）", strings.Join(problems, "; "))
	}
	return out, nil
}

// probeIndex 用指定指数最近 20 天有没有行情来判断源是否可用。
func probeIndex(ctx context.Context, s quoteSource, code string) error {
	return probeQuote(ctx, s, code, true)
}

// probeStock 用个股探活，适合不支持指数或指数响应结构不稳定的源。
func probeStock(ctx context.Context, s quoteSource, code string) error {
	return probeQuote(ctx, s, code, false)
}

func probeQuote(ctx context.Context, s quoteSource, code string, index bool) error {
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())
	pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := s.Kline(pctx, code, index, false, today.AddDays(-20), today)
	if err != nil {
		return err
	}
	if len(res.Bars) == 0 {
		return fmt.Errorf("最近 20 天没有 %s 行情", code)
	}
	return nil
}

func sourceNames(sources []quoteSource) []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		out = append(out, s.Name())
	}
	return out
}

func fetchQuotes(ctx context.Context, st *store.Store, sources []quoteSource, codes []string, since, until model.Date, full bool, limit int) (int, error) {
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())
	if until > 0 && until < today {
		today = until
	}

	if limit > 0 && limit < len(codes) {
		codes = codes[:limit]
	}
	jobs := make([]quoteJob, 0, len(codes))
	for _, code := range codes {
		_, index := model.IndexByCode(code)
		jobs = append(jobs, quoteJob{code: code, index: index})
	}

	f := &fetcher{st: st, sources: sources, since: since, full: full, today: today, fails: map[string]int{}}

	// 单个源连续失败达到 maxSourceFails 后会在本轮回退跳过。如果一整轮就此结束，
	// 排在后面的代码会永远停在旧日期；这里对失败的代码再补抓几轮，并在轮间清空
	// 连续失败计数、倒序处理，让被限流截断的尾部代码也能轮到。
	pending := jobs
	for pass := 0; pass < maxFetchPasses && len(pending) > 0; pass++ {
		if pass > 0 {
			slog.Info("重试失败代码", "pass", pass+1, "codes", len(pending))
			if err := waitRetry(ctx, fetchRetryDelay(pass)); err != nil {
				return f.newCodes, err
			}
			f.resetFails()
			reverseJobs(pending)
		}
		failed := make([]quoteJob, 0)
		for i, j := range pending {
			select {
			case <-ctx.Done():
				return f.newCodes, ctx.Err()
			default:
			}
			if err := f.one(ctx, j); err != nil {
				slog.Error("抓取失败", "code", j.code, "pass", pass+1, "error", err)
				failed = append(failed, j)
				continue
			}
			if (i+1)%25 == 0 || i+1 == len(pending) {
				slog.Info("抓取进度", "pass", pass+1, "done", i+1, "total", len(pending))
			}
		}
		pending = failed
	}
	if len(pending) > 0 {
		latest := latestSeriesDate(st)
		cutoff := latest.AddDays(-14)
		var recent, old []string
		for _, j := range pending {
			last := lastKnownDate(st, j.code)
			// 从未抓到过或近期还在交易的代码失败，说明数据可能停在半截；
			// 早已退市的代码失败是常态，不阻塞整次更新。
			if last == 0 || last >= cutoff {
				recent = append(recent, j.code)
			} else {
				old = append(old, j.code)
			}
		}
		if len(recent) > 0 {
			return f.newCodes, fmt.Errorf("%d 只代码行情未更新（已重试 %d 轮）: %s", len(recent), maxFetchPasses, strings.Join(recent, ", "))
		}
		if len(old) > 0 {
			slog.Warn("以下退市/长期停牌代码抓取失败，已忽略", "codes", strings.Join(old, ", "))
		}
	}
	return f.newCodes, nil
}

// maxFetchPasses 是一轮抓取后对失败代码补抓的总轮数（含首轮）。
const maxFetchPasses = 3

// fetchRetryDelay 在补抓轮次之间等待，给数据源的限流冷却留出恢复时间；测试可覆盖。
var fetchRetryDelay = func(pass int) time.Duration {
	return time.Duration(pass) * 15 * time.Second
}

func waitRetry(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func reverseJobs(jobs []quoteJob) {
	for i, j := 0, len(jobs)-1; i < j; i, j = i+1, j-1 {
		jobs[i], jobs[j] = jobs[j], jobs[i]
	}
}

func (f *fetcher) resetFails() {
	for name := range f.fails {
		delete(f.fails, name)
	}
}

func latestSeriesDate(st *store.Store) model.Date {
	var latest model.Date
	for _, buckets := range st.Series {
		for _, series := range buckets {
			if n := len(series.Price); n > 0 && series.Price[n-1].Date > latest {
				latest = series.Price[n-1].Date
			}
			if n := len(series.Total); n > 0 && series.Total[n-1].Date > latest {
				latest = series.Total[n-1].Date
			}
		}
	}
	return latest
}

func lastKnownDate(st *store.Store, code string) model.Date {
	var last model.Date
	for _, series := range st.Series[code] {
		if n := len(series.Price); n > 0 && series.Price[n-1].Date > last {
			last = series.Price[n-1].Date
		}
		if n := len(series.Total); n > 0 && series.Total[n-1].Date > last {
			last = series.Total[n-1].Date
		}
	}
	return last
}

// maxSourceFails 是单个源连续失败多少次后本轮回退到下一个源。
const maxSourceFails = 5

// orderSources 把该代码最近一次成功抓取的源排在最前面。
// 同一代码的序列按源分开存，切换源等于换一条复权基准，尽量别来回跳。
func (f *fetcher) orderSources(primary string) []quoteSource {
	if primary == "" || len(f.sources) < 2 {
		return f.sources
	}
	out := make([]quoteSource, 0, len(f.sources))
	for _, src := range f.sources {
		if src.Name() == primary {
			out = append(out, src)
		}
	}
	for _, src := range f.sources {
		if src.Name() != primary {
			out = append(out, src)
		}
	}
	return out
}

type fetcher struct {
	st       *store.Store
	sources  []quoteSource
	since    model.Date
	full     bool
	today    model.Date
	newCodes int
	fails    map[string]int
}

func (f *fetcher) one(ctx context.Context, j quoteJob) error {
	exists := f.st.Has(j.code)

	var problems []string
	empty := false
	for _, src := range f.orderSources(f.st.PrimarySource(j.code)) {
		if !src.Supports(j.code, j.index) {
			continue
		}
		if f.fails[src.Name()] >= maxSourceFails {
			continue
		}
		// 每个源按自己的序列续抓：该源第一次被用到时，从 since 补齐它的整段历史。
		begin := f.since
		if !f.full {
			if last := f.st.Last(j.code, src.Name()); last > 0 {
				begin = last.AddDays(1)
			}
		}
		if begin > f.today {
			return nil
		}
		raw, err := src.Kline(ctx, j.code, j.index, false, begin, f.today)
		if err != nil {
			f.fails[src.Name()]++
			problems = append(problems, fmt.Sprintf("%s 原始: %v", src.Name(), err))
			continue
		}
		if len(raw.Bars) == 0 {
			empty = true
			continue
		}
		var adj []model.Bar
		if !j.index {
			a, err := src.Kline(ctx, j.code, false, true, begin, f.today)
			if err != nil {
				f.fails[src.Name()]++
				problems = append(problems, fmt.Sprintf("%s 复权: %v", src.Name(), err))
				continue
			}
			adj = a.Bars
		}
		f.fails[src.Name()] = 0
		name := raw.Name
		if j.index {
			name = indexName(j.code)
		} else if name == "" {
			name = f.st.Name(j.code)
		}
		if name == "" {
			if look, ok := src.(nameLookup); ok {
				if n, err := look.LookupName(ctx, j.code, j.index); err == nil {
					name = n
				}
			}
		}
		f.st.Merge(j.code, name, src.Name(), raw.Bars, adj)
		if !exists {
			f.newCodes++
		}
		return nil
	}

	if empty {
		// 至少有一个源正常返回（区间内停牌或已退市），不算抓取失败。
		return nil
	}
	if len(problems) == 0 {
		return fmt.Errorf("%s 没有支持它的行情源", j.code)
	}
	return fmt.Errorf("%s 抓取失败: %s", j.code, strings.Join(problems, "; "))
}

func tencentIndexSupported(code string) bool {
	switch code {
	case "HSI", "HSCEI", "HSTECH":
		return true
	}
	return false
}

func indexName(code string) string {
	if def, ok := model.IndexByCode(code); ok {
		return def.Name
	}
	return code
}

func writeMeta(dataDir string, asOf model.Date, warnings []string) error {
	meta := map[string]any{
		"updatedAt": time.Now().UTC().Format(time.RFC3339),
		"asOf":      int(asOf),
		"warnings":  append([]string{}, warnings...),
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "meta.json"), append(raw, '\n'), 0o644)
}
