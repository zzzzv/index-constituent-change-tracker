package hsi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"index-tracker/internal/model"
)

// Review 是一次旗舰指数检讨解析结果。
type Review struct {
	AnnounceDate  model.Date
	EffectiveDate model.Date
	CalcDate      model.Date
	Events        []model.Event
	Warnings      []string
}

var indexNames = []struct {
	re   *regexp.Regexp
	code string
}{
	{regexp.MustCompile(`(?i)\bhang seng index\b`), "HSI"},
	{regexp.MustCompile(`(?i)\bhang seng china enterprises index\b`), "HSCEI"},
	{regexp.MustCompile(`(?i)\bhang seng tech index\b`), "HSTECH"},
}

var (
	monthPattern = `(January|February|March|April|May|June|July|August|September|October|November|December)`
	effRe        = regexp.MustCompile(`(?i)take effect on\s+(?:[A-Za-z]+,\s*)?(\d{1,2})\s+` + monthPattern + `\s+(\d{4})`)
	calcRe       = regexp.MustCompile(`(?i)assuming\s+the\s+(?:rebalancing\s+had\s+(?:been\s+)?(?:taken\s+place|undertaken)|constituent\s+changes\s+had\s+been\s+effective)\s+on\s+(\d{1,2})\s+` + monthPattern + `\s+(\d{4})`)
	rowRe        = regexp.MustCompile(`^\s{0,24}(\d{1,5})\s{2,}(.+?)\s*$`)
	anyIndexRe   = regexp.MustCompile(`(?i)^hang seng [a-z&'. -]*index$`)
)

// ExtractText 调用 pdftotext -layout 抽取文本；结果会缓存到同目录的 .txt。
func ExtractText(pdfPath string) (string, error) {
	txtPath := strings.TrimSuffix(pdfPath, filepath.Ext(pdfPath)) + ".txt"
	if raw, err := os.ReadFile(txtPath); err == nil && len(raw) > 0 {
		return string(raw), nil
	}
	bin, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", fmt.Errorf("未找到 pdftotext：请安装 poppler-utils（Windows 可用 Git 自带的 mingw64）")
	}
	// -table 对检讨公告的成分表更稳；失败时退回 -layout。
	out, err := exec.Command(bin, "-table", pdfPath, "-").Output()
	if err != nil || len(out) == 0 {
		out, err = exec.Command(bin, "-layout", pdfPath, "-").Output()
		if err != nil {
			return "", fmt.Errorf("pdftotext 处理 %s 失败: %w", pdfPath, err)
		}
	}
	text := string(out)
	if err := os.WriteFile(txtPath, []byte(text), 0o644); err != nil {
		return "", err
	}
	return text, nil
}

// ParseReview 解析旗舰指数检讨公告文本。
func ParseReview(text string, announceDate model.Date, source string) (Review, error) {
	review := Review{AnnounceDate: announceDate}
	eff, err := parseDateAfter(text, effRe)
	if err != nil {
		return review, fmt.Errorf("未找到生效日: %w", err)
	}
	review.EffectiveDate = eff
	if calc, err := parseDateAfter(text, calcRe); err == nil {
		review.CalcDate = calc
	} else {
		review.CalcDate = eff
		review.Warnings = append(review.Warnings, "未找到检讨计算日，按生效日处理")
	}

	lines := strings.Split(text, "\n")
	current := ""
	var currentGroup string
	parsing := false
	currentCode := ""
	var before, after map[string]float64
	var names, groups map[string]string
	resetTable := func() {
		before, after, names, groups = nil, nil, nil, nil
		parsing = false
		currentCode = ""
		currentGroup = ""
	}
	flush := func() {
		if currentCode == "" || len(before) == 0 {
			return
		}
		ev, warns := buildEvent(currentCode, review, before, after, names, groups, source)
		if len(warns) > 0 {
			review.Warnings = append(review.Warnings, warns...)
			return
		}
		for _, existing := range review.Events {
			if existing.ID == ev.ID {
				return
			}
		}
		review.Events = append(review.Events, ev)
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		normalized := strings.Join(strings.Fields(trimmed), " ")
		// 新的指数标题会结束当前表；同一指数的分页重复标题不会。
		if code := matchIndexName(normalized); code != "" {
			if parsing && code != currentCode {
				flush()
				resetTable()
			}
			current = code
			continue
		}
		// 我们不跟踪的指数（如恒生生物科技）出现在后面时，必须结束当前表。
		if anyIndexRe.MatchString(normalized) {
			flush()
			resetTable()
			current = ""
			continue
		}
		// 跨页会出现重复的 Appendix N，不能当作结束标志。
		if strings.HasPrefix(trimmed, "Appendix ") {
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "constituent list (assuming") {
			if current == "" {
				continue
			}
			if parsing && currentCode != current {
				flush()
				resetTable()
			}
			if !parsing {
				currentCode = current
				before, after, names, groups = map[string]float64{}, map[string]float64{}, map[string]string{}, map[string]string{}
				parsing = true
				currentGroup = ""
			}
			continue
		}
		if !parsing {
			continue
		}
		m := rowRe.FindStringSubmatch(line)
		if m == nil {
			if isGroupHeader(trimmed) {
				currentGroup = trimGroup(trimmed)
			}
			continue
		}
		code := eastmoneyCode(m[1])
		rest := m[2]
		vals, name := splitRow(rest)
		if len(vals) == 0 || name == "" {
			continue
		}
		var wBefore, wAfter float64
		hasBefore, hasAfter := false, false
		switch len(vals) {
		case 1:
			wBefore, hasBefore = parseWeight(vals[0])
		default:
			wBefore, hasBefore = parseWeight(vals[len(vals)-2])
			wAfter, hasAfter = parseWeight(vals[len(vals)-1])
		}
		names[code] = name
		if currentGroup != "" {
			groups[code] = currentGroup
		}
		if hasBefore {
			before[code] = wBefore
		}
		if hasAfter {
			after[code] = wAfter
		}
	}
	flush()

	if len(review.Events) == 0 {
		return review, fmt.Errorf("未解析出任何指数附录")
	}
	return review, nil
}

func buildEvent(code string, review Review, before, after map[string]float64, names, groups map[string]string, source string) (model.Event, []string) {
	var warns []string
	if err := validateSnapshot(code, "Before", before); err != nil {
		warns = append(warns, err.Error())
	}
	if err := validateSnapshot(code, "After", after); err != nil {
		warns = append(warns, err.Error())
	}
	if len(warns) > 0 {
		return model.Event{}, warns
	}
	ev := model.Event{
		ID:            fmt.Sprintf("%s-%d-quarterly", code, review.EffectiveDate),
		IndexCode:     code,
		Kind:          "quarterly",
		AnnounceDate:  int(review.AnnounceDate),
		CalcDate:      int(review.CalcDate),
		EffectiveDate: int(review.EffectiveDate),
		Source:        source,
		Before:        &model.Snapshot{AsOf: int(review.CalcDate), Weights: before, Names: names, Groups: groups},
		After:         &model.Snapshot{AsOf: int(review.CalcDate), Weights: after, Names: names, Groups: groups},
	}
	ev.Added, ev.Removed = diffMembers(before, after, names)
	ev.WeightOnly = len(ev.Added) == 0 && len(ev.Removed) == 0
	return ev, nil
}

var (
	minConstituents = 5
	weightTolerance = 2.0
)

func validateSnapshot(code, label string, weights map[string]float64) error {
	if len(weights) < minConstituents {
		return fmt.Errorf("%s %s 只解析到 %d 只成分，疑似表格布局变化", code, label, len(weights))
	}
	var sum float64
	for _, w := range weights {
		sum += w
	}
	if sum < 100-weightTolerance || sum > 100+weightTolerance {
		return fmt.Errorf("%s %s 权重合计 %.2f，偏离 100", code, label, sum)
	}
	return nil
}

func diffMembers(before, after map[string]float64, names map[string]string) (added, removed []model.Member) {
	for code, w := range after {
		if _, ok := before[code]; !ok {
			added = append(added, model.Member{Code: code, Name: names[code], Weight: w})
		}
	}
	for code, w := range before {
		if _, ok := after[code]; !ok {
			removed = append(removed, model.Member{Code: code, Name: names[code], Weight: w})
		}
	}
	sort.Slice(added, func(i, j int) bool { return added[i].Code < added[j].Code })
	sort.Slice(removed, func(i, j int) bool { return removed[i].Code < removed[j].Code })
	return
}

func parseDateAfter(text string, re *regexp.Regexp) (model.Date, error) {
	m := re.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("正则未匹配")
	}
	day, _ := strconv.Atoi(m[1])
	month := monthNumber(m[2])
	year, _ := strconv.Atoi(m[3])
	if month == 0 || day == 0 || year == 0 {
		return 0, fmt.Errorf("非法日期")
	}
	return model.Date(year*10000 + month*100 + day), nil
}

func monthNumber(name string) int {
	months := []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}
	for i, m := range months {
		if strings.EqualFold(name, m) {
			return i + 1
		}
	}
	return 0
}

func matchIndexName(line string) string {
	for _, item := range indexNames {
		if item.re.MatchString(line) {
			return item.code
		}
	}
	return ""
}

var (
	numRe        = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
	nameTailNote = regexp.MustCompile(`(?:\s+\d{1,3}(?:\.\d+)?)?\s*[#*^]+\s*$`)
	nameTailNum  = regexp.MustCompile(`\s+\d{1,3}(?:\.\d+)?$`)
	nameHyphen   = regexp.MustCompile(`\s+-\s+([A-Z])$`)
)

// splitRow 把「名称 + 尾部若干数值」拆开；返回尾部数值（保持顺序）与名称。
// 表格里常见脚注符号（# / ## / *）跟在权重后面，需要先剥掉。
func splitRow(rest string) ([]string, string) {
	tokens := strings.Fields(rest)
	for len(tokens) > 0 {
		tokens[len(tokens)-1] = strings.TrimRight(tokens[len(tokens)-1], "#*^")
		if tokens[len(tokens)-1] == "" {
			tokens = tokens[:len(tokens)-1]
			continue
		}
		break
	}
	if len(tokens) == 0 {
		return nil, ""
	}
	start := len(tokens)
	for start > 0 {
		token := tokens[start-1]
		if token == "-" || numRe.MatchString(token) {
			start--
			continue
		}
		break
	}
	vals := tokens[start:]
	name := strings.Join(tokens[:start], " ")
	// 完整成分表里 FAF 紧跟在名称后（如「MIDEA GROUP (H) 95 #」），
	// 加粗/脚注符号也可能落在名称或权重末尾，统一剥掉。
	name = strings.TrimSpace(nameTailNote.ReplaceAllString(name, ""))
	name = strings.TrimSpace(nameTailNum.ReplaceAllString(name, ""))
	name = nameHyphen.ReplaceAllString(name, "-$1")
	return vals, name
}

func parseWeight(s string) (float64, bool) {
	if s == "-" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || v >= 100 {
		return 0, false
	}
	return v, true
}

func isGroupHeader(line string) bool {
	return strings.Contains(line, "constituents)") || strings.HasSuffix(line, "constituents)")
}

func trimGroup(line string) string {
	if i := strings.Index(line, "("); i > 0 {
		return strings.TrimSpace(line[:i])
	}
	return strings.TrimSpace(line)
}

func eastmoneyCode(code string) string {
	for len(code) < 5 {
		code = "0" + code
	}
	return code
}
