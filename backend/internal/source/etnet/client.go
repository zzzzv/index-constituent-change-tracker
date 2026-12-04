// Package etnet 抓取经济通（etnet）的港股 ETF 搜索页。
//
// etnet 的 ETF Search 页是服务端渲染的静态表格，按“追踪指数（Underlying Asset）”
// 过滤后直接返回该指数在香港上市的 ETF，含多柜台（HKD/RMB/USD）条目。
package etnet

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"index-tracker/internal/ratelimit"
)

const (
	host      = "www.etnet.com.hk"
	searchURL = "https://www.etnet.com.hk/www/eng/etf/etf_search.php"
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
)

// Product 是一只港股 ETF（同一产品的不同柜台算不同记录）。
type Product struct {
	Code       string // 5 位港交所代码，如 02800
	Name       string
	Underlying string // 追踪指数英文名
	Currency   string // HKD / RMB / USD
}

// Client 是并发安全的 etnet 客户端。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
}

// New 创建客户端。etnet 是普通网页，限速保守一些。
func New() *Client {
	return &Client{
		HTTP:    &http.Client{Timeout: 30 * time.Second},
		Limiter: ratelimit.New(time.Second, map[string]time.Duration{host: 900 * time.Millisecond}),
	}
}

var (
	rowRe      = regexp.MustCompile(`(?s)<tr class="ETFfoList[^"]*"[^>]*>(.*?)</tr>`)
	cellRe     = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	codeRe     = regexp.MustCompile(`etfcode=(\d{5})`)
	currencyRe = regexp.MustCompile(`(?s)>(HKD|RMB|USD)<`)
	tagRe      = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe    = regexp.MustCompile(`\s+`)
)

// ETFs 返回追踪指定指数的全部港股 ETF；underlying 必须与页面上的英文名完全一致。
func (c *Client) ETFs(ctx context.Context, underlying string) ([]Product, error) {
	q := url.Values{}
	q.Set("underlying", underlying)
	body, err := c.get(ctx, searchURL+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	return parse(body, underlying), nil
}

func parse(body []byte, underlying string) []Product {
	seen := map[string]bool{}
	var out []Product
	for _, row := range rowRe.FindAllSubmatch(body, -1) {
		cells := cellRe.FindAllSubmatch(row[1], -1)
		if len(cells) < 5 {
			continue
		}
		code := ""
		if m := codeRe.FindSubmatch(cells[0][1]); m != nil {
			code = string(m[1])
		}
		if code == "" {
			continue
		}
		asset := clean(cells[2][1])
		if asset != underlying {
			continue
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		product := Product{
			Code:       code,
			Name:       productName(cells[1][1]),
			Underlying: asset,
		}
		if m := currencyRe.FindSubmatch(cells[4][1]); m != nil {
			product.Currency = string(m[1])
		}
		out = append(out, product)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

func productName(raw []byte) string {
	text := clean(raw)
	// 名称单元格里还会塞“Break 52W Lo”之类的小标签。
	if i := strings.Index(text, "Break 52W"); i >= 0 {
		text = text[:i]
	}
	return strings.TrimSpace(text)
}

func clean(raw []byte) string {
	text := tagRe.ReplaceAllString(string(raw), " ")
	text = html.UnescapeString(text)
	return strings.TrimSpace(spaceRe.ReplaceAllString(text, " "))
}

func (c *Client) get(ctx context.Context, rawurl string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		if err := c.Limiter.Wait(ctx, host); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept-Language", "en")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("etnet 请求失败: %w", err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
			c.Limiter.Cooldown(host, 60*time.Second)
			lastErr = fmt.Errorf("etnet HTTP %d", resp.StatusCode)
			continue
		case resp.StatusCode != http.StatusOK:
			lastErr = fmt.Errorf("etnet HTTP %d", resp.StatusCode)
			continue
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}
		return body, nil
	}
	return nil, lastErr
}
