# TrendRadar

面向个人用户的中国 + 全球热点发现、趋势追踪、舆情分析与商业机会挖掘工具。当前仓库是按 `docs/` 设计基线实现的 MVP：Go 模块化单体 API + 独立采集 Worker + PostgreSQL/pgvector + React/TypeScript 前端。

> 趋势分数、热度和商业机会分数都是产品内部启发式指标，不是客观事实、未来预测或投资建议。所有第三方内容仅保存授权范围内的元数据、标题、摘要和原始链接。

## 已实现能力

- **P0 来源**：Hacker News（官方 Firebase API）、GitHub（REST API）、GDELT（2.0 Doc API）、RSS/Atom（由操作者配置并逐站审查）。
- **P1 来源**：Wikipedia Pageviews（官方 Wikimedia API，默认已批准）、YouTube Data API（需 API Key 和条款审查）、Mastodon（按实例审查）、官方新闻 RSS。
- **国内来源**：36氪、IT之家、爱范儿、少数派、Solidot、InfoQ 中文、开源中国、钛媒体、极客公园、雷锋网、人民网时政、新华网时政、中国新闻网。每个发布方是独立来源行，需逐站审查后启用。
- **P2 社交榜单**：微博、知乎使用官方 API Connector（需 token/secret）；百度热搜使用公开 board（无需 key，需条款审查）；抖音、小红书登记为 `restricted`，未授权前拒绝采集，不使用非官方抓取。
- **可追溯采集**：`sources` / `source_runs` / `source_items` 记录来源、游标、运行统计、错误分类、授权画像和保留策略。
- **幂等与失败隔离**：来源独立调度、数据库任务表、指数退避、429/503 处理、条件 GET、任务超时与游标断点。失败采集不会生成热度下降。
- **标准化**：URL 规范化、内容指纹、语言识别、关键词、实体、动作、地点和分类启发式提取；分类覆盖科技、财经、政策、社会、国际、健康、体育、娱乐、游戏、宠物、生活、教育、科学和综合。
- **热点雷达双通道**：雷达通道只显示多内容、多来源、上升/峰值或热度达到阈值的事件，其余进入「最新收录」；阈值由 `TRENDRADAR_RADAR_MIN_HOT` 控制（默认 0.45）。
- **事件聚类**：pg_trgm + 关键词 + 实体候选召回，语义/实体/时间/地点/动作加权评分，硬性地点/动作冲突，灰区保守新建 + 人工审核。
- **热度与趋势**：来源内 percentile 归一化、快照、增长率、加速度、robust z-score、跨来源覆盖度、数据质量标记。
- **证据与情感**：每条来源内容生成支持证据；词表情感分析始终可用，可选本地 Ollama 辅助；小样本输出 `unknown`。
- **商业机会**：需求信号 + 至少一条证据才生成；事实、推断、建议分区；附带验证计划和不确定性。
- **报告**：确定性日报、周报、行业专题报告和商业机会简报；事实段落绑定证据链接，报告注明时间范围、专题口径、缺失来源和局限。
- **REST API + Web UI**：总览、热点雷达、事件详情与 ECharts 热度曲线、机会、报告、数据源授权/健康、人工审核、设置。
- **安全**：API Key / Admin Key、限流、审计日志、CSP、非 root 容器、参数化 SQL、日志不含密钥。
- **部署**：原生运行（外部 PostgreSQL + API/Worker，API 可直接托管前端）与可选 Docker Compose；自动迁移、备份/恢复命令。

## 架构

```text
                    ┌────────────────────────────┐
 公开 API / RSS ──► │ Collector Worker            │
                    │ scheduler → jobs → runner   │
                    │ connectors → normalize      │
                    │ → cluster → analyze         │
                    └─────────────┬──────────────┘
                                  │
                    ┌─────────────▼──────────────┐
                    │ PostgreSQL + pgvector       │
                    │ sources / runs / items      │
                    │ events / snapshots / evidence│
                    │ sentiment / opportunities   │
                    │ reports / jobs / audit      │
                    └─────────────┬──────────────┘
                                  │
 浏览器 ──► Nginx / React UI ──► Go REST API (Chi)
```

后端包边界：

| 包 | 职责 |
|---|---|
| `internal/source/*` | Connector 契约与各来源适配器（P0、P1、RSS） |
| `internal/connectors` | Connector 注册表（隔离实现与契约） |
| `internal/normalize` | 文本、URL、指纹、语言、实体、关键词 |
| `internal/cluster` | 候选评分与灰区决策 |
| `internal/trend` | 热度/增长/异常计算（纯函数，可测试） |
| `internal/sentiment` | 词表 + 可选 Ollama 情感分析 |
| `internal/opportunity` | 需求信号与机会假设 |
| `internal/report` | 事实/推断/建议分区的报告渲染 |
| `internal/collector` | 调度、任务执行、聚类编排、快照、报告任务 |
| `internal/store` | 全部 SQL 与领域数据访问 |
| `internal/api` | Chi 路由、认证、限流、REST 处理 |
| `internal/database` | 连接池与嵌入式迁移 |

## 快速开始（原生运行，推荐）

不依赖 Docker。API 进程通过 `TRENDRADAR_WEB_DIR` 直接托管构建后的前端，Worker 独立运行；只需一个外部 PostgreSQL。

### 前置

- Go 1.24+（构建后端）
- Node.js 20+（构建前端）
- PostgreSQL 16+ 与 pgvector
- macOS 安装 pgvector：`brew install pgvector`；Linux 使用发行版包或从源码安装
- 创建数据库：`createdb trendradar`（如果 PostgreSQL 使用非默认端口，加 `-p`）

### 启动

```bash
# 零配置即可启动（所有参数均有安全本地默认值）；如需自定义代理/密钥：
# cp .env.example .env
./scripts/native-up.sh          # 构建 Go 二进制；缺少 web/dist 时会自动构建前端
# 打开 http://localhost:8080
```

`scripts/native-up.sh` 会：

1. 自动读取可选的 `.env` 配置（与 `go run`、`make dev-api` 和 `docker compose` 共用同一份文件）；
2. 检查 PostgreSQL 连通性；
3. 构建 `bin/trendradar-api` 与 `bin/trendradar-worker`；
4. 在缺少 `web/dist` 时构建前端；
5. 后台启动 API 和 Worker，PID/日志写入 `.run/`；
6. 等待 `/healthz` 就绪并输出访问地址。

常用操作：

```bash
./scripts/native-status.sh      # 进程与健康状态
./scripts/native-logs.sh        # 跟随 API 与 Worker 日志
./scripts/native-down.sh        # 停止 API 与 Worker
./scripts/native-up.sh --no-build       # 仅重启，不重新构建
./scripts/native-up.sh --build-web      # 重新构建前端后启动
make reclassify                         # 分类词表变更后重算已有事件分类
```

`native-down.sh` 会同时清理本仓库遗留的 `go run ./cmd/worker` 子进程；`native-status.sh` 会在检测到旧 Worker 时告警。旧 Worker 可能用过期代码消费任务，表现为 “no connector registered”。

也可以使用 Makefile：`make native-up`、`make native-status`、`make native-logs`、`make native-down`、`make native-build`。

### 首次使用

- 数据库迁移在 API/Worker 启动时自动执行，可重复运行。
- Hacker News、GitHub、GDELT、Wikipedia Pageviews 默认已批准并启用。
- **国内发布方 RSS 默认 `review_required` / disabled**：到「数据源」页面核对每个发布方的条款、版权和频率后，逐站点击「批准并启用」。没有统一批量批准，避免把“可访问”误当成“可采集/可再分发”。
- **无头浏览器与定时调度**：微博、知乎、百度、抖音、小红书、36氪默认内置 `headless_browser` 站点预设（自动驱动本机 Chrome / Edge / Chromium，Docker 下自动连接 `chromium` 容器），并支持在 Web 后台「数据源」页配置固定间隔、每日定点时间（`HH:MM`）、Cron 表达式、活跃时段与自定义 CSS 选择器网页源。
- **YouTube** 需要在 `.env` 设置 `TRENDRADAR_YOUTUBE_API_KEY`，确认 Google API 条款后批准；默认区域为 HK，可在来源配置中改为 TW/US/CN。
- **Mastodon** 默认实例为 `https://m.cmx.im`；需先审查该实例规则和隐私预期，再批准启用。
- 通用 RSS：`TRENDRADAR_RSS_FEEDS` 仍可用于额外 feed；不设置 `TRENDRADAR_RSS_AUTO_APPROVE=true` 时保持 `review_required`。
- GDELT 免费 Doc API 对共享 IP 可能返回 429；系统会显示 `rate_limited` 并退避，不影响其他来源。
- 国外来源（Hacker News、GitHub、GDELT、Wikipedia、YouTube 等）无法直连时，在 `.env` 设置 `TRENDRADAR_PROXY_URL`（如 `http://127.0.0.1:7890`）并重启 Worker；本地来源可通过 `TRENDRADAR_NO_PROXY` 绕过代理。
- 默认本地单用户模式不启用密钥。若通过局域网/公网访问，请在 `.env` 中设置 `TRENDRADAR_API_KEY` 和 `TRENDRADAR_ADMIN_KEY`，并在前面加 TLS 反向代理。

### 开发模式（前后端分离）

```bash
# 终端 1：API（自动读取根目录 .env，无 .env 时使用默认值）
make dev-api

# 终端 2：Worker
make dev-worker

# 终端 3：Vite（/api 代理到 :8080）
cd web && npm ci && npm run dev   # http://localhost:5173
```

### 可选：Docker Compose

仓库仍保留 Docker Compose（PostgreSQL + API + Worker + Nginx）。需要 Docker 时：

```bash
cp .env.example .env
# 填入 TRENDRADAR_API_KEY / TRENDRADAR_ADMIN_KEY
docker compose up --build -d
# Web: http://localhost:8081   API: http://localhost:8080
```

### 常用命令

```bash
make test             # Go 单元测试
make test-integration # 需要 TRENDRADAR_TEST_DATABASE_URL
make build            # 生成 bin/trendradar-api 与 bin/trendradar-worker
make web-build        # 前端类型检查与生产构建
make native-up / native-down / native-status / native-logs
```

## 配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `TRENDRADAR_DATABASE_URL` | `postgres://localhost:5432/trendradar?sslmode=disable` | PostgreSQL DSN |
| `TRENDRADAR_HTTP_ADDR` | `:8080` | API 监听地址 |
| `TRENDRADAR_WEB_DIR` | 空 | 设置后 API 直接托管该目录的 SPA（原生运行设为 `web/dist`） |
| `TRENDRADAR_API_KEY` | 空 | 设置后所有 `/api/v1` 读接口需要 `X-API-Key` |
| `TRENDRADAR_ADMIN_KEY` | 空 | 设置后管理写操作需要 `X-Admin-Key`；留空为本地单用户模式 |
| `TRENDRADAR_ALLOWED_ORIGIN` | `http://localhost:5173` | CORS 允许来源；原生 `.env.native` 为 `http://localhost:8080`，Docker 示例为 `http://localhost:8081` |
| `TRENDRADAR_RATE_LIMIT_PER_MIN` | `240` | 每 IP 每分钟请求上限（进程内） |
| `TRENDRADAR_WORKER_COUNT` | `2` | Worker 并发任务数 |
| `TRENDRADAR_SCHEDULER_TICK` | `15s` | 调度扫描间隔 |
| `TRENDRADAR_SOURCE_TIMEOUT` | `90s` | 单次 Connector Fetch 超时 |
| `TRENDRADAR_JOB_TIMEOUT` | `4m` | 单个任务总超时 |
| `TRENDRADAR_SNAPSHOT_INTERVAL` | `15m` | 热度快照周期 |
| `TRENDRADAR_REPORT_HOUR_UTC` | `8` | 每日报告生成小时（UTC） |
| `TRENDRADAR_RSS_FEEDS` | 空 | 逗号分隔 RSS/Atom URL |
| `TRENDRADAR_RSS_AUTO_APPROVE` | `false` | 显式确认 RSS 条款已审查并批准 |
| `TRENDRADAR_GITHUB_TOKEN` | 空 | 可选；匿名 Search API 配额很低 |
| `TRENDRADAR_GDELT_QUERY` | `(sourcelang:english OR sourcelang:chinese)` | GDELT 查询 |
| `TRENDRADAR_YOUTUBE_API_KEY` | 空 | YouTube Data API Key；只从环境读取，不写入数据库 |
| `TRENDRADAR_MASTODON_INSTANCE` | `https://m.cmx.im` | Mastodon 实例；来源配置可覆盖 |
| `TRENDRADAR_WEIBO_ACCESS_TOKEN` | 空 | 微博官方商业热搜 API 的 OAuth token；需对应权限 |
| `TRENDRADAR_ZHIHU_ACCESS_SECRET` | 空 | 知乎数据开放平台 Access Secret；热榜免费额度有限 |
| `TRENDRADAR_SOCIALTOAI_API_KEY` | 空 | SocialToAI 第三方热搜 API Key；按次计费，覆盖微博/知乎/抖音/小红书 |
| `TRENDRADAR_OLLAMA_URL` / `TRENDRADAR_OLLAMA_MODEL` | 空 / `qwen2.5:7b` | 可选本地模型 |
| `TRENDRADAR_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `TRENDRADAR_PROXY_URL` | 空 | Collector 出站 HTTP(S)/SOCKS 代理，如 `http://127.0.0.1:7890`；空时使用标准 `HTTP_PROXY` / `HTTPS_PROXY` |
| `TRENDRADAR_NO_PROXY` | `localhost,127.0.0.1,::1` | 代理绕过列表，逗号分隔 |

每个来源的采集间隔、授权状态、保留天数、RSS feed 列表和 GitHub 查询都存储在 `sources` 行中，可通过 `PATCH /api/v1/sources/{code}` 或 Web UI 修改。

## 数据源与授权

| 来源 | 接入方式 | 默认状态 | 备注 |
|---|---|---|---|
| Hacker News | 官方 Firebase API | approved / enabled | 仅标题、链接、分数和评论数；不存储全文 |
| GitHub | 官方 REST API | approved / enabled | 仅公开仓库元数据；要求署名 |
| GDELT | 官方 Doc API | approved / enabled | 仅标题、链接、语言、国家、时间；要求署名；遵守限流 |
| Wikipedia Pageviews | 官方 Wikimedia REST API | approved / enabled | 每日页面浏览量、标题和链接；聚合数据 CC0；要求描述性 User-Agent |
| YouTube Data API | 官方 Google API | **review_required / disabled** | 需要 API Key 和 Google 条款审查；只存视频元数据与公开计数 |
| Mastodon | 实例公开 API | **review_required / disabled** | 默认 `m.cmx.im`；逐实例审查；跳过 sensitive 内容 |
| 国内科技/创投 RSS | 发布方 feed | **review_required / disabled** | 36氪、IT之家、爱范儿、少数派、Solidot、InfoQ 中文、开源中国、钛媒体、极客公园、雷锋网 |
| 国内官方新闻 RSS | 发布方 feed | **review_required / disabled** | 人民网时政、新华网时政、中国新闻网 |
| 通用 RSS / Atom | 发布方 feed | **review_required / disabled** | 由 `TRENDRADAR_RSS_FEEDS` 配置；逐站审查条款、版权、频率和再利用权限 |
| 微博热搜 | 官方商业热搜 API | **review_required / disabled** | 需要 `TRENDRADAR_WEIBO_ACCESS_TOKEN` 及热搜权限；不抓取网页 AJAX 接口 |
| 知乎热榜 | 知乎数据开放平台 | **review_required / disabled** | 需要 `TRENDRADAR_ZHIHU_ACCESS_SECRET`；官方免费热榜额度有限 |
| 抖音热榜 | 官方开放平台 | **restricted / disabled** | 需审核通过的应用和热榜数据权限；未配置凭证 |
| 小红书热榜 | 授权数据服务 | **restricted / disabled** | 无官方公开热榜 API；仅接受有明确授权的数据服务 |
| 百度热搜 | 公开 board（`public_web`） | **review_required / disabled** | 无需 API key；非正式公开 API，需操作者确认 Baidu 条款后启用；不绕过反爬 |
| 微博/知乎/抖音/小红书（SocialToAI） | 第三方付费 API | **review_required / disabled** | 需要 `TRENDRADAR_SOCIALTOAI_API_KEY`；按次计费；需确认供应商授权和平台条款 |

微博和知乎已实现官方 API Connector，但必须由操作者提供 token/secret 并确认权限后启用。抖音、小红书登记为 `restricted`：Connector 会明确返回 `auth_required`，**不会**使用网页接口、签名逆向、Cookie 重放或反爬绕过。百度热搜使用公开 board 的 `public_web` Connector，无需 API key，但仍需操作者确认条款后启用，且不绕过反爬。

无法取得官方 key 时，可选用第三方付费数据服务。仓库已内置 **SocialToAI** Connector，覆盖微博、知乎、抖音、小红书（`weibo_socialtoai` / `zhihu_socialtoai` / `douyin_socialtoai` / `xiaohongshu_socialtoai`）；配置 `TRENDRADAR_SOCIALTOAI_API_KEY` 后启用。第三方服务同样需要 API key 和费用，且必须确认供应商有权转售/再分发对应平台数据。

| 第三方服务 | 覆盖 | 计费参考 | 说明 |
|---|---|---|---|
| SocialToAI（已集成） | 微博、知乎、抖音、小红书等 | 微博/知乎/抖音约 2 credits/次，小红书约 12 credits/次；注册赠 100 credits | 统一 `POST /v1/trending`；按次计费，失败免费 |
| DataXAPI | 知乎热榜 | 约 $0.002/次 | 单平台低成本，需单独接入 |
| TikHub | 抖音等 | 约 $0.001/请求起 | 抖音热榜成本较低，需单独接入 |
| WellByte / 数井 | 小红书热搜等 | 30 credits/次（1 credit=$0.001 起） | 小红书数据接口较多 |
| 极速数据 / 天行数据 | 微博、百度、抖音等 | 免费额度有限，套餐付费 | 聚合热搜 API，需核实数据来源与授权 |
| Apify | 知乎等 | 按结果/按次计费 | 海外平台，适合临时采集 |

价格和覆盖会变化，接入前以服务商当前文档为准；这些服务的授权和平台条款需要操作者自行确认。

授权流程：

1. 阅读来源条款并确认 `automated_access_allowed`、`storage_allowed`、`commercial_use_allowed`、`redistribution_allowed`。
2. 未知值保持 `null`，不默认为允许。
3. 通过 `PATCH /api/v1/sources/{code}` 记录授权、审查人备注和时间；启用要求 `authorization_status=approved` 且自动访问/持久化均为 true。
4. 未批准来源不会进入采集队列；停用来源不影响其他来源。
5. 商业上线前逐来源确认商业使用、持久化、展示、导出、API 再分发和删除要求。

**数据删除流程**：先在 Web UI 或 API 停用来源，再执行经审计的 SQL（先备份）：

```sql
BEGIN;
INSERT INTO audit_logs(actor, action, target_type, target_id, reason)
VALUES ('operator', 'source.data.delete', 'source', 'rss', 'publisher deletion request');
DELETE FROM source_items WHERE source_id = (SELECT id FROM sources WHERE code = 'rss');
COMMIT;
```

删除 `source_items` 会级联删除 `event_items` 和 `item_metrics`；事件本体和已有推断会保留，建议随后用 `GET /api/v1/events` 检查受影响事件并在 UI 中归档/拆分。商业部署前应把该流程固化为带审批的运维脚本。

## API 示例

```bash
curl 'http://localhost:8080/api/v1/events?sort=hot&limit=20'
curl 'http://localhost:8080/api/v1/events/{event_id}'
curl 'http://localhost:8080/api/v1/events/{event_id}/timeline'
curl 'http://localhost:8080/api/v1/trends'
curl 'http://localhost:8080/api/v1/opportunities?min_score=0.5'
curl 'http://localhost:8080/api/v1/sources'

# 管理操作（需 TRENDRADAR_ADMIN_KEY）
curl -X PATCH 'http://localhost:8080/api/v1/sources/rss' \
  -H 'X-Admin-Key: <key>' -H 'Content-Type: application/json' \
  -d '{"authorization_status":"approved","enabled":true,
       "automated_access_allowed":true,"storage_allowed":true,
       "reviewer_notes":"已逐站审查","reason":"initial review"}'

curl -X POST 'http://localhost:8080/api/v1/events/{event_id}/merge-review' \
  -H 'X-Admin-Key: <key>' -H 'Content-Type: application/json' \
  -d '{"target_event_id":"<uuid>","reason":"duplicate"}'

curl -X POST 'http://localhost:8080/api/v1/events/{event_id}/split-review' \
  -H 'X-Admin-Key: <key>' -H 'Content-Type: application/json' \
  -d '{"item_ids":["<uuid>"],"new_title":"拆分后标题","reason":"different event"}'

# 报告：daily / weekly / industry / opportunity
curl -X POST 'http://localhost:8080/api/v1/reports/generate' \
  -H 'X-Admin-Key: <key>' -H 'Content-Type: application/json' \
  -d '{"report_type":"industry","topic":"人工智能"}'
```

统一错误结构为 `{"code":"...","message":"...","request_id":"..."}`；分页使用 `limit` + `cursor`；时间为 ISO 8601 UTC。

## 测试与验收

```bash
go test ./...
TRENDRADAR_TEST_DATABASE_URL='postgres://localhost:5432/trendradar_test?sslmode=disable' \
  go test ./internal/integration -v
cd web && npm run build
```

自动化覆盖包括：

- URL 规范化、指纹、语言、实体、授权存储边界。
- Connector 解析、条件 GET、429/限流分类、健康检查（httptest）。
- 聚类同事件自动关联、地点冲突硬负向、灰区阈值。
- 增长/加速度/异常、数据不足、采集失败不产生下降。
- 情感 unknown/mixed、小样本保护；机会必须有需求信号 + 证据；报告事实必须有引用。
- 真实 PostgreSQL 集成：迁移、Runner 幂等与授权、聚类、合并/拆分/审核审计、游标分页、API 鉴权、报告 upsert、原生静态托管与 SPA 回退、一条内容唯一事件关联。

逐项对照见 [`docs/08-验收测试清单.md`](docs/08-验收测试清单.md) 与 [`docs/09-实现说明.md`](docs/09-实现说明.md)。连续运行 7 天、真实来源授权审查和备份恢复演练属于部署后的运行验收，脚本已提供但需要在实际环境中执行。

## 运维

### 备份与恢复

原生模式：

```bash
set -a; [ -f ./.env ] && . ./.env; set +a
mkdir -p backups
pg_dump "${TRENDRADAR_DATABASE_URL:-postgres://localhost:5432/trendradar?sslmode=disable}" --format=plain --no-owner > backups/trendradar.sql
./scripts/native-down.sh
psql "${TRENDRADAR_DATABASE_URL:-postgres://localhost:5432/trendradar?sslmode=disable}" -v ON_ERROR_STOP=1 < backups/trendradar.sql
./scripts/native-up.sh --no-build
```

Docker 模式：

```bash
docker compose exec -T db pg_dump -U trendradar -d trendradar --format=plain --no-owner > backups/trendradar.sql
docker compose stop api worker
docker compose exec -T db psql -U trendradar -d trendradar -v ON_ERROR_STOP=1 < backups/trendradar.sql
docker compose start api worker
```

建议每日备份并把文件同步到另一块磁盘；每季度做一次恢复演练。

### 健康与日志

- `GET /healthz`：数据库连通性。
- `GET /api/v1/sources`：授权状态、最近成功时间、连续失败、24h 成功率、中位延迟。
- `source_runs`：每次采集的 fetched/inserted/updated/error、耗时、错误分类。
- 结构化 JSON 日志输出到 stdout；密钥不会进入日志。
- 采集失败、配额耗尽和解析错误会记录为 `rate_limited` / `auth_required` / `parser_error` / `delayed`。

### 保留策略

- 每个来源可设置 `retention_days`；Worker 每日清理超过期限且**未关联事件**的来源条目，关联条目的元数据保留以维持证据可追溯性。
- `item_metrics` 保留 180 天，`source_runs` 保留 90 天，已完成任务保留 30 天。
- 备份中包含审计日志与事件版本。

## 安全

- 公网部署必须设置 `TRENDRADAR_API_KEY` 与 `TRENDRADAR_ADMIN_KEY`，并在反向代理层启用 TLS。
- Web UI 的密钥只保存在浏览器 localStorage；Nginx 提供 CSP、X-Frame-Options、nosniff 等响应头。
- API Key 使用常量时间比较；管理写操作写入 `audit_logs`。
- 不保存第三方登录 Cookie、验证码或敏感个人信息；不绕过登录/付费墙/访问控制。
- 默认不代理下载第三方正文；前端链接直接指向原始来源。
- 日志与容器配置不包含密钥；`docker compose` 中密钥来自 `.env`。

## 目录结构

```text
cmd/api            API 入口（可选托管前端静态文件）
cmd/worker         调度与采集 Worker
internal/...       后端模块（见上表）
web/               React + TypeScript + ECharts
scripts/           native-up/down/status/logs 原生进程脚本
docs/              PRD、技术设计、架构、计划、数据源、SQL/OpenAPI 草案、验收清单
.env.example       统一环境配置模板（原生运行与 Docker 通用，可选）
Dockerfile         API/Worker 镜像
docker-compose.yml 数据库 + Chromium + API + Worker + Web
```

## 已知限制

- 聚类是启发式初版；公式和阈值必须用人工标注配对集校准（设计文档已要求）。灰区默认不合并。
- 语义 embedding 尚未启用；pgvector 表已预留。跨语言聚类目前依赖实体/关键词/时间/动作与标题相似度。
- 情感分析以词表和本地模型为主，不代表公众态度；小样本强制输出 `unknown`。
- 机会提取是确定性启发式，未做市场规模验证；所有机会均为假设。研究预印本/DOI 类内容不作为需求证据，避免把论文摘要误判为商业机会。
- Web 界面没有多用户/细粒度权限；单用户访问密钥模式。
- 前端单页包约 800KB（ECharts 占主要部分），可按需代码分割。
- 原生模式已在本机 PostgreSQL 18 + pgvector 0.8.7 上运行验证；Docker Compose 配置已提供并通过 YAML 解析，但当前主机无可用 Docker 二进制，未实际启动验证。
- 原生模式由 `scripts/native-up.sh` 管理：API 与 Worker 是后台进程，PID/日志在 `.run/`；停止请执行 `scripts/native-down.sh`。

## 设计文档

- [`docs/01-PRD.md`](docs/01-PRD.md)
- [`docs/02-技术设计.md`](docs/02-技术设计.md)
- [`docs/03-系统架构与架构图.md`](docs/03-系统架构与架构图.md)
- [`docs/04-开发计划.md`](docs/04-开发计划.md)
- [`docs/05-数据源设计.md`](docs/05-数据源设计.md)
- [`docs/06-数据库设计.sql`](docs/06-数据库设计.sql)
- [`docs/07-API草案.yaml`](docs/07-API草案.yaml)
- [`docs/08-验收测试清单.md`](docs/08-验收测试清单.md)
- [`docs/09-实现说明.md`](docs/09-实现说明.md)
