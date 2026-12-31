package main

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxDecorations  = 10_000
	maxPreviewLines = 8
)

var (
	reNumber   = regexp.MustCompile(`[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?`)
	reIPv4Line = regexp.MustCompile(`(\d{1,3}(?:\.\d{1,3}){3}(?:/\d{1,2})?)`)
	reIPv6Line = regexp.MustCompile(`\[?([0-9A-Fa-f:]*:[0-9A-Fa-f:.]+(?:/\d{1,3})?)\]?`)
	reDateFind = regexp.MustCompile(`\d{4}[-/年]\d{1,2}[-/月]\d{1,2}(?:日)?(?:[T\s]+\d{1,2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?|\d{1,2}/[A-Za-z]{3}/\d{4}:\d{2}:\d{2}:\d{2}\s*[+-]\d{4}`)
)

var dateLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05 -07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02 15:04",
	"2006/01/02",
	"2006年01月02日 15:04:05",
	"2006年01月02日",
	"2006年1月2日 15:04:05",
	"2006年1月2日",
	"2006-1-2 15:04:05",
	"2006-1-2",
	"2006/1/2 15:04:05",
	"2006/1/2",
	"02/Jan/2006:15:04:05 -0700",
	"02/Jan/2006:15:04:05-0700",
}

type sortOption struct {
	ID      string
	Label   string
	Detail  string
	Reverse bool
	Fn      func([]string, bool) []string
}

func sortOptions() []sortOption {
	return []sortOption{
		{ID: "alpha-asc", Label: "按字母升序排序 (A)", Detail: "忽略大小写为主键，原文为次键", Reverse: false, Fn: sortAlpha},
		{ID: "alpha-desc", Label: "按字母降序排序 (Z)", Detail: "忽略大小写为主键，原文为次键", Reverse: true, Fn: sortAlpha},
		{ID: "num-asc", Label: "按数字升序排序", Detail: "支持负号、小数、科学计数法；无数字行排末尾", Reverse: false, Fn: sortNumeric},
		{ID: "num-desc", Label: "按数字降序排序", Detail: "支持负号、小数、科学计数法；无数字行排末尾", Reverse: true, Fn: sortNumeric},
		{ID: "len-asc", Label: "按字数从少到多排序", Detail: "按 Unicode 字符数（含中文）统计", Reverse: false, Fn: sortLength},
		{ID: "len-desc", Label: "按字数从多到少排序", Detail: "按 Unicode 字符数（含中文）统计", Reverse: true, Fn: sortLength},
		{ID: "date-asc", Label: "按日期和时间从旧到新排序", Detail: "支持 ISO/RFC3339/常规日期/Nginx 日志/时间戳", Reverse: false, Fn: sortDate},
		{ID: "date-desc", Label: "按日期和时间从新到旧排序", Detail: "支持 ISO/RFC3339/常规日期/Nginx 日志/时间戳", Reverse: true, Fn: sortDate},
		{ID: "freq-asc", Label: "按出现次数升序排序", Detail: "按行出现频次从低到高排列", Reverse: false, Fn: sortFrequency},
		{ID: "freq-desc", Label: "按出现次数降序排序", Detail: "按行出现频次从高到低排列", Reverse: true, Fn: sortFrequency},
		{ID: "ipv4-asc", Label: "IPv4 地址升序排序", Detail: "支持纯 IPv4、CIDR 与行内提取；非 IPv4 放末尾", Reverse: false, Fn: sortIPv4},
		{ID: "ipv4-desc", Label: "IPv4 地址降序排序", Detail: "支持纯 IPv4、CIDR 与行内提取；非 IPv4 放末尾", Reverse: true, Fn: sortIPv4},
		{ID: "ipv6-asc", Label: "IPv6 地址升序排序", Detail: "支持压缩 ::、CIDR 与 [ip]:port；非 IPv6 放末尾", Reverse: false, Fn: sortIPv6},
		{ID: "ipv6-desc", Label: "IPv6 地址降序排序", Detail: "支持压缩 ::、CIDR 与 [ip]:port；非 IPv6 放末尾", Reverse: true, Fn: sortIPv6},
		{ID: "ip-asc", Label: "IPv4 / IPv6 混合升序排序", Detail: "IPv4 在前，IPv6 在后，非 IP 放末尾", Reverse: false, Fn: sortIPMixed},
		{ID: "ip-desc", Label: "IPv4 / IPv6 混合降序排序", Detail: "IPv6 在前，IPv4 在后，非 IP 放末尾", Reverse: true, Fn: sortIPMixed},
		{ID: "reverse", Label: "反转行顺序", Detail: "首尾对调", Reverse: false, Fn: func(lines []string, _ bool) []string {
			out := append([]string(nil), lines...)
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
			return out
		}},
	}
}

func cloneStrings(src []string) []string {
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func sortAlpha(lines []string, reverse bool) []string {
	out := cloneStrings(lines)
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := strings.ToLower(out[i]), strings.ToLower(out[j])
		if li != lj {
			if reverse {
				return li > lj
			}
			return li < lj
		}
		if reverse {
			return out[i] > out[j]
		}
		return out[i] < out[j]
	})
	return out
}

func sortLength(lines []string, reverse bool) []string {
	out := cloneStrings(lines)
	sort.SliceStable(out, func(i, j int) bool {
		ni, nj := utf8.RuneCountInString(out[i]), utf8.RuneCountInString(out[j])
		if ni != nj {
			if reverse {
				return ni > nj
			}
			return ni < nj
		}
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	return out
}

// sortPartition 先将能解析键的行与不能解析的行分开，降序时依然把无效行留在末尾。
func sortPartition[K any](lines []string, parse func(string) (K, bool), less func(K, K) bool, reverse bool) []string {
	type entry struct {
		line string
		key  K
	}
	var valid []entry
	var invalid []string
	for _, line := range lines {
		if k, ok := parse(line); ok {
			valid = append(valid, entry{line: line, key: k})
		} else {
			invalid = append(invalid, line)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool {
		if less(valid[i].key, valid[j].key) {
			return !reverse
		}
		if less(valid[j].key, valid[i].key) {
			return reverse
		}
		return false
	})
	out := make([]string, 0, len(lines))
	for _, e := range valid {
		out = append(out, e.line)
	}
	return append(out, invalid...)
}

func sortNumeric(lines []string, reverse bool) []string {
	parse := func(line string) (float64, bool) {
		m := reNumber.FindString(line)
		if m == "" {
			return 0, false
		}
		v, err := strconv.ParseFloat(m, 64)
		return v, err == nil
	}
	return sortPartition(lines, parse, func(a, b float64) bool { return a < b }, reverse)
}

func parseDateTime(s string) (time.Time, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return time.Time{}, false
	}
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, trimmed, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func extractDateFromLine(line string) (time.Time, bool) {
	if t, ok := parseDateTime(line); ok {
		return t, true
	}
	if m := reDateFind.FindString(line); m != "" {
		if t, ok := parseDateTime(m); ok {
			return t, true
		}
	}
	// 兜底：行内独立 10 位或 13 位 Unix 时间戳
	trimmed := strings.TrimSpace(line)
	if reUnixDigits.MatchString(trimmed) {
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			var t time.Time
			if len(trimmed) >= 13 {
				t = time.UnixMilli(n)
			} else {
				t = time.Unix(n, 0)
			}
			if t.Year() >= 1970 && t.Year() <= 2100 {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

func sortDate(lines []string, reverse bool) []string {
	return sortPartition(lines, extractDateFromLine, func(a, b time.Time) bool { return a.Before(b) }, reverse)
}

func sortFrequency(lines []string, reverse bool) []string {
	counts := make(map[string]int, len(lines))
	for _, line := range lines {
		counts[line]++
	}
	out := cloneStrings(lines)
	sort.SliceStable(out, func(i, j int) bool {
		ci, cj := counts[out[i]], counts[out[j]]
		if ci != cj {
			if reverse {
				return ci > cj
			}
			return ci < cj
		}
		li, lj := strings.ToLower(out[i]), strings.ToLower(out[j])
		if li != lj {
			return li < lj
		}
		return out[i] < out[j]
	})
	return out
}

type ipKey struct {
	addr   netip.Addr
	prefix int
}

func parseIPOrCIDR(raw string) (ipKey, bool) {
	s := strings.Trim(strings.TrimSpace(raw), "[]")
	if s == "" {
		return ipKey{}, false
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return ipKey{addr: p.Addr().Unmap(), prefix: p.Bits()}, true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return ipKey{addr: a.Unmap(), prefix: -1}, true
	}
	return ipKey{}, false
}

func compareIPKey(a, b ipKey) int {
	if c := a.addr.Compare(b.addr); c != 0 {
		return c
	}
	if a.prefix < b.prefix {
		return -1
	}
	if a.prefix > b.prefix {
		return 1
	}
	return 0
}

func extractIPKey(line string, wantV4, wantV6 bool) (ipKey, bool) {
	if k, ok := parseIPOrCIDR(line); ok {
		if (wantV4 && k.addr.Is4()) || (wantV6 && k.addr.Is6()) {
			return k, true
		}
	}
	bestPos := -1
	var bestKey ipKey
	if wantV4 {
		for _, loc := range reIPv4Line.FindAllStringIndex(line, -1) {
			if k, ok := parseIPOrCIDR(line[loc[0]:loc[1]]); ok && k.addr.Is4() {
				bestPos = loc[0]
				bestKey = k
				break
			}
		}
	}
	if wantV6 {
		for _, loc := range reIPv6Line.FindAllStringIndex(line, -1) {
			if k, ok := parseIPOrCIDR(line[loc[0]:loc[1]]); ok && k.addr.Is6() && !k.addr.Is4In6() {
				if bestPos == -1 || loc[0] < bestPos {
					bestPos = loc[0]
					bestKey = k
				}
				break
			}
		}
	}
	return bestKey, bestPos != -1
}

func sortIPv4(lines []string, reverse bool) []string {
	return sortPartition(
		lines,
		func(line string) (ipKey, bool) { return extractIPKey(line, true, false) },
		func(a, b ipKey) bool { return compareIPKey(a, b) < 0 },
		reverse,
	)
}

func sortIPv6(lines []string, reverse bool) []string {
	return sortPartition(
		lines,
		func(line string) (ipKey, bool) { return extractIPKey(line, false, true) },
		func(a, b ipKey) bool { return compareIPKey(a, b) < 0 },
		reverse,
	)
}

func sortIPMixed(lines []string, reverse bool) []string {
	return sortPartition(
		lines,
		func(line string) (ipKey, bool) { return extractIPKey(line, true, true) },
		func(a, b ipKey) bool { return compareIPKey(a, b) < 0 },
		reverse,
	)
}

// dedupeLines 保留首次出现并删除重复的非空白行；空白行原样保留。
func dedupeLines(lines []string) ([]string, int) {
	seen := make(map[string]struct{}, len(lines))
	out := make([]string, 0, len(lines))
	removed := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			out = append(out, line)
			continue
		}
		if _, ok := seen[line]; ok {
			removed++
			continue
		}
		seen[line] = struct{}{}
		out = append(out, line)
	}
	return out, removed
}

type decorationMenuItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
}

type decorationItem struct {
	Line    int                  `json:"line"`
	ID      string               `json:"id,omitempty"`
	Text    string               `json:"text"`
	Icon    string               `json:"icon,omitempty"`
	Tone    string               `json:"tone,omitempty"`
	Tooltip string               `json:"tooltip,omitempty"`
	Menu    []decorationMenuItem `json:"menu,omitempty"`
}

// decoTier 控制重复行标注的精简级别，以适配 Winc 对 winc/setDecorations 单条消息 1 MiB（MAX_OTHER）的上限。
type decoTier int

const (
	decoTierFull        decoTier = iota // 完整文本 + 图标 + Tooltip + 带图标菜单
	decoTierCompactMenu                 // 精简文本 + 图标 + 短文案菜单（无 Tooltip / 菜单图标），保留点击菜单
	decoTierCompactText                 // 精简文本 + 图标（无 Tooltip / ID / 菜单）
	decoTierMinimal                     // 仅行号 + 最短文本
)

func buildDuplicateDecorations(lines []string) ([]decorationItem, map[int]int, int, int, bool) {
	return buildDuplicateDecorationsWithTier(lines, decoTierFull)
}

func buildDuplicateDecorationsWithTier(lines []string, tier decoTier) ([]decorationItem, map[int]int, int, int, bool) {
	groups := make(map[string][]int)
	var order []string
	for idx, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if _, exists := groups[line]; !exists {
			order = append(order, line)
		}
		groups[line] = append(groups[line], idx+1)
	}

	var items []decorationItem
	firstMap := make(map[int]int)
	markedLines := 0
	groupCount := 0

	for _, key := range order {
		nums := groups[key]
		if len(nums) < 2 {
			continue
		}
		groupCount++
		first := nums[0]
		var preview string
		if tier == decoTierFull {
			previewCount := len(nums)
			if previewCount > maxPreviewLines {
				previewCount = maxPreviewLines
			}
			previewParts := make([]string, previewCount)
			for i := 0; i < previewCount; i++ {
				previewParts[i] = strconv.Itoa(nums[i])
			}
			preview = strings.Join(previewParts, ", ")
			if len(nums) > maxPreviewLines {
				preview += fmt.Sprintf(", …（共 %d 行）", len(nums))
			}
		}

		for idx, lineNo := range nums {
			firstMap[lineNo] = first
			markedLines++
			if len(items) >= maxDecorations {
				continue
			}

			var item decorationItem
			item.Line = lineNo
			isFirst := idx == 0

			switch tier {
			case decoTierFull:
				item.ID = fmt.Sprintf("dup-%d", lineNo)
				item.Icon = "winc:warning"
				if isFirst {
					item.Text = fmt.Sprintf("重复 ×%d（首行）", len(nums))
					item.Tone = "info"
					item.Tooltip = fmt.Sprintf("此行共出现 %d 次，行号：%s", len(nums), preview)
					item.Menu = []decorationMenuItem{
						{ID: "remove-others", Title: "删除全部重复行（仅保留首次）", Icon: "winc:delete"},
						{ID: "remove-this-line", Title: "仅删除这一行", Icon: "winc:clean"},
						{ID: "clear-marks", Title: "清除全部重复项标记", Icon: "winc:check"},
					}
				} else {
					item.Text = fmt.Sprintf("重复 ×%d · 同第 %d 行", len(nums), first)
					item.Tone = "warning"
					item.Tooltip = fmt.Sprintf("与第 %d 行完全相同，共出现 %d 次（行号：%s）", first, len(nums), preview)
					item.Menu = []decorationMenuItem{
						{ID: "jump-first", Title: fmt.Sprintf("跳转到首次出现（第 %d 行）", first), Icon: "winc:search"},
						{ID: "remove-this-line", Title: "仅删除这一行", Icon: "winc:clean"},
						{ID: "remove-others", Title: "删除全部重复行（仅保留首次）", Icon: "winc:delete"},
						{ID: "clear-marks", Title: "清除全部重复项标记", Icon: "winc:check"},
					}
				}
			case decoTierCompactMenu:
				item.ID = fmt.Sprintf("d%d", lineNo)
				item.Icon = "winc:warning"
				if isFirst {
					item.Text = fmt.Sprintf("重复×%d（首）", len(nums))
					item.Tone = "info"
					item.Menu = []decorationMenuItem{
						{ID: "remove-others", Title: "删全部重复"},
						{ID: "remove-this-line", Title: "删此行"},
						{ID: "clear-marks", Title: "清标记"},
					}
				} else {
					item.Text = fmt.Sprintf("重复×%d·#%d", len(nums), first)
					item.Tone = "warning"
					item.Menu = []decorationMenuItem{
						{ID: "jump-first", Title: "跳至首行"},
						{ID: "remove-this-line", Title: "删此行"},
						{ID: "remove-others", Title: "删全部重复"},
						{ID: "clear-marks", Title: "清标记"},
					}
				}
			case decoTierCompactText:
				item.Icon = "winc:warning"
				if isFirst {
					item.Text = fmt.Sprintf("重复×%d（首）", len(nums))
					item.Tone = "info"
				} else {
					item.Text = fmt.Sprintf("重复×%d·#%d", len(nums), first)
					item.Tone = "warning"
				}
			default: // decoTierMinimal
				if isFirst {
					item.Text = fmt.Sprintf("×%d首", len(nums))
				} else {
					item.Text = fmt.Sprintf("×%d#%d", len(nums), first)
				}
			}

			items = append(items, item)
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Line < items[j].Line })
	return items, firstMap, markedLines, groupCount, markedLines > maxDecorations
}
