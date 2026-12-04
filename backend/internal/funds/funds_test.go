package funds

import (
	"testing"

	"index-tracker/internal/model"
	"index-tracker/internal/source/etnet"
)

func TestMarketAndKind(t *testing.T) {
	cases := map[string]string{
		"513180": "sh",
		"159920": "sz",
		"501302": "sh",
		"000071": "of",
		"110031": "of",
	}
	for code, want := range cases {
		if got := marketOf(code); got != want {
			t.Errorf("marketOf(%s) = %s, want %s", code, got, want)
		}
	}

	kinds := map[string]string{
		"华夏恒生ETF联接A":        "联接",
		"平安恒生指数增强C":         "增强",
		"汇添富恒生指数(QDII-LOF)": "LOF",
		"恒生科技ETF华夏":         "ETF",
		"建信恒生科技指数发起(QDII)A": "指数",
	}
	for name, want := range kinds {
		if got := kindOf(name); got != want {
			t.Errorf("kindOf(%s) = %s, want %s", name, got, want)
		}
	}
}

func TestGroupProductsCollapsesCounters(t *testing.T) {
	products := []etnet.Product{
		{Code: "02800", Name: "TRACKER FUND", Currency: "HKD"},
		{Code: "82800", Name: "TRACKER FUND-R", Currency: "RMB"},
		{Code: "03115", Name: "ISHARESHSI", Currency: "USD"},
		{Code: "09115", Name: "ISHARESHSI-U", Currency: "USD"},
		{Code: "83115", Name: "ISHARESHSI-R", Currency: "RMB"},
	}
	def := model.IndexDef{Code: "HSI", Name: "恒生指数"}
	records := groupProducts(products, def)
	if len(records) != 2 {
		t.Fatalf("want 2 groups, got %d: %+v", len(records), records)
	}
	if records[0].Code != "02800" || records[0].Name != "TRACKER FUND" || records[0].Counters != 2 {
		t.Errorf("unexpected tracker group: %+v", records[0])
	}
	if records[1].Code != "03115" || records[1].Counters != 3 || records[1].Market != "hk" {
		t.Errorf("unexpected iShares group: %+v", records[1])
	}
}

func TestIndexRecordsSortsBySize(t *testing.T) {
	reg := &Registry{Funds: map[string]Record{
		"513180": {Code: "513180", Index: "HSTECH", Size: 10},
		"159740": {Code: "159740", Index: "HSTECH", Size: 30},
		"513330": {Code: "513330", Index: "HSIII", Size: 99},
	}}
	records := reg.IndexRecords("HSTECH")
	if len(records) != 2 || records[0].Code != "159740" {
		t.Fatalf("unexpected order: %+v", records)
	}
}
