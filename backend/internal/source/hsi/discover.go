// Package hsi 发现并解析恒生指数公司的指数检讨公告。
//
// 公告清单来自官网媒体中心的 AEM 模型 JSON；旗舰指数用 PDF（含全量权重），
// 主题/行业指数用 XLSX（只含调入调出）。
package hsi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

const (
	Host        = "www.hsi.com.hk"
	mediaURL    = "https://www.hsi.com.hk/content/wpb/hsil/en_hk/media-room.model.json"
	userAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	MaxBodySize = 32 << 20
)

// Doc 是一条公告。
type Doc struct {
	Title       string
	PublishDate model.Date
	URL         string // 绝对地址
	Kind        string // flagship | thematic
}

// Client 访问恒生官网。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
}

// New 创建客户端。
func New() *Client {
	return &Client{
		HTTP:    &http.Client{Timeout: 60 * time.Second},
		Limiter: ratelimit.New(time.Second, map[string]time.Duration{Host: time.Second}),
	}
}

// Discover 返回 2021 年以来的检讨公告（去重、按日期升序）。
func (c *Client) Discover(ctx context.Context) ([]Doc, error) {
	raw, err := c.get(ctx, mediaURL)
	if err != nil {
		return nil, err
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("媒体中心 JSON 解析失败: %w", err)
	}
	seen := map[string]bool{}
	var docs []Doc
	walk(root, func(node map[string]any) {
		el, ok := node["elements"].(map[string]any)
		if !ok {
			return
		}
		url := elemValue(el, "url")
		title := elemValue(el, "title")
		published := elemValue(el, "publishDate")
		if url == "" || title == "" || published == "" {
			return
		}
		lower := strings.ToLower(title)
		var kind string
		switch {
		case strings.HasSuffix(strings.ToLower(url), ".pdf") &&
			strings.Contains(lower, "announces index review results") &&
			!strings.Contains(lower, "esg"):
			kind = "flagship"
		case strings.HasSuffix(strings.ToLower(url), ".xlsx") &&
			strings.Contains(lower, "benchmark and thematic"):
			kind = "thematic"
		default:
			return
		}
		if seen[url] {
			return
		}
		seen[url] = true
		date, err := publishDate(published)
		if err != nil || date < 20210101 {
			return
		}
		docs = append(docs, Doc{
			Title:       title,
			PublishDate: date,
			URL:         "https://" + Host + url,
			Kind:        kind,
		})
	})
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].PublishDate == docs[j].PublishDate {
			return docs[i].URL < docs[j].URL
		}
		return docs[i].PublishDate < docs[j].PublishDate
	})
	return docs, nil
}

// Download 拉取公告原始文件；已存在时直接返回路径。
func (c *Client) Download(ctx context.Context, doc Doc, dir string) (string, error) {
	return c.downloadTo(ctx, doc.URL, dir)
}

func (c *Client) downloadTo(ctx context.Context, url, dir string) (string, error) {
	name := path.Base(url)
	dest := path.Join(dir, name)
	if fileExists(dest) {
		return dest, nil
	}
	raw, err := c.get(ctx, url)
	if err != nil {
		return "", err
	}
	if err := writeFile(dest, raw); err != nil {
		return "", err
	}
	return dest, nil
}

func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*2) * time.Second):
			}
		}
		if err := c.Limiter.Wait(ctx, Host); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "*/*")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodySize))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
			c.Limiter.Cooldown(Host, 60*time.Second)
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		case resp.StatusCode != http.StatusOK:
			lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, url)
		default:
			return body, nil
		}
	}
	return nil, fmt.Errorf("下载 %s 失败: %w", url, lastErr)
}

func walk(node any, fn func(map[string]any)) {
	switch v := node.(type) {
	case map[string]any:
		fn(v)
		for _, child := range v {
			walk(child, fn)
		}
	case []any:
		for _, child := range v {
			walk(child, fn)
		}
	}
}

func elemValue(elements map[string]any, key string) string {
	item, ok := elements[key].(map[string]any)
	if !ok {
		return ""
	}
	value, _ := item["value"].(string)
	return strings.TrimSpace(value)
}

func publishDate(s string) (model.Date, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.In(time.FixedZone("HKT", 8*3600))
			return model.Date(t.Year()*10000 + int(t.Month())*100 + t.Day()), nil
		}
	}
	return 0, fmt.Errorf("无法解析发布时间 %q", s)
}
