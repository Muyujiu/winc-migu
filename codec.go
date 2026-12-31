package main

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type codecOption struct {
	ID     string
	Label  string
	Detail string
	Fn     func(string) (string, error)
}

var (
	reUnicodeEscape = regexp.MustCompile(`\\u[0-9a-fA-F]{4}|\\U[0-9a-fA-F]{8}`)
	rePercentByte   = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
	reHTMLEntity    = regexp.MustCompile(`&(?:#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]+);`)
	reJWT           = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*$`)
	reUnixDigits    = regexp.MustCompile(`^-?\d{10}(?:\d{3})?$`)
)

func codecOptions() []codecOption {
	return []codecOption{
		{ID: "auto-decode", Label: "自动检测并解码", Detail: "自动识别 JWT、时间戳、Unicode、URL、HTML、Hex、Base64", Fn: autoDecodeBest},
		{ID: "base64-enc", Label: "Base64 编码", Detail: "标准 Base64（带 = 填充）", Fn: func(s string) (string, error) {
			return base64.StdEncoding.EncodeToString([]byte(s)), nil
		}},
		{ID: "base64-dec", Label: "Base64 解码", Detail: "兼容标准 / URL 安全及缺失填充", Fn: decodeBase64Flexible},
		{ID: "base64url-enc", Label: "Base64URL 编码", Detail: "URL 安全、无 = 填充", Fn: func(s string) (string, error) {
			return base64.RawURLEncoding.EncodeToString([]byte(s)), nil
		}},
		{ID: "base64url-dec", Label: "Base64URL 解码", Detail: "URL 安全 Base64 解码", Fn: decodeBase64Flexible},
		{ID: "url-enc", Label: "URL 编码（Query）", Detail: "空格编码为 +，适合查询参数", Fn: func(s string) (string, error) {
			return url.QueryEscape(s), nil
		}},
		{ID: "url-path-enc", Label: "URL 编码（Path）", Detail: "空格编码为 %20，适合路径片段", Fn: func(s string) (string, error) {
			return url.PathEscape(s), nil
		}},
		{ID: "url-dec", Label: "URL 解码", Detail: "还原 %XX 百分号编码", Fn: func(s string) (string, error) {
			return url.QueryUnescape(s)
		}},
		{ID: "html-enc", Label: "HTML 实体编码", Detail: "转义 < > & \" '", Fn: func(s string) (string, error) {
			return html.EscapeString(s), nil
		}},
		{ID: "html-dec", Label: "HTML 实体解码", Detail: "还原 &lt; &amp; &#x4E2D; 等", Fn: func(s string) (string, error) {
			return html.UnescapeString(s), nil
		}},
		{ID: "unicode-enc", Label: "Unicode 转义编码", Detail: "非 ASCII 字符转为 \\uXXXX", Fn: encodeUnicode},
		{ID: "unicode-dec", Label: "Unicode 转义解码", Detail: "还原 \\uXXXX 与 \\UXXXXXXXX（含代理对）", Fn: decodeUnicode},
		{ID: "hex-enc", Label: "Hex（十六进制）编码", Detail: "UTF-8 字节转小写十六进制", Fn: func(s string) (string, error) {
			return hex.EncodeToString([]byte(s)), nil
		}},
		{ID: "hex-dec", Label: "Hex（十六进制）解码", Detail: "支持 0x 前缀、空格或冒号分隔", Fn: decodeHexFlexible},
		{ID: "jwt-dec", Label: "JWT 解码", Detail: "拆分并格式化 Header / Payload JSON", Fn: decodeJWT},
		{ID: "ts-to-date", Label: "时间戳 → 日期时间", Detail: "支持 10 位秒 / 13 位毫秒", Fn: timestampToDate},
		{ID: "date-to-ts", Label: "日期时间 → 时间戳", Detail: "解析常见日期时间并输出秒 / 毫秒", Fn: dateToTimestamp},
		{ID: "rot13", Label: "ROT13 编解码", Detail: "英文字母轮转 13 位", Fn: func(s string) (string, error) {
			return applyROT13(s), nil
		}},
		{ID: "md5", Label: "计算 MD5", Detail: "输出 32 位小写十六进制摘要", Fn: func(s string) (string, error) {
			sum := md5.Sum([]byte(s))
			return hex.EncodeToString(sum[:]), nil
		}},
		{ID: "sha1", Label: "计算 SHA-1", Detail: "输出 40 位小写十六进制摘要", Fn: func(s string) (string, error) {
			sum := sha1.Sum([]byte(s))
			return hex.EncodeToString(sum[:]), nil
		}},
		{ID: "sha256", Label: "计算 SHA-256", Detail: "输出 64 位小写十六进制摘要", Fn: func(s string) (string, error) {
			sum := sha256.Sum256([]byte(s))
			return hex.EncodeToString(sum[:]), nil
		}},
		{ID: "sha512", Label: "计算 SHA-512", Detail: "输出 128 位小写十六进制摘要", Fn: func(s string) (string, error) {
			sum := sha512.Sum512([]byte(s))
			return hex.EncodeToString(sum[:]), nil
		}},
	}
}

type decodeResult struct {
	Kind   string
	Output string
}

// autoDecodeDetect 按置信度从高到低自动检测并解码输入文本。
func autoDecodeDetect(input string) (decodeResult, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return decodeResult{}, fmt.Errorf("输入为空，无法解码")
	}

	// 1. JWT（结构最具特征）
	if out, err := decodeJWT(trimmed); err == nil {
		return decodeResult{Kind: "JWT", Output: out}, nil
	}

	// 2. Unix 时间戳（10 位秒 / 13 位毫秒）
	if reUnixDigits.MatchString(trimmed) {
		if out, err := timestampToDate(trimmed); err == nil {
			return decodeResult{Kind: "Unix 时间戳", Output: out}, nil
		}
	}

	// 3. 日期时间 → 时间戳
	if t, ok := parseDateTime(trimmed); ok && len(trimmed) <= 40 {
		out := fmt.Sprintf("秒: %d | 毫秒: %d", t.Unix(), t.UnixMilli())
		return decodeResult{Kind: "日期时间→时间戳", Output: out}, nil
	}

	// 4. Unicode 转义
	if reUnicodeEscape.MatchString(input) {
		if out, err := decodeUnicode(input); err == nil && out != input {
			return decodeResult{Kind: "Unicode 转义", Output: out}, nil
		}
	}

	// 5. URL 百分号编码（路径/片段中的 + 保留原义，查询参数中的 + 按空格还原）
	if rePercentByte.MatchString(input) {
		if out, err := unescapeURLSmart(input); err == nil && out != input && utf8.ValidString(out) {
			return decodeResult{Kind: "URL 编码", Output: out}, nil
		}
	}

	// 6. HTML 实体
	if reHTMLEntity.MatchString(input) {
		out := html.UnescapeString(input)
		if out != input {
			return decodeResult{Kind: "HTML 实体", Output: out}, nil
		}
	}

	// 7. Hex（仅当解码结果为可打印 UTF-8 时采用，避免把普通英文词误判）
	if out, err := decodeHexStrictPrintable(trimmed); err == nil {
		return decodeResult{Kind: "Hex 十六进制", Output: out}, nil
	}

	// 8. Base64 / Base64URL（仅当解码结果为可打印 UTF-8 时采用）
	if out, err := decodeBase64StrictPrintable(trimmed); err == nil {
		return decodeResult{Kind: "Base64", Output: out}, nil
	}

	return decodeResult{}, fmt.Errorf("未识别出常见编码格式（可打开「编码 / 解码…」手动指定）")
}

func autoDecodeBest(input string) (string, error) {
	res, err := autoDecodeDetect(input)
	if err != nil {
		return "", err
	}
	return res.Output, nil
}

// unescapeURLSmart 对 URL 路径/片段使用 PathUnescape 以保留字面量 '+'，
// 仅对查询参数或普通查询串使用 QueryUnescape（将 '+' 还原为空格）。
func unescapeURLSmart(input string) (string, error) {
	if !strings.Contains(input, "://") && !strings.HasPrefix(input, "/") {
		return url.QueryUnescape(input)
	}
	mainPart, fragPart, hasFrag := strings.Cut(input, "#")
	pathPart, queryPart, hasQuery := strings.Cut(mainPart, "?")
	decPath, err := url.PathUnescape(pathPart)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(decPath)
	if hasQuery {
		decQuery, err := url.QueryUnescape(queryPart)
		if err != nil {
			return "", err
		}
		b.WriteByte('?')
		b.WriteString(decQuery)
	}
	if hasFrag {
		decFrag, err := url.PathUnescape(fragPart)
		if err != nil {
			return "", err
		}
		b.WriteByte('#')
		b.WriteString(decFrag)
	}
	return b.String(), nil
}

func decodeBase64Flexible(input string) (string, error) {
	clean := stripWhitespace(input)
	if clean == "" {
		return "", fmt.Errorf("Base64 内容为空")
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(clean, "-", "+"), "_", "/")
	if rem := len(normalized) % 4; rem != 0 {
		normalized += strings.Repeat("=", 4-rem)
	}
	raw, err := base64.StdEncoding.DecodeString(normalized)
	if err != nil {
		return "", fmt.Errorf("Base64 解码失败：%w", err)
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("解码结果不是有效 UTF-8 文本（%d 字节）", len(raw))
	}
	return string(raw), nil
}

func decodeBase64StrictPrintable(trimmed string) (string, error) {
	clean := stripWhitespace(trimmed)
	if len(clean) < 4 {
		return "", fmt.Errorf("too short")
	}
	// 仅允许 Base64 / Base64URL 字符集
	for _, r := range clean {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '+' || r == '/' || r == '-' || r == '_' || r == '=') {
			return "", fmt.Errorf("invalid char")
		}
	}
	// 纯数字避免与普通 ID 混淆
	if allDigits(clean) {
		return "", fmt.Errorf("all digits")
	}
	out, err := decodeBase64Flexible(clean)
	if err != nil || !isMostlyPrintable(out) {
		return "", fmt.Errorf("not printable")
	}
	return out, nil
}

func decodeHexFlexible(input string) (string, error) {
	clean := strings.TrimSpace(input)
	clean = strings.TrimPrefix(strings.TrimPrefix(clean, "0x"), "0X")
	clean = strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "", ":", "", "-", "").Replace(clean)
	if clean == "" {
		return "", fmt.Errorf("Hex 内容为空")
	}
	if len(clean)%2 != 0 {
		return "", fmt.Errorf("Hex 长度必须为偶数")
	}
	raw, err := hex.DecodeString(clean)
	if err != nil {
		return "", fmt.Errorf("Hex 解码失败：%w", err)
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("解码结果不是有效 UTF-8 文本（%d 字节）", len(raw))
	}
	return string(raw), nil
}

func decodeHexStrictPrintable(trimmed string) (string, error) {
	hasPrefix := strings.HasPrefix(trimmed, "0x") || strings.HasPrefix(trimmed, "0X")
	clean := strings.TrimPrefix(strings.TrimPrefix(trimmed, "0x"), "0X")
	clean = strings.NewReplacer(" ", "", ":", "").Replace(clean)
	if len(clean) < 4 || len(clean)%2 != 0 {
		return "", fmt.Errorf("bad len")
	}
	if !hasPrefix && len(clean) < 6 {
		return "", fmt.Errorf("too short without 0x")
	}
	if allDigits(clean) && !hasPrefix {
		return "", fmt.Errorf("all digits")
	}
	for _, r := range clean {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return "", fmt.Errorf("not hex")
		}
	}
	raw, err := hex.DecodeString(clean)
	if err != nil || !utf8.Valid(raw) || !isMostlyPrintable(string(raw)) {
		return "", fmt.Errorf("not printable")
	}
	return string(raw), nil
}

func encodeUnicode(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s) * 2)
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		} else if r <= 0xFFFF {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, "\\u%04x\\u%04x", r1, r2)
		}
	}
	return b.String(), nil
}

func decodeUnicode(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+6 <= len(s) && s[i+1] == 'u' {
			v, err := strconv.ParseUint(s[i+2:i+6], 16, 32)
			if err == nil {
				r := rune(v)
				// 处理 UTF-16 代理对（如 Emoji \uD83D\uDE00）
				if utf16.IsSurrogate(r) && i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
					v2, err2 := strconv.ParseUint(s[i+8:i+12], 16, 32)
					if err2 == nil {
						decoded := utf16.DecodeRune(r, rune(v2))
						if decoded != utf8.RuneError {
							b.WriteRune(decoded)
							i += 12
							continue
						}
					}
				}
				b.WriteRune(r)
				i += 6
				continue
			}
		}
		if s[i] == '\\' && i+10 <= len(s) && s[i+1] == 'U' {
			v, err := strconv.ParseUint(s[i+2:i+10], 16, 32)
			if err == nil && utf8.ValidRune(rune(v)) {
				b.WriteRune(rune(v))
				i += 10
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String(), nil
}

func decodeJWT(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if !reJWT.MatchString(trimmed) {
		return "", fmt.Errorf("不是有效的 JWT 格式")
	}
	parts := strings.Split(trimmed, ".")
	headerRaw, err := decodeBase64Flexible(parts[0])
	if err != nil {
		return "", fmt.Errorf("JWT Header 解码失败：%w", err)
	}
	payloadRaw, err := decodeBase64Flexible(parts[1])
	if err != nil {
		return "", fmt.Errorf("JWT Payload 解码失败：%w", err)
	}
	var header, payload any
	if err := json.Unmarshal([]byte(headerRaw), &header); err != nil {
		return "", fmt.Errorf("JWT Header 不是有效 JSON")
	}
	if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
		return "", fmt.Errorf("JWT Payload 不是有效 JSON")
	}
	doc := map[string]any{
		"header":    header,
		"payload":   payload,
		"signature": parts[2],
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func timestampToDate(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return "", fmt.Errorf("不是合法的 Unix 时间戳")
	}
	var t time.Time
	switch {
	case len(trimmed) == 13 || (strings.HasPrefix(trimmed, "-") && len(trimmed) == 14):
		t = time.UnixMilli(n)
	case len(trimmed) == 10 || (strings.HasPrefix(trimmed, "-") && len(trimmed) == 11):
		t = time.Unix(n, 0)
	default:
		return "", fmt.Errorf("仅支持 10 位秒或 13 位毫秒时间戳")
	}
	if t.Year() < 1970 || t.Year() > 2100 {
		return "", fmt.Errorf("时间戳超出常见范围（1970-2100）")
	}
	return fmt.Sprintf("%s (UTC: %s)", t.Local().Format("2006-01-02 15:04:05 -07:00"), t.UTC().Format(time.RFC3339)), nil
}

func dateToTimestamp(input string) (string, error) {
	t, ok := parseDateTime(strings.TrimSpace(input))
	if !ok {
		return "", fmt.Errorf("无法识别的日期时间格式")
	}
	return fmt.Sprintf("秒: %d\n毫秒: %d", t.Unix(), t.UnixMilli()), nil
}

func applyROT13(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune('A' + (r-'A'+13)%26)
		case r >= 'a' && r <= 'z':
			b.WriteRune('a' + (r-'a'+13)%26)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func stripWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isMostlyPrintable(s string) bool {
	if s == "" {
		return false
	}
	total, okCount := 0, 0
	for _, r := range s {
		total++
		if unicode.IsPrint(r) || r == '\n' || r == '\r' || r == '\t' {
			okCount++
		}
	}
	return okCount == total
}
