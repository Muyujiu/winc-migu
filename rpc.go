package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPC 是基于 stdio Content-Length 分帧的单线程 JSON-RPC 2.0 传输层。
type RPC struct {
	reader  *bufio.Reader
	writer  *bufio.Writer
	nextID  int64
	pending map[int64]func(rpcMessage)
}

func NewRPC(in io.Reader, out io.Writer) *RPC {
	return &RPC{
		reader:  bufio.NewReaderSize(in, 64*1024),
		writer:  bufio.NewWriterSize(out, 64*1024),
		nextID:  1,
		pending: make(map[int64]func(rpcMessage)),
	}
}

func (r *RPC) Read() (rpcMessage, error) {
	contentLength := -1
	for {
		line, err := r.reader.ReadString('\n')
		if err != nil {
			return rpcMessage{}, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
		trimmed := strings.TrimSpace(line)
		if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
			key := strings.ToLower(strings.TrimSpace(trimmed[:idx]))
			if key == "content-length" {
				n, err := strconv.Atoi(strings.TrimSpace(trimmed[idx+1:]))
				if err != nil || n < 0 {
					return rpcMessage{}, fmt.Errorf("invalid Content-Length: %q", trimmed)
				}
				contentLength = n
			}
		}
	}
	if contentLength < 0 {
		return rpcMessage{}, fmt.Errorf("missing Content-Length header")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r.reader, body); err != nil {
		return rpcMessage{}, err
	}
	var msg rpcMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		return rpcMessage{}, err
	}
	return msg, nil
}

func (r *RPC) sendJSONBytes(data []byte) error {
	if _, err := fmt.Fprintf(r.writer, "Content-Length: %d\r\n\r\n", len(data)); err != nil {
		return err
	}
	if _, err := r.writer.Write(data); err != nil {
		return err
	}
	return r.writer.Flush()
}

func (r *RPC) sendRaw(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return r.sendJSONBytes(data)
}

func (r *RPC) Notify(method string, params any) {
	_ = r.sendRaw(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}

func marshalRequestEnvelope(id int64, method string, params any) ([]byte, error) {
	return json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
}

func (r *RPC) RequestWithLimit(method string, params any, maxBytes int, cb func(rpcMessage)) (bool, int) {
	id := r.nextID
	data, err := marshalRequestEnvelope(id, method, params)
	if err != nil {
		return false, 0
	}
	if maxBytes > 0 && len(data) > maxBytes {
		return false, len(data)
	}
	r.nextID++
	if cb != nil {
		r.pending[id] = cb
	}
	_ = r.sendJSONBytes(data)
	return true, len(data)
}

func (r *RPC) Request(method string, params any, cb func(rpcMessage)) {
	_, _ = r.RequestWithLimit(method, params, 0, cb)
}

func (r *RPC) dispatchReply(msg rpcMessage) bool {
	if msg.Method != "" || len(msg.ID) == 0 {
		return false
	}
	var id int64
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		return true
	}
	if cb, ok := r.pending[id]; ok {
		delete(r.pending, id)
		cb(msg)
	}
	return true
}

// 文本坐标与行操作工具函数。

type position struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type selectionRange struct {
	Start    position `json:"start"`
	End      position `json:"end"`
	Reversed bool     `json:"reversed"`
}

type textEdit struct {
	Start position `json:"start"`
	End   position `json:"end"`
	Text  string   `json:"text"`
}

type editorState struct {
	Document   int64            `json:"document"`
	Revision   int64            `json:"revision"`
	Name       string           `json:"name"`
	ReadOnly   bool             `json:"readOnly"`
	Text       string           `json:"text"`
	Selections []selectionRange `json:"selections"`
}

func normalizeNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func splitLogicalLines(text string) ([]string, bool) {
	norm := normalizeNewlines(text)
	if norm == "" {
		return nil, false
	}
	hadTrailing := strings.HasSuffix(norm, "\n")
	if hadTrailing {
		norm = norm[:len(norm)-1]
	}
	return strings.Split(norm, "\n"), hadTrailing
}

// applyIncrementalChange 按 Winc 的 1-based UTF-32 (rune) 行列应用单处增量修改。
func applyIncrementalChange(text string, start, end position, replacement string) string {
	lines := strings.Split(normalizeNewlines(text), "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	sLine := clamp(start.Line-1, 0, len(lines)-1)
	eLine := clamp(end.Line-1, sLine, len(lines)-1)

	sRunes := []rune(lines[sLine])
	eRunes := []rune(lines[eLine])
	sCol := clamp(start.Column-1, 0, len(sRunes))
	eCol := clamp(end.Column-1, 0, len(eRunes))

	chunk := string(sRunes[:sCol]) + normalizeNewlines(replacement) + string(eRunes[eCol:])
	newLines := strings.Split(chunk, "\n")
	merged := make([]string, 0, len(lines)-(eLine-sLine+1)+len(newLines))
	merged = append(merged, lines[:sLine]...)
	merged = append(merged, newLines...)
	merged = append(merged, lines[eLine+1:]...)
	return strings.Join(merged, "\n")
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func selectionLineRange(lines []string, sels []selectionRange) (int, int) {
	total := len(lines)
	if total == 0 {
		return 0, 0
	}
	if len(sels) == 0 {
		return 0, total
	}
	s := sels[0]
	if s.Start.Line == s.End.Line && s.Start.Column == s.End.Column {
		return 0, total
	}
	startIdx := clamp(s.Start.Line-1, 0, total-1)
	endIdx := clamp(s.End.Line, startIdx+1, total)
	if s.End.Line > s.Start.Line && s.End.Column == 1 {
		endIdx = clamp(s.End.Line-1, startIdx+1, total)
	}
	return startIdx, endIdx
}

// selectionTextAndEdit 返回主选区文本与替换范围；无选区时返回整篇文档。
func selectionTextAndEdit(rawText string, sels []selectionRange) (string, position, position, bool) {
	norm := normalizeNewlines(rawText)
	rawLines := strings.Split(norm, "\n")
	if len(rawLines) == 0 {
		rawLines = []string{""}
	}
	fullStart := position{Line: 1, Column: 1}
	fullEnd := position{Line: len(rawLines), Column: utf8.RuneCountInString(rawLines[len(rawLines)-1]) + 1}

	if len(sels) == 0 {
		return norm, fullStart, fullEnd, false
	}
	s := sels[0]
	if s.Start.Line == s.End.Line && s.Start.Column == s.End.Column {
		return norm, fullStart, fullEnd, false
	}

	sLine := clamp(s.Start.Line-1, 0, len(rawLines)-1)
	eLine := clamp(s.End.Line-1, sLine, len(rawLines)-1)
	sRunes := []rune(rawLines[sLine])
	eRunes := []rune(rawLines[eLine])
	sCol := clamp(s.Start.Column-1, 0, len(sRunes))
	eCol := clamp(s.End.Column-1, 0, len(eRunes))

	var selected string
	if sLine == eLine {
		if eCol < sCol {
			sCol, eCol = eCol, sCol
		}
		selected = string(sRunes[sCol:eCol])
	} else {
		var b strings.Builder
		b.WriteString(string(sRunes[sCol:]))
		for i := sLine + 1; i < eLine; i++ {
			b.WriteByte('\n')
			b.WriteString(rawLines[i])
		}
		b.WriteByte('\n')
		b.WriteString(string(eRunes[:eCol]))
		selected = b.String()
	}
	return selected, position{Line: sLine + 1, Column: sCol + 1}, position{Line: eLine + 1, Column: eCol + 1}, true
}

func lineRangeEdit(rawText string, startIdx, endIdx int, replacementLines []string) textEdit {
	rawLines := strings.Split(normalizeNewlines(rawText), "\n")
	lastIdx := endIdx - 1
	return textEdit{
		Start: position{Line: startIdx + 1, Column: 1},
		End:   position{Line: lastIdx + 1, Column: utf8.RuneCountInString(rawLines[lastIdx]) + 1},
		Text:  strings.Join(replacementLines, "\n"),
	}
}

// minimalLineRangeEdit 裁掉未变化的首尾行，尽量缩小 winc/applyEdit 的 JSON 体积（避免触及 1 MiB 上限）。
func minimalLineRangeEdit(rawText string, startIdx, endIdx int, origLines, replacementLines []string) (textEdit, bool) {
	prefix := 0
	for prefix < len(origLines) && prefix < len(replacementLines) && origLines[prefix] == replacementLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(origLines)-prefix && suffix < len(replacementLines)-prefix &&
		origLines[len(origLines)-1-suffix] == replacementLines[len(replacementLines)-1-suffix] {
		suffix++
	}
	newStart := startIdx + prefix
	newEnd := endIdx - suffix
	newRepl := replacementLines[prefix : len(replacementLines)-suffix]
	if newStart == newEnd && len(newRepl) == 0 {
		return textEdit{}, false
	}
	if len(newRepl) > 0 && newStart < newEnd {
		return lineRangeEdit(rawText, newStart, newEnd, newRepl), true
	}
	rawLines := strings.Split(normalizeNewlines(rawText), "\n")
	if len(newRepl) == 0 {
		if newEnd < len(rawLines) {
			return textEdit{
				Start: position{Line: newStart + 1, Column: 1},
				End:   position{Line: newEnd + 1, Column: 1},
				Text:  "",
			}, true
		}
		if newStart > 0 {
			return textEdit{
				Start: position{Line: newStart, Column: utf8.RuneCountInString(rawLines[newStart-1]) + 1},
				End:   position{Line: newEnd, Column: utf8.RuneCountInString(rawLines[newEnd-1]) + 1},
				Text:  "",
			}, true
		}
		return textEdit{
			Start: position{Line: 1, Column: 1},
			End:   position{Line: newEnd, Column: utf8.RuneCountInString(rawLines[newEnd-1]) + 1},
			Text:  "",
		}, true
	}
	return lineRangeEdit(rawText, startIdx, endIdx, replacementLines), true
}

func deleteSingleLineEdit(rawText string, targetLine int) (textEdit, bool) {
	rawLines := strings.Split(normalizeNewlines(rawText), "\n")
	total := len(rawLines)
	if targetLine < 1 || targetLine > total {
		return textEdit{}, false
	}
	if total == 1 {
		return textEdit{
			Start: position{Line: 1, Column: 1},
			End:   position{Line: 1, Column: utf8.RuneCountInString(rawLines[0]) + 1},
			Text:  "",
		}, true
	}
	if targetLine < total {
		return textEdit{
			Start: position{Line: targetLine, Column: 1},
			End:   position{Line: targetLine + 1, Column: 1},
			Text:  "",
		}, true
	}
	prevLen := utf8.RuneCountInString(rawLines[total-2])
	return textEdit{
		Start: position{Line: total - 1, Column: prevLen + 1},
		End:   position{Line: total, Column: utf8.RuneCountInString(rawLines[total-1]) + 1},
		Text:  "",
	}, true
}

// 插件主体状态与事件处理。

type docState struct {
	document     int64
	revision     int64
	text         string
	autoMark     bool
	dupFirstLine map[int]int
}

type extractPreview struct {
	label       string
	sourceDoc   int64
	sourceRev   int64
	sourceName  string
	sourceStart position
	sourceEnd   position
	isSelection bool
	matches     []string
	output      string
}

type Plugin struct {
	rpc               *RPC
	docs              map[int64]*docState
	previewTab        int64
	lastExtract       *extractPreview
	hasRequestsCap    bool
	supportedRequests map[string]bool
}

func NewPlugin(rpc *RPC) *Plugin {
	return &Plugin{
		rpc:  rpc,
		docs: make(map[int64]*docState),
	}
}

func (p *Plugin) Run() error {
	for {
		msg, err := p.rpc.Read()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		p.Handle(msg)
	}
}

func (p *Plugin) notifyUser(message string, isError bool) {
	params := map[string]any{"message": message}
	if isError {
		params["level"] = "error"
	}
	p.rpc.Notify("winc/notify", params)
}

// maxOtherMessageBytes 为非 LARGE_METHODS 单条 JSON-RPC 消息正文的保守字节上限。
// Winc 对 winc/setDecorations、winc/showDiff、winc/applyEdit、winc/showPick 等均强制限制 MAX_OTHER = 1 MiB（1,048,576 字节），此处留出约 44 KiB 余量。
const (
	maxOtherMessageBytes = 980 * 1024
	maxDecorationsBytes  = maxOtherMessageBytes
	autoMarkLiveMaxBytes = 256 * 1024
)

func marshalDecorationsEnvelope(docID, revision int64, items []decorationItem) ([]byte, error) {
	if items == nil {
		items = []decorationItem{}
	}
	return json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  struct {
			Document int64            `json:"document"`
			Revision int64            `json:"revision"`
			Items    []decorationItem `json:"items"`
		} `json:"params"`
	}{
		JSONRPC: "2.0",
		Method:  "winc/setDecorations",
		Params: struct {
			Document int64            `json:"document"`
			Revision int64            `json:"revision"`
			Items    []decorationItem `json:"items"`
		}{
			Document: docID,
			Revision: revision,
			Items:    items,
		},
	})
}

// buildDecorationsWithinBudget 按丰富度从高到低尝试精简级别，确保最终 JSON-RPC 正文不超过 maxDecorationsBytes。
func buildDecorationsWithinBudget(docID, revision int64, lines []string) ([]byte, decoTier, int, map[int]int, int, int, bool) {
	tiers := []decoTier{decoTierFull, decoTierCompactText, decoTierMinimal}
	var lastItems []decorationItem
	var lastFirst map[int]int
	var lastMarked, lastGroups int
	var lastTruncated bool

	for _, tier := range tiers {
		items, firstMap, markedCount, groupCount, truncated := buildDuplicateDecorationsWithTier(lines, tier)
		body, err := marshalDecorationsEnvelope(docID, revision, items)
		if err == nil && len(body) <= maxDecorationsBytes {
			return body, tier, len(items), firstMap, markedCount, groupCount, truncated
		}
		lastItems, lastFirst, lastMarked, lastGroups, lastTruncated = items, firstMap, markedCount, groupCount, truncated
	}

	// 极端兜底：即使最小格式仍超上限，二分查找最大可发送前缀。
	lo, hi, best := 0, len(lastItems), 0
	var bestBody []byte
	for lo <= hi {
		mid := (lo + hi) / 2
		body, err := marshalDecorationsEnvelope(docID, revision, lastItems[:mid])
		if err == nil && len(body) <= maxDecorationsBytes {
			best = mid
			bestBody = body
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if bestBody == nil {
		bestBody, _ = marshalDecorationsEnvelope(docID, revision, nil)
		best = 0
	}
	return bestBody, decoTierMinimal, best, lastFirst, lastMarked, lastGroups, best < lastMarked || lastTruncated
}

func (p *Plugin) sendDecorations(doc *docState, items []decorationItem) {
	body, err := marshalDecorationsEnvelope(doc.document, doc.revision, items)
	if err != nil {
		return
	}
	_ = p.rpc.sendJSONBytes(body)
}

func (p *Plugin) refreshMarks(doc *docState, notifyResult bool) {
	lines, _ := splitLogicalLines(doc.text)
	body, tier, sentCount, firstMap, markedCount, groupCount, truncated := buildDecorationsWithinBudget(doc.document, doc.revision, lines)
	doc.dupFirstLine = firstMap
	if err := p.rpc.sendJSONBytes(body); err != nil {
		if notifyResult {
			p.notifyUser(fmt.Sprintf("发送重复项标记失败：%v", err), true)
		}
		return
	}
	pausedAutoMark := false
	if doc.autoMark && len(body) > autoMarkLiveMaxBytes {
		doc.autoMark = false
		pausedAutoMark = true
	}
	if !notifyResult {
		if pausedAutoMark {
			p.notifyUser("重复项标记数据较大，已暂停输入时自动刷新（修改后可重新点击「标记重复行」更新）", false)
		}
		return
	}
	suffix := ""
	if pausedAutoMark {
		suffix = "；数据较大，已关闭输入时自动刷新"
	}
	switch {
	case groupCount == 0:
		p.notifyUser("未发现重复行", false)
	case truncated && sentCount == 0:
		p.notifyUser(fmt.Sprintf("重复项数据过大，受 1 MiB 协议上限限制未能标记（共 %d 行 / %d 组）", markedCount, groupCount), true)
	case truncated:
		p.notifyUser(fmt.Sprintf("已标记前 %d 行重复项（实际共 %d 行 / %d 组，已按协议上限截断；点击标注可弹菜单%s）", sentCount, markedCount, groupCount, suffix), false)
	case tier >= decoTierCompactText:
		p.notifyUser(fmt.Sprintf("已标记 %d 行重复项（共 %d 组；点击行尾标注或图标可弹出完整操作菜单%s）", sentCount, groupCount, suffix), false)
	default:
		p.notifyUser(fmt.Sprintf("已标记 %d 行重复项（共 %d 组%s）", sentCount, groupCount, suffix), false)
	}
}

func (p *Plugin) clearMarks(doc *docState, notifyResult bool) {
	doc.autoMark = false
	doc.dupFirstLine = nil
	p.sendDecorations(doc, nil)
	if notifyResult {
		p.notifyUser("已清除重复项标记", false)
	}
}

func (p *Plugin) Handle(msg rpcMessage) {
	if p.rpc.dispatchReply(msg) {
		return
	}
	switch msg.Method {
	case "winc/initialize":
		p.onInitialize(msg.Params)
		return
	case "winc/documentOpened":
		p.onOpened(msg.Params)
	case "winc/documentChanged":
		p.onChanged(msg.Params)
	case "winc/documentClosed":
		p.onClosed(msg.Params)
	case "winc/pageOpened":
		p.onPageOpened(msg.Params)
	case "winc/pageClosed":
		p.onPageClosed(msg.Params)
	case "winc/click":
		p.onPageClick(msg.Params)
	case "winc/action":
		p.onAction(msg.Params)
	case "winc/decorationClicked":
		p.onDecorationClicked(msg.Params)
	}
}

func (p *Plugin) onInitialize(raw json.RawMessage) {
	var params struct {
		Capabilities struct {
			Requests []string `json:"requests"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	if params.Capabilities.Requests != nil {
		p.hasRequestsCap = true
		p.supportedRequests = make(map[string]bool, len(params.Capabilities.Requests))
		for _, method := range params.Capabilities.Requests {
			p.supportedRequests[method] = true
		}
	}
}

func (p *Plugin) supportsRequest(method string) bool {
	if !p.hasRequestsCap {
		return true
	}
	return p.supportedRequests[method]
}

func isMethodNotFound(err *rpcError) bool {
	if err == nil {
		return false
	}
	return err.Code == -32601 || strings.Contains(strings.ToLower(err.Message), "method not found")
}

func (p *Plugin) onPageOpened(raw json.RawMessage) {
	var params struct {
		Page string `json:"page"`
		Tab  int64  `json:"tab"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	if params.Page != "extract-preview" {
		return
	}
	p.previewTab = params.Tab
	p.renderExtractPreview()
}

func (p *Plugin) onPageClosed(raw json.RawMessage) {
	var params struct {
		Page string `json:"page"`
		Tab  int64  `json:"tab"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	if params.Page == "extract-preview" && (params.Tab == 0 || params.Tab == p.previewTab) {
		p.previewTab = 0
	}
}

func (p *Plugin) onPageClick(raw json.RawMessage) {
	var params struct {
		Page string `json:"page"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	if params.Page != "extract-preview" {
		return
	}
	if params.ID == "apply-to-source" {
		ex := p.lastExtract
		if ex == nil {
			p.notifyUser("没有可应用的提取结果", true)
			return
		}
		p.applyEdit(
			ex.sourceDoc,
			ex.sourceRev,
			[]textEdit{{Start: ex.sourceStart, End: ex.sourceEnd, Text: ex.output}},
			fmt.Sprintf("已将 %d 条提取结果写回原位置（按 Ctrl/⌘+Z 可还原）", len(ex.matches)),
		)
	}
}

const maxPreviewCodeRunes = 90_000

func truncateForCodeNode(s string) (string, bool) {
	runes := []rune(s)
	if len(runes) <= maxPreviewCodeRunes && len(s) <= 360_000 {
		return s, false
	}
	if len(runes) > maxPreviewCodeRunes {
		runes = runes[:maxPreviewCodeRunes]
	}
	out := string(runes)
	for len(out) > 360_000 && len(runes) > 0 {
		runes = runes[:len(runes)-1000]
		out = string(runes)
	}
	return out, true
}

func (p *Plugin) renderExtractPreview() {
	if p.previewTab == 0 {
		return
	}
	ex := p.lastExtract
	if ex == nil {
		p.rpc.Notify("winc/render", map[string]any{
			"page": "extract-preview",
			"tab":  p.previewTab,
			"nodes": []map[string]any{
				{"type": "heading", "text": "迷谷 · 提取结果预览"},
				{"type": "text", "text": "暂无提取结果。在编辑器中运行「迷谷：提取字符串…」并选择在新标签中预览即可在此查看，不会覆盖原文。"},
			},
		})
		return
	}
	scope := "全文"
	if ex.isSelection {
		scope = "选区"
	}
	if ex.sourceName != "" {
		scope = ex.sourceName + " · " + scope
	}
	shownText, truncated := truncateForCodeNode(ex.output)
	summary := fmt.Sprintf("共 %d 条（已去重） · 来源：%s · 原文未修改（下方文本框可自由全选/复制）", len(ex.matches), scope)
	if truncated {
		summary += " · 提示：内容较长，预览已截断至前 9 万字符；点击下方按钮或选择直接替换可处理全部内容。"
	}
	p.rpc.Notify("winc/render", map[string]any{
		"page": "extract-preview",
		"tab":  p.previewTab,
		"nodes": []map[string]any{
			{"type": "heading", "text": fmt.Sprintf("提取结果 · %s", ex.label)},
			{"type": "text", "text": summary},
			{"type": "button", "id": "apply-to-source", "text": "用此结果替换原文", "icon": "winc:check"},
			{"type": "code", "id": "extract-result", "language": "text", "editable": true, "text": shownText},
		},
	})
}

func (p *Plugin) onOpened(raw json.RawMessage) {
	var params struct {
		Document int64  `json:"document"`
		Revision int64  `json:"revision"`
		Text     string `json:"text"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	p.docs[params.Document] = &docState{
		document: params.Document,
		revision: params.Revision,
		text:     normalizeNewlines(params.Text),
	}
}

func (p *Plugin) onChanged(raw json.RawMessage) {
	var params struct {
		Document int64   `json:"document"`
		Revision int64   `json:"revision"`
		Text     *string `json:"text"`
		Changes  []struct {
			Start position `json:"start"`
			End   position `json:"end"`
			Text  string   `json:"text"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	doc, ok := p.docs[params.Document]
	if !ok {
		return
	}
	if params.Text != nil {
		doc.text = normalizeNewlines(*params.Text)
	} else {
		for _, ch := range params.Changes {
			doc.text = applyIncrementalChange(doc.text, ch.Start, ch.End, ch.Text)
		}
	}
	doc.revision = params.Revision
	if doc.autoMark {
		p.refreshMarks(doc, false)
	}
}

func (p *Plugin) onClosed(raw json.RawMessage) {
	var params struct {
		Document int64 `json:"document"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	delete(p.docs, params.Document)
}

func (p *Plugin) withActiveEditor(fn func(editorState)) {
	p.rpc.Request("winc/getEditor", map[string]any{"text": true}, func(reply rpcMessage) {
		if reply.Error != nil {
			p.notifyUser(reply.Error.Message, true)
			return
		}
		if len(reply.Result) == 0 || string(reply.Result) == "null" {
			p.notifyUser("当前没有打开的文本文档", true)
			return
		}
		var ed editorState
		if err := json.Unmarshal(reply.Result, &ed); err != nil {
			p.notifyUser("读取编辑器状态失败", true)
			return
		}
		norm := normalizeNewlines(ed.Text)
		if doc, ok := p.docs[ed.Document]; ok {
			doc.revision = ed.Revision
			doc.text = norm
		} else {
			p.docs[ed.Document] = &docState{document: ed.Document, revision: ed.Revision, text: norm}
		}
		fn(ed)
	})
}

func (p *Plugin) applyEdit(docID, revision int64, edits []textEdit, successMsg string) {
	params := map[string]any{
		"document": docID,
		"revision": revision,
		"edits":    edits,
	}
	sent, size := p.rpc.RequestWithLimit("winc/applyEdit", params, maxOtherMessageBytes, func(reply rpcMessage) {
		if reply.Error != nil {
			p.notifyUser(reply.Error.Message, true)
			return
		}
		p.notifyUser(successMsg, false)
	})
	if !sent {
		if size > maxOtherMessageBytes {
			p.notifyUser(fmt.Sprintf("修改内容序列化后达到 %.2f MiB，超过 Winc 单条消息 1 MiB 协议上限（请先选中较小的文本片段再执行）", float64(size)/(1<<20)), true)
			return
		}
		p.notifyUser("生成编辑请求失败", true)
	}
}

func fitPickItemsWithinBudget(id int64, title, placeholder string, items []map[string]string, maxBytes int) ([]map[string]string, string, bool) {
	params := map[string]any{
		"title":       title,
		"placeholder": placeholder,
		"items":       items,
	}
	if data, err := marshalRequestEnvelope(id, "winc/showPick", params); err == nil && len(data) <= maxBytes {
		return items, title, false
	}
	lo, hi, best := 1, len(items), 0
	var bestTitle string
	for lo <= hi {
		mid := (lo + hi) / 2
		candidateTitle := fmt.Sprintf("%s（受 1 MiB 限制，显示前 %d / %d 条）", title, mid, len(items))
		params["title"] = candidateTitle
		params["items"] = items[:mid]
		if data, err := marshalRequestEnvelope(id, "winc/showPick", params); err == nil && len(data) <= maxBytes {
			best = mid
			bestTitle = candidateTitle
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best == 0 {
		return nil, title, true
	}
	return items[:best], bestTitle, true
}

func (p *Plugin) showPick(title, placeholder string, items []map[string]string, onPick func(int)) {
	if len(items) == 0 {
		return
	}
	fittedItems, fittedTitle, _ := fitPickItemsWithinBudget(p.rpc.nextID, title, placeholder, items, maxOtherMessageBytes)
	if len(fittedItems) == 0 {
		p.notifyUser("列表内容过大，超过 Winc 单条消息 1 MiB 协议上限", true)
		return
	}
	sent, _ := p.rpc.RequestWithLimit("winc/showPick", map[string]any{
		"title":       fittedTitle,
		"placeholder": placeholder,
		"items":       fittedItems,
	}, maxOtherMessageBytes, func(reply rpcMessage) {
		if reply.Error != nil {
			p.notifyUser(reply.Error.Message, true)
			return
		}
		if len(reply.Result) == 0 || string(reply.Result) == "null" {
			return
		}
		var res struct {
			Index *int `json:"index"`
		}
		if err := json.Unmarshal(reply.Result, &res); err != nil || res.Index == nil {
			return
		}
		if *res.Index >= 0 && *res.Index < len(fittedItems) {
			onPick(*res.Index)
		}
	})
	if !sent {
		p.notifyUser("列表内容过大，超过 Winc 单条消息 1 MiB 协议上限", true)
	}
}

func (p *Plugin) showInput(title, placeholder string, onSubmit func(string)) {
	p.rpc.Request("winc/showInput", map[string]any{
		"title":       title,
		"placeholder": placeholder,
	}, func(reply rpcMessage) {
		if reply.Error != nil {
			p.notifyUser(reply.Error.Message, true)
			return
		}
		if len(reply.Result) == 0 || string(reply.Result) == "null" {
			return
		}
		var res struct {
			Value string `json:"value"`
		}
		if err := json.Unmarshal(reply.Result, &res); err != nil {
			return
		}
		if res.Value == "" {
			return
		}
		onSubmit(res.Value)
	})
}

func (p *Plugin) onAction(raw json.RawMessage) {
	var params struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	switch params.Action {
	case "auto-decode":
		p.withActiveEditor(p.actionAutoDecode)
	case "auto-format":
		p.withActiveEditor(p.actionAutoFormat)
	case "format-menu":
		opts := formatOptions()
		items := make([]map[string]string, len(opts))
		for i, opt := range opts {
			items[i] = map[string]string{"label": opt.Label, "detail": opt.Detail}
		}
		p.showPick("迷谷：格式化代码", "输入关键词筛选，如 json / xml / html / yaml / sql / go / css / 压缩", items, func(idx int) {
			opt := opts[idx]
			p.withActiveEditor(func(ed editorState) {
				if opt.ID == "auto-format" {
					p.actionAutoFormat(ed)
					return
				}
				p.actionFormat(ed, opt)
			})
		})
	case "codec-menu":
		opts := codecOptions()
		items := make([]map[string]string, len(opts))
		for i, opt := range opts {
			items[i] = map[string]string{"label": opt.Label, "detail": opt.Detail}
		}
		p.showPick("迷谷：编码 / 解码", "输入关键词筛选，如 base64 / url / jwt / sha", items, func(idx int) {
			opt := opts[idx]
			p.withActiveEditor(func(ed editorState) {
				if opt.ID == "auto-decode" {
					p.actionAutoDecode(ed)
					return
				}
				p.actionCodec(ed, opt)
			})
		})
	case "extract-menu":
		opts := extractorOptions()
		items := make([]map[string]string, len(opts))
		for i, opt := range opts {
			items[i] = map[string]string{"label": opt.Label, "detail": opt.Detail}
		}
		p.showPick("迷谷：提取字符串", "选择要提取的类型，或选自定义正则", items, func(idx int) {
			opt := opts[idx]
			if opt.ID == "custom" {
				p.showInput("输入自定义正则表达式", "例如：ORDER-\\d+ 或 user_\\w+", func(pattern string) {
					p.withActiveEditor(func(ed editorState) {
						p.actionExtractRegex(ed, pattern)
					})
				})
				return
			}
			p.withActiveEditor(func(ed editorState) {
				p.actionExtract(ed, opt)
			})
		})
	case "line-menu":
		opts := sortOptions()
		items := make([]map[string]string, 0, len(opts)+3)
		items = append(items,
			map[string]string{"label": "标记重复行", "detail": "高亮并标记全部重复的非空白行（左键点击标注可弹操作菜单）"},
			map[string]string{"label": "删除重复行（保留首次）", "detail": "删除全文或选中区域内的重复非空白行（可撤销）"},
			map[string]string{"label": "清除重复项标记", "detail": "清除当前文档的重复行标注"},
		)
		for _, opt := range opts {
			items = append(items, map[string]string{"label": opt.Label, "detail": opt.Detail})
		}
		p.showPick("迷谷：排序与去重", "输入重复、字母、数字、字数、日期、出现次数、ipv4、ipv6", items, func(idx int) {
			switch idx {
			case 0:
				p.withActiveEditor(func(ed editorState) {
					doc := p.docs[ed.Document]
					doc.autoMark = true
					p.refreshMarks(doc, true)
				})
			case 1:
				p.withActiveEditor(p.actionRemoveDuplicates)
			case 2:
				p.withActiveEditor(func(ed editorState) {
					p.clearMarks(p.docs[ed.Document], true)
				})
			default:
				opt := opts[idx-3]
				p.withActiveEditor(func(ed editorState) {
					p.actionSort(ed, opt)
				})
			}
		})
	case "sort-menu":
		opts := sortOptions()
		items := make([]map[string]string, len(opts))
		for i, opt := range opts {
			items[i] = map[string]string{"label": opt.Label, "detail": opt.Detail}
		}
		p.showPick("迷谷：排序", "输入字母、数字、字数、日期、出现次数、ipv4、ipv6", items, func(idx int) {
			opt := opts[idx]
			p.withActiveEditor(func(ed editorState) {
				p.actionSort(ed, opt)
			})
		})
	case "mark-duplicates":
		p.withActiveEditor(func(ed editorState) {
			doc := p.docs[ed.Document]
			doc.autoMark = true
			p.refreshMarks(doc, true)
		})
	case "clear-marks":
		p.withActiveEditor(func(ed editorState) {
			p.clearMarks(p.docs[ed.Document], true)
		})
	case "remove-duplicates":
		p.withActiveEditor(p.actionRemoveDuplicates)
	}
}

func (p *Plugin) onDecorationClicked(raw json.RawMessage) {
	var params struct {
		Document int64   `json:"document"`
		Line     int     `json:"line"`
		Item     *string `json:"item"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	if params.Item == nil || *params.Item == "" {
		p.showDecorationActionMenu(params.Document, params.Line)
		return
	}
	p.runDecorationAction(params.Document, params.Line, *params.Item)
}

func (p *Plugin) showDecorationActionMenu(docID int64, line int) {
	doc, ok := p.docs[docID]
	if !ok {
		return
	}
	firstLine := doc.dupFirstLine[line]
	type actionEntry struct {
		id     string
		label  string
		detail string
	}
	var actions []actionEntry
	if firstLine > 0 && firstLine != line {
		actions = append(actions, actionEntry{
			id:     "jump-first",
			label:  fmt.Sprintf("跳转到首次出现（第 %d 行）", firstLine),
			detail: "定位光标到该组重复行的第一次出现位置",
		})
	}
	actions = append(actions,
		actionEntry{
			id:     "remove-this-line",
			label:  fmt.Sprintf("仅删除这一行（第 %d 行）", line),
			detail: "删除当前行（按 Ctrl/⌘+Z 可还原）",
		},
		actionEntry{
			id:     "remove-others",
			label:  "删除全部重复行（仅保留首次）",
			detail: "按全文或当前选区去重（按 Ctrl/⌘+Z 可还原）",
		},
		actionEntry{
			id:     "clear-marks",
			label:  "清除全部重复项标记",
			detail: "隐藏当前文档的重复行标注",
		},
	)
	items := make([]map[string]string, len(actions))
	for i, a := range actions {
		items[i] = map[string]string{"label": a.label, "detail": a.detail}
	}
	p.showPick(fmt.Sprintf("迷谷：第 %d 行重复项操作", line), "选择要执行的操作", items, func(idx int) {
		p.runDecorationAction(docID, line, actions[idx].id)
	})
}

func (p *Plugin) runDecorationAction(docID int64, line int, action string) {
	switch action {
	case "clear-marks":
		if doc, ok := p.docs[docID]; ok {
			p.clearMarks(doc, true)
		}
	case "jump-first":
		doc, ok := p.docs[docID]
		if !ok {
			return
		}
		firstLine, exists := doc.dupFirstLine[line]
		if !exists {
			return
		}
		pos := position{Line: firstLine, Column: 1}
		p.rpc.Request("winc/setSelection", map[string]any{
			"document":   doc.document,
			"revision":   doc.revision,
			"selections": []selectionRange{{Start: pos, End: pos, Reversed: false}},
		}, func(reply rpcMessage) {
			if reply.Error != nil {
				p.notifyUser(fmt.Sprintf("无法跳转到第 %d 行：%s", firstLine, reply.Error.Message), true)
			}
		})
	case "remove-others":
		p.withActiveEditor(p.actionRemoveDuplicates)
	case "remove-this-line":
		p.withActiveEditor(func(ed editorState) {
			if ed.Document != docID {
				return
			}
			if ed.ReadOnly {
				p.notifyUser("文档为只读，无法删除", true)
				return
			}
			edit, ok := deleteSingleLineEdit(ed.Text, line)
			if !ok {
				return
			}
			p.applyEdit(ed.Document, ed.Revision, []textEdit{edit}, fmt.Sprintf("已删除第 %d 行", line))
		})
	}
}

func (p *Plugin) actionAutoDecode(ed editorState) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	target, start, end, _ := selectionTextAndEdit(ed.Text, ed.Selections)
	res, err := autoDecodeDetect(target)
	if err != nil {
		p.notifyUser(err.Error(), true)
		return
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{{Start: start, End: end, Text: res.Output}}, fmt.Sprintf("已自动解码（识别为 %s）", res.Kind))
}

func (p *Plugin) actionCodec(ed editorState, opt codecOption) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	target, start, end, _ := selectionTextAndEdit(ed.Text, ed.Selections)
	out, err := opt.Fn(target)
	if err != nil {
		p.notifyUser(err.Error(), true)
		return
	}
	if out == target {
		p.notifyUser(fmt.Sprintf("「%s」结果与原文相同", opt.Label), false)
		return
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{{Start: start, End: end, Text: out}}, fmt.Sprintf("已完成：%s", opt.Label))
}

func (p *Plugin) actionAutoFormat(ed editorState) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	target, start, end, _ := selectionTextAndEdit(ed.Text, ed.Selections)
	res, err := autoFormatDetect(target)
	if err != nil {
		p.notifyUser(err.Error(), true)
		return
	}
	if res.Output == target {
		p.notifyUser(fmt.Sprintf("内容已满足 %s 格式化结果，无需变动", res.Kind), false)
		return
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{{Start: start, End: end, Text: res.Output}}, fmt.Sprintf("已自动格式化（识别为 %s）", res.Kind))
}

func (p *Plugin) actionFormat(ed editorState, opt formatOption) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	target, start, end, _ := selectionTextAndEdit(ed.Text, ed.Selections)
	out, err := opt.Fn(target)
	if err != nil {
		p.notifyUser(err.Error(), true)
		return
	}
	if out == target {
		p.notifyUser(fmt.Sprintf("「%s」结果与原文相同，无需变动", opt.Label), false)
		return
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{{Start: start, End: end, Text: out}}, fmt.Sprintf("已完成：%s", opt.Label))
}

func (p *Plugin) actionExtract(ed editorState, opt extractorOption) {
	target, start, end, isSelection := selectionTextAndEdit(ed.Text, ed.Selections)
	matches := opt.Fn(target)
	if len(matches) == 0 {
		p.notifyUser(fmt.Sprintf("未找到匹配的 %s", strings.TrimPrefix(opt.Label, "提取 ")), false)
		return
	}
	label := strings.TrimPrefix(opt.Label, "提取 ")
	p.presentExtractResult(ed, label, target, start, end, isSelection, matches)
}

func (p *Plugin) actionExtractRegex(ed editorState, pattern string) {
	target, start, end, isSelection := selectionTextAndEdit(ed.Text, ed.Selections)
	matches, err := extractByRegex(target, pattern)
	if err != nil {
		p.notifyUser(err.Error(), true)
		return
	}
	if len(matches) == 0 {
		p.notifyUser(fmt.Sprintf("正则 %q 未匹配到内容", pattern), false)
		return
	}
	p.presentExtractResult(ed, fmt.Sprintf("正则 /%s/", pattern), target, start, end, isSelection, matches)
}

func findMatchRange(target string, baseStart position, needle string) (position, position, bool) {
	idx := strings.Index(target, needle)
	if idx < 0 {
		return position{}, position{}, false
	}
	advance := func(pos position, s string) position {
		line, col := pos.Line, pos.Column
		for _, r := range s {
			if r == '\n' {
				line++
				col = 1
			} else {
				col++
			}
		}
		return position{Line: line, Column: col}
	}
	sPos := advance(baseStart, target[:idx])
	ePos := advance(sPos, needle)
	return sPos, ePos, true
}

func shortExtractLabel(label string) string {
	if r := []rune(label); len(r) > 36 {
		if strings.HasPrefix(label, "正则 /") {
			return "自定义正则"
		}
		return string(r[:35]) + "…"
	}
	return label
}

func formatPickLabel(match string) (string, string) {
	if match == "" {
		return "(空匹配)", " · 空字符串"
	}
	if strings.TrimSpace(match) == "" {
		return fmt.Sprintf("(空白匹配 · %d 字符)", utf8.RuneCountInString(match)), " · 仅包含空白字符"
	}
	if r := []rune(match); len(r) > 190 {
		return string(r[:190]) + "…", ""
	}
	return match, ""
}

func isTooLargeError(err *rpcError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Message)
	return strings.Contains(msg, "too large") || strings.Contains(msg, "toolarge") || strings.Contains(msg, "1 mib") || strings.Contains(msg, "上限")
}

func (p *Plugin) previewInDiffTab(label string, matches []string, output string, fallbackPopup func()) {
	if !p.supportsRequest("winc/showDiff") {
		p.notifyUser("当前 Winc 版本不支持新标签预览，已切换为弹窗列表预览（未修改原文）", false)
		fallbackPopup()
		return
	}
	displayLabel := shortExtractLabel(label)
	params := map[string]any{
		"title": fmt.Sprintf("迷谷 · 提取结果 · %s", displayLabel),
		"id":    "migu-extract-preview",
		"left":  map[string]any{"title": "提取结果（原文未改动）", "text": ""},
		"right": map[string]any{"title": fmt.Sprintf("共 %d 条（已去重）", len(matches)), "text": output},
	}
	sent, size := p.rpc.RequestWithLimit("winc/showDiff", params, maxOtherMessageBytes, func(reply rpcMessage) {
		if reply.Error != nil {
			if isMethodNotFound(reply.Error) {
				p.notifyUser("当前 Winc 版本不支持新标签预览，已切换为弹窗列表预览（未修改原文）", false)
				fallbackPopup()
				return
			}
			if isTooLargeError(reply.Error) {
				p.notifyUser("提取结果超过 Winc 单条消息 1 MiB 协议上限，已切换为弹窗列表预览（未修改原文）", false)
				fallbackPopup()
				return
			}
			p.notifyUser(reply.Error.Message, true)
			return
		}
		p.notifyUser(fmt.Sprintf("已在对比标签预览 %d 条 %s（未修改原文；当前 Winc 版本暂不支持独立插件页）", len(matches), displayLabel), false)
	})
	if !sent {
		if size > maxOtherMessageBytes {
			p.notifyUser(fmt.Sprintf("提取结果序列化后达到 %.2f MiB，超过 Winc 单条消息 1 MiB 协议上限，已切换为弹窗列表预览（未修改原文）", float64(size)/(1<<20)), false)
			fallbackPopup()
			return
		}
		p.notifyUser("生成对比预览请求失败，已切换为弹窗列表预览", false)
		fallbackPopup()
	}
}

func (p *Plugin) presentExtractResult(
	ed editorState,
	label string,
	target string,
	start, end position,
	isSelection bool,
	matches []string,
) {
	output := strings.Join(matches, "\n")
	p.lastExtract = &extractPreview{
		label:       label,
		sourceDoc:   ed.Document,
		sourceRev:   ed.Revision,
		sourceName:  ed.Name,
		sourceStart: start,
		sourceEnd:   end,
		isSelection: isSelection,
		matches:     matches,
		output:      output,
	}

	displayLabel := shortExtractLabel(label)

	popupPreview := func() {
		limit := len(matches)
		truncated := false
		if limit > 1000 {
			limit = 1000
			truncated = true
		}
		items := make([]map[string]string, limit)
		for i := 0; i < limit; i++ {
			itemLabel, extra := formatPickLabel(matches[i])
			items[i] = map[string]string{
				"label":  itemLabel,
				"detail": fmt.Sprintf("第 %d / %d 条%s · 点击可在原文中定位", i+1, len(matches), extra),
			}
		}
		title := fmt.Sprintf("提取结果预览 · %s（%d 条）", displayLabel, len(matches))
		if truncated {
			title = fmt.Sprintf("提取结果预览 · %s（显示前 1000 / %d 条）", displayLabel, len(matches))
		}
		p.showPick(title, "输入关键词筛选，回车定位到原文", items, func(pickIdx int) {
			sPos, ePos, ok := findMatchRange(target, start, matches[pickIdx])
			if !ok {
				p.notifyUser(matches[pickIdx], false)
				return
			}
			p.rpc.Request("winc/setSelection", map[string]any{
				"document": ed.Document,
				"revision": ed.Revision,
				"selections": []selectionRange{{
					Start:    sPos,
					End:      ePos,
					Reversed: false,
				}},
			}, func(reply rpcMessage) {
				if reply.Error != nil {
					p.notifyUser(fmt.Sprintf("无法定位到原文（文档可能已修改或关闭）：%s", reply.Error.Message), true)
				}
			})
		})
	}

	choices := []map[string]string{
		{
			"label":  "在新标签中预览（不覆盖原文）",
			"detail": fmt.Sprintf("打开「提取结果」标签，共 %d 条（可自由复制；旧版 Winc 自动用对比标签预览）", len(matches)),
		},
		{
			"label":  "在弹窗列表中预览（不覆盖原文）",
			"detail": fmt.Sprintf("在可搜索弹窗中查看 %d 条结果，选中某一项可定位到原文", len(matches)),
		},
		{
			"label":  "直接替换选区 / 全文",
			"detail": "原位替换为提取结果（按 Ctrl/⌘+Z 可还原）",
		},
	}

	p.showPick(
		fmt.Sprintf("已提取 %d 条 %s：选择输出方式", len(matches), label),
		"默认可预览而不覆盖原文",
		choices,
		func(idx int) {
			switch idx {
			case 0:
				if !p.supportsRequest("winc/showPage") {
					p.previewInDiffTab(label, matches, output, popupPreview)
					return
				}
				p.rpc.Request("winc/showPage", map[string]any{
					"page":  "extract-preview",
					"focus": true,
				}, func(reply rpcMessage) {
					if reply.Error != nil {
						if isMethodNotFound(reply.Error) {
							p.previewInDiffTab(label, matches, output, popupPreview)
							return
						}
						p.notifyUser(reply.Error.Message, true)
						return
					}
					if p.previewTab != 0 {
						p.renderExtractPreview()
					}
					p.notifyUser(fmt.Sprintf("已在新标签预览 %d 条 %s（未修改原文）", len(matches), label), false)
				})
			case 1:
				popupPreview()
			case 2:
				if ed.ReadOnly {
					p.notifyUser("文档为只读，无法替换原文（可改选新标签或弹窗预览）", true)
					return
				}
				p.applyEdit(
					ed.Document,
					ed.Revision,
					[]textEdit{{Start: start, End: end, Text: output}},
					fmt.Sprintf("已提取 %s（共 %d 条，已去重；按 Ctrl/⌘+Z 可还原）", label, len(matches)),
				)
			}
		},
	)
}

func (p *Plugin) actionRemoveDuplicates(ed editorState) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	lines, _ := splitLogicalLines(ed.Text)
	if len(lines) == 0 {
		p.notifyUser("文档为空", false)
		return
	}
	startIdx, endIdx := selectionLineRange(lines, ed.Selections)
	cleaned, removed := dedupeLines(lines[startIdx:endIdx])
	if removed == 0 {
		p.notifyUser("没有需要删除的重复行", false)
		return
	}
	edit, changed := minimalLineRangeEdit(ed.Text, startIdx, endIdx, lines[startIdx:endIdx], cleaned)
	if !changed {
		p.notifyUser("没有需要删除的重复行", false)
		return
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{edit}, fmt.Sprintf("已删除 %d 行重复项", removed))
}

func (p *Plugin) actionSort(ed editorState, opt sortOption) {
	if ed.ReadOnly {
		p.notifyUser("文档为只读，无法修改", true)
		return
	}
	lines, _ := splitLogicalLines(ed.Text)
	if len(lines) <= 1 {
		p.notifyUser("行数不足，无需排序", false)
		return
	}
	startIdx, endIdx := selectionLineRange(lines, ed.Selections)
	target := lines[startIdx:endIdx]
	if len(target) <= 1 {
		p.notifyUser("选中行数不足，无需排序", false)
		return
	}
	sorted := opt.Fn(target, opt.Reverse)
	edit, changed := minimalLineRangeEdit(ed.Text, startIdx, endIdx, target, sorted)
	if !changed {
		p.notifyUser(fmt.Sprintf("当前已满足「%s」，无需变动", opt.Label), false)
		return
	}
	scope := "全部"
	if startIdx != 0 || endIdx != len(lines) {
		scope = "选中"
	}
	p.applyEdit(ed.Document, ed.Revision, []textEdit{edit}, fmt.Sprintf("已完成「%s」（%s %d 行）", opt.Label, scope, len(target)))
}
