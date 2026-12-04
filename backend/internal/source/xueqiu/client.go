// Package xueqiu 是东财、腾讯都不可用时（被 WAF 拦截）的港股行情后备源。
//
// 雪球要求先访问首页取得 xq_a_token 等 cookie，再调用 kline 接口；token 失效时
// 返回 error_code=400016，客户端会重新取一次 cookie 再试。
//
// 日线接口用负 count 作为“从 begin 往前取”的窗口，单页最多约 1200 根；
// 客户端按页向前翻，拼出完整区间。
package xueqiu

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

const (
	Host      = "stock.xueqiu.com"
	homeURL   = "https://xueqiu.com/"
	baseURL   = "https://stock.xueqiu.com/v5/stock/"
	pageSize  = 1200
	maxPages  = 8
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"
	referer   = "https://xueqiu.com/"

	// errToken 表示 cookie 缺失或过期，需要重新访问首页。
	errToken = "雪球 token 失效"
)

var hkt = time.FixedZone("HKT", 8*3600)

// Client 是并发安全的雪球行情客户端。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
	BaseURL string
	HomeURL string

	mu      sync.Mutex
	hasCook bool

	sem chan struct{}
}

// New 创建客户端；雪球按 cookie 限流，保持单连接和 350ms 间隔。
func New() *Client {
	jar, _ := cookiejar.New(nil) // nil 参数不会返回错误
	return &Client{
		HTTP:    &http.Client{Timeout: 30 * time.Second, Jar: jar},
		Limiter: ratelimit.New(400*time.Millisecond, map[string]time.Duration{Host: 350 * time.Millisecond}),
		BaseURL: baseURL,
		HomeURL: homeURL,
		sem:     make(chan struct{}, 1),
	}
}

// SetInterval 调整对雪球的最小请求间隔。
func (c *Client) SetInterval(d time.Duration) {
	if d > 0 {
		c.Limiter.SetMin(Host, d)
	}
}

// Result 是一次 kline 请求的结果。
type Result struct {
	Code string
	Bars []model.Bar
}

// Kline 拉取 [begin, end] 的日线；adjusted=true 为后复权。
func (c *Client) Kline(ctx context.Context, symbol string, adjusted bool, begin, end model.Date) (Result, error) {
	if begin <= 0 {
		begin = 19900101
	}
	if end <= 0 {
		end = 20500101
	}
	typ := "normal"
	if adjusted {
		typ = "after"
	}

	anchor := dateAnchor(end.AddDays(1))
	var all []model.Bar
	for page := 0; page < maxPages; page++ {
		bars, err := c.page(ctx, symbol, typ, anchor)
		if err != nil {
			return Result{}, err
		}
		if len(bars) == 0 {
			break
		}
		all = append(bars, all...)
		first := bars[0].Date
		if first <= begin || len(bars) < pageSize {
			break
		}
		next := dateAnchor(first)
		if !next.Before(anchor) {
			break
		}
		anchor = next
	}
	return Result{Code: symbol, Bars: normalize(all)}, nil
}

// Name 返回证券名称；symbol 与 Kline 相同（指数是 HKHSI 这种形式）。
func (c *Client) Name(ctx context.Context, symbol string) (string, error) {
	q := url.Values{}
	q.Set("symbol", symbol)
	q.Set("extend", "detail")

	body, err := c.get(ctx, "quote.json", q, symbol)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Data *struct {
			Quote *struct {
				Name string `json:"name"`
			} `json:"quote"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("雪球 %s 行情结构异常: %w", symbol, err)
	}
	if parsed.Data == nil || parsed.Data.Quote == nil {
		return "", nil
	}
	return strings.TrimSpace(parsed.Data.Quote.Name), nil
}

type klinePayload struct {
	Data json.RawMessage `json:"data"`
}

func (c *Client) page(ctx context.Context, symbol, typ string, anchor time.Time) ([]model.Bar, error) {
	q := url.Values{}
	q.Set("symbol", symbol)
	q.Set("begin", strconv.FormatInt(anchor.UnixMilli(), 10))
	q.Set("period", "day")
	q.Set("type", typ)
	q.Set("count", "-"+strconv.Itoa(pageSize))
	q.Set("indicator", "kline")

	body, err := c.get(ctx, "chart/kline.json", q, symbol)
	if err != nil {
		return nil, err
	}
	var parsed klinePayload
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("雪球 %s 响应不是 JSON: %w", symbol, err)
	}
	var data struct {
		Symbol string              `json:"symbol"`
		Column []string            `json:"column"`
		Item   [][]json.RawMessage `json:"item"`
	}
	if len(parsed.Data) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(parsed.Data, &data); err != nil {
		// 无效/退市代码会返回 "data":[]，按无数据处理。
		var empty []json.RawMessage
		if json.Unmarshal(parsed.Data, &empty) == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("雪球 %s 数据结构异常: %w", symbol, err)
	}
	closeAt := 5
	for i, col := range data.Column {
		if col == "close" {
			closeAt = i
			break
		}
	}
	out := make([]model.Bar, 0, len(data.Item))
	for _, row := range data.Item {
		if len(row) <= closeAt {
			continue
		}
		ms, err := strconv.ParseInt(rawString(row[0]), 10, 64)
		if err != nil || ms <= 0 {
			continue
		}
		close, err := parseFloat(rawString(row[closeAt]))
		if err != nil || close <= 0 {
			continue
		}
		out = append(out, model.Bar{Date: dateOf(ms), Close: close})
	}
	return out, nil
}

// get 负责 cookie 初始化与重试；返回值已读入内存。
func (c *Client) get(ctx context.Context, path string, q url.Values, symbol string) ([]byte, error) {
	if err := c.ensure(ctx); err != nil {
		return nil, err
	}
	rawURL := c.BaseURL + path + "?" + q.Encode()

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		body, retry, err := c.once(ctx, rawURL, symbol)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
		// token 过期：丢 cookie 重新握手。
		c.reset()
		if err := c.ensure(ctx); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, rawURL, symbol string) ([]byte, bool, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	if err := c.Limiter.Wait(ctx, Host); err != nil {
		return nil, false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("雪球 %s 请求失败: %w", symbol, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
		c.Limiter.Cooldown(Host, 60*time.Second)
		return nil, true, fmt.Errorf("雪球 %s HTTP %d（已冷却 60s）", symbol, resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound:
		return nil, false, fmt.Errorf("雪球 %s HTTP %d", symbol, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, true, fmt.Errorf("雪球 %s HTTP %d", symbol, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, true, err
	}
	var probe struct {
		ErrorCode        int    `json:"error_code"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &probe); err == nil && probe.ErrorCode != 0 {
		if probe.ErrorCode == 400016 || strings.Contains(probe.ErrorDescription, "登录") {
			return nil, true, fmt.Errorf("%s: %s", errToken, probe.ErrorDescription)
		}
		return nil, false, fmt.Errorf("雪球 %s: %s", symbol, probe.ErrorDescription)
	}
	return body, false, nil
}

// ensure 保证 cookie jar 里有 xq_a_token。
func (c *Client) ensure(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hasCook {
		return nil
	}
	if c.HTTP.Jar != nil {
		if c.tokened() {
			c.hasCook = true
			return nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.HomeURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("雪球首页请求失败: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("雪球首页 HTTP %d", resp.StatusCode)
	}
	if !c.tokened() {
		return fmt.Errorf("%s: 首页未返回 xq_a_token", errToken)
	}
	c.hasCook = true
	return nil
}

// reset 让下一次请求重新握手；不替换 Jar 指针，避免并发读取时的数据竞争。
func (c *Client) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hasCook = false
	if c.HTTP.Jar == nil {
		return
	}
	u, err := url.Parse(c.HomeURL)
	if err != nil {
		return
	}
	var expired []*http.Cookie
	for _, ck := range c.HTTP.Jar.Cookies(u) {
		expired = append(expired, &http.Cookie{
			Name:    ck.Name,
			Value:   "",
			Path:    ck.Path,
			Domain:  ck.Domain,
			Expires: time.Unix(0, 0),
			MaxAge:  -1,
		})
	}
	if len(expired) > 0 {
		c.HTTP.Jar.SetCookies(u, expired)
	}
}

func (c *Client) tokened() bool {
	if c.HTTP.Jar == nil {
		return false
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return false
	}
	for _, ck := range c.HTTP.Jar.Cookies(u) {
		if ck.Name == "xq_a_token" && ck.Value != "" {
			return true
		}
	}
	return false
}

func dateOf(ms int64) model.Date {
	t := time.UnixMilli(ms).In(hkt)
	return model.Date(t.Year()*10000 + int(t.Month())*100 + t.Day())
}

func dateAnchor(d model.Date) time.Time {
	return time.Date(int(d)/10000, time.Month(int(d)/100%100), int(d)%100, 0, 0, 0, 0, hkt)
}

func rawString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return ""
}

func parseFloat(s string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(s), 64)
}

func normalize(bars []model.Bar) []model.Bar {
	if len(bars) < 2 {
		return bars
	}
	seen := make(map[model.Date]bool, len(bars))
	out := make([]model.Bar, 0, len(bars))
	for _, bar := range bars {
		if bar.Date <= 0 || seen[bar.Date] {
			continue
		}
		seen[bar.Date] = true
		out = append(out, bar)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}
