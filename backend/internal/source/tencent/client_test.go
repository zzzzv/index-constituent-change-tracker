package tencent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"index-tracker/internal/model"
)

func TestParseBars(t *testing.T) {
	rows := [][]json.RawMessage{
		{json.RawMessage(`"2026-12-02"`), json.RawMessage(`"1"`), json.RawMessage(`"88.5"`)},
		{json.RawMessage(`"2026-12-03"`), json.RawMessage(`"2"`), json.RawMessage(`"89.25"`)},
		{json.RawMessage(`"bad-date"`), json.RawMessage(`"3"`), json.RawMessage(`"90"`)},
		{json.RawMessage(`"2026-12-04"`), json.RawMessage(`"4"`), json.RawMessage(`"0"`)},
	}
	bars := parseBars(rows)
	if len(bars) != 2 {
		t.Fatalf("bars = %+v", bars)
	}
	if bars[0].Date != model.Date(20261202) || bars[0].Close != 88.5 {
		t.Fatalf("first = %+v", bars[0])
	}
}

func TestKlineHandlesEmptyDataArray(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":[]}`))
	}))
	defer server.Close()

	client := New()
	client.BaseURL = server.URL + "/appstock/app/"
	result, err := client.Kline(context.Background(), "hk00011", false, 20261201, 20261204)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Bars) != 0 {
		t.Fatalf("bars = %+v", result.Bars)
	}
}

func TestKlineReadsRawAndAdjusted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("param")
		if !strings.HasPrefix(param, "hk00700,day,2026-12-01,2026-12-04,1000,") {
			t.Errorf("param = %q", param)
		}
		body := `{"code":0,"msg":"","data":{"hk00700":{"qt":{"hk00700":["116","腾讯控股","00700"]},"day":[["2026-12-01","1","400.0"],["2026-12-02","2","405.0"]]}}}`
		if strings.Contains(r.URL.Path, "hkfqkline") {
			body = `{"code":0,"msg":"","data":{"hk00700":{"qt":{"hk00700":["116","腾讯控股","00700"]},"hfqday":[["2026-12-01","1","500.0"],["2026-12-02","2","506.25"]]}}}`
			if !strings.Contains(param, ",hfq") {
				t.Errorf("adjusted param = %q", param)
			}
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	client := New()
	client.BaseURL = server.URL + "/appstock/app/"

	raw, err := client.Kline(context.Background(), "hk00700", false, 20261201, 20261204)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw.Bars) != 2 || raw.Name != "腾讯控股" {
		t.Fatalf("raw = %+v", raw)
	}
	if raw.Bars[1].Close != 405 {
		t.Fatalf("raw bars = %+v", raw.Bars)
	}

	adj, err := client.Kline(context.Background(), "hk00700", true, 20261201, 20261204)
	if err != nil {
		t.Fatal(err)
	}
	if len(adj.Bars) != 2 || adj.Bars[0].Close != 500 {
		t.Fatalf("adj = %+v", adj)
	}
}
