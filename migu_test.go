package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAutoDecodeAndCodecs(t *testing.T) {
	// JWT
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"123","name":"张三"}`))
	jwt := hdr + "." + pay + ".sig123"
	res, err := autoDecodeDetect(jwt)
	if err != nil || res.Kind != "JWT" || !strings.Contains(res.Output, "张三") {
		t.Fatalf("JWT auto decode failed: %+v %v", res, err)
	}

	// Unix timestamp
	res, err = autoDecodeDetect("1700000000")
	if err != nil || res.Kind != "Unix 时间戳" || !strings.Contains(res.Output, "2023-11-14") {
		t.Fatalf("timestamp auto decode failed: %+v %v", res, err)
	}

	// Unicode (including surrogate pair emoji)
	res, err = autoDecodeDetect(`\u4e2d\u6587\uD83D\uDE00`)
	if err != nil || res.Kind != "Unicode 转义" || res.Output != "中文😀" {
		t.Fatalf("unicode auto decode failed: %+v %v", res, err)
	}
	enc, err := encodeUnicode("中文😀")
	if err != nil || strings.ToLower(enc) != `\u4e2d\u6587\ud83d\ude00` {
		t.Fatalf("unicode encode failed: %q %v", enc, err)
	}

	// URL
	res, err = autoDecodeDetect("https%3A%2F%2Fwinc.si%2F%E4%B8%AD%E6%96%87")
	if err != nil || res.Kind != "URL 编码" || res.Output != "https://winc.si/中文" {
		t.Fatalf("URL auto decode failed: %+v %v", res, err)
	}

	// HTML
	res, err = autoDecodeDetect("&lt;div&gt;&amp;&quot;ok&quot;&lt;/div&gt;")
	if err != nil || res.Kind != "HTML 实体" || res.Output != `<div>&"ok"</div>` {
		t.Fatalf("HTML auto decode failed: %+v %v", res, err)
	}

	// Hex
	res, err = autoDecodeDetect("0x68656c6c6f")
	if err != nil || res.Kind != "Hex 十六进制" || res.Output != "hello" {
		t.Fatalf("Hex auto decode failed: %+v %v", res, err)
	}

	// Base64 (without padding)
	res, err = autoDecodeDetect("5L2g5aW9IFdpbmM")
	if err != nil || res.Kind != "Base64" || res.Output != "你好 Winc" {
		t.Fatalf("Base64 auto decode failed: %+v %v", res, err)
	}

	// ROT13 round-trip
	if applyROT13(applyROT13("Hello, Winc!")) != "Hello, Winc!" {
		t.Fatal("ROT13 round-trip failed")
	}
}

func TestExtractors(t *testing.T) {
	sample := `
服务器: 192.168.1.10, 10.0.0.2, 无效 999.999.1.1, 版本 1.2.3.4.5, 重复 10.0.0.2
IPv6: [2001:db8::1]:8080, fe80::1, C++ std::vector
链接: https://winc.si/docs(v1)?a=1，还有 https://example.com/a(b)。
域名: api.github.com, main.go, winc.si, mail@deeix.com
手机: 13812345678, +86-13912345678, 长数字 123456789012345
身份证: 11010519491231002X, 错误校验 110105194912310021
订单: ORDER-1001, ORDER-2002, ORDER-1001
`
	if got := extractIPv4s(sample); !reflect.DeepEqual(got, []string{"192.168.1.10", "10.0.0.2"}) {
		t.Fatalf("IPv4 mismatch: %v", got)
	}
	if got := extractIPv6s(sample); !reflect.DeepEqual(got, []string{"2001:db8::1", "fe80::1"}) {
		t.Fatalf("IPv6 mismatch: %v", got)
	}
	if got := extractURIs(sample); !reflect.DeepEqual(got, []string{"https://winc.si/docs(v1)?a=1", "https://example.com/a(b)"}) {
		t.Fatalf("URI mismatch: %v", got)
	}
	if got := extractEmails(sample); !reflect.DeepEqual(got, []string{"mail@deeix.com"}) {
		t.Fatalf("Email mismatch: %v", got)
	}
	if got := extractDomains(sample); !reflect.DeepEqual(got, []string{"winc.si", "example.com", "api.github.com", "deeix.com"}) {
		t.Fatalf("Domain mismatch: %v", got)
	}
	if got := extractCNPhones(sample); !reflect.DeepEqual(got, []string{"13812345678", "+86-13912345678"}) {
		t.Fatalf("Phone mismatch: %v", got)
	}
	if got := extractCNIDCards(sample); !reflect.DeepEqual(got, []string{"11010519491231002X"}) {
		t.Fatalf("IDCard mismatch: %v", got)
	}
	if got, err := extractByRegex(sample, `ORDER-\d+`); err != nil || !reflect.DeepEqual(got, []string{"ORDER-1001", "ORDER-2002"}) {
		t.Fatalf("Custom regex mismatch: %v %v", got, err)
	}
}

func TestSortModesAndDuplicates(t *testing.T) {
	// Alpha
	alpha := []string{"Banana", "apple", "Cherry", "Apple"}
	if got := sortAlpha(alpha, false); !reflect.DeepEqual(got, []string{"Apple", "apple", "Banana", "Cherry"}) {
		t.Fatalf("alpha asc: %v", got)
	}
	if got := sortAlpha(alpha, true); !reflect.DeepEqual(got, []string{"Cherry", "Banana", "apple", "Apple"}) {
		t.Fatalf("alpha desc: %v", got)
	}

	// Numeric
	num := []string{"x 100", "no-num", "x -2.5", "x 9", "x 10"}
	if got := sortNumeric(num, false); !reflect.DeepEqual(got, []string{"x -2.5", "x 9", "x 10", "x 100", "no-num"}) {
		t.Fatalf("num asc: %v", got)
	}
	if got := sortNumeric(num, true); !reflect.DeepEqual(got, []string{"x 100", "x 10", "x 9", "x -2.5", "no-num"}) {
		t.Fatalf("num desc: %v", got)
	}

	// Length (Unicode runes)
	lens := []string{"你好世界", "a", "中文", "abc"}
	if got := sortLength(lens, false); !reflect.DeepEqual(got, []string{"a", "中文", "abc", "你好世界"}) {
		t.Fatalf("len asc: %v", got)
	}
	if got := sortLength(lens, true); !reflect.DeepEqual(got, []string{"你好世界", "abc", "中文", "a"}) {
		t.Fatalf("len desc: %v", got)
	}

	// Date & Time
	dates := []string{
		"2026-12-30 12:00:00",
		"not-a-date",
		"2025-01-05",
		"2026/06/01 08:30:00",
	}
	if got := sortDate(dates, false); !reflect.DeepEqual(got, []string{"2025-01-05", "2026/06/01 08:30:00", "2026-12-30 12:00:00", "not-a-date"}) {
		t.Fatalf("date asc: %v", got)
	}
	if got := sortDate(dates, true); !reflect.DeepEqual(got, []string{"2026-12-30 12:00:00", "2026/06/01 08:30:00", "2025-01-05", "not-a-date"}) {
		t.Fatalf("date desc: %v", got)
	}

	// Frequency
	freq := []string{"b", "a", "b", "c", "b", "a"}
	if got := sortFrequency(freq, true); !reflect.DeepEqual(got, []string{"b", "b", "b", "a", "a", "c"}) {
		t.Fatalf("freq desc: %v", got)
	}
	if got := sortFrequency(freq, false); !reflect.DeepEqual(got, []string{"c", "a", "a", "b", "b", "b"}) {
		t.Fatalf("freq asc: %v", got)
	}

	// IPv4 / IPv6
	v4 := []string{"192.168.1.10", "2001:db8::1", "10.0.0.2", "192.168.1.2"}
	if got := sortIPv4(v4, false); !reflect.DeepEqual(got, []string{"10.0.0.2", "192.168.1.2", "192.168.1.10", "2001:db8::1"}) {
		t.Fatalf("ipv4 asc: %v", got)
	}
	if got := sortIPv4(v4, true); !reflect.DeepEqual(got, []string{"192.168.1.10", "192.168.1.2", "10.0.0.2", "2001:db8::1"}) {
		t.Fatalf("ipv4 desc: %v", got)
	}
	v6 := []string{"fe80::1", "10.0.0.1", "2001:db8::10", "::1", "[2001:db8::2]:443"}
	if got := sortIPv6(v6, false); !reflect.DeepEqual(got, []string{"::1", "[2001:db8::2]:443", "2001:db8::10", "fe80::1", "10.0.0.1"}) {
		t.Fatalf("ipv6 asc: %v", got)
	}
	if got := sortIPv6(v6, true); !reflect.DeepEqual(got, []string{"fe80::1", "2001:db8::10", "[2001:db8::2]:443", "::1", "10.0.0.1"}) {
		t.Fatalf("ipv6 desc: %v", got)
	}

	// Dedupe & duplicate decorations
	dupLines := []string{"a", "", "b", "a", "a", "b"}
	cleaned, removed := dedupeLines(dupLines)
	if removed != 3 || !reflect.DeepEqual(cleaned, []string{"a", "", "b"}) {
		t.Fatalf("dedupe mismatch: %v %d", cleaned, removed)
	}
	items, firstMap, marked, groups, truncated := buildDuplicateDecorations(dupLines)
	if marked != 5 || groups != 2 || truncated || len(items) != 5 || firstMap[5] != 1 {
		t.Fatalf("decorations mismatch: marked=%d groups=%d trunc=%v items=%d firstMap=%v", marked, groups, truncated, len(items), firstMap)
	}
}

func TestBinaryEndToEndJSONRPC(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	client := NewRPC(stdout, stdin)
	text := "192.168.1.10\n10.0.0.1\n192.168.1.10\n::1\n"

	client.Notify("winc/initialize", map[string]any{"protocol": 1})
	client.Notify("winc/documentOpened", map[string]any{"document": 1, "revision": 1, "text": text})

	// 1. 标记重复行
	client.Notify("winc/action", map[string]any{"action": "mark-duplicates"})
	req, err := client.Read()
	if err != nil || req.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor, got %+v (%v)", req, err)
	}
	replyJSON, _ := json.Marshal(editorState{
		Document:   1,
		Revision:   1,
		Text:       text,
		Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
	})
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(replyJSON)})
	dec, err := client.Read()
	if err != nil || dec.Method != "winc/setDecorations" {
		t.Fatalf("expected winc/setDecorations, got %+v (%v)", dec, err)
	}
	note, err := client.Read()
	if err != nil || note.Method != "winc/notify" {
		t.Fatalf("expected winc/notify, got %+v (%v)", note, err)
	}

	// 2. 点击标注菜单 → jump-first
	client.Notify("winc/decorationClicked", map[string]any{
		"document": 1,
		"revision": 1,
		"line":     3,
		"id":       "dup-3",
		"item":     "jump-first",
	})
	selReq, err := client.Read()
	if err != nil || selReq.Method != "winc/setSelection" {
		t.Fatalf("expected winc/setSelection, got %+v (%v)", selReq, err)
	}

	// 3. 打开排序选择面板 → 选择 IPv4 升序
	client.Notify("winc/action", map[string]any{"action": "sort-menu"})
	pickReq, err := client.Read()
	if err != nil || pickReq.Method != "winc/showPick" {
		t.Fatalf("expected winc/showPick, got %+v (%v)", pickReq, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickReq.ID, "result": map[string]any{"index": 10}})
	req, err = client.Read()
	if err != nil || req.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor after sort pick, got %+v (%v)", req, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(replyJSON)})
	editReq, err := client.Read()
	if err != nil || editReq.Method != "winc/applyEdit" {
		t.Fatalf("expected winc/applyEdit, got %+v (%v)", editReq, err)
	}
	var editParams struct {
		Edits []textEdit `json:"edits"`
	}
	_ = json.Unmarshal(editReq.Params, &editParams)
	expected := "10.0.0.1\n192.168.1.10\n192.168.1.10\n::1\n"
	if len(editParams.Edits) != 1 || applyIncrementalChange(text, editParams.Edits[0].Start, editParams.Edits[0].End, editParams.Edits[0].Text) != expected {
		t.Fatalf("unexpected edit: %+v", editParams.Edits)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": editReq.ID, "result": map[string]any{"applied": true}})
	note, err = client.Read()
	if err != nil || note.Method != "winc/notify" {
		t.Fatalf("expected notify after sort, got %+v (%v)", note, err)
	}

	// 4. 清除标记
	client.Notify("winc/action", map[string]any{"action": "clear-marks"})
	req, err = client.Read()
	if err != nil || req.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor for clear-marks, got %+v (%v)", req, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(replyJSON)})
	dec, err = client.Read()
	if err != nil || dec.Method != "winc/setDecorations" {
		t.Fatalf("expected empty decorations, got %+v (%v)", dec, err)
	}
	if !strings.Contains(string(dec.Params), `"items":[]`) {
		t.Fatalf("expected empty items array (not null), got %s", string(dec.Params))
	}
	note, err = client.Read()
	if err != nil || note.Method != "winc/notify" {
		t.Fatalf("expected notify after clear-marks, got %+v (%v)", note, err)
	}

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
	_ = fmt.Sprintf("ok")
}

func TestExtractPreviewTabAndPopup(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	client := NewRPC(stdout, stdin)
	text := "节点A 192.168.1.10\n节点B 10.0.0.2\n节点C 192.168.1.10\n"
	replyJSON, _ := json.Marshal(editorState{
		Document:   2,
		Revision:   3,
		Name:       "nodes.log",
		ReadOnly:   false,
		Text:       text,
		Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
	})

	client.Notify("winc/initialize", map[string]any{"protocol": 1})
	client.Notify("winc/documentOpened", map[string]any{"document": 2, "revision": 3, "text": text})

	// 1) 提取 IPv4 → 选择「在新标签中预览（不覆盖原文）」
	client.Notify("winc/action", map[string]any{"action": "extract-menu"})
	pickExtractor, err := client.Read()
	if err != nil || pickExtractor.Method != "winc/showPick" {
		t.Fatalf("expected extractor showPick, got %+v (%v)", pickExtractor, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickExtractor.ID, "result": map[string]any{"index": 0}})

	getEd, err := client.Read()
	if err != nil || getEd.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor, got %+v (%v)", getEd, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})

	pickMode, err := client.Read()
	if err != nil || pickMode.Method != "winc/showPick" {
		t.Fatalf("expected output-mode showPick, got %+v (%v)", pickMode, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickMode.ID, "result": map[string]any{"index": 0}})

	showPage, err := client.Read()
	if err != nil || showPage.Method != "winc/showPage" {
		t.Fatalf("expected winc/showPage, got %+v (%v)", showPage, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": showPage.ID, "result": map[string]any{"shown": true}})

	note, err := client.Read()
	if err != nil || note.Method != "winc/notify" {
		t.Fatalf("expected notify after showPage, got %+v (%v)", note, err)
	}

	// Winc 发送 pageOpened → 插件渲染预览页
	client.Notify("winc/pageOpened", map[string]any{"page": "extract-preview", "tab": 99})
	renderMsg, err := client.Read()
	if err != nil || renderMsg.Method != "winc/render" {
		t.Fatalf("expected winc/render, got %+v (%v)", renderMsg, err)
	}
	renderStr := string(renderMsg.Params)
	if !strings.Contains(renderStr, "192.168.1.10\\n10.0.0.2") || !strings.Contains(renderStr, "nodes.log") {
		t.Fatalf("unexpected render payload: %s", renderStr)
	}

	// 在预览页点击「用此结果替换原文」按钮
	client.Notify("winc/click", map[string]any{"page": "extract-preview", "tab": 99, "id": "apply-to-source"})
	editReq, err := client.Read()
	if err != nil || editReq.Method != "winc/applyEdit" {
		t.Fatalf("expected winc/applyEdit from apply-to-source button, got %+v (%v)", editReq, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": editReq.ID, "result": map[string]any{"applied": true}})
	note, err = client.Read()
	if err != nil || note.Method != "winc/notify" {
		t.Fatalf("expected notify after apply-to-source, got %+v (%v)", note, err)
	}

	// 2) 提取 IPv4 → 选择「在弹窗列表中预览（不覆盖原文）」并定位第 2 项
	client.Notify("winc/action", map[string]any{"action": "extract-menu"})
	pickExtractor, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickExtractor.ID, "result": map[string]any{"index": 0}})
	getEd, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})
	pickMode, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickMode.ID, "result": map[string]any{"index": 1}})

	popupList, err := client.Read()
	if err != nil || popupList.Method != "winc/showPick" {
		t.Fatalf("expected popup list showPick, got %+v (%v)", popupList, err)
	}
	if !strings.Contains(string(popupList.Params), "10.0.0.2") {
		t.Fatalf("expected 10.0.0.2 in popup preview list: %s", string(popupList.Params))
	}
	// 选择第 2 条（10.0.0.2），应在原文第 2 行高亮定位，而不修改文本
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": popupList.ID, "result": map[string]any{"index": 1}})
	selReq, err := client.Read()
	if err != nil || selReq.Method != "winc/setSelection" {
		t.Fatalf("expected winc/setSelection, got %+v (%v)", selReq, err)
	}
	var selParams struct {
		Selections []selectionRange `json:"selections"`
	}
	_ = json.Unmarshal(selReq.Params, &selParams)
	if len(selParams.Selections) != 1 || selParams.Selections[0].Start.Line != 2 {
		t.Fatalf("expected jump to line 2, got %+v", selParams.Selections)
	}

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestPerlRegexAndDomainRules(t *testing.T) {
	userPattern := `(?i)(?:\b(?!ASP\.NET\b|VB\.NET\b)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:com|net|org|biz|top|xyz|ru|cn|info|io|me|pro|fun|online|site|club|us|pl|in|fr|de|cc|pw|tk|ml|ga|cf|gq|su|to|tv|co|uk|jp|kr|hk|tw|edu|gov|vip|win|icu|work|live|dev|app|link|click|space|tech|store|shop|cloud|ws|la|bz|nl|it|es|br|au|ca|se|no|fi|dk|cz|ro|hu|ua|id|th|vn|sg|ai|gg|ds|fd|im|is|mu|be|ie|pt|gr|at|ch|mobi|name|asia|onion|rocks|center)\b|\binteract\.sh\b)`
	sample := "ASP.NET VB.NET asp.net sub.example.com interact.sh evil.onion foo.rocks a.center bar.xyz baz.ru run.sh main.go sub.example.com"

	got, err := extractByRegex(sample, userPattern)
	if err != nil {
		t.Fatalf("Perl regex failed: %v", err)
	}
	wantRegex := []string{"sub.example.com", "interact.sh", "evil.onion", "foo.rocks", "a.center", "bar.xyz", "baz.ru"}
	if !reflect.DeepEqual(got, wantRegex) {
		t.Fatalf("Perl regex mismatch: got=%v want=%v", got, wantRegex)
	}

	gotDomains := extractDomains(sample)
	if !reflect.DeepEqual(gotDomains, wantRegex) {
		t.Fatalf("extractDomains mismatch: got=%v want=%v", gotDomains, wantRegex)
	}

	if gotOOB := extractDomains("abc123.interact.sh deploy.sh"); !reflect.DeepEqual(gotOOB, []string{"abc123.interact.sh"}) {
		t.Fatalf("interact.sh subdomain mismatch: %v", gotOOB)
	}

	if _, err := extractByRegex("abc", `[unclosed`); err == nil {
		t.Fatal("expected error for invalid regex")
	}
}

func TestExtractPreviewFallbackToShowDiff(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	runCase := func(t *testing.T, advertiseCaps bool, expectShowPage bool) {
		t.Helper()
		cmd := exec.Command(bin)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = stdin.Close()
			if cmd.ProcessState == nil {
				_ = cmd.Wait()
			}
		}()

		client := NewRPC(stdout, stdin)
		text := "ASP.NET api.example.com interact.sh evil.onion run.sh\n"
		replyJSON, _ := json.Marshal(editorState{
			Document:   5,
			Revision:   1,
			Name:       "domains.txt",
			ReadOnly:   false,
			Text:       text,
			Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
		})

		initParams := map[string]any{"protocol": 1}
		if advertiseCaps {
			initParams["capabilities"] = map[string]any{
				"requests": []string{"winc/getEditor", "winc/showPick", "winc/showDiff", "winc/applyEdit", "winc/setSelection"},
			}
		}
		client.Notify("winc/initialize", initParams)
		client.Notify("winc/documentOpened", map[string]any{"document": 5, "revision": 1, "text": text})

		// 提取域名 (index 3 in extractorOptions)
		client.Notify("winc/action", map[string]any{"action": "extract-menu"})
		pickExtractor, err := client.Read()
		if err != nil || pickExtractor.Method != "winc/showPick" {
			t.Fatalf("expected extractor showPick, got %+v (%v)", pickExtractor, err)
		}
		_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickExtractor.ID, "result": map[string]any{"index": 3}})

		getEd, err := client.Read()
		if err != nil || getEd.Method != "winc/getEditor" {
			t.Fatalf("expected winc/getEditor, got %+v (%v)", getEd, err)
		}
		_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})

		pickMode, err := client.Read()
		if err != nil || pickMode.Method != "winc/showPick" {
			t.Fatalf("expected output-mode showPick, got %+v (%v)", pickMode, err)
		}
		_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickMode.ID, "result": map[string]any{"index": 0}})

		if expectShowPage {
			showPage, err := client.Read()
			if err != nil || showPage.Method != "winc/showPage" {
				t.Fatalf("expected winc/showPage first when caps absent, got %+v (%v)", showPage, err)
			}
			_ = client.sendRaw(map[string]any{
				"jsonrpc": "2.0",
				"id":      showPage.ID,
				"error":   map[string]any{"code": -32601, "message": "Method not found"},
			})
		}

		diffReq, err := client.Read()
		if err != nil || diffReq.Method != "winc/showDiff" {
			t.Fatalf("expected fallback winc/showDiff, got %+v (%v)", diffReq, err)
		}
		var diffParams struct {
			ID    string `json:"id"`
			Left  struct{ Text string `json:"text"` } `json:"left"`
			Right struct{ Text string `json:"text"` } `json:"right"`
		}
		if err := json.Unmarshal(diffReq.Params, &diffParams); err != nil {
			t.Fatalf("unmarshal showDiff params: %v", err)
		}
		if diffParams.Left.Text != "" || diffParams.Right.Text != "api.example.com\ninteract.sh\nevil.onion" {
			t.Fatalf("unexpected showDiff payload: %+v", diffParams)
		}
		_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": diffReq.ID, "result": map[string]any{"shown": true}})

		note, err := client.Read()
		if err != nil || note.Method != "winc/notify" {
			t.Fatalf("expected notify after showDiff, got %+v (%v)", note, err)
		}

		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %s", stderr.String())
		}
	}

	t.Run("capability_omits_showPage", func(t *testing.T) {
		runCase(t, true, false)
	})
	t.Run("showPage_returns_method_not_found", func(t *testing.T) {
		runCase(t, false, true)
	})
}

func TestEdgeCaseFixes(t *testing.T) {
	// 1. URL 路径中的 + 保留原义，query 中的 + 还原为空格
	res, err := autoDecodeDetect("https://example.com/a+b%20c?q=hello+world%21#sec+1%20x")
	if err != nil || res.Kind != "URL 编码" || res.Output != "https://example.com/a+b c?q=hello world!#sec+1 x" {
		t.Fatalf("smart URL decode failed: %+v %v", res, err)
	}
	res, err = autoDecodeDetect("q=a+b%20c")
	if err != nil || res.Output != "q=a b c" {
		t.Fatalf("query URL decode failed: %+v %v", res, err)
	}
	res, err = autoDecodeDetect("/docs/c++%20guide")
	if err != nil || res.Output != "/docs/c++ guide" {
		t.Fatalf("path URL decode failed: %+v %v", res, err)
	}

	// 2. IPv4-mapped IPv6 纯地址与 CIDR 一致视为 IPv4
	lines := []string{"::ffff:192.168.1.20", "10.0.0.1", "::ffff:192.168.1.2/120"}
	gotV4 := sortIPv4(lines, false)
	wantV4 := []string{"10.0.0.1", "::ffff:192.168.1.2/120", "::ffff:192.168.1.20"}
	if !reflect.DeepEqual(gotV4, wantV4) {
		t.Fatalf("sortIPv4 mapped IPv6 mismatch: got=%v want=%v", gotV4, wantV4)
	}

	// 3. 空白 / 空正则匹配项生成非空占位标签（满足 Winc showPick 校验）
	if lbl, extra := formatPickLabel(""); strings.TrimSpace(lbl) == "" || extra == "" {
		t.Fatalf("empty match label invalid: %q %q", lbl, extra)
	}
	if lbl, extra := formatPickLabel("   "); strings.TrimSpace(lbl) == "" || !strings.Contains(lbl, "3") || extra == "" {
		t.Fatalf("whitespace match label invalid: %q %q", lbl, extra)
	}

	// 4. 超长正则使用短标题
	longLabel := "正则 /" + strings.Repeat("a", 100) + "/"
	if got := shortExtractLabel(longLabel); got != "自定义正则" {
		t.Fatalf("shortExtractLabel mismatch: %q", got)
	}
	if got := shortExtractLabel("域名"); got != "域名" {
		t.Fatalf("shortExtractLabel changed short label: %q", got)
	}
}

func TestLargeDuplicateDecorationsStayUnder1MiB(t *testing.T) {
	// 复现用户场景：1952 行，其中 131 组共 1849 行重复 + 103 行唯一
	lines := make([]string, 0, 1952)
	for g := 0; g < 131; g++ {
		count := 14
		if g < 15 {
			count = 15 // 15*15 + 116*14 = 225 + 1624 = 1849
		}
		for k := 0; k < count; k++ {
			lines = append(lines, fmt.Sprintf("dup-group-%03d.example.com", g))
		}
	}
	for u := 0; u < 103; u++ {
		lines = append(lines, fmt.Sprintf("unique-%03d.example.com", u))
	}
	if len(lines) != 1952 {
		t.Fatalf("setup error: got %d lines", len(lines))
	}

	// 验证旧的完整格式确实超过 Winc MAX_OTHER (1 MiB)
	fullItems, _, marked, groups, _ := buildDuplicateDecorationsWithTier(lines, decoTierFull)
	fullBody, err := marshalDecorationsEnvelope(1, 1, fullItems)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("1849 items decoTierFull size = %d bytes (limit 1 MiB = %d)", len(fullBody), 1<<20)
	if len(fullBody) <= 1<<20 {
		t.Fatalf("expected decoTierFull for 1849 items to exceed 1 MiB, got %d bytes", len(fullBody))
	}
	if marked != 1849 || groups != 131 {
		t.Fatalf("unexpected counts: marked=%d groups=%d", marked, groups)
	}

	// 验证自适应精简后保留全部 1849 条标记且均带 id（保证可点击），且总大小 < 1 MiB
	body, tier, sentCount, _, gotMarked, gotGroups, truncated := buildDecorationsWithinBudget(1, 1, lines)
	t.Logf("1849 items selected tier=%d size=%d bytes sent=%d", tier, len(body), sentCount)
	if len(body) > maxDecorationsBytes || len(body) >= 1<<20 {
		t.Fatalf("message still exceeds limit: %d bytes", len(body))
	}
	if sentCount != 1849 || gotMarked != 1849 || gotGroups != 131 || truncated {
		t.Fatalf("expected all 1849 markers intact: sent=%d marked=%d groups=%d truncated=%v", sentCount, gotMarked, gotGroups, truncated)
	}
	if tier != decoTierCompactText {
		t.Fatalf("expected decoTierCompactText for 1849 items, got tier %d", tier)
	}
	if strings.Contains(string(body), `"id":""`) {
		t.Fatal("payload must not contain empty id")
	}

	// 压测 5000 与 10000 行重复：始终 <= maxDecorationsBytes 且每项均有非空 id 可点击
	for _, total := range []int{5000, 10000} {
		big := make([]string, total)
		for i := 0; i < total; i++ {
			big[i] = fmt.Sprintf("item-%04d", i%(total/2))
		}
		b, tr, sc, _, _, _, trunc := buildDecorationsWithinBudget(1, 1, big)
		t.Logf("%d items selected tier=%d size=%d bytes sent=%d truncated=%v", total, tr, len(b), sc, trunc)
		if len(b) > maxDecorationsBytes || len(b) >= 1<<20 {
			t.Fatalf("%d items exceeded limit: %d bytes", total, len(b))
		}
		if strings.Contains(string(b), `"id":""`) {
			t.Fatalf("%d items contained empty id", total)
		}
		var env struct {
			Params struct {
				Items []decorationItem `json:"items"`
			} `json:"params"`
		}
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatalf("unmarshal %d items: %v", total, err)
		}
		if len(env.Params.Items) != sc || sc != total {
			t.Fatalf("%d items expected all sent, got %d (sent=%d)", total, len(env.Params.Items), sc)
		}
		for _, it := range env.Params.Items {
			if it.Text == "" {
				t.Fatalf("empty text in item line %d", it.Line)
			}
			if it.ID == "" {
				t.Fatalf("missing id in item line %d (would disable click)", it.Line)
			}
		}
	}
}

func TestCompactDecorationClickOpensShowPick(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	client := NewRPC(stdout, stdin)
	text := "dup.example.com\nuniq.example.com\ndup.example.com\n"
	replyJSON, _ := json.Marshal(editorState{
		Document:   7,
		Revision:   1,
		Text:       text,
		Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
	})

	client.Notify("winc/initialize", map[string]any{"protocol": 1})
	client.Notify("winc/documentOpened", map[string]any{"document": 7, "revision": 1, "text": text})
	client.Notify("winc/action", map[string]any{"action": "mark-duplicates"})
	req, _ := client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": json.RawMessage(replyJSON)})
	_, _ = client.Read() // winc/setDecorations
	_, _ = client.Read() // winc/notify

	// 点击精简标注：Winc 发出不含 item 字段的 winc/decorationClicked
	client.Notify("winc/decorationClicked", map[string]any{
		"document": 7,
		"revision": 1,
		"line":     3,
		"id":       "d3",
	})
	pickReq, err := client.Read()
	if err != nil || pickReq.Method != "winc/showPick" {
		t.Fatalf("expected winc/showPick menu for item-less click, got %+v (%v)", pickReq, err)
	}
	if !strings.Contains(string(pickReq.Params), "跳转到首次出现（第 1 行）") {
		t.Fatalf("expected jump-first option in showPick: %s", string(pickReq.Params))
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickReq.ID, "result": map[string]any{"index": 0}})

	selReq, err := client.Read()
	if err != nil || selReq.Method != "winc/setSelection" {
		t.Fatalf("expected winc/setSelection after picking jump-first, got %+v (%v)", selReq, err)
	}
	var selParams struct {
		Selections []selectionRange `json:"selections"`
	}
	_ = json.Unmarshal(selReq.Params, &selParams)
	if len(selParams.Selections) != 1 || selParams.Selections[0].Start.Line != 1 {
		t.Fatalf("expected jump to line 1, got %+v", selParams.Selections)
	}

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestOneMiBGuardsAndMinimalEdits(t *testing.T) {
	// 1. minimalLineRangeEdit 裁掉相同首尾行并正确处理删行换行符
	orig := []string{"a", "b", "c", "d"}
	raw := strings.Join(orig, "\n")

	if ed, ok := minimalLineRangeEdit(raw, 0, 4, orig, []string{"a", "c", "d"}); !ok ||
		applyIncrementalChange(raw, ed.Start, ed.End, ed.Text) != "a\nc\nd" {
		t.Fatalf("delete middle line mismatch: ok=%v ed=%+v got=%q", ok, ed, applyIncrementalChange(raw, ed.Start, ed.End, ed.Text))
	}
	if ed, ok := minimalLineRangeEdit(raw, 0, 4, orig, []string{"a", "b", "c"}); !ok ||
		applyIncrementalChange(raw, ed.Start, ed.End, ed.Text) != "a\nb\nc" {
		t.Fatalf("delete last line mismatch: ok=%v ed=%+v got=%q", ok, ed, applyIncrementalChange(raw, ed.Start, ed.End, ed.Text))
	}
	if ed, ok := minimalLineRangeEdit(raw, 0, 4, orig, []string{"a", "c", "b", "d"}); !ok ||
		ed.Start != (position{Line: 2, Column: 1}) || ed.End != (position{Line: 3, Column: 2}) ||
		applyIncrementalChange(raw, ed.Start, ed.End, ed.Text) != "a\nc\nb\nd" {
		t.Fatalf("minimal swap mismatch: ok=%v ed=%+v", ok, ed)
	}
	if _, ok := minimalLineRangeEdit(raw, 0, 4, orig, orig); ok {
		t.Fatal("expected changed=false for identical lines")
	}

	// 2. applyEdit 超 1 MiB 时不发送 doomed 请求，改为友好错误通知
	var out bytes.Buffer
	rpc := NewRPC(bytes.NewReader(nil), &out)
	p := NewPlugin(rpc)
	bigText := strings.Repeat("A", maxOtherMessageBytes+1024)
	p.applyEdit(1, 1, []textEdit{{Start: position{1, 1}, End: position{1, 1}, Text: bigText}}, "ok")
	if len(rpc.pending) != 0 {
		t.Fatal("oversized applyEdit should not enqueue pending callback")
	}
	if !strings.Contains(out.String(), `"winc/notify"`) || !strings.Contains(out.String(), "1 MiB") {
		t.Fatalf("expected 1 MiB error notification, got: %s", out.String())
	}

	// 3. previewInDiffTab 超 1 MiB 时自动回退到 fallbackPopup
	out.Reset()
	rpc2 := NewRPC(bytes.NewReader(nil), &out)
	p2 := NewPlugin(rpc2)
	fellBack := false
	p2.previewInDiffTab("自定义正则", []string{"x"}, bigText, func() { fellBack = true })
	if !fellBack {
		t.Fatal("expected oversized showDiff to fall back to popup")
	}
	if strings.Contains(out.String(), `"winc/showDiff"`) {
		t.Fatalf("oversized showDiff should not have been sent: %s", out.String())
	}

	// 4. fitPickItemsWithinBudget 在极端转义/多字节下将 showPick 控制在 1 MiB 内
	heavyItems := make([]map[string]string, 1000)
	heavyVal := strings.Repeat(`"😀"`, 190) // JSON 含大量转义与 4 字节 emoji
	for i := range heavyItems {
		heavyItems[i] = map[string]string{
			"label":  heavyVal,
			"detail": heavyVal,
		}
	}
	fitted, fittedTitle, trimmed := fitPickItemsWithinBudget(1, "预览", "筛选", heavyItems, maxOtherMessageBytes)
	if !trimmed || len(fitted) == 0 || len(fitted) >= len(heavyItems) {
		t.Fatalf("expected heavy showPick items to be trimmed, got len=%d trimmed=%v", len(fitted), trimmed)
	}
	if !strings.Contains(fittedTitle, "1 MiB") {
		t.Fatalf("expected updated title with 1 MiB notice, got %q", fittedTitle)
	}
	env, err := marshalRequestEnvelope(1, "winc/showPick", map[string]any{
		"title": fittedTitle, "placeholder": "筛选", "items": fitted,
	})
	if err != nil || len(env) > maxOtherMessageBytes {
		t.Fatalf("fitted showPick still too large: %d (%v)", len(env), err)
	}

	// 5. 大文件（> 256 KiB）标记后自动关闭 autoMark 以避免每次按键发送大包
	out.Reset()
	rpc3 := NewRPC(bytes.NewReader(nil), &out)
	p3 := NewPlugin(rpc3)
	bigLines := make([]string, 5000)
	for i := range bigLines {
		bigLines[i] = fmt.Sprintf("item-%04d", i%2500)
	}
	doc := &docState{document: 9, revision: 1, text: strings.Join(bigLines, "\n"), autoMark: true}
	p3.refreshMarks(doc, true)
	if doc.autoMark {
		t.Fatal("expected autoMark to pause automatically when decorations exceed 256 KiB")
	}
	if !strings.Contains(out.String(), "已关闭输入时自动刷新") {
		t.Fatalf("expected autoMark pause note in notify, got last chunk length=%d", out.Len())
	}
}

func TestFormatters(t *testing.T) {
	// 1. JSON：保留原键顺序、大整数精度、中文/<>&不转义、2空格/Tab、按键名排序、压缩与错误处理
	rawJSON := `{"z":1,"id":9007199254740993,"a":"<b>中文</b>&ok","empty":{},"arr":[]}`
	got4, err := formatJSONIndent(rawJSON, "    ")
	if err != nil {
		t.Fatalf("JSON 4-space failed: %v", err)
	}
	want4 := "{\n    \"z\": 1,\n    \"id\": 9007199254740993,\n    \"a\": \"<b>中文</b>&ok\",\n    \"empty\": {},\n    \"arr\": []\n}"
	if got4 != want4 {
		t.Fatalf("JSON 4-space mismatch:\ngot:\n%s\nwant:\n%s", got4, want4)
	}
	if gotTab, err := formatJSONIndent(`{"k":1}`, "\t"); err != nil || gotTab != "{\n\t\"k\": 1\n}" {
		t.Fatalf("JSON tab indent failed: %q %v", gotTab, err)
	}
	if gotSort, err := formatJSONSortKeys(`{"z":1,"a":2,"id":9007199254740993}`, "    "); err != nil ||
		strings.Index(gotSort, `"a"`) > strings.Index(gotSort, `"id"`) ||
		strings.Index(gotSort, `"id"`) > strings.Index(gotSort, `"z"`) ||
		!strings.Contains(gotSort, "9007199254740993") {
		t.Fatalf("JSON sort keys failed: %q %v", gotSort, err)
	}
	if gotMin, err := minifyJSON(got4); err != nil || gotMin != rawJSON {
		t.Fatalf("JSON minify failed: %q %v", gotMin, err)
	}
	if _, err := formatJSONIndent(`{"a":1} trailing`, "    "); err == nil {
		t.Fatal("expected error for trailing JSON garbage")
	}

	// 2. XML / SVG：声明、注释、CDATA、自闭合、单行短文本内联
	rawXML := `<?xml version="1.0"?><root><name>MiGu</name><!-- note --><item id="1" b="2"/><raw><![CDATA[<a>1</a>]]></raw></root>`
	gotXML, err := formatMarkup(rawXML, "    ", false)
	if err != nil {
		t.Fatalf("XML format failed: %v", err)
	}
	if !strings.Contains(gotXML, "    <name>MiGu</name>\n") || !strings.Contains(gotXML, `id="1" b="2"/>`) || !strings.Contains(gotXML, "<![CDATA[<a>1</a>]]>") {
		t.Fatalf("unexpected XML output:\n%s", gotXML)
	}
	if gotMinXML, err := minifyMarkup(gotXML, false); err != nil || gotMinXML != rawXML {
		t.Fatalf("XML minify mismatch:\ngot:  %q\nwant: %q (%v)", gotMinXML, rawXML, err)
	}

	// 3. HTML：void 标签不递增缩进，pre / script 原文保护
	rawHTML := `<div><br><img src="a.png"><pre>  keep   space  </pre><script>if(a<b){x();}</script></div>`
	gotHTML, err := formatMarkup(rawHTML, "    ", true)
	if err != nil {
		t.Fatalf("HTML format failed: %v", err)
	}
	if !strings.Contains(gotHTML, "    <br>\n    <img src=\"a.png\">\n    <pre>  keep   space  </pre>\n    <script>if(a<b){x();}</script>\n</div>") {
		t.Fatalf("unexpected HTML output:\n%s", gotHTML)
	}
	if gotMinHTML, err := minifyMarkup(gotHTML, true); err != nil || !strings.Contains(gotMinHTML, "<pre>  keep   space  </pre>") {
		t.Fatalf("HTML minify damaged <pre>: %q %v", gotMinHTML, err)
	}

	// 4. YAML：4 空格缩进、保留注释、键顺序与多文档
	rawYAML := "# 顶层注释\nz: 1\nitems:\n  - name: a\n  - name: b\n---\nk: v\n"
	gotYAML, err := formatYAML(rawYAML, 4)
	if err != nil {
		t.Fatalf("YAML format failed: %v", err)
	}
	if !strings.Contains(gotYAML, "# 顶层注释") || strings.Index(gotYAML, "z: 1") > strings.Index(gotYAML, "items:") || !strings.Contains(gotYAML, "---") {
		t.Fatalf("unexpected YAML output:\n%s", gotYAML)
	}
	if _, err := formatYAML("a: [1, 2", 4); err == nil {
		t.Fatal("expected error for invalid YAML")
	}

	// 5. SQL：关键字大写、子句换行、子查询缩进、保护字符串与注释
	rawSQL := "select u.id, count(*) from users u left join orders o on u.id = o.user_id where u.status = 'select from' and u.age between 18 and 30 and u.id in (select user_id from vip) -- keep note\norder by u.id desc;"
	gotSQL, err := formatSQL(rawSQL, "    ")
	if err != nil {
		t.Fatalf("SQL format failed: %v", err)
	}
	if !strings.Contains(gotSQL, "SELECT u.id, COUNT(*)") ||
		!strings.Contains(gotSQL, "\nFROM users u") ||
		!strings.Contains(gotSQL, "\nLEFT JOIN orders o") ||
		!strings.Contains(gotSQL, "'select from'") ||
		!strings.Contains(gotSQL, "BETWEEN 18 AND 30") ||
		!strings.Contains(gotSQL, "    SELECT user_id") ||
		!strings.Contains(gotSQL, "-- keep note\nORDER BY") {
		t.Fatalf("unexpected SQL output:\n%s", gotSQL)
	}
	gotMinSQL, err := minifySQL("select a -- note\nfrom t where x = 'a  b'")
	if err != nil || !strings.Contains(gotMinSQL, "-- note\nfrom t") || !strings.Contains(gotMinSQL, "'a  b'") {
		t.Fatalf("SQL minify failed: %q %v", gotMinSQL, err)
	}

	// 6. Go：gofmt 格式化
	gotGo, err := formatGo("package main\nfunc main(){x:=1+2;_=x}")
	if err != nil || !strings.Contains(gotGo, "x := 1 + 2") {
		t.Fatalf("Go format failed: %q %v", gotGo, err)
	}
	if _, err := formatGo("package main\nfunc broken( {"); err == nil {
		t.Fatal("expected error for invalid Go code")
	}

	// 7. CSS：美化（保护 url(https://...) 与字符串）、压缩
	rawCSS := `.btn{color:red;background:url(https://example.com/a.png);content:"a;b";}`
	gotCSS, err := formatCSS(rawCSS, "    ")
	if err != nil {
		t.Fatalf("CSS format failed: %v", err)
	}
	if !strings.Contains(gotCSS, "    background: url(https://example.com/a.png);") || !strings.Contains(gotCSS, `    content: "a;b";`) {
		t.Fatalf("unexpected CSS output:\n%s", gotCSS)
	}
	gotMinCSS, err := minifyCSS("/* c */ .a .b { color: red; margin: 0; }")
	if err != nil || gotMinCSS != ".a .b{color:red;margin:0}" {
		t.Fatalf("CSS minify mismatch: %q %v", gotMinCSS, err)
	}

	// 8. autoFormatDetect 识别顺序
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"json", `{"a":1}`, "JSON"},
		{"html", `<div><br><span>hi</span></div>`, "HTML"},
		{"xml", `<?xml version="1.0"?><cfg><k>v</k></cfg>`, "XML"},
		{"go", "package p\nfunc f(){}", "Go"},
		{"sql", "select * from t where id=1", "SQL"},
		{"css", ".box{color:red;margin:0}", "CSS"},
		{"yaml", "name: migu\nversion: 1\n", "YAML"},
	}
	for _, tc := range cases {
		res, err := autoFormatDetect(tc.in)
		if err != nil || res.Kind != tc.want {
			t.Fatalf("autoFormatDetect(%s) got (%+v, %v), want %s", tc.name, res, err, tc.want)
		}
	}
	if _, err := autoFormatDetect("just some plain text without format"); err == nil {
		t.Fatal("expected error for unrecognized plain text")
	}
}

func TestFormatMenuEndToEnd(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	client := NewRPC(stdout, stdin)
	rawJSON := `{"z":1,"a":2}`
	replyJSON, _ := json.Marshal(editorState{
		Document:   11,
		Revision:   1,
		Text:       rawJSON,
		Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
	})

	client.Notify("winc/initialize", map[string]any{"protocol": 1})
	client.Notify("winc/documentOpened", map[string]any{"document": 11, "revision": 1, "text": rawJSON})

	// 1. 一键自动格式化
	client.Notify("winc/action", map[string]any{"action": "auto-format"})
	getEd, err := client.Read()
	if err != nil || getEd.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor for auto-format, got %+v (%v)", getEd, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})
	editReq, err := client.Read()
	if err != nil || editReq.Method != "winc/applyEdit" {
		t.Fatalf("expected winc/applyEdit for auto-format, got %+v (%v)", editReq, err)
	}
	var editParams struct {
		Edits []textEdit `json:"edits"`
	}
	_ = json.Unmarshal(editReq.Params, &editParams)
	want := "{\n    \"z\": 1,\n    \"a\": 2\n}"
	if len(editParams.Edits) != 1 || editParams.Edits[0].Text != want {
		t.Fatalf("unexpected auto-format edit: %+v", editParams.Edits)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": editReq.ID, "result": map[string]any{"applied": true}})
	note, err := client.Read()
	if err != nil || note.Method != "winc/notify" || !strings.Contains(string(note.Params), "JSON") {
		t.Fatalf("expected JSON notify after auto-format, got %+v (%v)", note, err)
	}

	// 2. 打开格式化菜单 → 选择 JSON 按键名排序（index 4）
	client.Notify("winc/action", map[string]any{"action": "format-menu"})
	pickReq, err := client.Read()
	if err != nil || pickReq.Method != "winc/showPick" {
		t.Fatalf("expected winc/showPick for format-menu, got %+v (%v)", pickReq, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickReq.ID, "result": map[string]any{"index": 4}})
	getEd, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})
	editReq, err = client.Read()
	if err != nil || editReq.Method != "winc/applyEdit" {
		t.Fatalf("expected winc/applyEdit for json-sort, got %+v (%v)", editReq, err)
	}
	_ = json.Unmarshal(editReq.Params, &editParams)
	wantSort := "{\n    \"a\": 2,\n    \"z\": 1\n}"
	if len(editParams.Edits) != 1 || editParams.Edits[0].Text != wantSort {
		t.Fatalf("unexpected json-sort edit: %+v", editParams.Edits)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": editReq.ID, "result": map[string]any{"applied": true}})
	_, _ = client.Read() // notify

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestLineMenuEndToEnd(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "migu")
	build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	client := NewRPC(stdout, stdin)
	text := "b\na\nb\n"
	replyJSON, _ := json.Marshal(editorState{
		Document:   12,
		Revision:   1,
		Text:       text,
		Selections: []selectionRange{{Start: position{1, 1}, End: position{1, 1}}},
	})

	client.Notify("winc/initialize", map[string]any{"protocol": 1})
	client.Notify("winc/documentOpened", map[string]any{"document": 12, "revision": 1, "text": text})

	// 1. 打开合并菜单 line-menu → 校验含重复行与排序项，选择 index 0（标记重复行）
	client.Notify("winc/action", map[string]any{"action": "line-menu"})
	pickReq, err := client.Read()
	if err != nil || pickReq.Method != "winc/showPick" {
		t.Fatalf("expected winc/showPick for line-menu, got %+v (%v)", pickReq, err)
	}
	body := string(pickReq.Params)
	for _, want := range []string{"标记重复行", "删除重复行（保留首次）", "清除重复项标记", "IPv4 地址升序排序"} {
		if !strings.Contains(body, want) {
			t.Fatalf("line-menu missing %q: %s", want, body)
		}
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickReq.ID, "result": map[string]any{"index": 0}})
	getEd, err := client.Read()
	if err != nil || getEd.Method != "winc/getEditor" {
		t.Fatalf("expected winc/getEditor for mark-duplicates, got %+v (%v)", getEd, err)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})
	dec, err := client.Read()
	if err != nil || dec.Method != "winc/setDecorations" {
		t.Fatalf("expected winc/setDecorations, got %+v (%v)", dec, err)
	}
	_, _ = client.Read() // notify

	// 2. 再次打开 line-menu → 选择 index 3（按字母升序排序）
	client.Notify("winc/action", map[string]any{"action": "line-menu"})
	pickReq, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": pickReq.ID, "result": map[string]any{"index": 3}})
	getEd, _ = client.Read()
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": getEd.ID, "result": json.RawMessage(replyJSON)})
	editReq, err := client.Read()
	if err != nil || editReq.Method != "winc/applyEdit" {
		t.Fatalf("expected winc/applyEdit for sort from line-menu, got %+v (%v)", editReq, err)
	}
	var editParams struct {
		Edits []textEdit `json:"edits"`
	}
	_ = json.Unmarshal(editReq.Params, &editParams)
	if len(editParams.Edits) != 1 || applyIncrementalChange(text, editParams.Edits[0].Start, editParams.Edits[0].End, editParams.Edits[0].Text) != "a\nb\nb\n" {
		t.Fatalf("unexpected edit from line-menu sort: %+v", editParams.Edits)
	}
	_ = client.sendRaw(map[string]any{"jsonrpc": "2.0", "id": editReq.ID, "result": map[string]any{"applied": true}})
	_, _ = client.Read() // notify

	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("binary exited with error: %v (stderr: %s)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}
