package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"io"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const defaultFormatIndent = "    " // 4 空格

type formatOption struct {
	ID     string
	Label  string
	Detail string
	Fn     func(string) (string, error)
}

type formatResult struct {
	Kind   string
	Output string
}

func formatOptions() []formatOption {
	return []formatOption{
		{ID: "auto-format", Label: "自动识别并格式化", Detail: "自动识别 JSON、XML、HTML、Go、SQL、CSS、YAML（默认 4 空格）", Fn: autoFormatBest},
		{ID: "json-pretty-4", Label: "JSON 美化（4 空格）", Detail: "保留原键顺序与大整数精度（默认）", Fn: func(s string) (string, error) {
			return formatJSONIndent(s, "    ")
		}},
		{ID: "json-pretty-2", Label: "JSON 美化（2 空格）", Detail: "保留原键顺序与大整数精度", Fn: func(s string) (string, error) {
			return formatJSONIndent(s, "  ")
		}},
		{ID: "json-pretty-tab", Label: "JSON 美化（Tab 缩进）", Detail: "保留原键顺序与大整数精度", Fn: func(s string) (string, error) {
			return formatJSONIndent(s, "\t")
		}},
		{ID: "json-sort", Label: "JSON 美化（按键名排序）", Detail: "4 空格缩进，按键名字母升序排列（便于 Diff 对比）", Fn: func(s string) (string, error) {
			return formatJSONSortKeys(s, defaultFormatIndent)
		}},
		{ID: "json-minify", Label: "JSON 压缩（单行）", Detail: "移除空白字符并保留键顺序与大整数精度", Fn: minifyJSON},
		{ID: "xml-pretty", Label: "XML / SVG 美化（4 空格）", Detail: "保留声明、注释、CDATA、属性顺序与命名空间", Fn: func(s string) (string, error) {
			return formatMarkup(s, defaultFormatIndent, false)
		}},
		{ID: "xml-minify", Label: "XML / SVG 压缩", Detail: "移除标签间多余空白，保留 CDATA 与属性", Fn: func(s string) (string, error) {
			return minifyMarkup(s, false)
		}},
		{ID: "html-pretty", Label: "HTML 美化（4 空格）", Detail: "识别 void 标签，保护 pre / script / style / textarea 原文", Fn: func(s string) (string, error) {
			return formatMarkup(s, defaultFormatIndent, true)
		}},
		{ID: "html-minify", Label: "HTML 压缩", Detail: "移除标签间多余空白，保护 pre / script / style / textarea", Fn: func(s string) (string, error) {
			return minifyMarkup(s, true)
		}},
		{ID: "yaml-pretty", Label: "YAML 美化（4 空格）", Detail: "基于 yaml.v3，保留注释、键顺序与多文档", Fn: func(s string) (string, error) {
			return formatYAML(s, 4)
		}},
		{ID: "sql-pretty", Label: "SQL 美化（4 空格）", Detail: "关键字大写、核心子句换行与子查询缩进", Fn: func(s string) (string, error) {
			return formatSQL(s, defaultFormatIndent)
		}},
		{ID: "sql-minify", Label: "SQL 压缩", Detail: "合并多余空白并保留字符串与注释边界", Fn: minifySQL},
		{ID: "go-fmt", Label: "Go 格式化（gofmt）", Detail: "调用标准库 go/format.Source（按官方规范使用 Tab）", Fn: formatGo},
		{ID: "css-pretty", Label: "CSS 美化（4 空格）", Detail: "规范大括号与声明换行，保留注释与字符串", Fn: func(s string) (string, error) {
			return formatCSS(s, defaultFormatIndent)
		}},
		{ID: "css-minify", Label: "CSS 压缩", Detail: "移除注释与多余空白", Fn: minifyCSS},
	}
}

func autoFormatBest(input string) (string, error) {
	res, err := autoFormatDetect(input)
	if err != nil {
		return "", err
	}
	return res.Output, nil
}

var (
	reSQLStart = regexp.MustCompile(`(?is)^(?:\s*(?:--[^\n]*\n|/\*[\s\S]*?\*/))*\s*(?:select|with|insert|update|delete|create|alter|drop)\b`)
	reGoStart  = regexp.MustCompile(`(?m)^\s*(?:package|func|type|import|var|const)\s+`)
	reHTMLHint = regexp.MustCompile(`(?i)<(?:!doctype\s+html|html|head|body|div|span|p|br|hr|img|script|style|input|meta|link|section|article|header|footer|nav|table|form|button)\b`)
	reCSSHint  = regexp.MustCompile(`(?s)[^{}\s][^{}]*\{\s*[a-zA-Z\-]+\s*:\s*[^;{}]+(?:\s*;\s*[a-zA-Z\-]+\s*:\s*[^;{}]+)*\s*;?\s*\}`)
	reYAMLHint = regexp.MustCompile(`(?m)^(?:---(?:\s|$)|[A-Za-z0-9_.\-"]+\s*:(?:\s|$)|-\s+\S)`)
)

// autoFormatDetect 按特征顺序自动识别输入格式并执行美化。
func autoFormatDetect(input string) (formatResult, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return formatResult{}, fmt.Errorf("输入为空，无法格式化")
	}

	// 1. JSON
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if out, err := formatJSONIndent(input, defaultFormatIndent); err == nil {
			return formatResult{Kind: "JSON", Output: out}, nil
		}
	}

	// 2. HTML / XML
	if strings.HasPrefix(trimmed, "<") && strings.Contains(trimmed, ">") {
		lower := strings.ToLower(trimmed)
		isHTML := strings.HasPrefix(lower, "<!doctype html") ||
			(!strings.HasPrefix(lower, "<?xml") && reHTMLHint.MatchString(trimmed))
		if isHTML {
			if out, err := formatMarkup(input, defaultFormatIndent, true); err == nil {
				return formatResult{Kind: "HTML", Output: out}, nil
			}
		} else {
			if out, err := formatMarkup(input, defaultFormatIndent, false); err == nil {
				return formatResult{Kind: "XML", Output: out}, nil
			}
		}
	}

	// 3. Go
	if reGoStart.MatchString(trimmed) && !reSQLStart.MatchString(trimmed) {
		if out, err := formatGo(input); err == nil {
			return formatResult{Kind: "Go", Output: out}, nil
		}
	}

	// 4. SQL
	if reSQLStart.MatchString(trimmed) {
		if out, err := formatSQL(input, defaultFormatIndent); err == nil {
			return formatResult{Kind: "SQL", Output: out}, nil
		}
	}

	// 5. CSS
	if strings.Contains(trimmed, "{") && strings.Contains(trimmed, "}") &&
		strings.Contains(trimmed, ":") && reCSSHint.MatchString(trimmed) {
		if out, err := formatCSS(input, defaultFormatIndent); err == nil {
			return formatResult{Kind: "CSS", Output: out}, nil
		}
	}

	// 6. YAML（放在最后，避免把 JSON / CSS / Go 误判为 YAML）
	if (strings.Contains(trimmed, "\n") || strings.HasPrefix(trimmed, "---")) && reYAMLHint.MatchString(trimmed) {
		if out, err := formatYAML(input, 4); err == nil {
			return formatResult{Kind: "YAML", Output: out}, nil
		}
	}

	return formatResult{}, fmt.Errorf("未识别出支持的代码格式（可打开「格式化代码…」手动指定）")
}

// ---------- JSON ----------

func writeJSONStringNoEscape(b *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	raw := bytes.TrimSuffix(tmp.Bytes(), []byte("\n"))
	b.Write(raw)
	return nil
}

func writeJSONValue(b *bytes.Buffer, dec *json.Decoder, tok json.Token, indent string, depth int) error {
	switch v := tok.(type) {
	case json.Delim:
		if v == '{' || v == '[' {
			closeDelim := byte('}')
			if v == '[' {
				closeDelim = ']'
			}
			b.WriteByte(byte(v))
			if !dec.More() {
				endTok, err := dec.Token()
				if err != nil {
					return err
				}
				if d, ok := endTok.(json.Delim); !ok || byte(d) != closeDelim {
					return fmt.Errorf("期望 %q，实际得到 %v", closeDelim, endTok)
				}
				b.WriteByte(closeDelim)
				return nil
			}
			nextDepth := depth + 1
			first := true
			for dec.More() {
				if !first {
					b.WriteByte(',')
				}
				first = false
				b.WriteByte('\n')
				for i := 0; i < nextDepth; i++ {
					b.WriteString(indent)
				}
				if v == '{' {
					keyTok, err := dec.Token()
					if err != nil {
						return err
					}
					key, ok := keyTok.(string)
					if !ok {
						return fmt.Errorf("期望对象键字符串，实际得到 %v", keyTok)
					}
					if err := writeJSONStringNoEscape(b, key); err != nil {
						return err
					}
					b.WriteString(": ")
				}
				valTok, err := dec.Token()
				if err != nil {
					return err
				}
				if err := writeJSONValue(b, dec, valTok, indent, nextDepth); err != nil {
					return err
				}
			}
			endTok, err := dec.Token()
			if err != nil {
				return err
			}
			if d, ok := endTok.(json.Delim); !ok || byte(d) != closeDelim {
				return fmt.Errorf("期望 %q，实际得到 %v", closeDelim, endTok)
			}
			b.WriteByte('\n')
			for i := 0; i < depth; i++ {
				b.WriteString(indent)
			}
			b.WriteByte(closeDelim)
			return nil
		}
		return fmt.Errorf("意外的分隔符 %q", v)
	case string:
		return writeJSONStringNoEscape(b, v)
	case json.Number:
		b.WriteString(v.String())
		return nil
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
		return nil
	case nil:
		b.WriteString("null")
		return nil
	default:
		return fmt.Errorf("不支持的 JSON token: %T", tok)
	}
}

func formatJSONIndent(input, indent string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("JSON 内容为空")
	}
	dec := json.NewDecoder(strings.NewReader(input))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("JSON 语法错误：%w", err)
	}
	var b bytes.Buffer
	if err := writeJSONValue(&b, dec, tok, indent, 0); err != nil {
		return "", fmt.Errorf("JSON 语法错误：%w", err)
	}
	if extra, err := dec.Token(); err != io.EOF {
		if err != nil {
			return "", fmt.Errorf("JSON 尾部存在语法错误：%w", err)
		}
		return "", fmt.Errorf("JSON 尾部存在多余内容：%v", extra)
	}
	return b.String(), nil
}

func formatJSONSortKeys(input, indent string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("JSON 内容为空")
	}
	dec := json.NewDecoder(strings.NewReader(input))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return "", fmt.Errorf("JSON 语法错误：%w", err)
	}
	if extra, err := dec.Token(); err != io.EOF {
		if err != nil {
			return "", fmt.Errorf("JSON 尾部存在语法错误：%w", err)
		}
		return "", fmt.Errorf("JSON 尾部存在多余内容：%v", extra)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(val); err != nil {
		return "", fmt.Errorf("JSON 格式化失败：%w", err)
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func minifyJSON(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", fmt.Errorf("JSON 内容为空")
	}
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(trimmed)); err != nil {
		return "", fmt.Errorf("JSON 语法错误：%w", err)
	}
	return b.String(), nil
}

// ---------- XML / HTML ----------

type markupTokenKind int

const (
	mkText markupTokenKind = iota
	mkOpen
	mkClose
	mkSelfClose
	mkComment
	mkCDATA
	mkDecl // <?xml ...?> or <!DOCTYPE ...>
	mkRaw  // <script>...</script>, <pre>...</pre>, etc. (HTML)
)

type markupToken struct {
	kind markupTokenKind
	name string // lowercase tag name for open/close/selfClose/raw
	raw  string
}

var htmlVoidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

var htmlRawTags = map[string]bool{
	"pre": true, "script": true, "style": true, "textarea": true,
}

func extractTagName(s string) string {
	i := 0
	for i < len(s) && (s[i] == '<' || s[i] == '/' || isSpaceByte(s[i])) {
		i++
	}
	start := i
	for i < len(s) && !isSpaceByte(s[i]) && s[i] != '>' && s[i] != '/' {
		i++
	}
	return strings.ToLower(s[start:i])
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func findTagEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func tokenizeMarkup(input string, isHTML bool) ([]markupToken, error) {
	var tokens []markupToken
	n := len(input)
	i := 0
	for i < n {
		if input[i] != '<' {
			j := strings.IndexByte(input[i:], '<')
			if j < 0 {
				tokens = append(tokens, markupToken{kind: mkText, raw: input[i:]})
				break
			}
			tokens = append(tokens, markupToken{kind: mkText, raw: input[i : i+j]})
			i += j
			continue
		}
		// Comment
		if strings.HasPrefix(input[i:], "<!--") {
			end := strings.Index(input[i+4:], "-->")
			if end < 0 {
				return nil, fmt.Errorf("未闭合的注释 <!--")
			}
			raw := input[i : i+4+end+3]
			tokens = append(tokens, markupToken{kind: mkComment, raw: raw})
			i += len(raw)
			continue
		}
		// CDATA
		if strings.HasPrefix(input[i:], "<![CDATA[") {
			end := strings.Index(input[i+9:], "]]>")
			if end < 0 {
				return nil, fmt.Errorf("未闭合的 CDATA 段")
			}
			raw := input[i : i+9+end+3]
			tokens = append(tokens, markupToken{kind: mkCDATA, raw: raw})
			i += len(raw)
			continue
		}
		// Processing instruction <?...?>
		if strings.HasPrefix(input[i:], "<?") {
			end := strings.Index(input[i+2:], "?>")
			if end < 0 {
				return nil, fmt.Errorf("未闭合的处理指令 <?")
			}
			raw := input[i : i+2+end+2]
			tokens = append(tokens, markupToken{kind: mkDecl, raw: raw})
			i += len(raw)
			continue
		}
		// Declaration <!DOCTYPE ...> etc.
		if strings.HasPrefix(input[i:], "<!") {
			end := findTagEnd(input, i+2)
			if end < 0 {
				return nil, fmt.Errorf("未闭合的声明标签 <!")
			}
			raw := input[i : end+1]
			tokens = append(tokens, markupToken{kind: mkDecl, raw: raw})
			i = end + 1
			continue
		}
		// Closing tag </...>
		if strings.HasPrefix(input[i:], "</") {
			end := findTagEnd(input, i+2)
			if end < 0 {
				return nil, fmt.Errorf("未闭合的结束标签")
			}
			raw := input[i : end+1]
			tokens = append(tokens, markupToken{kind: mkClose, name: extractTagName(raw), raw: raw})
			i = end + 1
			continue
		}
		// Opening or self-closing tag
		end := findTagEnd(input, i+1)
		if end < 0 {
			return nil, fmt.Errorf("未闭合的标签 %q", input[i:min(i+24, n)])
		}
		raw := input[i : end+1]
		name := extractTagName(raw)
		if name == "" {
			// 非标签的 '<'（例如比较符号），作为纯文本保留
			tokens = append(tokens, markupToken{kind: mkText, raw: "<"})
			i++
			continue
		}
		trimmedEnd := strings.TrimSpace(raw[:len(raw)-1])
		isSelf := strings.HasSuffix(trimmedEnd, "/") || (isHTML && htmlVoidTags[name])
		if isSelf {
			tokens = append(tokens, markupToken{kind: mkSelfClose, name: name, raw: raw})
			i = end + 1
			continue
		}
		if isHTML && htmlRawTags[name] {
			closeIdx := findClosingTagCI(input, end+1, name)
			if closeIdx >= 0 {
				closeEnd := findTagEnd(input, closeIdx+2)
				if closeEnd >= 0 {
					full := input[i : closeEnd+1]
					tokens = append(tokens, markupToken{kind: mkRaw, name: name, raw: full})
					i = closeEnd + 1
					continue
				}
			}
		}
		tokens = append(tokens, markupToken{kind: mkOpen, name: name, raw: raw})
		i = end + 1
	}
	return tokens, nil
}

func findClosingTagCI(s string, from int, tag string) int {
	lowerTag := strings.ToLower(tag)
	needle := "</" + lowerTag
	i := from
	for i < len(s) {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			return -1
		}
		pos := i + rel
		if pos+len(needle) <= len(s) && strings.EqualFold(s[pos:pos+len(needle)], needle) {
			next := pos + len(needle)
			if next < len(s) && (s[next] == '>' || isSpaceByte(s[next])) {
				return pos
			}
		}
		i = pos + 1
	}
	return -1
}

func formatMarkup(input, indent string, isHTML bool) (string, error) {
	if strings.TrimSpace(input) == "" {
		kind := "XML"
		if isHTML {
			kind = "HTML"
		}
		return "", fmt.Errorf("%s 内容为空", kind)
	}
	tokens, err := tokenizeMarkup(input, isHTML)
	if err != nil {
		return "", err
	}
	hasTag := false
	for _, tk := range tokens {
		if tk.kind != mkText {
			hasTag = true
			break
		}
	}
	if !hasTag {
		kind := "XML"
		if isHTML {
			kind = "HTML"
		}
		return "", fmt.Errorf("未检测到有效的 %s 标签", kind)
	}

	var out []string
	depth := 0
	writeLine := func(d int, text string) {
		out = append(out, strings.Repeat(indent, d)+text)
	}

	for i := 0; i < len(tokens); i++ {
		tk := tokens[i]
		switch tk.kind {
		case mkText:
			t := strings.TrimSpace(tk.raw)
			if t == "" {
				continue
			}
			writeLine(depth, t)
		case mkOpen:
			// 将 <tag>短文本</tag> 保持单行
			if i+2 < len(tokens) && tokens[i+1].kind == mkText && tokens[i+2].kind == mkClose && tokens[i+2].name == tk.name {
				mid := strings.TrimSpace(tokens[i+1].raw)
				if !strings.Contains(mid, "\n") {
					writeLine(depth, tk.raw+mid+tokens[i+2].raw)
					i += 2
					continue
				}
			}
			// 空标签 <tag></tag> 或 <tag>   </tag>
			if i+1 < len(tokens) && tokens[i+1].kind == mkClose && tokens[i+1].name == tk.name {
				writeLine(depth, tk.raw+tokens[i+1].raw)
				i++
				continue
			}
			writeLine(depth, tk.raw)
			depth++
		case mkClose:
			if depth > 0 {
				depth--
			}
			writeLine(depth, tk.raw)
		case mkSelfClose, mkComment, mkCDATA, mkDecl:
			writeLine(depth, tk.raw)
		case mkRaw:
			writeLine(depth, tk.raw)
		}
	}
	return strings.Join(out, "\n"), nil
}

func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return b.String()
}

func minifyMarkup(input string, isHTML bool) (string, error) {
	if strings.TrimSpace(input) == "" {
		kind := "XML"
		if isHTML {
			kind = "HTML"
		}
		return "", fmt.Errorf("%s 内容为空", kind)
	}
	tokens, err := tokenizeMarkup(input, isHTML)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, tk := range tokens {
		switch tk.kind {
		case mkText:
			if strings.TrimSpace(tk.raw) == "" {
				continue
			}
			b.WriteString(strings.TrimSpace(collapseWhitespace(tk.raw)))
		default:
			b.WriteString(tk.raw)
		}
	}
	return b.String(), nil
}

// ---------- YAML ----------

func formatYAML(input string, indentWidth int) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("YAML 内容为空")
	}
	dec := yaml.NewDecoder(strings.NewReader(input))
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indentWidth)

	count := 0
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = enc.Close()
			return "", fmt.Errorf("YAML 语法错误：%w", err)
		}
		if doc.Kind == 0 {
			continue
		}
		if err := enc.Encode(&doc); err != nil {
			_ = enc.Close()
			return "", fmt.Errorf("YAML 格式化失败：%w", err)
		}
		count++
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("YAML 格式化失败：%w", err)
	}
	if count == 0 {
		return "", fmt.Errorf("YAML 内容为空")
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// ---------- SQL ----------

type sqlTokenKind int

const (
	sqlWord sqlTokenKind = iota
	sqlString
	sqlLineComment
	sqlBlockComment
	sqlPunct // ( ) , ;
	sqlOther
)

type sqlToken struct {
	kind sqlTokenKind
	raw  string
}

func tokenizeSQL(input string) []sqlToken {
	var tokens []sqlToken
	n := len(input)
	for i := 0; i < n; {
		c := input[i]
		if isSpaceByte(c) {
			i++
			continue
		}
		// Line comment --
		if c == '-' && i+1 < n && input[i+1] == '-' {
			end := strings.IndexByte(input[i:], '\n')
			if end < 0 {
				tokens = append(tokens, sqlToken{kind: sqlLineComment, raw: input[i:]})
				break
			}
			tokens = append(tokens, sqlToken{kind: sqlLineComment, raw: input[i : i+end]})
			i += end + 1
			continue
		}
		// Block comment /* */
		if c == '/' && i+1 < n && input[i+1] == '*' {
			end := strings.Index(input[i+2:], "*/")
			if end < 0 {
				tokens = append(tokens, sqlToken{kind: sqlBlockComment, raw: input[i:]})
				break
			}
			tokens = append(tokens, sqlToken{kind: sqlBlockComment, raw: input[i : i+2+end+2]})
			i += 2 + end + 2
			continue
		}
		// Quoted string / identifier
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			j := i + 1
			for j < n {
				if input[j] == '\\' && quote != '`' && j+1 < n {
					j += 2
					continue
				}
				if input[j] == quote {
					if j+1 < n && input[j+1] == quote {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			tokens = append(tokens, sqlToken{kind: sqlString, raw: input[i:j]})
			i = j
			continue
		}
		if c == '(' || c == ')' || c == ',' || c == ';' {
			tokens = append(tokens, sqlToken{kind: sqlPunct, raw: string(c)})
			i++
			continue
		}
		if unicode.IsLetter(rune(c)) || c == '_' {
			j := i + 1
			for j < n && (isASCIIAlphaNum(input[j]) || input[j] == '_') {
				j++
			}
			tokens = append(tokens, sqlToken{kind: sqlWord, raw: input[i:j]})
			i = j
			continue
		}
		if isASCIIDigit(c) {
			j := i + 1
			for j < n && (isASCIIDigit(input[j]) || input[j] == '.') {
				j++
			}
			tokens = append(tokens, sqlToken{kind: sqlOther, raw: input[i:j]})
			i = j
			continue
		}
		// Multi-char operators
		if i+1 < n {
			two := input[i : i+2]
			if two == "<>" || two == "!=" || two == "<=" || two == ">=" || two == "||" {
				tokens = append(tokens, sqlToken{kind: sqlOther, raw: two})
				i += 2
				continue
			}
		}
		tokens = append(tokens, sqlToken{kind: sqlOther, raw: string(c)})
		i++
	}
	return tokens
}

var sqlKeywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "AND": true, "OR": true,
	"NOT": true, "IN": true, "IS": true, "NULL": true, "AS": true,
	"ASC": true, "DESC": true, "DISTINCT": true, "JOIN": true,
	"LEFT": true, "RIGHT": true, "INNER": true, "OUTER": true,
	"FULL": true, "CROSS": true, "ON": true, "GROUP": true, "BY": true,
	"HAVING": true, "ORDER": true, "LIMIT": true, "OFFSET": true,
	"UNION": true, "ALL": true, "INSERT": true, "INTO": true,
	"VALUES": true, "UPDATE": true, "SET": true, "DELETE": true,
	"CREATE": true, "DROP": true, "ALTER": true, "TABLE": true,
	"ADD": true, "COLUMN": true, "PRIMARY": true, "KEY": true,
	"FOREIGN": true, "REFERENCES": true, "DEFAULT": true, "UNIQUE": true,
	"INDEX": true, "WITH": true, "RETURNING": true, "CASE": true,
	"WHEN": true, "THEN": true, "ELSE": true, "END": true,
	"LIKE": true, "ILIKE": true, "BETWEEN": true, "EXISTS": true,
	"TRUE": true, "FALSE": true, "CAST": true, "USING": true,
	"COUNT": true, "SUM": true, "AVG": true, "MIN": true, "MAX": true,
	"COALESCE": true, "IFNULL": true,
}

var sqlFuncNames = map[string]bool{
	"COUNT": true, "SUM": true, "AVG": true, "MIN": true, "MAX": true,
	"COALESCE": true, "IFNULL": true, "CAST": true,
}

var sqlMultiWordClauses = [][]string{
	{"LEFT", "OUTER", "JOIN"},
	{"RIGHT", "OUTER", "JOIN"},
	{"FULL", "OUTER", "JOIN"},
	{"LEFT", "JOIN"},
	{"RIGHT", "JOIN"},
	{"INNER", "JOIN"},
	{"OUTER", "JOIN"},
	{"FULL", "JOIN"},
	{"CROSS", "JOIN"},
	{"GROUP", "BY"},
	{"ORDER", "BY"},
	{"UNION", "ALL"},
	{"INSERT", "INTO"},
	{"DELETE", "FROM"},
	{"CREATE", "TABLE"},
	{"DROP", "TABLE"},
	{"ALTER", "TABLE"},
}

var sqlSingleWordClauses = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "JOIN": true,
	"HAVING": true, "LIMIT": true, "OFFSET": true, "UNION": true,
	"VALUES": true, "UPDATE": true, "SET": true, "WITH": true,
	"RETURNING": true,
}

var sqlIndentedBreaks = map[string]bool{
	"AND": true, "OR": true, "ON": true, "WHEN": true, "ELSE": true, "END": true,
}

func matchSQLMultiWord(tokens []sqlToken, i int) ([]string, bool) {
	for _, phrase := range sqlMultiWordClauses {
		if i+len(phrase) > len(tokens) {
			continue
		}
		ok := true
		for k, w := range phrase {
			if tokens[i+k].kind != sqlWord || strings.ToUpper(tokens[i+k].raw) != w {
				ok = false
				break
			}
		}
		if ok {
			return phrase, true
		}
	}
	return nil, false
}

func formatSQL(input, indent string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("SQL 内容为空")
	}
	tokens := tokenizeSQL(input)
	if len(tokens) == 0 {
		return "", fmt.Errorf("SQL 内容为空")
	}

	var b bytes.Buffer
	depth := 0
	var parenIsSubquery []bool
	atLineStart := true
	lastWord := ""
	needSpace := false
	inBetween := false

	writeIndent := func(d int) {
		for k := 0; k < d; k++ {
			b.WriteString(indent)
		}
	}
	newline := func(d int) {
		raw := b.String()
		if raw != "" && !strings.HasSuffix(raw, "\n") {
			b.WriteByte('\n')
		}
		writeIndent(d)
		atLineStart = true
		needSpace = false
	}
	emit := func(text string, spaceAfter bool) {
		if needSpace && !atLineStart {
			b.WriteByte(' ')
		}
		b.WriteString(text)
		atLineStart = false
		needSpace = spaceAfter
	}

	for i := 0; i < len(tokens); i++ {
		tk := tokens[i]
		switch tk.kind {
		case sqlLineComment:
			if !atLineStart {
				b.WriteByte(' ')
			}
			b.WriteString(tk.raw)
			newline(depth)
			continue
		case sqlBlockComment:
			emit(tk.raw, true)
			continue
		case sqlPunct:
			switch tk.raw {
			case "(":
				sub := false
				if i+1 < len(tokens) && tokens[i+1].kind == sqlWord {
					nw := strings.ToUpper(tokens[i+1].raw)
					if nw == "SELECT" || nw == "WITH" {
						sub = true
					}
				}
				// 关键字后加空格（如 IN (...)），函数名后不加空格（如 COUNT(*)）
				if sqlKeywords[lastWord] && !sqlFuncNames[lastWord] && needSpace && !atLineStart {
					b.WriteByte(' ')
				}
				b.WriteByte('(')
				parenIsSubquery = append(parenIsSubquery, sub)
				if sub {
					depth++
					newline(depth)
				} else {
					atLineStart = false
					needSpace = false
				}
			case ")":
				sub := false
				if len(parenIsSubquery) > 0 {
					sub = parenIsSubquery[len(parenIsSubquery)-1]
					parenIsSubquery = parenIsSubquery[:len(parenIsSubquery)-1]
				}
				if sub {
					if depth > 0 {
						depth--
					}
					newline(depth)
				}
				b.WriteByte(')')
				atLineStart = false
				needSpace = true
			case ",":
				b.WriteByte(',')
				needSpace = true
				atLineStart = false
			case ";":
				b.WriteByte(';')
				depth = 0
				parenIsSubquery = nil
				inBetween = false
				if i+1 < len(tokens) {
					newline(0)
				} else {
					atLineStart = false
					needSpace = false
				}
			}
			lastWord = ""
			continue
		case sqlWord:
			if phrase, ok := matchSQLMultiWord(tokens, i); ok {
				if b.Len() > 0 && !atLineStart {
					newline(depth)
				}
				emit(strings.Join(phrase, " "), true)
				lastWord = phrase[len(phrase)-1]
				inBetween = false
				i += len(phrase) - 1
				continue
			}
			up := strings.ToUpper(tk.raw)
			if up == "BETWEEN" {
				inBetween = true
				emit(up, true)
				lastWord = up
				continue
			}
			if up == "AND" && inBetween {
				inBetween = false
				emit(up, true)
				lastWord = up
				continue
			}
			if sqlSingleWordClauses[up] {
				if b.Len() > 0 && !atLineStart {
					newline(depth)
				}
				inBetween = false
				emit(up, true)
				lastWord = up
				continue
			}
			if sqlIndentedBreaks[up] {
				extra := 0
				if up == "AND" || up == "OR" || up == "ON" || up == "WHEN" || up == "ELSE" {
					extra = 1
				}
				if b.Len() > 0 && !atLineStart {
					newline(depth + extra)
				}
				emit(up, true)
				lastWord = up
				continue
			}
			if sqlKeywords[up] {
				emit(up, true)
				lastWord = up
			} else {
				emit(tk.raw, true)
				lastWord = ""
			}
		case sqlString:
			emit(tk.raw, true)
			lastWord = ""
		default:
			if tk.raw == "." {
				// 去除点号前后多余空格（如 t . id -> t.id）
				raw := b.String()
				if strings.HasSuffix(raw, " ") {
					b.Truncate(len(raw) - 1)
				}
				b.WriteByte('.')
				needSpace = false
				atLineStart = false
				lastWord = ""
				continue
			}
			emit(tk.raw, true)
			lastWord = ""
		}
	}
	return strings.TrimRight(b.String(), " \t\n"), nil
}

func minifySQL(input string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("SQL 内容为空")
	}
	tokens := tokenizeSQL(input)
	if len(tokens) == 0 {
		return "", fmt.Errorf("SQL 内容为空")
	}
	var b strings.Builder
	for i, tk := range tokens {
		if i > 0 {
			prev := tokens[i-1]
			if prev.kind == sqlLineComment {
				b.WriteByte('\n')
			} else if tk.raw != "," && tk.raw != ";" && tk.raw != ")" && tk.raw != "." &&
				prev.raw != "(" && prev.raw != "." {
				b.WriteByte(' ')
			}
		}
		b.WriteString(tk.raw)
	}
	return b.String(), nil
}

// ---------- Go ----------

func formatGo(input string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("Go 代码为空")
	}
	out, err := format.Source([]byte(input))
	if err != nil {
		return "", fmt.Errorf("Go 格式化失败：%w", err)
	}
	res := string(out)
	if !strings.HasSuffix(input, "\n") {
		res = strings.TrimSuffix(res, "\n")
	}
	return res, nil
}

// ---------- CSS ----------

func formatCSS(input, indent string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("CSS 内容为空")
	}
	var b bytes.Buffer
	depth := 0
	var quote byte
	inSpace := false
	atLineStart := true
	inDeclValue := false
	n := len(input)

	writeIndent := func(d int) {
		for k := 0; k < d; k++ {
			b.WriteString(indent)
		}
	}
	trimTrailingSpaces := func() {
		raw := b.String()
		trimmed := strings.TrimRight(raw, " \t")
		if len(trimmed) < len(raw) {
			b.Truncate(len(trimmed))
		}
	}

	for i := 0; i < n; i++ {
		c := input[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < n {
				i++
				b.WriteByte(input[i])
			} else if c == quote {
				quote = 0
			}
			atLineStart = false
			inSpace = false
			continue
		}
		if c == '/' && i+1 < n && input[i+1] == '*' {
			end := strings.Index(input[i+2:], "*/")
			if end < 0 {
				b.WriteString(input[i:])
				break
			}
			comment := input[i : i+2+end+2]
			if !atLineStart {
				b.WriteByte('\n')
			}
			writeIndent(depth)
			b.WriteString(comment)
			b.WriteByte('\n')
			atLineStart = true
			inSpace = false
			i += 2 + end + 1
			continue
		}
		if c == '"' || c == '\'' {
			if atLineStart {
				writeIndent(depth)
				atLineStart = false
			} else if inSpace {
				b.WriteByte(' ')
			}
			quote = c
			b.WriteByte(c)
			inSpace = false
			continue
		}
		if isSpaceByte(c) {
			inSpace = true
			continue
		}
		switch c {
		case '{':
			trimTrailingSpaces()
			if b.Len() > 0 && !atLineStart {
				b.WriteByte(' ')
			}
			b.WriteString("{\n")
			depth++
			atLineStart = true
			inSpace = false
			inDeclValue = false
		case '}':
			if depth > 0 {
				depth--
			}
			trimTrailingSpaces()
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
			writeIndent(depth)
			b.WriteString("}\n")
			atLineStart = true
			inSpace = false
			inDeclValue = false
		case ';':
			trimTrailingSpaces()
			b.WriteString(";\n")
			atLineStart = true
			inSpace = false
			inDeclValue = false
		case ':':
			if atLineStart {
				writeIndent(depth)
				atLineStart = false
			} else if inSpace && depth == 0 {
				// 保留选择器中的伪类前空格（如 `div :hover`）
				b.WriteByte(' ')
			}
			b.WriteByte(':')
			// 仅在属性声明的第一个冒号后补空格，避免破坏 url(https://...) 或嵌套伪类
			if depth > 0 && !inDeclValue && !(i+1 < n && input[i+1] == '/') {
				b.WriteByte(' ')
				inDeclValue = true
			}
			inSpace = false
		default:
			if atLineStart {
				writeIndent(depth)
				atLineStart = false
			} else if inSpace {
				b.WriteByte(' ')
			}
			b.WriteByte(c)
			inSpace = false
		}
	}
	return strings.TrimRight(b.String(), " \t\n"), nil
}

func minifyCSS(input string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("CSS 内容为空")
	}
	var b bytes.Buffer
	var quote byte
	inSpace := false
	n := len(input)

	trimTrailingSpaces := func() {
		raw := b.String()
		trimmed := strings.TrimRight(raw, " \t")
		if len(trimmed) < len(raw) {
			b.Truncate(len(trimmed))
		}
	}

	for i := 0; i < n; i++ {
		c := input[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < n {
				i++
				b.WriteByte(input[i])
			} else if c == quote {
				quote = 0
			}
			inSpace = false
			continue
		}
		if c == '/' && i+1 < n && input[i+1] == '*' {
			end := strings.Index(input[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 1
			inSpace = true
			continue
		}
		if c == '"' || c == '\'' {
			if inSpace && b.Len() > 0 {
				last := b.String()[b.Len()-1]
				if last != '{' && last != '}' && last != ';' && last != ':' && last != ',' {
					b.WriteByte(' ')
				}
			}
			quote = c
			b.WriteByte(c)
			inSpace = false
			continue
		}
		if isSpaceByte(c) {
			inSpace = true
			continue
		}
		if c == '{' || c == '}' || c == ';' || c == ',' {
			trimTrailingSpaces()
			if c == '}' && strings.HasSuffix(b.String(), ";") {
				b.Truncate(b.Len() - 1)
			}
			b.WriteByte(c)
			inSpace = false
			continue
		}
		if inSpace && b.Len() > 0 {
			last := b.String()[b.Len()-1]
			if last != '{' && last != '}' && last != ';' && last != ':' && last != ',' {
				b.WriteByte(' ')
			}
		}
		b.WriteByte(c)
		inSpace = false
	}
	return strings.TrimSpace(b.String()), nil
}
