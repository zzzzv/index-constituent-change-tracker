// Package csindex 抓取中证指数公司官网的指数日线。
//
// 接口来自官网指数详情页的走势数据（无需登录）：
// https://www.csindex.com.cn/csindex-home/perf/index-perf?indexCode=<code>&startDate=<yyyymmdd>&endDate=<yyyymmdd>
package csindex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/extrame/xls"

	"index-tracker/internal/model"
	"index-tracker/internal/ratelimit"
)

const (
	Host      = "www.csindex.com.cn"
	ossHost   = "oss-ch.csindex.com.cn"
	perfBase  = "https://www.csindex.com.cn/csindex-home/perf/index-perf"
	niconsURL = "https://www.csindex.com.cn/csindex-home/indexInfo/index-nicons"
	consBase  = "https://oss-ch.csindex.com.cn/static/html/csindex/public/uploads/file/autofile/cons/%scons.xls"
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
	referer   = "https://www.csindex.com.cn/"
)

// Client 是并发安全的行情客户端。
type Client struct {
	HTTP    *http.Client
	Limiter *ratelimit.Limiter
}

// New 创建客户端。
func New() *Client {
	return &Client{
		HTTP: &http.Client{Timeout: 30 * time.Second},
		Limiter: ratelimit.New(500*time.Millisecond, map[string]time.Duration{
			Host:    500 * time.Millisecond,
			ossHost: 300 * time.Millisecond,
		}),
	}
}

// SetInterval 调整对中证官网的最小请求间隔。
func (c *Client) SetInterval(d time.Duration) {
	if d > 0 {
		c.Limiter.SetMin(Host, d)
	}
}

// Result 是一次指数日线请求的结果。
type Result struct {
	Code string
	Name string
	Bars []model.Bar
}

type perfResponse struct {
	Code string    `json:"code"`
	Msg  string    `json:"msg"`
	Data []perfRow `json:"data"`
}

type perfRow struct {
	TradeDate string  `json:"tradeDate"`
	IndexCode string  `json:"indexCode"`
	IndexName string  `json:"indexNameCnAll"`
	Close     float64 `json:"close"`
}

// Kline 拉取 [begin, end] 的指数日线收盘价。
func (c *Client) Kline(ctx context.Context, code string, begin, end model.Date) (Result, error) {
	q := url.Values{}
	q.Set("indexCode", code)
	if begin > 0 {
		q.Set("startDate", strconv.Itoa(int(begin)))
	}
	if end > 0 {
		q.Set("endDate", strconv.Itoa(int(end)))
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		res, retry, err := c.once(ctx, code, q)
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

func (c *Client) once(ctx context.Context, code string, q url.Values) (Result, bool, error) {
	if err := c.Limiter.Wait(ctx, Host); err != nil {
		return Result{}, false, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, perfBase+"?"+q.Encode(), nil)
	if err != nil {
		return Result{}, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Result{}, true, fmt.Errorf("%s 请求失败: %w", code, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
		c.Limiter.Cooldown(Host, 60*time.Second)
		return Result{}, true, fmt.Errorf("%s HTTP %d（已冷却 60s）", code, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return Result{}, true, fmt.Errorf("%s HTTP %d", code, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return Result{}, true, err
	}
	res, err := parsePerf(body, code)
	if err != nil {
		return Result{}, true, err
	}
	return res, false, nil
}

// SampleMember 是指数样本中的一只证券。
type SampleMember struct {
	Code string // 5 位港股代码
	Name string
}

type niconsResponse struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Proposed []sampleFile `json:"拟生效文件"`
		History  []sampleFile `json:"拟生效历史文件"`
	} `json:"data"`
}

type sampleFile struct {
	FileName string `json:"fileName"`
	FilePath string `json:"filePath"`
}

// ProposedSampleURL 返回“拟生效样本”的下载地址；该指数本轮没有调样时返回空。
func (c *Client) ProposedSampleURL(ctx context.Context, code string) (string, error) {
	q := url.Values{}
	q.Set("indexCode", code)
	q.Set("fileLang", "1")
	body, err := c.get(ctx, niconsURL+"?"+q.Encode(), Host)
	if err != nil {
		return "", err
	}
	var parsed niconsResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("%s 样本接口不是 JSON: %w", code, err)
	}
	if parsed.Code != "" && parsed.Code != "200" {
		return "", fmt.Errorf("%s 样本接口返回 %s: %s", code, parsed.Code, parsed.Msg)
	}
	if len(parsed.Data.Proposed) == 0 {
		return "", nil
	}
	return parsed.Data.Proposed[0].FilePath, nil
}

// Sample 读取样本列表及其日期；proposed=true 读“拟生效样本”，没有时 ok=false。
func (c *Client) Sample(ctx context.Context, code string, proposed bool) (model.Date, []SampleMember, bool, error) {
	link := fmt.Sprintf(consBase, code)
	if proposed {
		l, err := c.ProposedSampleURL(ctx, code)
		if err != nil {
			return 0, nil, false, err
		}
		if l == "" {
			return 0, nil, false, nil
		}
		link = l
	}
	body, err := c.get(ctx, link, ossHost)
	if err != nil {
		return 0, nil, false, err
	}
	date, members, err := parseSampleXLS(body)
	if err != nil {
		return 0, nil, false, fmt.Errorf("%s 样本文件解析失败: %w", code, err)
	}
	return date, members, true, nil
}

// get 带限速与退避重试地抓取一个 URL。
func (c *Client) get(ctx context.Context, rawURL, host string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		body, retry, err := c.getOnce(ctx, rawURL, host)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c *Client) getOnce(ctx context.Context, rawURL, host string) ([]byte, bool, error) {
	if err := c.Limiter.Wait(ctx, host); err != nil {
		return nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("%s 请求失败: %w", rawURL, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
		c.Limiter.Cooldown(host, 60*time.Second)
		return nil, true, fmt.Errorf("%s HTTP %d（已冷却 60s）", rawURL, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, true, fmt.Errorf("%s HTTP %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	return body, false, nil
}

// parseSampleXLS 解析中证样本 xls；第一列是日期，成分券代码/名称按表头定位。
func parseSampleXLS(raw []byte) (model.Date, []SampleMember, error) {
	wb, err := xls.OpenReader(bytes.NewReader(raw), "utf-8")
	if err != nil {
		return 0, nil, err
	}
	if wb.NumSheets() == 0 {
		return 0, nil, fmt.Errorf("没有工作表")
	}
	sheet := wb.GetSheet(0)
	if sheet == nil {
		return 0, nil, fmt.Errorf("工作表为空")
	}

	codeCol, nameCol := 4, 5
	if header := sheet.Row(0); header != nil {
		for i := 0; i <= int(header.LastCol()); i++ {
			h := strings.ToLower(strings.TrimSpace(header.Col(i)))
			if strings.Contains(h, "constituent code") || strings.Contains(h, "成份券代码") || strings.Contains(h, "成分券代码") {
				codeCol, nameCol = i, i+1
				break
			}
		}
	}

	var date model.Date
	members := make([]SampleMember, 0, 64)
	for r := 1; r <= int(sheet.MaxRow); r++ {
		row := sheet.Row(r)
		if row == nil || row.LastCol() < codeCol {
			continue
		}
		code := normalizeSampleCode(row.Col(codeCol))
		name := strings.TrimSpace(row.Col(nameCol))
		if code == "" || name == "" {
			continue
		}
		if date == 0 {
			if d, err := parseSampleDate(row.Col(0)); err == nil {
				date = d
			}
		}
		members = append(members, SampleMember{Code: code, Name: name})
	}
	if date == 0 {
		return 0, nil, fmt.Errorf("样本文件没有日期")
	}
	return date, members, nil
}

// normalizeSampleCode 把 0020.HK 规范成 5 位 00020。
func normalizeSampleCode(raw string) string {
	code := strings.ToUpper(strings.TrimSpace(raw))
	code = strings.TrimSuffix(code, ".HK")
	if code == "" {
		return ""
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return ""
		}
	}
	for len(code) < 5 {
		code = "0" + code
	}
	return code
}

func parseSampleDate(raw string) (model.Date, error) {
	s := strings.TrimSpace(raw)
	if len(s) >= 8 {
		digits := s[:8]
		if v, err := strconv.Atoi(digits); err == nil && v > 19900000 && v < 21000000 {
			return model.Date(v), nil
		}
	}
	return model.ParseDate(s)
}

// parsePerf 解析 index-perf 响应；区间内没有数据时返回空 Bars。
func parsePerf(body []byte, code string) (Result, error) {
	var parsed perfResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Result{}, fmt.Errorf("%s 响应不是 JSON: %w", code, err)
	}
	if parsed.Code != "" && parsed.Code != "200" {
		return Result{}, fmt.Errorf("%s 接口返回 %s: %s", code, parsed.Code, parsed.Msg)
	}
	out := Result{Code: code}
	for _, row := range parsed.Data {
		if row.IndexCode != "" {
			out.Code = row.IndexCode
		}
		if out.Name == "" {
			out.Name = row.IndexName
		}
		if row.Close <= 0 {
			continue
		}
		d, err := model.ParseDate(row.TradeDate)
		if err != nil {
			continue
		}
		out.Bars = append(out.Bars, model.Bar{Date: d, Close: row.Close})
	}
	return out, nil
}
