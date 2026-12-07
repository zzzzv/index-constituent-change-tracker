package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vmihailenco/msgpack/v5"

	"index-tracker/internal/model"
)

func mustDate(t *testing.T, s string) model.Date {
	t.Helper()
	d, err := model.ParseDate(s)
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return d
}

func bar(date model.Date, close float64) model.Bar {
	return model.Bar{Date: date, Close: close}
}

// 同一个代码的两个源必须落在各自的桶里，互不污染。
func TestMergeKeepsSourcesSeparate(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-12-04")
	d2 := mustDate(t, "2026-12-07")

	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d1, 21.14)}, []model.Bar{bar(d1, 185.18)})
	s.Merge("00883", "中国海洋石油", "eastmoney", []model.Bar{bar(d2, 21.30)}, []model.Bar{bar(d2, 632.50)})

	buckets := s.Series["00883"]
	if len(buckets) != 2 {
		t.Fatalf("buckets = %d, want 2", len(buckets))
	}
	if got := seriesLast(buckets["tencent"]); got != d1 {
		t.Errorf("tencent last = %d, want %d", got, d1)
	}
	if got := buckets["tencent"].Price[0].Close; got != 21.14 {
		t.Errorf("tencent price = %v, want 21.14", got)
	}
	if got := buckets["tencent"].Total[0].Close; got != 185.18 {
		t.Errorf("tencent total = %v, want 185.18（不能被东财的复权价覆盖）", got)
	}
	if got := s.Last("00883", "eastmoney"); got != d2 {
		t.Errorf("eastmoney last = %d, want %d", got, d2)
	}
	if got := s.PrimarySource("00883"); got != "eastmoney" {
		t.Errorf("primary = %q, want eastmoney", got)
	}
}

// Pick 优先最新日期，其次 bar 数，再其次 primary，最后按源名排序，保证结果确定。
func TestPickOrdering(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-12-04")
	d2 := mustDate(t, "2026-12-07")

	s.Merge("00700", "腾讯控股", "tencent", []model.Bar{bar(d1, 334.4)}, nil)
	s.Merge("00700", "腾讯控股", "eastmoney", []model.Bar{bar(d1, 334.4), bar(d2, 339.2)}, nil)

	picked, ok := s.Pick("00700")
	if !ok || picked.Source != "eastmoney" {
		t.Fatalf("picked = %v, want eastmoney", picked.Source)
	}

	// 两条序列日期与长度相同：primary 胜出。
	s.Merge("00005", "汇丰控股", "tencent", []model.Bar{bar(d1, 100)}, nil)
	s.Merge("00005", "汇丰控股", "eastmoney", []model.Bar{bar(d1, 100)}, nil)
	s.Merge("00005", "汇丰控股", "tencent", []model.Bar{bar(d1, 100)}, nil) // 记为 primary
	picked, ok = s.Pick("00005")
	if !ok || picked.Source != "tencent" {
		t.Fatalf("picked = %v, want tencent（primary）", picked.Source)
	}
}

// 换源后只补了一天的半条序列不能被选中，否则整段历史会丢。
func TestPickSkipsIncompleteSeries(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var tencent []model.Bar
	for i := 0; i < 5; i++ {
		tencent = append(tencent, bar(mustDate(t, "2026-11-30").AddDays(i), 21.0+float64(i)/10))
	}
	s.Merge("00883", "中国海洋石油", "tencent", tencent, nil)
	s.Merge("00883", "中国海洋石油", "eastmoney", []model.Bar{bar(mustDate(t, "2026-12-07"), 21.3)}, nil)

	picked, ok := s.Pick("00883")
	if !ok || picked.Source != "tencent" {
		t.Fatalf("picked = %v, want tencent（东财只有一天，回补未完成）", picked.Source)
	}
}

// v1（按代码单序列）的 history 与切片要能读成 legacy 桶，不丢数据。
func TestLegacyFormatLoads(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, quotesDir, "daily"), 0o755); err != nil {
		t.Fatal(err)
	}
	d1 := mustDate(t, "2026-12-04")

	old := legacyHistoryFile{
		V:       1,
		Updated: int(time.Now().Unix()),
		Series: map[string]*model.Series{
			"00883": {
				Code:   "00883",
				Name:   "中国海洋石油",
				Source: "eastmoney",
				Price:  []model.Bar{bar(d1, 21.14)},
				Total:  []model.Bar{bar(d1, 185.18)},
			},
		},
	}
	raw, err := msgpack.Marshal(&old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, quotesDir, historyName), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	buckets := s.Series["00883"]
	if _, ok := buckets[LegacySource]; !ok {
		t.Fatalf("legacy 桶缺失: %+v", buckets)
	}
	if got := s.Last("00883", LegacySource); got != d1 {
		t.Errorf("legacy last = %d, want %d", got, d1)
	}
	if picked, ok := s.Pick("00883"); !ok || picked.Source != LegacySource {
		t.Errorf("pick = %v, want legacy", picked)
	}
}

// 真实源覆盖到 legacy 之后，落盘时丢掉混源的 legacy。
func TestLegacyDroppedOnceCovered(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-12-04")
	d2 := mustDate(t, "2026-12-07")
	s.Merge("00883", "中国海洋石油", LegacySource, []model.Bar{bar(d1, 21.14)}, []model.Bar{bar(d1, 185.18)})
	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d1, 21.14), bar(d2, 21.30)}, []model.Bar{bar(d1, 185.18), bar(d2, 185.98)})
	if err := s.Save(true, false); err != nil {
		t.Fatalf("save: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	buckets := reopened.Series["00883"]
	if _, ok := buckets[LegacySource]; ok {
		t.Errorf("legacy 桶应被丢弃: %+v", buckets)
	}
	if got := seriesLast(buckets["tencent"]); got != d2 {
		t.Errorf("tencent last = %d, want %d", got, d2)
	}
}

// 真实源虽然更新到同一天，但 bar 数明显少于 legacy 时不能丢 legacy（回补没做完）。
func TestLegacyKeptUntilBackfillComplete(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-11-30")
	d2 := mustDate(t, "2026-12-01")
	d3 := mustDate(t, "2026-12-02")
	s.Merge("00883", "中国海洋石油", LegacySource, []model.Bar{bar(d1, 20), bar(d2, 21), bar(d3, 21.3)}, nil)
	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d3, 21.3)}, nil)

	if s.covered("00883", s.Series["00883"]) {
		t.Fatal("tencent 只有一天，不应该覆盖 legacy")
	}
}

// 落在 HistoryMax 之前的数据（补历史）必须触发 history 重写，不能只写切片。
func TestBackfillRewritesHistory(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-12-04")
	d2 := mustDate(t, "2026-12-07")
	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d2, 21.30)}, nil)
	if err := s.Save(true, false); err != nil {
		t.Fatalf("save: %v", err)
	}

	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d1, 21.14)}, nil)
	if !s.dirty {
		t.Fatal("补历史后 dirty 应为 true")
	}
	if err := s.Save(false, false); err != nil {
		t.Fatalf("save: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	series := reopened.Series["00883"]["tencent"]
	if len(series.Price) != 2 || series.Price[0].Date != d1 {
		t.Errorf("重开后序列 = %+v, 期望包含 %d", series.Price, d1)
	}
}

// 新日期的增量只写切片，重开后能合并回内存。
func TestSlicesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	d1 := mustDate(t, "2026-12-04")
	d2 := mustDate(t, "2026-12-07")
	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d1, 21.14)}, []model.Bar{bar(d1, 185.18)})
	if err := s.Save(true, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	s.Merge("00883", "中国海洋石油", "tencent", []model.Bar{bar(d2, 21.30)}, []model.Bar{bar(d2, 185.98)})
	if s.dirty {
		t.Fatal("新日期不应触发 history 重写")
	}
	if err := s.Save(false, false); err != nil {
		t.Fatalf("save: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	series := reopened.Series["00883"]["tencent"]
	if seriesLast(series) != d2 {
		t.Errorf("last = %d, want %d", seriesLast(series), d2)
	}
	if got := series.Total[len(series.Total)-1].Close; got != 185.98 {
		t.Errorf("total = %v, want 185.98", got)
	}
}
