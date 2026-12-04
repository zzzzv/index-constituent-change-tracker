package xueqiu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

func newTestClient(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	c := New()
	c.HomeURL = srv.URL + "/"
	c.BaseURL = srv.URL + "/v5/stock/"
	c.Limiter = ratelimit.New(time.Millisecond, nil)
	return c
}

func msOf(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 0, 0, 0, 0, hkt).UnixMilli()
}

func TestKlineParsesBarsInHKTime(t *testing.T) {
	var gotBegin, gotType, gotSymbol string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "xq_a_token", Value: "tok", Path: "/"})
		fmt.Fprint(w, "<html></html>")
	})
	mux.HandleFunc("GET /v5/stock/chart/kline.json", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotBegin, gotType, gotSymbol = q.Get("begin"), q.Get("type"), q.Get("symbol")
		fmt.Fprintf(w, `{"data":{"symbol":"HKHSI","column":["timestamp","volume","open","high","low","close"],"item":[[%d,1,1,1,1,100.5],[%d,1,1,1,1,101.5]]}}`,
			msOf(2026, 11, 25), msOf(2026, 11, 26))
	})
	c := newTestClient(t, mux)

	res, err := c.Kline(context.Background(), "HKHSI", false, model.Date(20260101), model.Date(20261126))
	if err != nil {
		t.Fatalf("Kline 失败: %v", err)
	}
	if gotSymbol != "HKHSI" || gotType != "normal" {
		t.Fatalf("请求参数不对: symbol=%q type=%q", gotSymbol, gotType)
	}
	wantBegin := fmt.Sprint(time.Date(2026, 11, 27, 0, 0, 0, 0, hkt).UnixMilli())
	if gotBegin != wantBegin {
		t.Fatalf("begin 应为 end+1 天，得到 %s，期望 %s", gotBegin, wantBegin)
	}
	if len(res.Bars) != 2 {
		t.Fatalf("应有 2 根日线，得到 %d", len(res.Bars))
	}
	if res.Bars[0].Date != model.Date(20261125) || res.Bars[1].Date != model.Date(20261126) {
		t.Fatalf("日期解析错误: %+v", res.Bars)
	}
	if res.Bars[0].Close != 100.5 || res.Bars[1].Close != 101.5 {
		t.Fatalf("收盘价解析错误: %+v", res.Bars)
	}
}

func TestKlineRefreshesTokenOn400016(t *testing.T) {
	var homeHits, klineHits int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&homeHits, 1)
		http.SetCookie(w, &http.Cookie{Name: "xq_a_token", Value: fmt.Sprintf("tok%d", n), Path: "/"})
		fmt.Fprint(w, "<html></html>")
	})
	mux.HandleFunc("GET /v5/stock/chart/kline.json", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&klineHits, 1)
		if n == 1 {
			fmt.Fprint(w, `{"error_code":400016,"error_description":"遇到错误，请刷新页面或者重新登录帐号后再试"}`)
			return
		}
		fmt.Fprintf(w, `{"data":{"symbol":"00700","column":["timestamp","close"],"item":[[%d,352.0]]}}`, msOf(2026, 11, 25))
	})
	c := newTestClient(t, mux)

	res, err := c.Kline(context.Background(), "00700", false, model.Date(20261101), model.Date(20261126))
	if err != nil {
		t.Fatalf("Kline 应重试成功: %v", err)
	}
	if len(res.Bars) != 1 || res.Bars[0].Close != 352 {
		t.Fatalf("解析结果不对: %+v", res.Bars)
	}
	if homeHits != 2 {
		t.Fatalf("token 失效后应重新握手一次，首页访问 %d 次", homeHits)
	}
}

func TestKlineHandlesEmptyData(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "xq_a_token", Value: "tok", Path: "/"})
	})
	mux.HandleFunc("GET /v5/stock/chart/kline.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	})
	c := newTestClient(t, mux)

	res, err := c.Kline(context.Background(), "09999", false, model.Date(20261101), model.Date(20261126))
	if err != nil {
		t.Fatalf("空数据不应报错: %v", err)
	}
	if len(res.Bars) != 0 {
		t.Fatalf("应为空，得到 %+v", res.Bars)
	}
}

func TestName(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "xq_a_token", Value: "tok", Path: "/"})
	})
	mux.HandleFunc("GET /v5/stock/quote.json", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("symbol"); got != "HKHSIII" {
			t.Errorf("symbol 应为 HKHSIII，得到 %q", got)
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]any{"quote": map[string]any{"name": "恒生互联网科技业指数"}}})
		w.Write(b)
	})
	c := newTestClient(t, mux)

	name, err := c.Name(context.Background(), "HKHSIII")
	if err != nil {
		t.Fatalf("Name 失败: %v", err)
	}
	if name != "恒生互联网科技业指数" {
		t.Fatalf("名称解析错误: %q", name)
	}
}
