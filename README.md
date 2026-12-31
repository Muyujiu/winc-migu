# 迷谷 · MiGu（Winc Go 单文件二进制代码插件）

> 《山海经·南山经·招摇之山》：“有木焉，其状如榖而黑理，其花四照，其名曰**迷谷**，**佩之不迷**。”

纯 Go 编译为单个可执行文件的 Winc 代码插件（仅引入两个纯 Go 零传递依赖库：`dlclark/regexp2` 用于兼容 Perl 正则、`gopkg.in/yaml.v3` 用于 YAML 格式化），常驻内存低、响应快，支持 **自动编解码、代码格式化、字符串提取（含新标签/对比标签/弹窗预览）、17 种排序、删除与标记重复行（含点击菜单）**。

中文界面显示为 **迷谷**，英文界面显示为 **MiGu**（通过 `locales/zh-CN.json` 与 `locales/en-US.json` 自动切换）。

## 功能总览

### 1. 常见编码自动解码 / 编码
- **一键自动解码**（`迷谷：自动解码`）：按置信度自动识别 JWT、Unix 时间戳（10/13 位）、日期时间、Unicode 转义（`\uXXXX` / `\UXXXXXXXX` / UTF-16 代理对）、URL 百分号编码、HTML 实体、Hex、Base64 / Base64URL。
- **编解码菜单**（`迷谷：编码 / 解码…`）：
  - Base64 / Base64URL 编码与解码
  - URL 编码（Query / Path）与解码
  - HTML 实体编码与解码
  - Unicode (`\uXXXX`) 编码与解码
  - Hex（十六进制）编码与解码
  - JWT 解码（格式化 Header / Payload JSON）
  - Unix 时间戳 ↔ 日期时间
  - ROT13 编解码
  - MD5 / SHA-1 / SHA-256 / SHA-512 摘要计算

### 2. 代码格式化（默认 4 空格缩进，支持选区或全文）
- **一键自动格式化**（`迷谷：自动格式化`）：自动识别 JSON、XML、HTML、Go、SQL、CSS、YAML 并执行美化（工具栏与右键菜单均可直达）。
- **格式化菜单**（`迷谷：格式化代码…`）：
  - **JSON**：美化（4 空格 / 2 空格 / Tab 缩进，均保留原键顺序与大整数精度）、按键名排序美化（4 空格，便于 Diff 对比）、压缩为单行
  - **XML / SVG**：美化（4 空格，保留声明、注释、CDATA、属性顺序与命名空间）、压缩
  - **HTML**：美化（4 空格，识别 void 标签，保护 `<pre>` / `<script>` / `<style>` / `<textarea>` 原文）、压缩
  - **YAML**：美化（4 空格，基于 `yaml.v3`，保留注释、键顺序与多文档）
  - **SQL**：美化（关键字大写、核心子句换行与 4 空格子查询缩进，跳过字符串与注释）、压缩
  - **Go**：调用标准库 `go/format.Source`（官方 `gofmt`，使用 Tab）
  - **CSS**：美化（4 空格，保留注释、字符串与 `url(https://...)`）、压缩
- 所有写回均走单次可撤销编辑，并受 Winc `1 MiB` 单条消息上限保护（超大文档请先选中局部片段）。

### 3. 提取常见 / 自定义字符串
打开 `迷谷：提取字符串…`，提取结果自动去重并保留首次出现顺序。提取后会弹出输出方式选择（**支持只读文档预览**）：
- **在新标签中预览（不覆盖原文）**：打开「提取结果」新标签页，显示统计与来源信息、可自由全选/复制的文本框，并附带「用此结果替换原文」按钮；若当前 Winc 版本暂不支持 `winc/showPage`（如 `v0.4.0`），会自动回退到 `winc/showDiff` 对比标签预览（若仍不支持则回退弹窗列表）。
- **在弹窗列表中预览（不覆盖原文）**：在可搜索的弹窗列表里查看全部结果（最多前 1,000 条），选中某一项可直接在原文中高亮定位。
- **直接替换选区 / 全文**：原位替换，按 `Ctrl+Z` / `⌘Z` 可一键还原原文。

支持的提取类型：
- IPv4（严格校验 `0-255` 与边界）
- IPv6（兼容压缩 `::` 与 `[ip]` 包裹）
- URI / URL（自动剥离尾部标点，遇中文标点截断，保留成对圆括号）
- 域名（过滤 `main.go`、`ASP.NET`、`VB.NET`、`run.sh` 等噪点，支持 Punycode、常见与新兴顶级域及 `interact.sh`）
- 电子邮件地址
- 手机号（中国大陆，兼容 `+86` 前缀与分隔符）
- 身份证号（中国大陆，按国标 **GB 11643** 严格校验 18 位校验码，并兼容 15 位旧号）
- **自定义正则表达式提取**（优先使用线性时间 RE2；遇到前瞻/后顾/反向引用等 Perl 语法时自动切换至 `regexp2` 并带 3 秒超时保护）

### 4. 排序（17 种模式，支持选区或全文）
打开 `迷谷：排序…`（可输入关键词实时筛选）：
- 按字母升序 (A) / 降序 (Z)
- 按数字升序 / 降序（支持负号、小数、科学计数法；无数字行放末尾）
- 按字数从少到多 / 从多到少（按 Unicode 字符数统计，准确支持中文）
- 按日期和时间从旧到新 / 从新到旧（ISO / RFC 3339 / 常规日期 / Nginx 日志 / 时间戳）
- 按出现次数升序 / 降序
- IPv4 地址升序 / 降序
- IPv6 地址升序 / 降序
- IPv4 / IPv6 混合升序 / 降序
- 反转行顺序

### 5. 删除 / 标记重复行
- **标记重复行**：忽略纯空白行，行尾显示 `重复 ×N（首行）` / `重复 ×N · 同第 M 行`，并随编辑自动刷新。
- **行内标注点击菜单**：点击行尾文字或行号栏图标，可：
  - 跳转到首次出现（`winc/setSelection`）
  - 仅删除这一行（`winc/applyEdit`）
  - 删除全部重复行（仅保留首次）
  - 清除全部重复项标记
- **删除重复行（保留首次）**：支持选区或全文，整次修改为单个撤销单元。

## 安装到 Winc

### 方式一：通过 Git 地址安装（推荐，自动下载对应平台二进制）
1. 打开 Winc → **设置 › 插件 › 添加插件**。
2. 填入仓库地址：`https://github.com/Muyujiu/winc-migu`。
3. Winc 会自动根据 `plugin.json` 中的 `main.binaries` 下载本机平台对应的预编译 ZIP，校验字节数与 SHA-256，并解压到 `.winc-bin/` 目录。
4. 启用插件并同意权限：
   - `file`（`scope: "all"`）：允许读取与修改当前工作区、独立打开的文件及未命名缓冲区的文本（Winc 对 `winc/getEditor`、`winc/applyEdit`、`winc/setSelection` 与文档同步都会核对文件权限）；
   - `commands`：允许使用 `winc/setSelection` 定位到重复行或提取匹配项；
   - 受限 `process`：仅允许启动 `${plugin:dir}/.winc-bin/migu`（Windows 为 `migu.exe`）。

### 方式二：本地开发加载
本地目录原地加载时 Winc 不会自动下载 `main.binaries`，当前 `plugin.json` 指向 `./.winc-bin/migu`（Windows 为 `./.winc-bin/migu.exe`），请先编译：

```bash
mkdir -p .winc-bin
go build -trimpath -ldflags="-s -w" -o .winc-bin/migu .
```

然后打开 Winc → **设置 › 插件 › 添加插件 › 加载开发插件**，选择本目录。

## 自动构建与发布（GitHub Actions）

- **CI**（`.github/workflows/ci.yml`）：每次推送或 PR 到 `main` 时运行 `go vet ./...`、`go test -race ./...` 及 `plugin.json` / 语言包校验。
- **Release**（`.github/workflows/release.yml`）：推送 `v*` 标签（或在 Actions 页面手动触发 `Release` 工作流）后自动：
  1. 运行测试并交叉编译 6 个平台（`macos-arm64`、`macos-x64`、`linux-arm64`、`linux-x64`、`windows-arm64`、`windows-x64`）；
  2. 打包为保留 Unix `+x` 权限的 `.zip` 并生成 `checksums.txt`；
  3. 创建/更新 GitHub Release 并上传全部附件；
  4. 自动回写 `plugin.json` 的 `version`、`main.command`、`permissions` 与 `main.binaries`（含精确 `url`、`sha256`、`size`）到 `main` 分支。

```bash
# 发布新版本示例
git tag v0.1.0
git push origin v0.1.0
```

## 本地运行测试

```bash
go test -v ./...
```
