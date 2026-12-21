// Package dataset 把事件与行情拼成浏览器可直接读取的列式 MessagePack。
package dataset

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/vmihailenco/msgpack/v5"

	"index-tracker/internal/funds"
	"index-tracker/internal/model"
	"index-tracker/internal/store"
)

const Schema = 1

// Options 控制构建范围。
type Options struct {
	Start    model.Date
	OutDir   string
	DataDir  string
	Warnings []string
}

// IndexEntry 是 manifest 里的指数条目。
type IndexEntry struct {
	Code       string   `json:"code"`
	Name       string   `json:"name"`
	Family     string   `json:"family,omitempty"` // 所属指数系列，首页分组用
	File       string   `json:"file"`
	HasWeights bool     `json:"hasWeights"`
	EventCount int      `json:"eventCount"`
	FundCount  int      `json:"fundCount"`
	FirstEvent int      `json:"firstEvent,omitempty"`
	LastEvent  int      `json:"lastEvent,omitempty"`
	Warnings   []string `json:"warnings,omitempty"` // 只与该指数相关的数据问题，展示在对应指数页
}

// Manifest 是前端入口。
type Manifest struct {
	Schema      int          `json:"schema"`
	GeneratedAt string       `json:"generatedAt"`
	AsOf        int          `json:"asOf"`
	Start       int          `json:"start"`
	Calendar    string       `json:"calendar"`
	Stocks      string       `json:"stocks"`
	Funds       string       `json:"funds"`
	Indices     []IndexEntry `json:"indices"`
	Warnings    []string     `json:"warnings"`
}

type calendarFile struct {
	V     int    `msgpack:"v"`
	Dates []byte `msgpack:"dates"`
}

type stockCol struct {
	Start    int    `msgpack:"start"`
	LastReal int    `msgpack:"lastReal"`
	Price    []byte `msgpack:"price"`
	Total    []byte `msgpack:"total"`
}

type stocksFile struct {
	V      int        `msgpack:"v"`
	Codes  []string   `msgpack:"codes"`
	Names  []string   `msgpack:"names"`
	Series []stockCol `msgpack:"series"`
}

type barsCol struct {
	Start int    `msgpack:"start"`
	Close []byte `msgpack:"close"`
}

type indexFile struct {
	V      int           `msgpack:"v"`
	Code   string        `msgpack:"code"`
	Name   string        `msgpack:"name"`
	Bars   barsCol       `msgpack:"bars"`
	Events []model.Event `msgpack:"events"`
}

// Build 生成 calendar/stocks/index/*.msgpack 与 manifest.json。
func Build(st *store.Store, events map[string]*model.EventsFile, opt Options) (*Manifest, error) {
	if opt.Start == 0 {
		opt.Start = 20200101
	}
	calendar := buildCalendar(st, opt.Start)
	if len(calendar) == 0 {
		return nil, fmt.Errorf("没有行情数据，先运行 update")
	}
	index := map[model.Date]int{}
	for i, d := range calendar {
		index[d] = i
	}

	if err := os.MkdirAll(filepath.Join(opt.OutDir, "index"), 0o755); err != nil {
		return nil, err
	}
	manifest := &Manifest{
		Schema:      Schema,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		AsOf:        int(calendar[len(calendar)-1]),
		Start:       int(calendar[0]),
		Calendar:    "calendar.msgpack",
		Stocks:      "stocks.msgpack",
		Funds:       "funds.json",
		Warnings:    append([]string{}, opt.Warnings...),
	}

	// 挂钩基金：注册表由 ict update 抓取，这里只读 data/funds/registry.json。
	fundCounts, fundWarnings, err := writeFunds(opt.DataDir, opt.OutDir, manifest.AsOf)
	if err != nil {
		return nil, err
	}
	manifest.Warnings = append(manifest.Warnings, fundWarnings...)

	// 日历
	if err := writeMsgpack(filepath.Join(opt.OutDir, "calendar.msgpack"), &calendarFile{V: 1, Dates: int32Bytes(calendar)}); err != nil {
		return nil, err
	}

	// 个股
	codes := collectCodes(events)
	owners := collectCodeOwners(events)
	indexWarnings := map[string][]string{}
	// 个股层面的问题归到引用它的指数，避免首页显示与当前页无关的提示。
	warnCode := func(code, message string) {
		for _, idx := range owners[code] {
			indexWarnings[idx] = append(indexWarnings[idx], message)
		}
		if len(owners[code]) == 0 {
			manifest.Warnings = append(manifest.Warnings, message)
		}
	}
	stocksData := stocksFile{V: 1}
	for _, code := range codes {
		series, ok := st.Pick(code)
		if !ok {
			warnCode(code, fmt.Sprintf("%s 在行情里缺失", code))
			continue
		}
		col, ok := alignStock(series, calendar, index)
		if !ok {
			warnCode(code, fmt.Sprintf("%s 在 %s 之后没有行情", code, calendar[0]))
			continue
		}
		stocksData.Codes = append(stocksData.Codes, code)
		stocksData.Names = append(stocksData.Names, series.Name)
		stocksData.Series = append(stocksData.Series, col)
	}
	if err := writeMsgpack(filepath.Join(opt.OutDir, "stocks.msgpack"), &stocksData); err != nil {
		return nil, err
	}

	// 指数
	for _, def := range model.Indices {
		series, ok := st.Pick(def.Code)
		if !ok {
			manifest.Warnings = append(manifest.Warnings, fmt.Sprintf("指数 %s 没有行情", def.Code))
			continue
		}
		bars, _ := alignBars(series.Price, calendar, index)
		list := make([]model.Event, 0)
		var fileEvents []model.Event
		if ef, ok := events[def.Code]; ok {
			fileEvents = ef.Events
		}
		for _, ev := range fileEvents {
			if ev.EffectiveDate < int(opt.Start) {
				continue
			}
			if ev.Before != nil {
				kept, dropped := keepKnown(ev.Before.Weights, st)
				ev.Before.Weights = kept
				ev.Before.Names = keepKnownNames(ev.Before.Names, kept)
				if dropped > 0 {
					indexWarnings[def.Code] = append(indexWarnings[def.Code], fmt.Sprintf("%s %s 有 %d 只成分缺少行情，已从快照剔除", def.Code, ev.ID, dropped))
				}
			}
			if ev.After != nil {
				kept, dropped := keepKnown(ev.After.Weights, st)
				ev.After.Weights = kept
				ev.After.Names = keepKnownNames(ev.After.Names, kept)
				if dropped > 0 {
					indexWarnings[def.Code] = append(indexWarnings[def.Code], fmt.Sprintf("%s %s 有 %d 只成分缺少行情，已从快照剔除", def.Code, ev.ID, dropped))
				}
			}
			applyQuoteNames(st, &ev)
			list = append(list, ev)
		}
		file := indexFile{V: 1, Code: def.Code, Name: def.Name, Bars: bars, Events: list}
		// manifest 里的路径是 URL，必须用 /，否则 Windows 上生成的 \ 无法在浏览器里取到。
		name := path.Join("index", def.Code+".msgpack")
		if err := writeMsgpack(filepath.Join(opt.OutDir, "index", def.Code+".msgpack"), &file); err != nil {
			return nil, err
		}
		entry := IndexEntry{
			Code:       def.Code,
			Name:       def.Name,
			Family:     def.Family,
			File:       name,
			HasWeights: def.HasFull,
			EventCount: len(list),
			FundCount:  fundCounts[def.Code],
			Warnings:   indexWarnings[def.Code],
		}
		if len(list) > 0 {
			entry.FirstEvent = list[0].EffectiveDate
			entry.LastEvent = list[len(list)-1].EffectiveDate
		}
		manifest.Indices = append(manifest.Indices, entry)
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opt.OutDir, "manifest.json"), append(raw, '\n'), 0o644); err != nil {
		return nil, err
	}
	if err := writeEvents(opt.OutDir, events); err != nil {
		return nil, err
	}
	return manifest, nil
}

// writeEvents 把原始事件文件一并写进数据集，站点即可直接提供
// <data-base>/events/<code>.json；本地 ict update --seed-url 用它补齐首次运行的空白数据目录。
func writeEvents(outDir string, files map[string]*model.EventsFile) error {
	if len(files) == 0 {
		return nil
	}
	dir := filepath.Join(outDir, "events")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	codes := make([]string, 0, len(files))
	for code := range files {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		raw, err := json.MarshalIndent(files[code], "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, code+".json"), append(raw, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func buildCalendar(st *store.Store, start model.Date) []model.Date {
	set := map[model.Date]bool{}
	for _, def := range model.Indices {
		if series, ok := st.Pick(def.Code); ok {
			for _, b := range series.Price {
				// 个别源会在周末/休市日给出脏数据（例如周六收盘），混进日历会把
				// 所有个股都推后一天并误标成“行情中止”，这里直接过滤掉周末。
				if b.Date >= start && isTradingDay(b.Date) {
					set[b.Date] = true
				}
			}
		}
	}
	out := make([]model.Date, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func isTradingDay(d model.Date) bool {
	wd := d.Time().Weekday()
	return wd != time.Saturday && wd != time.Sunday
}

func collectCodes(events map[string]*model.EventsFile) []string {
	set := map[string]bool{}
	for _, file := range events {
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

// collectCodeOwners 记录每个成分股被哪些指数的事件引用，用于把个股层面的
// 数据缺失警告归到受影响的指数，而不是让所有页面都看到。
func collectCodeOwners(events map[string]*model.EventsFile) map[string][]string {
	owners := map[string]map[string]bool{}
	add := func(code, index string) {
		if owners[code] == nil {
			owners[code] = map[string]bool{}
		}
		owners[code][index] = true
	}
	for index, file := range events {
		for _, ev := range file.Events {
			for _, m := range ev.Added {
				add(m.Code, index)
			}
			for _, m := range ev.Removed {
				add(m.Code, index)
			}
			if ev.Before != nil {
				for code := range ev.Before.Weights {
					add(code, index)
				}
			}
			if ev.After != nil {
				for code := range ev.After.Weights {
					add(code, index)
				}
			}
		}
	}
	out := make(map[string][]string, len(owners))
	for code, set := range owners {
		list := make([]string, 0, len(set))
		for index := range set {
			list = append(list, index)
		}
		sort.Strings(list)
		out[code] = list
	}
	return out
}

// alignStock 把一只股票的原始/复权序列对齐到日历，并修正拆股。
func alignStock(series *model.Series, calendar []model.Date, index map[model.Date]int) (stockCol, bool) {
	if len(series.Price) == 0 {
		return stockCol{}, false
	}
	rawByDate := make(map[model.Date]float64, len(series.Price))
	for _, b := range series.Price {
		rawByDate[b.Date] = b.Close
	}
	adjByDate := make(map[model.Date]float64, len(series.Total))
	for _, b := range series.Total {
		adjByDate[b.Date] = b.Close
	}

	startIdx := -1
	for _, b := range series.Price {
		if i, ok := index[b.Date]; ok {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		return stockCol{}, false
	}

	n := len(calendar) - startIdx
	prices := make([]float32, n)
	totals := make([]float32, n)
	var (
		lastPrice, lastTotal float64
		prevRatio            float64
		prevRaw, prevAdj     float64
		splitFactor          = 1.0
		adjScale             = 1.0
		lastReal             = startIdx
	)
	for i := startIdx; i < len(calendar); i++ {
		date := calendar[i]
		raw, hasRaw := rawByDate[date]
		adj, hasAdj := adjByDate[date]
		if hasRaw && raw > 0 {
			if hasAdj && adj > 0 {
				ratio := adj / raw
				if prevRatio > 0 && prevRaw > 0 && prevAdj > 0 {
					f := ratio / prevRatio
					if math.Abs(math.Log(f)) >= math.Log(1.15) {
						if math.Abs(math.Log(raw/prevRaw)) < math.Log(1.10) {
							// 原始价几乎没动、后复权却跳变：是复权基准换了（数据源把新的
							// 复权因子只套在断点之后），把后续复权值折回旧基准，否则会被
							// 当成拆股放大，页面出现一天涨跌数倍的假行情。
							adjScale *= 1 / f
						} else {
							// 原始价自己跳变：真实拆股/合股（或拆股叠加当日行情），
							// 用比例把原始价接回复权口径。
							splitFactor *= f
						}
					}
				}
				prevRatio = ratio
				prevRaw = raw
				prevAdj = adj
				lastTotal = adj * adjScale
			}
			lastPrice = raw * splitFactor
			lastReal = i
		} else if hasAdj && adj > 0 {
			lastTotal = adj * adjScale
		}
		prices[i-startIdx] = float32(lastPrice)
		totals[i-startIdx] = float32(lastTotal)
	}
	return stockCol{
		Start:    startIdx,
		LastReal: lastReal,
		Price:    float32Bytes(prices),
		Total:    float32Bytes(totals),
	}, true
}

func alignBars(bars []model.Bar, calendar []model.Date, index map[model.Date]int) (barsCol, bool) {
	if len(bars) == 0 || len(calendar) == 0 {
		return barsCol{}, false
	}
	startIdx := -1
	for _, b := range bars {
		if i, ok := index[b.Date]; ok {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		return barsCol{}, false
	}
	byDate := make(map[model.Date]float64, len(bars))
	for _, b := range bars {
		byDate[b.Date] = b.Close
	}
	out := make([]float32, len(calendar)-startIdx)
	var last float64
	for i := startIdx; i < len(calendar); i++ {
		if v, ok := byDate[calendar[i]]; ok && v > 0 {
			last = v
		}
		out[i-startIdx] = float32(last)
	}
	return barsCol{Start: startIdx, Close: float32Bytes(out)}, true
}

func keepKnown(weights map[string]float64, st *store.Store) (map[string]float64, int) {
	out := make(map[string]float64, len(weights))
	dropped := 0
	for code, w := range weights {
		if st.Has(code) {
			out[code] = w
		} else {
			dropped++
		}
	}
	return out, dropped
}

func keepKnownNames(names map[string]string, weights map[string]float64) map[string]string {
	if names == nil {
		return nil
	}
	out := make(map[string]string, len(names))
	for code, name := range names {
		if _, ok := weights[code]; ok {
			out[code] = name
		}
	}
	return out
}

// applyQuoteNames 用行情面板里的中文名覆盖 HSI 公告原文的英文简称。
// 公告 PDF 是唯一的中文名来源不可用（中文字形没有 ToUnicode），
// 而行情源返回的就是中文名；查不到时保留公告原名。
func applyQuoteNames(st *store.Store, ev *model.Event) {
	rename := func(members []model.Member) {
		for i := range members {
			if name := st.Name(members[i].Code); name != "" {
				members[i].Name = name
			}
		}
	}
	rename(ev.Added)
	rename(ev.Removed)
	renameSnapshot := func(snapshot *model.Snapshot) {
		if snapshot == nil {
			return
		}
		if snapshot.Names == nil {
			snapshot.Names = make(map[string]string, len(snapshot.Weights))
		}
		for code := range snapshot.Weights {
			if name := st.Name(code); name != "" {
				snapshot.Names[code] = name
			}
		}
	}
	renameSnapshot(ev.Before)
	renameSnapshot(ev.After)
}

func writeMsgpack(path string, value any) error {
	raw, err := msgpack.Marshal(value)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// fundsDoc 是前端读取的 funds.json：按指数分组的挂钩基金列表。
type fundsDoc struct {
	V         int                       `json:"v"`
	AsOf      int                       `json:"asOf"`
	UpdatedAt string                    `json:"updatedAt,omitempty"`
	Indices   map[string][]funds.Record `json:"indices"`
}

func writeFunds(dataDir, outDir string, asOf int) (map[string]int, []string, error) {
	counts := map[string]int{}
	doc := fundsDoc{V: 1, AsOf: asOf, Indices: map[string][]funds.Record{}}
	var warnings []string

	reg, err := funds.Load(dataDir)
	if err != nil {
		warnings = append(warnings, "挂钩基金注册表读取失败: "+err.Error())
	} else {
		doc.UpdatedAt = reg.UpdatedAt
		for _, def := range model.Indices {
			records := reg.IndexRecords(def.Code)
			doc.Indices[def.Code] = records
			counts[def.Code] = len(records)
		}
	}

	raw, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		return nil, warnings, err
	}
	target := filepath.Join(outDir, "funds.json")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return nil, warnings, err
	}
	if err := os.Rename(tmp, target); err != nil {
		return nil, warnings, err
	}
	return counts, warnings, nil
}

func int32Bytes(dates []model.Date) []byte {
	out := make([]byte, len(dates)*4)
	for i, d := range dates {
		binary.LittleEndian.PutUint32(out[i*4:], uint32(d))
	}
	return out
}

func float32Bytes(values []float32) []byte {
	out := make([]byte, len(values)*4)
	for i, v := range values {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}
