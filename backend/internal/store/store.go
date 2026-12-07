// Package store 负责原始行情的落盘：全量回补写 history.msgpack，日常增量写每日切片。
//
// 这样仓库每天只增加一个十几 KB 的 JSON，而不是重写几 MB 的面板文件。
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vmihailenco/msgpack/v5"

	"index-tracker/internal/model"
)

const (
	historyName = "history.msgpack"
	quotesDir   = "quotes"
)

// LegacySource 是 v1 单序列数据迁移后的占位源名。
// 旧格式没有记录每根 bar 的来源，混源的历史只能整体降级，等真实源重新覆盖。
const LegacySource = "legacy"

// Store 是 history.msgpack 与 daily/*.json 合并后的内存视图。
//
// 行情按「代码 → 数据源 → 序列」分桶：不同源的后复权基准互不相同，
// 一旦把两个源的 bar 混进同一条序列，拆股判定和收益计算都会被污染。
type Store struct {
	Dir        string
	Series     map[string]map[string]*model.Series
	Primary    map[string]string // 代码 → 最近一次成功抓取的源
	HistoryMax model.Date
	sliceDates []model.Date
	names      map[string]string
	dirty      bool // 有落在 HistoryMax 之前的数据，需要重写 history
}

type historyFile struct {
	V       int                                 `msgpack:"v"`
	Updated int                                 `msgpack:"updated"`
	Series  map[string]map[string]*model.Series `msgpack:"series"`
	Primary map[string]string                   `msgpack:"primary,omitempty"`
}

// legacyHistoryFile 是 v1（按代码单序列）格式。
type legacyHistoryFile struct {
	V       int                      `msgpack:"v"`
	Updated int                      `msgpack:"updated"`
	Series  map[string]*model.Series `msgpack:"series"`
}

type sliceFile struct {
	Date   int                              `json:"date"`
	Quotes map[string]map[string]sliceQuote `json:"quotes"`
}

// legacySliceFile 是 v1（不含源）的日切片格式。
type legacySliceFile struct {
	Date   int                   `json:"date"`
	Quotes map[string]sliceQuote `json:"quotes"`
}

type sliceQuote struct {
	Close float64 `json:"c"`
	Adj   float64 `json:"a,omitempty"`
	Name  string  `json:"n,omitempty"`
}

// Open 读取历史文件与全部日切片。
func Open(dir string) (*Store, error) {
	s := &Store{
		Dir:     dir,
		Series:  map[string]map[string]*model.Series{},
		Primary: map[string]string{},
		names:   map[string]string{},
	}
	if err := s.loadHistory(); err != nil {
		return nil, err
	}
	if err := s.loadSlices(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadHistory() error {
	path := filepath.Join(s.Dir, quotesDir, historyName)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var hf historyFile
	if err := msgpack.Unmarshal(raw, &hf); err == nil && hf.V >= 2 {
		for code, buckets := range hf.Series {
			for source, series := range buckets {
				s.put(code, source, series)
			}
		}
		for code, source := range hf.Primary {
			s.Primary[code] = source
		}
		return nil
	}
	// v1：一条序列混着多个源，无法还原每根 bar 的出处，整体归入 legacy。
	var old legacyHistoryFile
	if err := msgpack.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	for code, series := range old.Series {
		s.put(code, LegacySource, series)
	}
	return nil
}

func (s *Store) loadSlices() error {
	dir := filepath.Join(s.Dir, quotesDir, "daily")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		date, quotes, err := parseSlice(raw)
		if err != nil {
			return fmt.Errorf("解析日切片 %s 失败: %w", name, err)
		}
		s.sliceDates = append(s.sliceDates, date)
		if date > s.HistoryMax {
			s.HistoryMax = date
		}
		for code, bySource := range quotes {
			for source, q := range bySource {
				series := s.ensure(code, source)
				if q.Name != "" && series.Name == "" {
					series.Name = q.Name
					s.names[code] = q.Name
				}
				series.Price = appendBar(series.Price, model.Bar{Date: date, Close: q.Close})
				if q.Adj > 0 {
					series.Total = appendBar(series.Total, model.Bar{Date: date, Close: q.Adj})
				}
			}
		}
	}
	return nil
}

// parseSlice 同时兼容 v2（按源嵌套）与 v1（扁平、无源）两种日切片。
func parseSlice(raw []byte) (model.Date, map[string]map[string]sliceQuote, error) {
	var sf sliceFile
	if err := json.Unmarshal(raw, &sf); err == nil && len(sf.Quotes) > 0 {
		return model.Date(sf.Date), sf.Quotes, nil
	}
	var old legacySliceFile
	if err := json.Unmarshal(raw, &old); err != nil {
		return 0, nil, err
	}
	out := make(map[string]map[string]sliceQuote, len(old.Quotes))
	for code, q := range old.Quotes {
		out[code] = map[string]sliceQuote{LegacySource: q}
	}
	return model.Date(old.Date), out, nil
}

func (s *Store) put(code, source string, series *model.Series) {
	if series == nil {
		return
	}
	if source == "" {
		source = LegacySource
	}
	buckets := s.Series[code]
	if buckets == nil {
		buckets = map[string]*model.Series{}
		s.Series[code] = buckets
	}
	buckets[source] = series
	series.Source = source
	if series.Name != "" {
		s.names[code] = series.Name
	}
	if last := seriesLast(series); last > s.HistoryMax {
		s.HistoryMax = last
	}
}

func (s *Store) ensure(code, source string) *model.Series {
	if source == "" {
		source = LegacySource
	}
	buckets := s.Series[code]
	if buckets == nil {
		buckets = map[string]*model.Series{}
		s.Series[code] = buckets
	}
	series, ok := buckets[source]
	if !ok {
		series = &model.Series{Code: code, Source: source}
		buckets[source] = series
	}
	return series
}

// seriesLast 返回一条序列的最后一个日期。
func seriesLast(series *model.Series) model.Date {
	if series == nil {
		return 0
	}
	var last model.Date
	if n := len(series.Price); n > 0 {
		last = series.Price[n-1].Date
	}
	if n := len(series.Total); n > 0 && series.Total[n-1].Date > last {
		last = series.Total[n-1].Date
	}
	return last
}

func appendBar(bars []model.Bar, bar model.Bar) []model.Bar {
	n := len(bars)
	if n > 0 {
		if last := bars[n-1]; last.Date == bar.Date {
			bars[n-1] = bar
			return bars
		} else if last.Date > bar.Date {
			// 乱序插入（极少见），二分定位后覆盖。
			i := sort.Search(n, func(i int) bool { return bars[i].Date >= bar.Date })
			if i < n && bars[i].Date == bar.Date {
				bars[i] = bar
				return bars
			}
			bars = append(bars, model.Bar{})
			copy(bars[i+1:], bars[i:])
			bars[i] = bar
			return bars
		}
	}
	return append(bars, bar)
}

// Last 返回该代码在某个源上已有的最后日期。
func (s *Store) Last(code, source string) model.Date {
	buckets, ok := s.Series[code]
	if !ok {
		return 0
	}
	return seriesLast(buckets[source])
}

// Codes 返回全部已知代码。
func (s *Store) Codes() []string {
	out := make([]string, 0, len(s.Series))
	for code := range s.Series {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// Name 返回已知名称。
func (s *Store) Name(code string) string { return s.names[code] }

// Merge 写入一段行情；价格是不复权收盘，复权是后复权收盘。
// 只会写进 source 自己的序列，绝不与其它源的数据混在一起。
func (s *Store) Merge(code, name, source string, raw, adj []model.Bar) {
	if source == "" {
		source = LegacySource
	}
	series := s.ensure(code, source)
	if name != "" {
		series.Name = name
		s.names[code] = name
	}
	for _, b := range raw {
		if b.Date <= s.HistoryMax {
			s.dirty = true
		}
		series.Price = appendBar(series.Price, b)
	}
	for _, b := range adj {
		if b.Date <= s.HistoryMax {
			s.dirty = true
		}
		series.Total = appendBar(series.Total, b)
	}
	s.Primary[code] = source
}

// PrimarySource 返回该代码最近一次成功抓取的数据源。
func (s *Store) PrimarySource(code string) string { return s.Primary[code] }

// Has 判断代码是否已有任何源的数据。
func (s *Store) Has(code string) bool {
	buckets, ok := s.Series[code]
	if !ok {
		return false
	}
	for _, series := range buckets {
		if seriesLast(series) > 0 {
			return true
		}
	}
	return false
}

// Pick 在多个源的序列里挑一条用于出图：优先日期最新的，其次 bar 最多的，
// 再其次最近成功抓取的那个源，最后按名字排序保证结果确定。
//
// 不足最长序列一半 bar 的源直接跳过：那是换源后回补还没完成的半条序列，
// 用它出图会凭空丢掉前面几千个交易日。
func (s *Store) Pick(code string) (*model.Series, bool) {
	buckets := s.Series[code]
	if len(buckets) == 0 {
		return nil, false
	}
	maxBars := 0
	for _, series := range buckets {
		if n := len(series.Price); n > maxBars {
			maxBars = n
		}
	}
	if maxBars == 0 {
		return nil, false
	}
	primary := s.Primary[code]
	var best *model.Series
	bestSource := ""
	for source, series := range buckets {
		if seriesLast(series) == 0 {
			continue
		}
		if len(series.Price)*2 < maxBars {
			continue
		}
		if best == nil || betterSeries(series, source, best, bestSource, primary) {
			best, bestSource = series, source
		}
	}
	if best == nil {
		return nil, false
	}
	return best, true
}

func betterSeries(a *model.Series, aSource string, b *model.Series, bSource, primary string) bool {
	if la, lb := seriesLast(a), seriesLast(b); la != lb {
		return la > lb
	}
	if len(a.Price) != len(b.Price) {
		return len(a.Price) > len(b.Price)
	}
	if (aSource == primary) != (bSource == primary) {
		return aSource == primary
	}
	return aSource < bSource
}

// Save 落盘。full、出现新代码或有数据落在 HistoryMax 之前时重写 history，否则只写新日期的切片。
func (s *Store) Save(full bool, forceHistory bool) error {
	rawDir := filepath.Join(s.Dir, quotesDir)
	dailyDir := filepath.Join(rawDir, "daily")
	if err := os.MkdirAll(dailyDir, 0o755); err != nil {
		return err
	}
	if full || forceHistory || s.dirty {
		if err := s.writeHistory(); err != nil {
			return err
		}
		s.dirty = false
		if err := os.RemoveAll(dailyDir); err != nil {
			return err
		}
		return os.MkdirAll(dailyDir, 0o755)
	}
	return s.writeSlices()
}

func (s *Store) writeHistory() error {
	hf := historyFile{
		V:       2,
		Updated: int(time.Now().Unix()),
		Series:  map[string]map[string]*model.Series{},
		Primary: map[string]string{},
	}
	var max model.Date
	for code, buckets := range s.Series {
		for source, series := range buckets {
			if seriesLast(series) == 0 {
				continue
			}
			if source == LegacySource && s.covered(code, buckets) {
				// 真实源已经补齐同样长、同样新的历史，混源的旧序列可以丢掉。
				continue
			}
			sort.Slice(series.Price, func(i, j int) bool { return series.Price[i].Date < series.Price[j].Date })
			sort.Slice(series.Total, func(i, j int) bool { return series.Total[i].Date < series.Total[j].Date })
			if hf.Series[code] == nil {
				hf.Series[code] = map[string]*model.Series{}
			}
			hf.Series[code][source] = series
			if last := seriesLast(series); last > max {
				max = last
			}
		}
		entries, ok := hf.Series[code]
		if !ok || len(entries) == 0 {
			delete(hf.Series, code)
			continue
		}
		if source := s.Primary[code]; source != "" {
			if _, ok := entries[source]; ok {
				hf.Primary[code] = source
			}
		}
	}
	raw, err := msgpack.Marshal(&hf)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(s.Dir, quotesDir, historyName), raw, 0o644); err != nil {
		return err
	}
	s.HistoryMax = max
	return nil
}

// covered 判断该代码是否已有真实源完整覆盖了 legacy（不比它旧、也不比它短）。
func (s *Store) covered(code string, buckets map[string]*model.Series) bool {
	legacy := buckets[LegacySource]
	if seriesLast(legacy) == 0 {
		return true
	}
	for source, series := range buckets {
		if source == LegacySource {
			continue
		}
		if seriesLast(series) >= seriesLast(legacy) && len(series.Price) >= len(legacy.Price) {
			return true
		}
	}
	return false
}

func (s *Store) writeSlices() error {
	// 收集需要新写入的日期：date → code → source → quote。
	dates := map[model.Date]map[string]map[string]sliceQuote{}
	for code, buckets := range s.Series {
		for source, series := range buckets {
			if source == LegacySource && s.covered(code, buckets) {
				continue
			}
			for _, b := range series.Price {
				if b.Date <= s.HistoryMax {
					continue
				}
				if dates[b.Date] == nil {
					dates[b.Date] = map[string]map[string]sliceQuote{}
				}
				bySource := dates[b.Date][code]
				if bySource == nil {
					bySource = map[string]sliceQuote{}
					dates[b.Date][code] = bySource
				}
				bySource[source] = sliceQuote{Close: b.Close, Name: series.Name}
			}
			for _, b := range series.Total {
				if b.Date <= s.HistoryMax {
					continue
				}
				bySource := dates[b.Date][code]
				if bySource == nil {
					continue
				}
				q, ok := bySource[source]
				if !ok {
					// 只有复权价、没有原始价：忽略（正常不会发生）。
					continue
				}
				q.Adj = b.Close
				bySource[source] = q
			}
		}
	}
	dir := filepath.Join(s.Dir, quotesDir, "daily")
	var max model.Date
	for date, quotes := range dates {
		sf := sliceFile{Date: int(date), Quotes: quotes}
		raw, err := json.Marshal(&sf)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, date.String()+".json")
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return err
		}
		if date > max {
			max = date
		}
	}
	// 让调用方拿到最新的 asOf（update 用它写 meta.json）。
	if max > s.HistoryMax {
		s.HistoryMax = max
	}
	return nil
}

// SliceDates 返回已加载的日切片日期，便于调试。
func (s *Store) SliceDates() []model.Date {
	out := append([]model.Date(nil), s.sliceDates...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
