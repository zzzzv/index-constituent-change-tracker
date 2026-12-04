package eastmoney

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"index-tracker/internal/model"
)

// 天天基金的公开接口：
//   - fundcode_search.js 是一次性下发的全部基金列表（代码、简称、类型）；
//   - FundDetailInformation.ashx 返回单只基金的概况，其中 INDEXCODE 就是跟踪指数代码。
//
// 两者组合即可反查“哪些基金跟踪某个指数”，不需要逐个猜名称。
const (
	fundListHost   = "fund.eastmoney.com"
	fundListURL    = "https://fund.eastmoney.com/js/fundcode_search.js"
	fundDetailHost = "fundmobapi.eastmoney.com"
	fundDetailURL  = "https://fundmobapi.eastmoney.com/FundMApi/FundDetailInformation.ashx"
)

// FundItem 是基金列表里的一条记录。
type FundItem struct {
	Code string // 6 位基金代码
	Name string // 基金简称
	Type string // 基金类型，如“指数型-海外股票”
}

// FundDetail 是基金概况中与“跟踪什么指数”有关的字段。
type FundDetail struct {
	Code      string
	Name      string
	FullName  string
	Type      string
	IndexCode string
	IndexName string
	Company   string
	Size      float64 // 净资产，亿元
	Since     model.Date
}

type fundListResponse [][]string

type fundDetailResponse struct {
	ErrCode int `json:"ErrCode"`
	Datas   *struct {
		FCODE     string          `json:"FCODE"`
		SHORTNAME string          `json:"SHORTNAME"`
		FULLNAME  string          `json:"FULLNAME"`
		FTYPE     string          `json:"FTYPE"`
		INDEXCODE string          `json:"INDEXCODE"`
		INDEXNAME string          `json:"INDEXNAME"`
		JJGS      string          `json:"JJGS"`
		ESTABDATE string          `json:"ESTABDATE"`
		ENDNAV    json.RawMessage `json:"ENDNAV"`
	} `json:"Datas"`
}

// FundList 拉取全部基金列表。返回值里包含股票型、债券型等所有品种，调用方自行筛选。
func (c *Client) FundList(ctx context.Context) ([]FundItem, error) {
	body, err := c.fundGet(ctx, fundListHost, fundListURL, "https://fund.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	return parseFundList(body)
}

func parseFundList(body []byte) ([]FundItem, error) {
	text := strings.TrimSpace(string(body))
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("基金列表格式无法识别")
	}
	var rows fundListResponse
	if err := json.Unmarshal([]byte(text[start:end+1]), &rows); err != nil {
		return nil, fmt.Errorf("解析基金列表失败: %w", err)
	}
	out := make([]FundItem, 0, len(rows))
	for _, row := range rows {
		if len(row) < 4 || len(row[0]) != 6 {
			continue
		}
		out = append(out, FundItem{Code: row[0], Name: row[2], Type: row[3]})
	}
	return out, nil
}

// FundDetail 查询单只基金的跟踪指数与规模。
func (c *Client) FundDetail(ctx context.Context, code string) (FundDetail, error) {
	q := url.Values{}
	q.Set("FCODE", code)
	q.Set("deviceid", "Wap")
	q.Set("plat", "Wap")
	q.Set("product", "EFund")
	q.Set("version", "2.0.0")

	body, err := c.fundGet(ctx, fundDetailHost, fundDetailURL+"?"+q.Encode(), "https://fund.eastmoney.com/")
	if err != nil {
		return FundDetail{}, err
	}
	var parsed fundDetailResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return FundDetail{}, fmt.Errorf("%s 基金概况不是 JSON: %w", code, err)
	}
	if parsed.Datas == nil {
		return FundDetail{}, fmt.Errorf("%s 没有基金概况", code)
	}
	d := parsed.Datas
	out := FundDetail{
		Code:      firstNonEmpty(d.FCODE, code),
		Name:      d.SHORTNAME,
		FullName:  d.FULLNAME,
		Type:      d.FTYPE,
		IndexCode: strings.TrimSpace(d.INDEXCODE),
		IndexName: d.INDEXNAME,
		Company:   d.JJGS,
	}
	if v, err := parseJSONFloat(d.ENDNAV); err == nil && v > 0 {
		out.Size = v / 1e8
	}
	if since, err := model.ParseDate(d.ESTABDATE); err == nil {
		out.Since = since
	}
	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseJSONFloat(raw json.RawMessage) (float64, error) {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if text == "" || text == "null" {
		return 0, fmt.Errorf("空值")
	}
	return strconv.ParseFloat(text, 64)
}

// fundGet 带并发上限、限速与重试的 GET。
func (c *Client) fundGet(ctx context.Context, host, rawurl, referer string) ([]byte, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * 500 * time.Millisecond):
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
		req.Header.Set("Referer", referer)
		req.Header.Set("Accept", "application/json, text/plain, */*")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("%s 请求失败: %w", host, err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
			c.Limiter.Cooldown(host, 60*time.Second)
			lastErr = fmt.Errorf("%s HTTP %d", host, resp.StatusCode)
			continue
		case resp.StatusCode != http.StatusOK:
			lastErr = fmt.Errorf("%s HTTP %d", host, resp.StatusCode)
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
