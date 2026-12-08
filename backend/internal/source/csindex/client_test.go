package csindex

import "testing"

func TestParsePerf(t *testing.T) {
	body := []byte(`{"code":"200","msg":"Success","data":[
		{"tradeDate":"20261207","indexCode":"931637","indexNameCnAll":"中证港股通互联网指数","close":569.85},
		{"tradeDate":"20261208","indexCode":"931637","indexNameCnAll":"中证港股通互联网指数","close":580.93},
		{"tradeDate":"bad","indexCode":"931637","close":1},
		{"tradeDate":"20261209","indexCode":"931637","close":0}
	]}`)

	res, err := parsePerf(body, "931637")
	if err != nil {
		t.Fatalf("parsePerf: %v", err)
	}
	if res.Code != "931637" || res.Name != "中证港股通互联网指数" {
		t.Errorf("unexpected header: %+v", res)
	}
	if len(res.Bars) != 2 {
		t.Fatalf("want 2 bars, got %d: %+v", len(res.Bars), res.Bars)
	}
	if res.Bars[0].Date != 20261207 || res.Bars[0].Close != 569.85 {
		t.Errorf("unexpected first bar: %+v", res.Bars[0])
	}
	if res.Bars[1].Date != 20261208 || res.Bars[1].Close != 580.93 {
		t.Errorf("unexpected last bar: %+v", res.Bars[1])
	}
}

func TestParsePerfEmptyAndError(t *testing.T) {
	res, err := parsePerf([]byte(`{"code":"200","msg":"Success","data":[]}`), "931573")
	if err != nil {
		t.Fatalf("parsePerf empty: %v", err)
	}
	if len(res.Bars) != 0 {
		t.Errorf("want no bars, got %d", len(res.Bars))
	}

	if _, err := parsePerf([]byte(`{"code":"400","msg":"Parameter Errors","data":null}`), "931573"); err == nil {
		t.Fatal("want error for non-200 code")
	}
}
