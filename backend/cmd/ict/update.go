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
	source := fs.String("source", "auto", "行情源：auto | eastmoney | tencent | xueqiu")
	if err := fs.Parse(args); err != nil {
		return err
	}

	start, err := model.ParseDate(*since)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		return err
	}

	var warnings []string
	mgr := events.New(filepath.Join(*dataDir, "events"), filepath.Join(*dataDir, "cache", "events"), hsi.New())
	eventFiles, err := mgr.Load()
	if err != nil {
		return err
	}
	if !*skipEvents {
		changed, err := mgr.Update(ctx)
		if err != nil {
			return err
		}
		warnings = append(warnings, mgr.Warnings...)
		if changed {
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

		dwell := time.Duration(*interval) * time.Millisecond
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
		}
		sources, err := pickSources(ctx, all, *source)
		if err != nil {
			return err
		}
		slog.Info("可用行情源", "sources", sourceNames(sources))

		newCodes, err := fetchQuotes(ctx, st, sources, codes, start, *full, *limit)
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
	Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error)
}

// nameLookup 是能单独查名称的源（雪球的 kline 接口不返回名称）。
type nameLookup interface {
	LookupName(ctx context.Context, code string, index bool) (string, error)
}

type eastSource struct{ c *eastmoney.Client }

func (s *eastSource) Name() string { return "eastmoney" }

func (s *eastSource) Supports(string, bool) bool { return true }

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

func (s *tencentSource) Kline(ctx context.Context, code string, index, adjusted bool, begin, end model.Date) (quoteResult, error) {
	res, err := s.c.Kline(ctx, "hk"+code, adjusted, begin, end)
	if err != nil {
		return quoteResult{}, err
	}
	return quoteResult{Name: res.Name, Bars: res.Bars}, nil
}

type xueqiuSource struct{ c *xueqiu.Client }

func (s *xueqiuSource) Name() string { return "xueqiu" }

func (s *xueqiuSource) Supports(string, bool) bool { return true }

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

// pickSources 探测各源可用性；prefer=auto 时保留全部可用源，否则只用指定源。
func pickSources(ctx context.Context, all []quoteSource, prefer string) ([]quoteSource, error) {
	if prefer != "" && prefer != "auto" {
		for _, s := range all {
			if s.Name() != prefer {
				continue
			}
			if err := probe(ctx, s); err != nil {
				return nil, fmt.Errorf("行情源 %s 不可用: %w", prefer, err)
			}
			return []quoteSource{s}, nil
		}
		return nil, fmt.Errorf("未知行情源 %q（可选 auto/eastmoney/tencent/xueqiu）", prefer)
	}

	var out []quoteSource
	var problems []string
	for _, s := range all {
		if err := probe(ctx, s); err != nil {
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

func probe(ctx context.Context, s quoteSource) error {
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())
	pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := s.Kline(pctx, "HSI", true, false, today.AddDays(-20), today)
	if err != nil {
		return err
	}
	if len(res.Bars) == 0 {
		return fmt.Errorf("最近 20 天没有 HSI 行情")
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

func fetchQuotes(ctx context.Context, st *store.Store, sources []quoteSource, codes []string, since model.Date, full bool, limit int) (int, error) {
	now := time.Now().In(time.FixedZone("HKT", 8*3600))
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())

	if limit > 0 && limit < len(codes) {
		codes = codes[:limit]
	}
	jobs := make([]quoteJob, 0, len(codes))
	for _, code := range codes {
		_, index := model.IndexByCode(code)
		jobs = append(jobs, quoteJob{code: code, index: index})
	}

	f := &fetcher{st: st, sources: sources, since: since, full: full, today: today, fails: map[string]int{}}

	for i, j := range jobs {
		select {
		case <-ctx.Done():
			return f.newCodes, ctx.Err()
		default:
		}
		if err := f.one(ctx, j); err != nil {
			slog.Error("抓取失败", "code", j.code, "error", err)
			continue
		}
		if (i+1)%25 == 0 || i+1 == len(jobs) {
			slog.Info("抓取进度", "done", i+1, "total", len(jobs))
		}
	}
	return f.newCodes, nil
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
