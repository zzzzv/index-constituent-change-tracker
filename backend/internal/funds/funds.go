// Package funds 维护“哪些基金跟踪某个指数”的注册表。
//
// 内地基金来自天天基金的公开接口：全量基金列表 + 单只基金概况里的 INDEXCODE；
// 港股 ETF 来自 etnet 的 ETF Search 页面。抓取结果缓存在 data/funds/registry.json，
// 由 update 增量刷新，build / serve 只读缓存，不再访问网络。
package funds

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/source/eastmoney"
	"index-tracker/internal/source/etnet"
)

const (
	registryDir  = "funds"
	registryName = "registry.json"
	// ttlDays 是内地基金概况的缓存天数。跟踪指数几乎不变，只需要定期发现新基金。
	ttlDays = 30
	workers = 3
)

// Record 是一只会被展示的基金（或港股 ETF）。
type Record struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Market    string  `json:"market"` // hk | sh | sz | of
	Kind      string  `json:"kind"`   // ETF | LOF | 联接 | 增强 | 指数
	Index     string  `json:"index"`  // 跟踪指数代码，HSI / HSCEI / HSTECH / HSIII / HSHCI
	IndexName string  `json:"indexName,omitempty"`
	Company   string  `json:"company,omitempty"`
	Currency  string  `json:"currency,omitempty"`
	Size      float64 `json:"size,omitempty"`     // 亿元；港股 ETF 没有
	Since     int     `json:"since,omitempty"`    // 成立日期 yyyymmdd
	Counters  int     `json:"counters,omitempty"` // 港股同一产品的柜台数
	Fetched   int     `json:"fetched,omitempty"`  // 内地基金概况的抓取日期
}

// Registry 是 data/funds/registry.json 的结构。
type Registry struct {
	V         int               `json:"v"`
	UpdatedAt string            `json:"updatedAt"`
	Funds     map[string]Record `json:"funds"`
}

// Load 读取注册表；文件不存在时返回空表。
func Load(dataDir string) (*Registry, error) {
	path := filepath.Join(dataDir, registryDir, registryName)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Registry{V: 1, Funds: map[string]Record{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var reg Registry
	if err := json.Unmarshal(raw, &reg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if reg.Funds == nil {
		reg.Funds = map[string]Record{}
	}
	if reg.V == 0 {
		reg.V = 1
	}
	return &reg, nil
}

// IndexRecords 返回跟踪指定指数的基金，按规模降序（没有规模的排后面）。
func (r *Registry) IndexRecords(code string) []Record {
	out := make([]Record, 0, 16)
	for _, rec := range r.Funds {
		if rec.Index == code {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Size != b.Size {
			return a.Size > b.Size
		}
		return a.Code < b.Code
	})
	return out
}

// hkUnderlying 是 5 个指数在 etnet 上的英文名；没有对应产品的指数会返回 0 条。
var hkUnderlying = map[string]string{
	"HSI":    "Hang Seng Index",
	"HSCEI":  "Hang Seng China Enterprises Index",
	"HSTECH": "Hang Seng TECH Index",
	"HSIII":  "Hang Seng Internet & Information Technology Index",
	"HSHCI":  "Hang Seng Healthcare Index",
}

// hkMinProducts 防御 etnet 改版：这 3 个指数至少有 1 只港股 ETF，
// 解析结果为 0 视为抓取异常，保留旧缓存而不是清空。
var hkMinProducts = map[string]int{"HSI": 1, "HSCEI": 1, "HSTECH": 1}

// candidates 只保留可能跟踪本站指数的内地基金，避免对两万只基金逐个请求。
var candidateName = regexp.MustCompile(`恒生|恒指|H股|国企|港股通科技|港股通互联网`)

func candidate(item eastmoney.FundItem) bool {
	return strings.HasPrefix(item.Type, "指数型") &&
		candidateName.MatchString(item.Name) &&
		!strings.Contains(item.Name, "恒生前海")
}

// Update 增量刷新注册表：发现新基金、定期重读概况、刷新港股 ETF。
func Update(ctx context.Context, dataDir string) ([]string, error) {
	reg, err := Load(dataDir)
	if err != nil {
		return nil, err
	}
	now := hktNow()
	today := model.Date(now.Year()*10000 + int(now.Month())*100 + now.Day())

	em := eastmoney.New(workers)
	et := etnet.New()

	var warnings []string
	next := map[string]Record{}

	items, err := em.FundList(ctx)
	if err == nil && len(items) < 1000 {
		// 全量基金有两万多只；过少说明接口返回异常，不能据此清空注册表。
		err = fmt.Errorf("基金列表只有 %d 条，疑似接口异常", len(items))
	}
	if err != nil {
		warnings = append(warnings, "基金列表抓取失败，沿用缓存: "+err.Error())
		for code, rec := range reg.Funds {
			next[code] = rec
		}
	} else {
		next, warnings, err = refreshMainland(ctx, em, reg, items, today, warnings)
		if err != nil {
			return warnings, err
		}
	}

	next, warnings = refreshHongKong(ctx, et, reg, next, warnings)

	old := reg.Funds
	reg.Funds = next
	if !reflect.DeepEqual(old, next) {
		reg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := save(dataDir, reg); err != nil {
			return warnings, err
		}
	} else if _, err := os.Stat(filepath.Join(dataDir, registryDir, registryName)); err != nil {
		reg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := save(dataDir, reg); err != nil {
			return warnings, err
		}
	}
	return warnings, nil
}

func refreshMainland(ctx context.Context, em *eastmoney.Client, reg *Registry, items []eastmoney.FundItem, today model.Date, warnings []string) (map[string]Record, []string, error) {
	next := make(map[string]Record, len(items))
	var jobs []eastmoney.FundItem
	for _, item := range items {
		if !candidate(item) {
			continue
		}
		old, ok := reg.Funds[item.Code]
		if ok && fresh(old.Fetched, today) {
			next[item.Code] = old
			continue
		}
		jobs = append(jobs, item)
	}

	var (
		mu       sync.Mutex
		failed   int
		firstErr string
		wg       sync.WaitGroup
	)
	queue := make(chan eastmoney.FundItem)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range queue {
				detail, err := em.FundDetail(ctx, item.Code)
				mu.Lock()
				if err != nil {
					failed++
					if firstErr == "" {
						firstErr = err.Error()
					}
					if old, ok := reg.Funds[item.Code]; ok {
						next[item.Code] = old
					}
					mu.Unlock()
					continue
				}
				next[item.Code] = recordFromDetail(detail, item, today)
				mu.Unlock()
			}
		}()
	}
	for _, item := range jobs {
		select {
		case queue <- item:
		case <-ctx.Done():
			close(queue)
			wg.Wait()
			return next, warnings, ctx.Err()
		}
	}
	close(queue)
	wg.Wait()

	if failed > 0 {
		warnings = append(warnings, fmt.Sprintf("有 %d 只基金概况抓取失败（示例：%s），已沿用旧缓存", failed, firstErr))
	}
	return next, warnings, nil
}

func recordFromDetail(detail eastmoney.FundDetail, item eastmoney.FundItem, today model.Date) Record {
	code := detail.Code
	if code == "" {
		code = item.Code
	}
	name := detail.Name
	if name == "" {
		name = item.Name
	}
	return Record{
		Code:      code,
		Name:      name,
		Market:    marketOf(code),
		Kind:      kindOf(name),
		Index:     detail.IndexCode,
		IndexName: detail.IndexName,
		Company:   detail.Company,
		Size:      round2(detail.Size),
		Since:     int(detail.Since),
		Fetched:   int(today),
	}
}

func refreshHongKong(ctx context.Context, et *etnet.Client, reg *Registry, next map[string]Record, warnings []string) (map[string]Record, []string) {
	for _, def := range model.Indices {
		underlying := hkUnderlying[def.Code]
		if underlying == "" {
			continue
		}
		products, err := et.ETFs(ctx, underlying)
		if err == nil && len(products) < hkMinProducts[def.Code] {
			err = fmt.Errorf("etnet 没有解析到 %q 的 ETF", underlying)
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("港股 ETF（%s）抓取失败，沿用缓存: %v", def.Code, err))
			for code, rec := range reg.Funds {
				if rec.Market == "hk" && rec.Index == def.Code {
					next[code] = rec
				}
			}
			continue
		}
		for _, rec := range groupProducts(products, def) {
			next[rec.Code] = rec
		}
	}
	return next, warnings
}

// groupProducts 把同一产品的 HKD/RMB/USD 柜台合并成一条，优先保留 HKD 柜台。
func groupProducts(products []etnet.Product, def model.IndexDef) []Record {
	type group struct {
		primary etnet.Product
		count   int
	}
	groups := map[string]*group{}
	order := []string{}
	for _, p := range products {
		key := baseName(p.Name)
		g, ok := groups[key]
		if !ok {
			groups[key] = &group{primary: p, count: 1}
			order = append(order, key)
			continue
		}
		g.count++
		if g.primary.Currency != "HKD" && p.Currency == "HKD" {
			g.primary = p
		}
	}

	out := make([]Record, 0, len(order))
	for _, key := range order {
		g := groups[key]
		out = append(out, Record{
			Code:      g.primary.Code,
			Name:      baseName(g.primary.Name),
			Market:    "hk",
			Kind:      "ETF",
			Index:     def.Code,
			IndexName: def.Name,
			Currency:  g.primary.Currency,
			Counters:  g.count,
		})
	}
	return out
}

var counterSuffix = regexp.MustCompile(`(?i)[-\s](R|U|RM|USD|RMB)$`)

func baseName(name string) string {
	return strings.TrimSpace(counterSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
}

// marketOf 根据基金代码判断交易场所：A 股 ETF/LOF 为 sh/sz，其余归为场外。
func marketOf(code string) string {
	switch {
	case strings.HasPrefix(code, "15"), strings.HasPrefix(code, "16"):
		return "sz"
	case strings.HasPrefix(code, "50"), strings.HasPrefix(code, "51"),
		strings.HasPrefix(code, "52"), strings.HasPrefix(code, "56"),
		strings.HasPrefix(code, "58"):
		return "sh"
	}
	return "of"
}

func kindOf(name string) string {
	switch {
	case strings.Contains(name, "联接") || strings.Contains(name, "连接"):
		return "联接"
	case strings.Contains(name, "增强"):
		return "增强"
	case strings.Contains(name, "LOF"):
		return "LOF"
	case strings.Contains(name, "ETF"):
		return "ETF"
	}
	return "指数"
}

func fresh(fetched int, today model.Date) bool {
	if fetched == 0 {
		return false
	}
	return model.Date(fetched).AddDays(ttlDays) >= today
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

func hktNow() time.Time {
	return time.Now().In(time.FixedZone("HKT", 8*3600))
}

func save(dataDir string, reg *Registry) error {
	dir := filepath.Join(dataDir, registryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, registryName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
