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

// Store 是 history.msgpack 与 daily/*.json 合并后的内存视图。
type Store struct {
	Dir        string
	Series     map[string]*model.Series
	HistoryMax model.Date
	sliceDates []model.Date
	names      map[string]string
}

type historyFile struct {
	V       int                      `msgpack:"v"`
	Updated int                      `msgpack:"updated"`
	Series  map[string]*model.Series `msgpack:"series"`
}

type sliceFile struct {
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
	s := &Store{Dir: dir, Series: map[string]*model.Series{}, names: map[string]string{}}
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
	if err := msgpack.Unmarshal(raw, &hf); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	for code, series := range hf.Series {
		s.Series[code] = series
		if series.Name != "" {
			s.names[code] = series.Name
		}
		for _, b := range series.Price {
			if b.Date > s.HistoryMax {
				s.HistoryMax = b.Date
			}
		}
		for _, b := range series.Total {
			if b.Date > s.HistoryMax {
				s.HistoryMax = b.Date
			}
		}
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
		var sf sliceFile
		if err := json.Unmarshal(raw, &sf); err != nil {
			return fmt.Errorf("解析日切片 %s 失败: %w", name, err)
		}
		date := model.Date(sf.Date)
		s.sliceDates = append(s.sliceDates, date)
		for code, q := range sf.Quotes {
			series := s.ensure(code)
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
	return nil
}

func (s *Store) ensure(code string) *model.Series {
	series, ok := s.Series[code]
	if !ok {
		series = &model.Series{Code: code}
		s.Series[code] = series
	}
	return series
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

// Last 返回该代码已有的最后日期。
func (s *Store) Last(code string) model.Date {
	series, ok := s.Series[code]
	if !ok {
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
func (s *Store) Merge(code, name, source string, raw, adj []model.Bar) {
	series := s.ensure(code)
	if name != "" {
		series.Name = name
		s.names[code] = name
	}
	if source != "" {
		series.Source = source
	}
	for _, b := range raw {
		series.Price = appendBar(series.Price, b)
	}
	for _, b := range adj {
		series.Total = appendBar(series.Total, b)
	}
}

// Source 返回该代码上次使用的数据源。
func (s *Store) Source(code string) string {
	if series, ok := s.Series[code]; ok {
		return series.Source
	}
	return ""
}

// Has 判断代码是否已存在。
func (s *Store) Has(code string) bool {
	_, ok := s.Series[code]
	return ok
}

// Save 落盘。full 或出现新代码时重写 history，否则只写新日期的切片。
func (s *Store) Save(full bool, forceHistory bool) error {
	rawDir := filepath.Join(s.Dir, quotesDir)
	if err := os.MkdirAll(filepath.Join(rawDir, "daily"), 0o755); err != nil {
		return err
	}
	if full || forceHistory {
		if err := s.writeHistory(); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(rawDir, "daily")); err != nil {
			return err
		}
		return os.MkdirAll(filepath.Join(rawDir, "daily"), 0o755)
	}
	return s.writeSlices()
}

func (s *Store) writeHistory() error {
	hf := historyFile{V: 1, Updated: int(time.Now().Unix()), Series: map[string]*model.Series{}}
	var max model.Date
	for code, series := range s.Series {
		if len(series.Price) == 0 && len(series.Total) == 0 {
			continue
		}
		sort.Slice(series.Price, func(i, j int) bool { return series.Price[i].Date < series.Price[j].Date })
		sort.Slice(series.Total, func(i, j int) bool { return series.Total[i].Date < series.Total[j].Date })
		hf.Series[code] = series
		for _, b := range series.Price {
			if b.Date > max {
				max = b.Date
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

func (s *Store) writeSlices() error {
	// 收集需要新写入的日期。
	dates := map[model.Date]map[string]sliceQuote{}
	for code, series := range s.Series {
		for _, b := range series.Price {
			if b.Date <= s.HistoryMax {
				continue
			}
			q := sliceQuote{Close: b.Close, Name: series.Name}
			if m, ok := dates[b.Date]; ok {
				cur := m[code]
				cur.Close = b.Close
				if cur.Name == "" {
					cur.Name = series.Name
				}
				m[code] = cur
			} else {
				dates[b.Date] = map[string]sliceQuote{code: q}
			}
		}
		for _, b := range series.Total {
			if b.Date <= s.HistoryMax {
				continue
			}
			m, ok := dates[b.Date]
			if !ok {
				// 只有复权价、没有原始价：忽略（正常不会发生）。
				continue
			}
			q := m[code]
			q.Adj = b.Close
			m[code] = q
		}
	}
	dir := filepath.Join(s.Dir, quotesDir, "daily")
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
	}
	return nil
}

// SliceDates 返回已加载的日切片日期，便于调试。
func (s *Store) SliceDates() []model.Date {
	out := append([]model.Date(nil), s.sliceDates...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
