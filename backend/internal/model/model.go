// Package model 定义数据集与事件共用的基础类型。
package model

import (
	"fmt"
	"time"
)

// 日期一律使用 yyyymmdd 整数，排序与比较天然可用。
type Date int

// Bar 是一根日线，只保留收盘价。
type Bar struct {
	Date  Date    `json:"d" msgpack:"d"`
	Close float64 `json:"c" msgpack:"c"`
}

// Series 是一段按日期升序排列的行情。
type Series struct {
	Code   string `json:"code" msgpack:"code"`
	Name   string `json:"name" msgpack:"name"`
	Source string `json:"source,omitempty" msgpack:"source,omitempty"` // eastmoney | tencent | xueqiu
	Price  []Bar  `json:"price" msgpack:"price"`                       // 拆股修正、不含股息
	Total  []Bar  `json:"total" msgpack:"total"`                       // 后复权（含股息）
}

// 指数系列（指数公司）分组名，首页按此分组展示；新增指数公司时在这里补一个。
const (
	FamilyHSI = "恒生指数系列"
	FamilyCSI = "中证指数系列"
)

// IndexDef 描述支持的指数。
type IndexDef struct {
	Code    string
	Name    string
	Family  string // 所属指数系列，manifest 里原样传给前端分组
	SecID   string
	HasFull bool // 是否有官方全量权重，可冻结成份做对比
}

// Indices 是支持的指数；SecID 只给东财行情源用，中证指数走官网行情、留空。
var Indices = []IndexDef{
	{Code: "HSI", Name: "恒生指数", Family: FamilyHSI, SecID: "100.HSI", HasFull: true},
	{Code: "HSCEI", Name: "恒生中国企业指数", Family: FamilyHSI, SecID: "100.HSCEI", HasFull: true},
	{Code: "HSTECH", Name: "恒生科技指数", Family: FamilyHSI, SecID: "124.HSTECH", HasFull: true},
	{Code: "HSIII", Name: "恒生互联网科技业指数", Family: FamilyHSI, SecID: "124.HSIII", HasFull: false},
	{Code: "HSHCI", Name: "恒生医疗保健指数", Family: FamilyHSI, SecID: "124.HSHCI", HasFull: false},
	{Code: "931573", Name: "中证港股通科技指数", Family: FamilyCSI, HasFull: false},
	{Code: "931637", Name: "中证港股通互联网指数", Family: FamilyCSI, HasFull: false},
}

// IndexByCode 返回指数定义。
func IndexByCode(code string) (IndexDef, bool) {
	for _, idx := range Indices {
		if idx.Code == code {
			return idx, true
		}
	}
	return IndexDef{}, false
}

// Member 是事件中的一只成分股。
type Member struct {
	Code   string  `json:"code" msgpack:"code"`
	Name   string  `json:"name" msgpack:"name"`
	Weight float64 `json:"weight" msgpack:"weight"` // 官方权重（%），没有全量权重时为 0
}

// Snapshot 是检讨计算日口径的成分与权重快照。
type Snapshot struct {
	AsOf    int                `json:"asOf" msgpack:"asOf"`
	Weights map[string]float64 `json:"weights" msgpack:"weights"`
	Names   map[string]string  `json:"names" msgpack:"names"`
	Groups  map[string]string  `json:"groups,omitempty" msgpack:"groups,omitempty"`
}

// 事件类型：旗舰检讨、主题指数调整、中证定期调样、中证临时调整。
const (
	KindQuarterly  = "quarterly"
	KindThematic   = "thematic"
	KindSemiAnnual = "semi-annual"
	KindAdhoc      = "adhoc"
)

// Event 是一次指数调整。
type Event struct {
	ID                string    `json:"id" msgpack:"id"`
	IndexCode         string    `json:"indexCode" msgpack:"indexCode"`
	Kind              string    `json:"kind" msgpack:"kind"` // quarterly | thematic | semi-annual
	AnnounceDate      int       `json:"announceDate" msgpack:"announceDate"`
	CalcDate          int       `json:"calcDate" msgpack:"calcDate"`
	EffectiveDate     int       `json:"effectiveDate" msgpack:"effectiveDate"`
	EffectiveInferred bool      `json:"effectiveInferred,omitempty" msgpack:"effectiveInferred,omitempty"`
	WeightOnly        bool      `json:"weightOnly,omitempty" msgpack:"weightOnly,omitempty"`
	Added             []Member  `json:"added" msgpack:"added"`
	Removed           []Member  `json:"removed" msgpack:"removed"`
	Before            *Snapshot `json:"before,omitempty" msgpack:"before,omitempty"`
	After             *Snapshot `json:"after,omitempty" msgpack:"after,omitempty"`
	Source            string    `json:"source" msgpack:"source"`
}

// EventsFile 是 data/events/<CODE>.json 的结构。
type EventsFile struct {
	Code   string  `json:"code"`
	Events []Event `json:"events"`
}

// ParseDate 接受 20261204 / 2026-12-04。
func ParseDate(s string) (Date, error) {
	for _, layout := range []string{"20060102", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return Date(t.Year()*10000 + int(t.Month())*100 + t.Day()), nil
		}
	}
	return 0, fmt.Errorf("无法解析日期 %q", s)
}

// Time 返回香港时区的零时。
func (d Date) Time() time.Time {
	return time.Date(int(d)/10000, time.Month(int(d)/100%100), int(d)%100, 0, 0, 0, 0, time.UTC)
}

func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", int(d)/10000, int(d)/100%100, int(d)%100)
}

// AddDays 返回自然日偏移后的日期。
func (d Date) AddDays(n int) Date {
	t := d.Time().AddDate(0, 0, n)
	return Date(t.Year()*10000 + int(t.Month())*100 + t.Day())
}

// MonthDay 返回 12 月 4 日这样的展示文本。
func (d Date) MonthDay() string {
	return fmt.Sprintf("%02d-%02d", int(d)/100%100, int(d)%100)
}
