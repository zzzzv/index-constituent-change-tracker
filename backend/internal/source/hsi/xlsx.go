package hsi

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/xuri/excelize/v2"

	"index-tracker/internal/model"
)

// ThematicChange 是一个主题/行业指数的调入调出。
type ThematicChange struct {
	IndexCode string
	IndexName string
	Added     []model.Member
	Removed   []model.Member
}

var knownThematic = map[string]string{
	"hang seng internet & information technology index": "HSIII",
	"hang seng healthcare index":                        "HSHCI",
}

var (
	indexHeadingRe = regexp.MustCompile(`^\d+\.\s*(.+?)\s*$`)
	oldDetailRe    = regexp.MustCompile(`^\d+\s+(\d{1,5})\s+(.+?)\s*$`)
)

// ParseThematicXLSX 读取「Index Review Results for Benchmark and Thematic Indexes」。
// 2024 年起是单表 Review Result；更早的版本按指数分类分多个 sheet，明细在「Additions/Removals」下。
func ParseThematicXLSX(path string) (map[string]*ThematicChange, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("打开 %s 失败: %w", path, err)
	}
	defer f.Close()

	if sheet := findSheet(f, "Review Result"); sheet != "" {
		out, err := parseNewLayout(f, sheet)
		if err == nil && len(out) > 0 {
			return out, nil
		}
	}
	out, recognized := parseOldLayout(f)
	if !recognized {
		return nil, fmt.Errorf("%s 无法识别工作表结构（既不是 Review Result，也不是 Additions/Removals）", path)
	}
	return out, nil
}

func parseNewLayout(f *excelize.File, sheet string) (map[string]*ThematicChange, error) {
	rows, err := f.GetRows(sheet)
	if err != nil {
		return nil, err
	}
	cols := map[string]int{}
	headerAt := -1
	for i, row := range rows {
		for j, cell := range row {
			switch strings.ToLower(strings.TrimSpace(cell)) {
			case "index code":
				cols["code"] = j
			case "index name":
				cols["name"] = j
			case "add/del":
				cols["action"] = j
			case "stock code", "security code":
				cols["stock"] = j
			case "company", "company name":
				cols["company"] = j
			}
		}
		if _, ok := cols["code"]; ok {
			if _, ok := cols["action"]; ok {
				if _, ok := cols["stock"]; ok {
					headerAt = i
					break
				}
			}
		}
	}
	if headerAt < 0 {
		return nil, fmt.Errorf("%s 找不到表头", sheet)
	}
	out := map[string]*ThematicChange{}
	for _, row := range rows[headerAt+1:] {
		code := cell(row, cols["code"])
		if code == "" {
			continue
		}
		action := strings.ToLower(cell(row, cols["action"]))
		stock, ok := parseStockCode(cell(row, cols["stock"]))
		if !ok {
			continue
		}
		entry, ok := out[code]
		if !ok {
			entry = &ThematicChange{IndexCode: code, IndexName: cell(row, cols["name"])}
			out[code] = entry
		}
		member := model.Member{Code: stock, Name: cell(row, cols["company"])}
		if strings.HasPrefix(action, "add") {
			entry.Added = append(entry.Added, member)
		} else if strings.HasPrefix(action, "del") || strings.HasPrefix(action, "rem") {
			entry.Removed = append(entry.Removed, member)
		}
	}
	return out, nil
}

func parseOldLayout(f *excelize.File) (map[string]*ThematicChange, bool) {
	out := map[string]*ThematicChange{}
	recognized := false
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			continue
		}
		current := ""
		action := ""
		for _, row := range rows {
			line := strings.TrimSpace(strings.Join(nonEmpty(row), " "))
			if line == "" {
				continue
			}
			if m := indexHeadingRe.FindStringSubmatch(line); m != nil {
				current = canonicalThematic(m[1])
				if current != "" {
					recognized = true
				}
				action = ""
				continue
			}
			switch strings.ToLower(line) {
			case "additions":
				action = "add"
				continue
			case "removals":
				action = "del"
				continue
			}
			if current == "" || action == "" {
				continue
			}
			m := oldDetailRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			stock, ok := parseStockCode(m[1])
			if !ok {
				continue
			}
			member := model.Member{Code: stock, Name: strings.TrimSpace(m[2])}
			entry, ok := out[current]
			if !ok {
				entry = &ThematicChange{IndexCode: current}
				out[current] = entry
			}
			if action == "add" {
				entry.Added = append(entry.Added, member)
			} else {
				entry.Removed = append(entry.Removed, member)
			}
		}
	}
	return out, recognized
}

func canonicalThematic(name string) string {
	key := strings.ToLower(strings.Join(strings.Fields(name), " "))
	key = strings.Trim(key, `"“”`)
	for known, code := range knownThematic {
		if key == known {
			return code
		}
	}
	return ""
}

func findSheet(f *excelize.File, name string) string {
	for _, sheet := range f.GetSheetList() {
		if strings.EqualFold(strings.TrimSpace(sheet), name) {
			return sheet
		}
	}
	return ""
}

func nonEmpty(row []string) []string {
	out := make([]string, 0, len(row))
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			out = append(out, strings.TrimSpace(cell))
		}
	}
	return out
}

func cell(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

var stockCodeRe = regexp.MustCompile(`^\d{1,5}$`)

// parseStockCode 兼容 700 / 00700 / 1797.HK / 9988 HK 等写法。
func parseStockCode(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if i := strings.IndexAny(s, ". "); i > 0 {
		s = s[:i]
	}
	if !stockCodeRe.MatchString(s) {
		return "", false
	}
	return eastmoneyCode(s), true
}
