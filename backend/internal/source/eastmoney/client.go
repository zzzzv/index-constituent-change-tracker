// Package eastmoney 抓取东方财富的港股指数与个股日线。
//
// 接口来自网页行情中心的公开 kline 接口（参考 akshare 的 index_hk_daily_em）：
// https://push2his.eastmoney.com/api/qt/stock/kline/get?secid=<market>.<code>&klt=101&fqt=<0|2>
package eastmoney

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

const (
	Host      = "push2his.eastmoney.com"
	klineBase = "https://push2his.eastmoney.com/api/qt/stock/kline/get"
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	referer   = "https://quote.eastmoney.com/"
	ut        = "f057cbcbce2a86e2866ab8877db1d059"
)

// Client 是并发安全的行情客户端。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
	sem     chan struct{}
}

// New 创建客户端；concurrency 控制同时打开的连接数。
func New(concurrency int) *Client {
	if concurrency < 1 {
		concurrency = 1
	}
	return &Client{
		HTTP: &http.Client{Timeout: 25 * time.Second},
		Limiter: ratelimit.New(400*time.Millisecond, map[string]time.Duration{
			Host:           350 * time.Millisecond,
			fundListHost:   400 * time.Millisecond,
			fundDetailHost: 150 * time.Millisecond,
		}),
		sem: make(chan struct{}, concurrency),
	}
}

// SetInterval 调整对东财的最小请求间隔（用于限流后放慢速度）。
func (c *Client) SetInterval(d time.Duration) {
	if d > 0 {
		c.Limiter.SetMin(Host, d)
	}
}

// Result 是一次 kline 请求的结果。
type Result struct {
	Code string
	Name string
	Bars []model.Bar
}

type klineResponse struct {
	RC   int `json:"rc"`
	Data *struct {
		Code   string   `json:"code"`
		Name   string   `json:"name"`
		Klines []string `json:"klines"`
	} `json:"data"`
}

// Kline 拉取 [begin, end] 的日线；fqt=0 不复权，fqt=2 后复权。
func (c *Client) Kline(ctx context.Context, secid string, fqt int, begin, end model.Date) (Result, error) {
	q := url.Values{}
	q.Set("secid", secid)
	q.Set("klt", "101")
	q.Set("fqt", strconv.Itoa(fqt))
	q.Set("beg", "0")
	if begin > 0 {
		q.Set("beg", strconv.Itoa(int(begin)))
	}
	q.Set("end", "20500101")
	if end > 0 {
		q.Set("end", strconv.Itoa(int(end)))
	}
	q.Set("lmt", "10000")
	q.Set("fields1", "f1,f2,f3,f4,f5,f6")
	q.Set("fields2", "f51,f52,f53,f54,f55,f56,f57")
	q.Set("ut", ut)

	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		res, retry, err := c.once(ctx, secid, q)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if !retry {
			return Result{}, err
		}
	}
	return Result{}, lastErr
}

func (c *Client) once(ctx context.Context, secid string, q url.Values) (Result, bool, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return Result{}, false, ctx.Err()
	}
	if err := c.Limiter.Wait(ctx, Host); err != nil {
		return Result{}, false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, klineBase+"?"+q.Encode(), nil)
	if err != nil {
		return Result{}, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Result{}, true, fmt.Errorf("%s 请求失败: %w", secid, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
		c.Limiter.Cooldown(Host, 60*time.Second)
		return Result{}, true, fmt.Errorf("%s HTTP %d（已冷却 60s）", secid, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return Result{}, true, fmt.Errorf("%s HTTP %d", secid, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return Result{}, true, err
	}
	var parsed klineResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, true, fmt.Errorf("%s 响应不是 JSON: %w", secid, err)
	}
	if parsed.Data == nil {
		// 区间内没有数据（停牌/退市）不是错误。
		return Result{Code: secid}, false, nil
	}
	out := Result{Code: parsed.Data.Code, Name: parsed.Data.Name, Bars: make([]model.Bar, 0, len(parsed.Data.Klines))}
	for _, line := range parsed.Data.Klines {
		parts := strings.Split(line, ",")
		if len(parts) < 3 {
			continue
		}
		d, err := model.ParseDate(parts[0])
		if err != nil {
			continue
		}
		close, err := strconv.ParseFloat(parts[2], 64)
		if err != nil {
			continue
		}
		out.Bars = append(out.Bars, model.Bar{Date: d, Close: close})
	}
	return out, false, nil
}

// StockSecID 把 4~5 位港股代码转成东财 secid。
func StockSecID(code string) string {
	code = strings.TrimSpace(code)
	for len(code) < 5 {
		code = "0" + code
	}
	return "116." + code
}

// NormalizeStockCode 统一成 5 位。
func NormalizeStockCode(code string) string {
	code = strings.TrimSpace(code)
	for len(code) < 5 {
		code = "0" + code
	}
	return code
}

// ErrNoData 表示接口正常但没有数据。
var ErrNoData = errors.New("no data")
