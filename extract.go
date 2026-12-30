package main

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
)

type extractorOption struct {
	ID     string
	Label  string
	Detail string
	Fn     func(string) []string
}

var (
	reIPv4Extract = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	reIPv6Extract = regexp.MustCompile(`(?i)\[?(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:\.\d{1,3}\.\d{1,3}\.\d{1,3})?\]?`)
	reURIExtract  = regexp.MustCompile(`(?i)\b(?:https?|ftp|wss?|sftp|ssh|file)://[^\s<>"'` + "`" + `，。；：！？（）【】《》「」『』“”‘’]+`)
	reEmail       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reDomain      = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,24}|xn--[a-z0-9\-]{2,})\b`)
	reCNPhone     = regexp.MustCompile(`(?:\+?86[-\s]?)?1[3-9]\d{9}`)
	reCNIDCard18  = regexp.MustCompile(`\d{17}[\dXx]`)
	reCNIDCard15  = regexp.MustCompile(`\d{15}`)
)

// commonTLDs 用于过滤 `main.go`、`config.json`、`foo.bar` 这类非域名噪点。
var commonTLDs = map[string]bool{
	"com": true, "cn": true, "net": true, "org": true, "io": true, "dev": true,
	"app": true, "ai": true, "si": true, "me": true, "co": true, "cc": true,
	"tv": true, "info": true, "biz": true, "xyz": true, "top": true, "vip": true,
	"site": true, "online": true, "store": true, "shop": true, "tech": true, "cloud": true,
	"pro": true, "fun": true, "club": true, "win": true, "icu": true, "work": true,
	"live": true, "link": true, "click": true, "space": true, "ws": true, "bz": true,
	"edu": true, "gov": true, "mil": true, "int": true, "uk": true, "us": true,
	"jp": true, "kr": true, "de": true, "fr": true, "ru": true, "su": true,
	"au": true, "ca": true, "sg": true, "hk": true, "tw": true, "in": true,
	"nl": true, "se": true, "no": true, "fi": true, "dk": true, "ch": true,
	"es": true, "it": true, "pt": true, "br": true, "mx": true, "pl": true,
	"cz": true, "ro": true, "hu": true, "ua": true, "gr": true, "at": true,
	"be": true, "ie": true, "id": true, "th": true, "vn": true, "eu": true,
	"asia": true, "gg": true, "im": true, "ly": true, "to": true, "la": true,
	"pw": true, "tk": true, "ml": true, "ga": true, "cf": true, "gq": true,
	"ds": true, "fd": true, "is": true, "mu": true, "mobi": true, "name": true,
	"onion": true, "rocks": true, "center": true,
	"local": true, "internal": true, "lan": true, "arpa": true,
}

// ignoredDomains 过滤容易被误判为域名的技术框架名称。
var ignoredDomains = map[string]bool{
	"asp.net": true,
	"vb.net":  true,
}

func extractorOptions() []extractorOption {
	return []extractorOption{
		{ID: "ipv4", Label: "提取 IPv4 地址", Detail: "严格校验八位组范围（0-255）", Fn: extractIPv4s},
		{ID: "ipv6", Label: "提取 IPv6 地址", Detail: "兼容压缩形式 :: 与 [ip] 包裹", Fn: extractIPv6s},
		{ID: "uri", Label: "提取 URI / URL", Detail: "支持 http/https/ftp/ws/wss/sftp/ssh", Fn: extractURIs},
		{ID: "domain", Label: "提取域名", Detail: "按常见顶级域与 Punycode 过滤文件名噪点", Fn: extractDomains},
		{ID: "email", Label: "提取电子邮件地址", Detail: "匹配标准 email 格式", Fn: extractEmails},
		{ID: "phone", Label: "提取手机号（中国大陆）", Detail: "兼容 +86 前缀与分隔符", Fn: extractCNPhones},
		{ID: "idcard", Label: "提取身份证号（中国大陆）", Detail: "按国标 GB 11643 校验 18 位校验码（并兼容 15 位）", Fn: extractCNIDCards},
		{ID: "custom", Label: "自定义正则表达式提取…", Detail: "弹窗输入任意正则并提取所有匹配项", Fn: nil},
	}
}

func dedupePreserveOrder(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func hasNonDigitBoundary(s string, start, end int) bool {
	if start > 0 && isASCIIDigit(s[start-1]) {
		return false
	}
	if end < len(s) && isASCIIDigit(s[end]) {
		return false
	}
	return true
}

func extractIPv4s(text string) []string {
	locs := reIPv4Extract.FindAllStringIndex(text, -1)
	var out []string
	for _, loc := range locs {
		s, e := loc[0], loc[1]
		// 排除版本号片段如 1.2.3.4.5
		if s > 0 && (isASCIIDigit(text[s-1]) || text[s-1] == '.') {
			continue
		}
		if e < len(text) && (isASCIIDigit(text[e]) || text[e] == '.') {
			continue
		}
		tok := text[s:e]
		if addr, err := netip.ParseAddr(tok); err == nil && addr.Is4() {
			out = append(out, tok)
		}
	}
	return dedupePreserveOrder(out)
}

func extractIPv6s(text string) []string {
	locs := reIPv6Extract.FindAllStringIndex(text, -1)
	var out []string
	for _, loc := range locs {
		tok := strings.Trim(text[loc[0]:loc[1]], "[]")
		if tok == "" || tok == "::" {
			// 孤立的 "::" 容易误匹配 C++/Rust 作用域分隔符，整行恰好等于 "::" 时除外
			if tok == "::" && strings.TrimSpace(text) == "::" {
				out = append(out, tok)
			}
			continue
		}
		// 排除紧贴字母/下划线的 C++/Rust 符号片段
		if loc[0] > 0 && (isASCIIAlphaNum(text[loc[0]-1]) || text[loc[0]-1] == '_') {
			continue
		}
		if loc[1] < len(text) && (isASCIIAlphaNum(text[loc[1]]) || text[loc[1]] == '_') {
			continue
		}
		if addr, err := netip.ParseAddr(tok); err == nil && addr.Is6() && !addr.Is4In6() {
			out = append(out, tok)
		}
	}
	return dedupePreserveOrder(out)
}

func extractURIs(text string) []string {
	raw := reURIExtract.FindAllString(text, -1)
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		u = trimTrailingPunct(u)
		if u != "" {
			out = append(out, u)
		}
	}
	return dedupePreserveOrder(out)
}

// trimTrailingPunct 剥离 URL 末尾的常见标点，同时保留成对的圆括号。
func trimTrailingPunct(u string) string {
	for len(u) > 0 {
		last := u[len(u)-1]
		if strings.ContainsRune(".,;:!?]}>\"'", rune(last)) {
			u = u[:len(u)-1]
			continue
		}
		if last == ')' && strings.Count(u, ")") > strings.Count(u, "(") {
			u = u[:len(u)-1]
			continue
		}
		// 处理末尾多字节中文标点
		trimmed := strings.TrimRight(u, "。，；：！？）】》」』”’")
		if trimmed != u {
			u = trimmed
			continue
		}
		break
	}
	return u
}

func extractEmails(text string) []string {
	return dedupePreserveOrder(reEmail.FindAllString(text, -1))
}

func extractDomains(text string) []string {
	// 排除邮箱地址的 @ 前后噪点：记录域名匹配时跳过紧邻 @ 左侧片段
	locs := reDomain.FindAllStringIndex(text, -1)
	var out []string
	for _, loc := range locs {
		s, e := loc[0], loc[1]
		if s > 0 && text[s-1] == '.' {
			continue
		}
		if e < len(text) && (text[e] == '.' || isASCIIAlphaNum(text[e])) {
			continue
		}
		tok := strings.ToLower(text[s:e])
		if ignoredDomains[tok] {
			continue
		}
		if _, err := netip.ParseAddr(tok); err == nil {
			continue
		}
		parts := strings.Split(tok, ".")
		if len(parts) < 2 {
			continue
		}
		tld := parts[len(parts)-1]
		if !commonTLDs[tld] && !strings.HasPrefix(tld, "xn--") && tok != "interact.sh" && !strings.HasSuffix(tok, ".interact.sh") {
			continue
		}
		out = append(out, tok)
	}
	return dedupePreserveOrder(out)
}

func extractCNPhones(text string) []string {
	locs := reCNPhone.FindAllStringIndex(text, -1)
	var out []string
	for _, loc := range locs {
		if !hasNonDigitBoundary(text, loc[0], loc[1]) {
			continue
		}
		out = append(out, text[loc[0]:loc[1]])
	}
	return dedupePreserveOrder(out)
}

var idCardWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
var idCardChecks = [11]byte{'1', '0', 'X', '9', '8', '7', '6', '5', '4', '3', '2'}

// validCNIDCard18 按国标 GB 11643 校验 18 位身份证号校验码及出生年月基本合法性。
func validCNIDCard18(id string) bool {
	if len(id) != 18 {
		return false
	}
	sum := 0
	for i := 0; i < 17; i++ {
		if !isASCIIDigit(id[i]) {
			return false
		}
		sum += int(id[i]-'0') * idCardWeights[i]
	}
	year := int(id[6]-'0')*1000 + int(id[7]-'0')*100 + int(id[8]-'0')*10 + int(id[9]-'0')
	month := int(id[10]-'0')*10 + int(id[11]-'0')
	day := int(id[12]-'0')*10 + int(id[13]-'0')
	if year < 1900 || year > 2099 || month < 1 || month > 12 || day < 1 || day > 31 {
		return false
	}
	last := id[17]
	if last == 'x' {
		last = 'X'
	}
	return last == idCardChecks[sum%11]
}

func extractCNIDCards(text string) []string {
	var out []string
	// 先提取经过校验码验证的 18 位身份证
	for _, loc := range reCNIDCard18.FindAllStringIndex(text, -1) {
		if !hasNonDigitBoundary(text, loc[0], loc[1]) {
			continue
		}
		tok := strings.ToUpper(text[loc[0]:loc[1]])
		if validCNIDCard18(tok) {
			out = append(out, tok)
		}
	}
	// 再检查独立 15 位数字串中符合出生月日格式的旧身份证
	for _, loc := range reCNIDCard15.FindAllStringIndex(text, -1) {
		if !hasNonDigitBoundary(text, loc[0], loc[1]) {
			continue
		}
		tok := text[loc[0]:loc[1]]
		month := (tok[8]-'0')*10 + (tok[9] - '0')
		day := (tok[10]-'0')*10 + (tok[11] - '0')
		if month >= 1 && month <= 12 && day >= 1 && day <= 31 {
			out = append(out, tok)
		}
	}
	return dedupePreserveOrder(out)
}

const regexMatchTimeout = 3 * time.Second

func extractByRegex(text, pattern string) ([]string, error) {
	if re, err := regexp.Compile(pattern); err == nil {
		return dedupePreserveOrder(re.FindAllString(text, -1)), nil
	}
	re2, err := regexp2.Compile(pattern, regexp2.None)
	if err != nil {
		return nil, fmt.Errorf("正则表达式无效：%w", err)
	}
	re2.MatchTimeout = regexMatchTimeout
	var matches []string
	m, err := re2.FindStringMatch(text)
	for err == nil && m != nil {
		matches = append(matches, m.String())
		m, err = re2.FindNextMatch(m)
	}
	if err != nil {
		return nil, fmt.Errorf("正则匹配失败（可能存在回溯超时）：%w", err)
	}
	return dedupePreserveOrder(matches), nil
}
