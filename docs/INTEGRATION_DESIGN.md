# TeamForge 集成与重构设计文档

> 目标：基于 TeamForge（`github.com/limideck/teamforge`）副本二次开发，吸收 Huginn（`github.com/scrypster/huginn`）的代码智能亮点，构建一个**团队 AI 协作平台**。
>
> 工作目录：`/Users/leven/space/book/huginn/teamforge`（TeamForge 的副本）
> 阶段策略：**先集成（打通能力），后重构（理顺架构）**

---

## 0. 背景与现状核实

### 0.1 TeamForge 已经具备的能力（无需从 Huginn 搬）

经源码核实，TeamForge 已自带以下模块，直接复用：

| 能力                      | 位置                                                   | 说明                                                    |
| ------------------------- | ------------------------------------------------------ | ------------------------------------------------------- |
| 多 Agent delegate         | `internal/agent/delegate/`                             | preset 委托 + `hostfs` 文件系统隔离，已有 delegate 能力 |
| Embedding 索引 + 向量存储 | `internal/embedding/`                                  | `Indexer` + pgvector `vector(1536)`，已有向量基础设施   |
| BM25 排序                 | `internal/searchrank/`                                 | 纯内存 BM25-style ranker（无向量、无持久化）            |
| 6 路频道接入              | `plugins/channels/{telegram,qq,feishu,weixin,webhook}` | 直接复用                                                |
| per-user-per-agent 记忆   | `internal/memory/` + `ctx_agent_memory` 表             | 复合主键，含审计/快照                                   |
| 持久化调度                | `internal/scheduler/` (River + cron)                   | 跨重启安全                                              |
| 信任边界                  | `internal/authz/`                                      | 工具执行 mint 可信身份，`CurrentSpeaker` 仅个性化       |
| 插件契约                  | `pkg/plugins`                                          | Plugin/Host/Catalog，编译期自注册                       |

### 0.2 Huginn 真正要吸的亮点（TeamForge 缺的）

TeamForge 有 embedding 管道但**没有仓库级代码理解**。Huginn 的独家价值：

| 亮点                        | Huginn 位置                                     | 移植价值                           |
| --------------------------- | ----------------------------------------------- | ---------------------------------- |
| **BM25 + HNSW 混合检索**    | `internal/search/` (`HybridSearcher`, RRF 融合) | TeamForge 只有纯 BM25，无向量近似检索 |
| **代码符号索引 + 影响分析** | `symbol.Registry`、符号边图（存 Pebble）        | TeamForge 完全无"改文件前看依赖"能力  |
| **文件级 chunk 切分**       | `search.ChunkFile`                              | 代码检索粒度更细                   |

> 移植成本核实：`internal/search/` 仅依赖标准库 + 自身 `hnsw` 子包（零业务耦合）；`Embedder` 是独立接口（`Embed(ctx, text) ([]float32, error)`）。可干净抽成模块，把 Ollama embedder 换成对接 TeamForge 的 `embedding.Embedder`。

### 0.3 结论

**不要重复造 TeamForge 已有的 delegate / embedding / channel**。真正要吸的是 Huginn 的**代码智能引擎**（混合检索 + 符号图），并把它接到 TeamForge 已有的 pgvector 存储与 agent 运行时上。

---

## 1. 总体架构

```
teamforge/  (TeamForge 副本基座)
├── pkg/plugins, pkg/providers, pkg/channel   # 照搬 TeamForge，不动
├── internal/
│   ├── agent/                                # TeamForge 现有，集成时不动
│   │   └── delegate/                         # 已有 delegate，重构期增强
│   ├── embedding/                            # TeamForge 现有 pgvector 管道，集成时扩展
│   ├── codeintel/        ← 新增（移植 Huginn search + symbol）
│   │   ├── hybrid.go      (BM25 + HNSW, RRF)
│   │   ├── bm25.go
│   │   ├── hnsw/          (向量近似检索)
│   │   ├── symbol/        (符号抽取 + 边图 + 影响分析)
│   │   └── embedder.go    (适配 TeamForge embedding.Embedder 接口)
│   ├── memory/, authz/, scheduler/, channel/ # TeamForge 现有
│   └── server/            # 集成期新增 codeintel 的 REST/WS 端点
├── plugins/channels/      # 照搬 TeamForge
└── web/                   # TeamForge 现有 React，集成期加 codeintel 视图
```

**核心集成思路**：Huginn 的 `codeintel` 作为独立内部包落地，复用 TeamForge 已有的两样东西——

1. **向量存储**：HNSW 的向量 + BM25 的倒排，统一落到 TeamForge `internal/embedding` 的 pgvector 表（替代 Huginn 用 Pebble 存符号边的做法）。
2. **Embedder**：实现 `codeintel.Embedder` 接口对接 TeamForge 的 `embedding.Embedder`（`internal/embedding/indexer.go:24`），使 Ollama/OpenAI embeddings 直接复用。

---

## 2. 阶段一：集成（打通能力，最小侵入）

目标：**不重构 TeamForge 主干，把 Huginn 代码智能作为一个可插拔子系统接进去，端到端跑通**。

### 2.1 移植 `codeintel` 包（独立、零耦合）

- 从 Huginn `internal/search/` 抽取：
  - `hybrid.go` → `internal/codeintel/hybrid.go`（`HybridSearcher`，保留 RRF 融合）
  - `bm25.go` → `internal/codeintel/bm25.go`
  - `hnsw/` → `internal/codeintel/hnsw/`
  - `ChunkFile` 等工具函数
- 定义接口，解耦 Huginn 的 Ollama 依赖：
  ```go
  package codeintel
  type Embedder interface {
      Embed(ctx context.Context, text string) ([]float32, error)
  }
  ```
  - 提供 `TeamForgeEmbedder` 适配器，包装 `embedding.Embedder`（`internal/embedding`）。
- 新增 `internal/codeintel/symbol/`：移植 Huginn 的符号抽取（`go/parser` 提取函数/类型/调用边），边图存 PostgreSQL（新增 `code_symbol` / `code_edge` 表，替代 Pebble）。

### 2.2 索引管线（接 TeamForge embedding 队列）

- 新增 `internal/codeintel/indexer.go`：
  - 监听仓库路径（集成期从 agent 的 `Workspace` 触发；重构期接 git hook / 文件监听）。
  - chunk → BM25 索引 + 调 `TeamForgeEmbedder` 产向量 → 写 pgvector。
  - 符号抽取 → 写 `code_symbol` / `code_edge`。
- 复用 TeamForge `internal/embedding/river.go` 的 River 队列做后台异步索引（跨重启安全，与 TeamForge 调度一致）。

### 2.3 暴露给 Agent 的工具

- 新增 codeintel 工具（注册进 TeamForge `pkg/tools` 注册表）：
  - `code_search`：混合检索（BM25 + HNSW RRF），返回相关 chunk + 文件路径。
  - `impact_analysis`：给定文件路径，返回符号边图中依赖它的上下游（移植 Huginn 影响分析）。
  - `symbol_lookup`：按符号名查定义与引用。
- 这些工具作为普通 plugin 工具接入（仿 `plugins/tools/webfetch` 的注册方式），**不改动 agent 运行时**。

### 2.4 端点与前端（最小）

- `internal/server/` 新增：`POST /api/codeintel/index`（触发索引）、`GET /api/codeintel/search`、`GET /api/codeintel/impact?path=`。
- `web/` 在 Agent 配置页加 "Code Intelligence" 开关；Chat 视图展示 code_search 引用来源。

### 2.5 集成期验收标准

- [ ] `teamforged server` 启动，不破坏现有频道/记忆/调度。
- [ ] 对某个 agent Workspace 触发索引，pgvector 与 `code_symbol` 表有数据。
- [ ] Agent 调用 `code_search` 能返回相关代码；`impact_analysis` 能返回依赖关系。
- [ ] 现有 Telegram/飞书/微信频道功能回归正常。

---

## 3. 阶段二：重构（理顺架构）

目标：**在集成跑通后，把 Huginn 亮点深化为平台级能力，消除"临时拼接"痕迹**。

### 3.1 检索统一

- 将 TeamForge `internal/searchrank`（纯 BM25）与 `codeintel/hybrid`（BM25+HNSW）统一为一个检索抽象 `Retriever` 接口，按场景（代码 vs 知识 vs 记忆）路由。
- 向量维度对齐：`codeintel` 复用 TeamForge 的 `StorageDim = 1536` 约定（`internal/embedding/storage.go`），统一 pgvector 列。

### 3.2 Delegate 增强（吸 Huginn threadmgr 思想）

- Huginn `threadmgr` 的 **DAG 依赖 + 文件租约** 是解决并发写冲突的精华。TeamForge `delegate` 已有 hostfs 隔离，重构期加入：
  - 文件租约（`leases.go` 思想）：多 delegate 并发写同一文件时串行化。
  - DAG 任务依赖：让一个 agent 的输出作为另一个的输入。
- 实现为 `delegate` 包的增强，不另起系统。

### 3.3 记忆系统外部化（可选，吸 Huginn MuninnDB 思想）

- 核心记忆仍用 TeamForge 内建 per-user-per-agent（团队合规需要）。
- 重构期把 Huginn 的"跨项目知识沉淀"做成**可选外部记忆插件** `plugins/memory/`，通过 MCP 协议对接 MuninnDB 式服务，满足跨团队知识共享。
- 以 plugin 形式接入，保持 TeamForge `pkg/plugins` 契约纯净。

### 3.4 符号图产品化

- 影响分析从"工具"升级为平台能力：在 Web UI 提供文件依赖图可视化（基于 `code_symbol` / `code_edge`）。
- 增量索引：从全量扫描改为 git diff 驱动（接 TeamForge `internal/vault` 或 git 监听）。

### 3.5 重构期验收标准

- [ ] 检索抽象统一，代码/知识/记忆三类检索共用一个 `Retriever` 路由。
- [ ] 多 delegate 并发写文件不冲突（文件租约生效）。
- [ ] 可选外部记忆插件可独立启用/禁用。
- [ ] 代码依赖图在 Web UI 可视化，增量索引正常。

---

## 4. 关键技术决策（待确认）

| #  | 决策点          | 推荐                                                   | 备选                                |
| -- | --------------- | ------------------------------------------------------ | ----------------------------------- |
| D1 | 向量存储        | 复用 TeamForge pgvector                                   | 另建独立向量库                      |
| D2 | Embedder 来源   | 复用 TeamForge `embedding.Embedder`（Ollama/OpenAI 可配） | 直接接 Huginn Ollama embedder       |
| D3 | 符号边图存储    | 新增 pg 表 `code_symbol`/`code_edge`                   | 复用 Pebble（偏离 TeamForge 存储哲学） |
| D4 | 集成期前端      | 最小开关 + 工具结果展示                                | 完整可视化（留到重构期）            |
| D5 | 重构期 delegate | 增强 TeamForge `delegate` 包                              | 整体替换为 Huginn threadmgr         |

---

## 5. 风险与缓解

- **R1 Huginn search 包与 TeamForge 命名/类型冲突**：移植时统一放入 `internal/codeintel/` 命名空间，不污染顶层。
- **R2 pgvector 维度不匹配**：TeamForge 固定 `1536`，Huginn HNSW 维度由 embedder 决定；通过 `ToStorageVector` 对齐（零填充/padding，TeamForge 已有该逻辑）。
- **R3 索引性能**：大仓库全量 chunk + embed 成本高；用 River 队列异步 + 增量（重构期 git diff）缓解。
- **R4 不破坏现有功能**：集成期所有 codeintel 代码走独立包 + plugin 注册，主干（agent/channel/memory）零改动，可随时回退。

---

## 6. 实施步骤（建议执行顺序）

1. **Step 1** ✅ **已完成**（2026-07-18）：在 `teamforge` 建 `internal/codeintel/`，移植 Huginn `search` 包（BM25+HNSW+ChunkFile+Hybrid RRF），定义 `Embedder` 接口（解耦 Ollama），保留 `OllamaEmbedder` 作为可选实现。
   - 文件：`internal/codeintel/{searcher,health,bm25,chunker,hybrid,ollama_embedder}.go` + `hnsw/index.go`
   - 验证：`go test ./internal/codeintel/...` 全部通过；`go vet` 干净。
   - 注意：`codeintel` 包零业务耦合，未触碰 TeamForge 主干（`pkg/agent`、`internal/agent` 等均未改动）。
   - 已知：克隆后首次 `go build ./...` 会因 TeamForge 的 spec-first 工作流（需先生成 `api/server`、`api/types`）报错，与本次移植无关，后续用 `mise run build` 或执行 codegen 即可。
2. **Step 2** ✅ **已完成**（2026-07-18）：打通"Huginn 引擎 × TeamForge embedding"的桥接，目录级代码索引可跑通。
   - `internal/codeintel/stella_embedder.go`：`TeamForgeEmbedder` 适配器，包装 `*embedding.Service`（TeamForge 的 provider chain：API+local 回退、privacy 门控），实现 `codeintel.Embedder` 接口。这正是"吸 Huginn 亮点 + 接 TeamForge 能力"的关键桥。
   - `internal/codeintel/indexer.go`：`Indexer` 递归遍历目录（跳过 `.git`/`node_modules`/`vendor`）、`ChunkFile` 切分、构造并维护内存 `HybridSearcher`，提供 `IndexDir`/`Search`/`Health`。
   - 验证：`go test ./internal/codeintel/...` 全绿（含 IndexDir+搜索、BM25-only、跳过 VCS 目录三场景）。
   - **范围裁定（重要）**：集成期刻意**不碰数据库 schema**。Huginn 的 HNSW 是内存索引，符号边图也先用内存版；"向量持久化到 pgvector" 和 "新增 `code_symbol`/`code_edge` 表做影响分析" 推迟到**重构期**（见第 3 节），以保持集成期对 TeamForge 主干零侵入。
3. **Step 3** ✅ **已完成**（2026-07-18）：把代码智能注册成 agent 可调用工具，接进 TeamForge 的 plugin 机制。
   - `internal/codeintel/tools.go`：`Tools` 聚合 `code_index` + `code_search` 两个工具（共享同一 `*Indexer` 实例）。`code_index` 建/重建内存索引，`code_search` 跑混合检索返回 JSON 命中（path + start_line + content）。
   - `plugins/tools/codeintel/codeintel.go`：仿 `plugins/tools/webfetch` 的 `init()` + `pkgplugins.Register` 范式注册为 `tool/codeintel` plugin，共享包级 `*Indexer` 单例，embedder 默认 Ollama（`STELLA_CODEINTEL_OLLAMA_URL` / `STELLA_CODEINTEL_OLLAMA_MODEL` 可配）。
   - `cmd/stellad/plugins_imports.go`：加空白 import 触发自注册。
   - 验证：`go test ./plugins/tools/codeintel/... ./internal/codeintel/...` 全绿。用 fake `pkgplugins.Host` 触发 plugin 的 `Register`，断言能 Build 出 `code_index`/`code_search`，并端到端验证 index→search 命中 `auth.go`。
   - **范围裁定**：集成期未实现 `code_impact`（符号影响分析）与 `symbol_lookup`——它们依赖符号图（Huginn `symbol.Registry`），留到重构期 DB 化时一并做。当前两个工具已能让 agent "索引仓库 + 混合检索"，达成阶段一核心价值。
4. **Step 4** ✅ **已完成**（2026-07-18）：加 server 端点 + 共享索引器，阶段一端到端打通。
   - `internal/codeintel/indexer.go`：新增包级共享单例 `codeintel.Default()`（Ollama embedder，环境变量可配）+ `SetDefault()` 注入点，使 **agent 工具与 HTTP server 共享同一索引实例**。
   - `internal/server/codeintel.go`：`CodeIntelIndex`（POST /api/codeintel/index）+ `CodeIntelSearch`（GET /api/codeintel/search）两个 handler，复用 `writeData`/`writeError`/`decodeJSON`。
   - `internal/server/server.go`：`Server` 加 `codeintel` 字段 + `Deps.CodeIntel` 注入点。
   - `internal/server/routes.go`：在 `apiserver.HandlerFromMux` **之前**注册两个路由（集成期手写，重构期迁移到 spec-first API）。
   - `cmd/stellad/gateway.go`：组合根注入 `codeintel.Default()`。
   - 验证：`go build ./...` 全绿（含 cmd/stellad）；HTTP handler 单测（index→search 命中、缺参 400、禁用 503）全过。
   - **关键里程碑**：阶段一完成。TeamForge 现在自带 **Huginn 的混合检索引擎**——agent 可通过 `code_index`/`code_search` 工具使用，运维可通过 REST API 触发/查询，二者共享同一内存索引。

---

## 阶段一完成总结

| Step | 内容                                                                            | 状态 |
| ---- | ------------------------------------------------------------------------------- | ---- |
| 1    | 移植 Huginn `search` 包为 `internal/codeintel/`（BM25+HNSW+Chunker+Hybrid RRF） | ✅   |
| 2    | `TeamForgeEmbedder` 适配器 + `Indexer` 目录索引                                    | ✅   |
| 3    | `code_index`/`code_search` 工具注册为 plugin（共享 `codeintel.Default()`）      | ✅   |
| 4    | REST 端点 + 共享索引器注入 + 全项目编译通过                                     | ✅   |

**已具备能力**：团队在 TeamForge 上对任一本地仓库执行 `code_index` 后，所有 agent（及 REST API）即可用混合检索（BM25 关键词 + 向量语义）定位代码。

**阶段一刻意的边界**（留待重构期）：

- 索引在内存，进程重启即丢（无 pgvector 持久化）
- 无符号图 / 影响分析（无 `code_symbol`/`code_edge`）
- 无 DAG 委托 / 文件租约增强
- HTTP 端点手写、非 spec-first
- embedder 默认 Ollama，未接 TeamForge `embedding.Service`

---

5. **Step 5+**：进入阶段二重构（检索统一为 `Retriever` 接口、向量持久化 pgvector、符号图 `code_symbol`/`code_edge` 表 + 影响分析 `code_impact`、delegate 增强 DAG+租约、外部记忆插件、依赖图可视化、HTTP 端点迁移 spec-first）。

---

## 7. 待你确认的点

- [ ] 方向：以 TeamForge 为基座、只吸 Huginn 代码智能（而非多 agent），是否认可？
- [ ] D1–D5 五个决策是否同意推荐项？
- [ ] 是否先从 Step 1（移植 search 包 + 单测）开始动手？
