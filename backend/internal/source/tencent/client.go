// Package tencent 是东方财富被限流时的港股行情后备源。
//
// 腾讯行情接口一次最多返回约 1000 根日线，客户端按 end 向前翻页，拼出完整区间。
// 复权数据用 hkfqkline（hfq = 后复权），原始数据用 fqkline。
package tencent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

const (
	Host      = "web.ifzq.gtimg.cn"
	baseURL   = "https://web.ifzq.gtimg.cn/appstock/app/"
	pageSize  = 1000
	maxPages  = 8
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	referer   = "https://gu.qq.com/"
)

// Client 是并发安全的腾讯行情客户端。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
	BaseURL string
	sem     chan struct{}
}

// New 创建客户端；腾讯接口限制较松，但保持单连接和 250ms 间隔。
func New() *Client {
	return &Client{
		HTTP:    &http.Client{Timeout: 20 * time.Second},
		Limiter: ratelimit.New(300*time.Millisecond, map[string]time.Duration{Host: 250 * time.Millisecond}),
		BaseURL: baseURL,
		sem:     make(chan struct{}, 1),
	}
}

// Result 是一次 K 线请求的结果。
type Result struct {
	Code string
	Name string
	Bars []model.Bar
}

// SetInterval 调整对腾讯的最小请求间隔。
func (c *Client) SetInterval(d time.Duration) {
	if d > 0 {
		c.Limiter.SetMin(Host, d)
	}
}

// Kline 拉取 [begin, end] 的日线；adjusted=true 为后复权。
func (c *Client) Kline(ctx context.Context, symbol string, adjusted bool, begin, end model.Date) (Result, error) {
	if begin <= 0 {
		begin = 19900101
	}
	if end <= 0 {
		end = 20500101
	}
	var all []model.Bar
	name := ""
	pageEnd := end

	for page := 0; page < maxPages; page++ {
		bars, pageName, err := c.page(ctx, symbol, adjusted, begin, pageEnd)
		if err != nil {
			return Result{}, err
		}
		if pageName != "" {
			name = pageName
		}
		if len(bars) == 0 {
			break
		}
		all = append(bars, all...)
		first := bars[0].Date
		if first <= begin || len(bars) < pageSize {
			break
		}
		nextEnd := first.AddDays(-1)
		if nextEnd >= pageEnd {
			break
		}
		pageEnd = nextEnd
	}

	return Result{Code: symbol, Name: name, Bars: normalize(all)}, nil
}

type payload struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type klineEntry struct {
	Day    [][]json.RawMessage          `json:"day"`
	HfqDay [][]json.RawMessage          `json:"hfqday"`
	Qt     map[string][]json.RawMessage `json:"qt"`
}

func (c *Client) page(ctx context.Context, symbol string, adjusted bool, begin, end model.Date) ([]model.Bar, string, error) {
	path := "fqkline/get"
	key := "day"
	mode := ""
	if adjusted {
		path = "hkfqkline/get"
		key = "hfqday"
		mode = "hfq"
	}
	param := fmt.Sprintf("%s,day,%s,%s,%d,%s", symbol, begin.String(), end.String(), pageSize, mode)
	rawURL := c.BaseURL + path + "?param=" + url.QueryEscape(param)

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		bars, name, retry, err := c.once(ctx, rawURL, symbol, key)
		if err == nil {
			return bars, name, nil
		}
		lastErr = err
		if !retry {
			return nil, "", err
		}
	}
	return nil, "", lastErr
}

func (c *Client) once(ctx context.Context, rawURL, symbol, key string) ([]model.Bar, string, bool, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, "", false, ctx.Err()
	}
	if err := c.Limiter.Wait(ctx, Host); err != nil {
		return nil, "", false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", true, fmt.Errorf("腾讯 %s 请求失败: %w", symbol, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
		return nil, "", false, fmt.Errorf("腾讯 %s HTTP %d", symbol, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", true, fmt.Errorf("腾讯 %s HTTP %d", symbol, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", true, err
	}
	var parsed payload
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", true, fmt.Errorf("腾讯 %s 响应不是 JSON: %w", symbol, err)
	}
	if parsed.Code != 0 {
		return nil, "", false, fmt.Errorf("腾讯 %s: %s", symbol, parsed.Msg)
	}
	var data map[string]klineEntry
	if err := json.Unmarshal(parsed.Data, &data); err != nil {
		// 无效/退市代码会返回 "data":[]，按无数据处理。
		var empty []json.RawMessage
		if json.Unmarshal(parsed.Data, &empty) == nil {
			return nil, "", false, nil
		}
		return nil, "", false, fmt.Errorf("腾讯 %s 数据结构异常: %w", symbol, err)
	}
	entry, ok := data[symbol]
	if !ok {
		return nil, "", false, nil
	}
	var rows [][]json.RawMessage
	switch key {
	case "hfqday":
		rows = entry.HfqDay
	default:
		rows = entry.Day
	}
	return parseBars(rows), qtName(entry.Qt, symbol), false, nil
}

func parseBars(rows [][]json.RawMessage) []model.Bar {
	out := make([]model.Bar, 0, len(rows))
	for _, row := range rows {
		if len(row) < 3 {
			continue
		}
		date, err := model.ParseDate(rawString(row[0]))
		if err != nil {
			continue
		}
		close, err := parseFloat(rawString(row[2]))
		if err != nil || close <= 0 {
			continue
		}
		out = append(out, model.Bar{Date: date, Close: close})
	}
	return out
}

func qtName(qt map[string][]json.RawMessage, symbol string) string {
	fields, ok := qt[symbol]
	if !ok || len(fields) < 2 {
		return ""
	}
	return strings.TrimSpace(rawString(fields[1]))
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
