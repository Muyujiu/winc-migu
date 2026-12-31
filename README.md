# winc-migu · 迷谷（MiGu）

> 《山海经·南山经·招摇之山》：“有木焉，其状如榖而黑理，其花四照，其名曰**迷谷**，**佩之不迷**。”

**迷谷（MiGu）** 的源代码与插件清单仓库 —— 使用 Go 静态编译为单文件二进制的 Winc 代码插件，提供自动编解码、代码格式化、字符串提取、17 种稳定排序及重复行标记/删除。

## 目录结构

```text
.
├── plugins/migu/          # Winc Registry v1 插件目录
│   ├── plugin.json        # 插件清单（id: muyujiu.migu）
│   ├── README.md          # 插件功能、权限与数据隐私说明
│   ├── LICENSE            # MIT 许可协议
│   └── locales/           # 中英文界面文案
├── main.go                # 插件入口
├── rpc.go                 # stdio JSON-RPC 2.0 传输层与事件调度
├── codec.go               # 自动解码与 20+ 种编解码 / 摘要
├── format.go              # JSON / XML / HTML / YAML / SQL / Go / CSS 格式化
├── extract.go             # 常用字符串与双引擎（RE2 + regexp2）正则提取
├── sort.go                # 17 种稳定排序与重复行标注（适配 1 MiB 上限）
├── migu_test.go           # 单元测试与端到端 JSON-RPC 协议测试
└── .github/workflows/     # CI 校验与 6 平台自动构建发布
```

插件完整功能、权限与隐私说明请参见 [plugins/migu/README.md](plugins/migu/README.md)。

## 本地测试与构建

```bash
go vet ./...
go test -race -v ./...

# 本地开发加载到 Winc 时，需编译至 plugins/migu/.winc-bin/
mkdir -p plugins/migu/.winc-bin
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o plugins/migu/.winc-bin/migu .
```

## 自动构建与发布

- **CI**（`.github/workflows/ci.yml`）：运行 `go vet ./...`、`go test -race -v ./...` 并校验 `plugins/migu/plugin.json` 与双语语言包。
- **Release**（`.github/workflows/release.yml`）：推送 `v*` 标签后交叉编译 6 个平台（`macos`/`linux`/`windows` × `arm64`/`x64`），打包为保留 Unix `+x` 权限的 ZIP 并生成 `checksums.txt`，上传至 GitHub Release，同时自动回写 `plugins/migu/plugin.json` 中的 `version` 与 `main.binaries` 到 `main` 分支。

## 许可协议

[MIT License](LICENSE)
