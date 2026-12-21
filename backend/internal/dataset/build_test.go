package dataset

import (
	"encoding/binary"
	"math"
	"testing"

	"index-tracker/internal/model"
	"index-tracker/internal/store"
)

func decodeF32(t *testing.T, raw []byte) []float32 {
	t.Helper()
	if len(raw)%4 != 0 {
		t.Fatalf("float32 序列长度 %d 不是 4 的倍数", len(raw))
	}
	out := make([]float32, len(raw)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	return out
}

func testSeries(raw, adj []float64) *model.Series {
	series := &model.Series{Code: "TEST"}
	for i := range raw {
		d := model.Date(20260101 + i)
		series.Price = append(series.Price, model.Bar{Date: d, Close: raw[i]})
		if i < len(adj) {
			series.Total = append(series.Total, model.Bar{Date: d, Close: adj[i]})
		}
	}
	return series
}

func testCalendar(n int) ([]model.Date, map[model.Date]int) {
	dates := make([]model.Date, n)
	index := make(map[model.Date]int, n)
	for i := 0; i < n; i++ {
		dates[i] = model.Date(20260101 + i)
		index[dates[i]] = i
	}
	return dates, index
}

func assertSeries(t *testing.T, got []float32, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("长度 %d，期望 %d", len(got), len(want))
	}
	for i := range want {
		if math.Abs(float64(got[i])-want[i]) > 1e-3 {
			t.Fatalf("第 %d 个值 %.4f，期望 %.4f", i, got[i], want[i])
		}
	}
}

// 真实拆股：原始价腰斩、后复权连续，价格应被接回复权口径。
func TestAlignStockCorrectsSplit(t *testing.T) {
	series := testSeries(
		[]float64{100, 100, 100, 50, 50},
		[]float64{100, 100, 100, 100, 100},
	)
	dates, index := testCalendar(5)
	col, ok := alignStock(series, dates, index)
	if !ok {
		t.Fatal("alignStock 失败")
	}
	assertSeries(t, decodeF32(t, col.Price), []float64{100, 100, 100, 100, 100})
	assertSeries(t, decodeF32(t, col.Total), []float64{100, 100, 100, 100, 100})
}

// 后复权基准跳变：原始价不动、复权价突然放大，不能被当成拆股放大价格。
func TestAlignStockIgnoresAdjustedBasisBreak(t *testing.T) {
	series := testSeries(
		[]float64{10, 10, 10, 10, 10},
		[]float64{10, 10, 10, 50, 50},
	)
	dates, index := testCalendar(5)
	col, ok := alignStock(series, dates, index)
	if !ok {
		t.Fatal("alignStock 失败")
	}
	assertSeries(t, decodeF32(t, col.Price), []float64{10, 10, 10, 10, 10})
	assertSeries(t, decodeF32(t, col.Total), []float64{10, 10, 10, 10, 10})
}

// 普通行情：原始价与复权价同步下跌，不做任何修正。
func TestAlignStockLeavesNormalMoveAlone(t *testing.T) {
	series := testSeries(
		[]float64{10, 10, 8},
		[]float64{10, 10, 8},
	)
	dates, index := testCalendar(3)
	col, ok := alignStock(series, dates, index)
	if !ok {
		t.Fatal("alignStock 失败")
	}
	assertSeries(t, decodeF32(t, col.Price), []float64{10, 10, 8})
	assertSeries(t, decodeF32(t, col.Total), []float64{10, 10, 8})
}

// 复权价断点之后再次出现真实拆股，两个修正要能叠加。
func TestAlignStockHandlesBreakThenSplit(t *testing.T) {
	series := testSeries(
		[]float64{10, 10, 10, 5, 5},
		[]float64{10, 10, 30, 30, 30},
	)
	dates, index := testCalendar(5)
	col, ok := alignStock(series, dates, index)
	if !ok {
		t.Fatal("alignStock 失败")
	}
	// 第 3 天复权基准跳 3 倍（折回），第 4 天原始价腰斩（拆股 2 倍）。
	assertSeries(t, decodeF32(t, col.Price), []float64{10, 10, 10, 10, 10})
	assertSeries(t, decodeF32(t, col.Total), []float64{10, 10, 10, 10, 10})
}

func TestBuildCalendarSkipsWeekend(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// 2026-12-11 周五，12-12 周六，12-14 周一；周六脏数据不能进入日历。
	bars := []model.Bar{
		{Date: 20261211, Close: 100},
		{Date: 20261212, Close: 101},
		{Date: 20261214, Close: 102},
	}
	st.Merge("HSI", "恒生指数", "xueqiu", bars, nil)

	got := buildCalendar(st, 20261201)
	want := []model.Date{20261211, 20261214}
	if len(got) != len(want) {
		t.Fatalf("calendar = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calendar = %v, want %v", got, want)
		}
	}
}

func TestCollectCodeOwners(t *testing.T) {
	files := map[string]*model.EventsFile{
		"931637": {
			Code: "931637",
			Events: []model.Event{{
				ID:        "931637-20220613-semi-annual",
				IndexCode: "931637",
				Added:     []model.Member{{Code: "00020"}},
				Removed:   []model.Member{{Code: "01089"}},
			}},
		},
		"931573": {
			Code: "931573",
			Events: []model.Event{{
				ID:        "931573-20221212-semi-annual",
				IndexCode: "931573",
				Added:     []model.Member{{Code: "00020"}},
			}},
		},
	}
	owners := collectCodeOwners(files)
	if got := owners["00020"]; len(got) != 2 || got[0] != "931573" || got[1] != "931637" {
		t.Fatalf("00020 owners = %v", got)
	}
	if got := owners["01089"]; len(got) != 1 || got[0] != "931637" {
		t.Fatalf("01089 owners = %v", got)
	}
	if got := owners["99999"]; len(got) != 0 {
		t.Fatalf("unknown code owners = %v", got)
	}
}
