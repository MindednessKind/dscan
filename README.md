# dscan

目录 / JS / Swagger 一体化的资产发现工具。单文件静态编译，输出规范化 JSON。

```
                 ┌────────── passive ──────────┐
                 │ robots.txt / sitemap.xml    │
                 │ wayback CDX (可选)          │
                 └──────────────┬──────────────┘
      ┌──────────────┬──────────┴────────┬──────────────┬─────────────┐
      │ 字典爆破      │ HTML 爬虫          │ JS 提取       │ Swagger 解析 │
      │ wordlist×扩展 │ a/link/form/url()  │ fetch/路径/块 │ 文档发现+端点 │
      └──────┬───────┴──────────┬─────────┴──────┬───────┴──────┬──────┘
             └──────────────────┴────────────────┴──────────────┘
                                    │
                       统一去重 + 软 404 过滤 + 状态验证
                                    │
                          规范化 JSON / NDJSON
```

## 特性

- **统一探针**：所有阶段共享同一 HTTP 客户端、请求缓存、限速器、软 404 校准与状态过滤，同一 URL 只请求一次。
- **阶段顺序**：`passive → crawl → js → swagger → brute → derived → verify`；轻量高价值阶段先跑，`--max-requests` 截断爆破时 JS/Swagger 覆盖不受影响。
- **六路发现**：被动（robots/sitemap/wayback）、字典爆破、HTML 爬虫、JS 路径提取、Swagger/OpenAPI 文档解析、备份/敏感文件派生。
- **软 404 识别**：先请求两条随机路径建立基线，按状态码、长度容差、正文归一化哈希、标题过滤通配响应。
- **递归爆破**：仅对真正的目录（301 到斜杠、目录列表、带斜杠的 200/401/403）递归，`-d` 控制深度。
- **限速与退避**：令牌桶全局限速；遇到 429/503 自动暂停（尊重 `Retry-After`），默认不跟随重定向。
- **零运行时依赖**：内置字典嵌入二进制，`CGO_ENABLED=0` 静态编译，可拷贝到任意同架构机器。

## 构建

源码位于 `src/`，根目录 `Makefile` 是构建入口：

```bash
make                 # 本机 -> dist/dscan(.exe)
make windows-amd64   # 单目标
make cross           # windows/linux/darwin，amd64/arm64 -> dist/
make test            # go test ./...
```

Windows 上用 `mingw32-make` 替代 `make`。Go 不在 PATH 时显式传入：

```bash
mingw32-make GO=D:/Tools/go/bin/go.exe cross
```

产物在 `dist/`，`CGO_ENABLED=0` 保证无 C 运行时依赖。

## 快速开始

```bash
# 基础：内置字典 + 默认全部阶段
dscan -u https://example.com -o out.json

# 带扩展名和限速，输出到文件
dscan -u https://example.com -e php,js,json,bak -t 40 -rate 80 -o out.json

# 外部大字典（推荐叠加 SecLists / Assetnote）
dscan -u https://example.com -w D:/Tools/fuzzDicts/dir.txt -e php,zip

# 仅被动 + 爆破，不联网第三方
dscan -u https://example.com --stages passive,brute,verify

# 查询 Wayback 历史 URL
dscan -u https://example.com --wayback

# NDJSON 流式输出
dscan -u https://example.com --jsonl -q | jq -c 'select(.type=="finding")'

# 多目标
dscan -l targets.txt -o all.json
```

## 阶段说明

| 阶段 | 内容 |
|---|---|
| `passive` | `/robots.txt` 的 Allow/Disallow 与 Sitemap，`/sitemap.xml`（支持 sitemapindex 递归），可选 Wayback CDX |
| `brute` | 内置字典 + `-w` 外部字典，`-e` 扩展名，目录递归 `-d` |
| `crawl` | 同源 HTML 爬虫，提取 a/link/script/form/`url()`/meta refresh 与内联脚本路径，`--crawl-depth` 控制 |
| `js` | 分析 `<script src>`、webpack chunk、sourceMappingURL；正则提取绝对路径、fetch/axios/jQuery/XHR、`url:` 属性、baseURL、相对路径；chunk 递归分析，`--max-js` 限制 |
| `swagger` | 常见 Swagger/OpenAPI 路径探测（含 `swagger-resources`、`swagger-config` 跟随）；JSON/YAML 解析；提取 `paths`、方法、summary、operationId、tags、参数；端点自动加入验证队列 |
| `derived` | `.git/.svn/.env/actuator/...` 敏感路径；对已发现文件派生 `.bak/.old/.swp/~/.zip/.sql` 等备份候选 |
| `verify` | 对以上所有候选统一发请求，合并来源标签并填充状态码 |

默认全部启用；`--stages` 指定白名单，`--skip` 排除阶段。

## 常用参数

| 参数 | 默认 | 说明 |
|---|---|---|
| `-u/--url` | — | 目标，可重复/逗号分隔；无 scheme 时按 `http://` 处理 |
| `-l/--list` | — | 目标文件，每行一个 |
| `-w/--wordlist` | 内置 | 外部字典，可重复/逗号分隔 |
| `-e/--extensions` | 空 | 追加扩展名，如 `php,js,json` |
| `-t/--threads` | 40 | 并发数 |
| `-rate` | 100 | 全局每秒请求数，0 不限 |
| `-d/--depth` | 2 | 目录递归深度 |
| `--crawl-depth` | 2 | HTML 爬虫深度 |
| `--timeout` | 10 | 单请求超时（秒） |
| `--retries` | 1 | 失败/限流重试 |
| `--max-requests` | 0 | 全局请求上限 |
| `--max-js` | 100 | 最多分析 JS 文件数，0 不限 |
| `--max-body` | 2 | 单响应读取上限（MB） |
| `-mc/--match-codes` | 200,204,206,301,302,303,307,308,401,403,405,500 | 保留状态码 |
| `-fc/--filter-codes` | 404,400,410,429 | 过滤状态码 |
| `-H/--header` | — | 自定义请求头，可重复 |
| `-b/--cookie` | — | Cookie |
| `--proxy` | — | HTTP(S) 代理 |
| `-k/--insecure` | false | 跳过 TLS 校验 |
| `--random-agent` | false | 每请求随机 UA |
| `--wayback` | false | 查询 web.archive.org |
| `--soft404-tolerance` | 10 | 软 404 长度容差（字节） |
| `--no-auto-calibrate` | false | 关闭软 404 校准 |
| `--no-builtin` | false | 不使用内置字典 |
| `-o/--output` | stdout | 输出文件 |
| `--jsonl` | false | NDJSON 输出 |
| `--compact` | false | 紧凑 JSON |
| `-v/-q` | false | 阶段日志 / 静默 |

## JSON 结构

```json
{
  "tool": "dscan",
  "version": "1.0.0",
  "generated_at": "2026-11-20T15:00:00+08:00",
  "config": {
    "targets": ["https://example.com"],
    "threads": 40, "rate": 100, "depth": 2,
    "stages": ["brute", "crawl", "derived", "js", "passive", "swagger", "verify"]
  },
  "results": [
    {
      "target": "https://example.com",
      "started_at": "2026-11-20T14:59:00+08:00",
      "finished_at": "2026-11-20T14:59:12+08:00",
      "duration_ms": 12345,
      "summary": {
        "requests": 1200,
        "errors": 0,
        "findings": 42,
        "endpoints": 17,
        "js_sources": 6,
        "soft404_filtered": 12,
        "waf_hits": 0,
        "by_source": {"brute": 20, "crawl": 9, "js": 8, "swagger": 3, "derived": 2},
        "by_status": {"200": 30, "301": 5, "403": 7}
      },
      "findings": [
        {
          "url": "https://example.com/admin/",
          "host": "example.com",
          "path": "/admin/",
          "method": "GET",
          "status": 200,
          "length": 1234,
          "words": 42,
          "lines": 30,
          "content_type": "text/html",
          "title": "Admin",
          "redirect": "",
          "depth": 1,
          "source": ["brute", "crawl"],
          "tags": ["admin", "dirlisting"],
          "hash": "…",
          "verified": true
        }
      ],
      "endpoints": [
        {
          "path": "/api/orders",
          "method": "GET",
          "summary": "List orders",
          "operation_id": "listOrders",
          "tags": ["orders"],
          "params": ["page"],
          "doc_url": "https://example.com/v3/api-docs",
          "status": 200,
          "verified_url": "https://example.com/api/orders",
          "base_path": "/api"
        }
      ],
      "js_sources": [
        {"url": "https://example.com/app.js", "status": 200, "length": 9000,
         "paths": ["https://example.com/api/v1/users"], "chunks": ["https://example.com/static/js/chunk-1.js"]}
      ],
      "passive": {
        "robots": ["/secret-admin"],
        "sitemap": ["/sitemap-page"],
        "wayback": []
      },
      "errors": []
    }
  ]
}
```

NDJSON 每行一个对象，`type` 为 `meta` / `finding` / `endpoint` / `summary`，finding/endpoint 记录带 `target` 字段。

## 设计要点

1. **先被动后主动**：robots/sitemap/wayback/JS 中拿到的真实路径直接进入验证队列，减少盲扫。
2. **指纹与字典联动**：默认字典已包含 Spring Actuator、Swagger、Tomcat、Jenkins、Nacos、Druid、WordPress 等常见路径；建议按目标指纹再叠加专用字典。
3. **递归安全**：只对目录特征响应递归，深度默认 2；`--max-requests` 可做硬上限。
4. **误报控制**：软 404 校准 + 响应指纹过滤；`-fc` 可追加自定义过滤码。
5. **来源可追溯**：每个 finding 的 `source` 是数组，同一路径被多个阶段发现会合并。

## 限制

- 仅支持 HTTP(S) 代理；SOCKS5 请用本地 HTTP 网关转换。
- 不处理登录表单/CSRF/验证码，需要认证时用 `-H` / `-b` 注入凭据。
- 默认不跟随重定向（目录爆破依赖 301 判断目录），`--follow-redirects` 可开启。
- Swagger 路径优先按站点根解析，同时尝试目标 base path 作为备用候选。
- Wayback 需要外网访问 `web.archive.org`。

## 验证

```bash
go test ./...     # 单元测试 + 端到端假站测试（六路发现、软 404、Swagger JSON/YAML）
go vet ./...
```
