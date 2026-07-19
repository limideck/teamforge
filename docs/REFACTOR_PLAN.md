# TeamForge 重构计划（阶段二）

> 接《INTEGRATION_DESIGN.md》阶段一。阶段一已把 Huginn 的混合检索引擎（BM25+HNSW）作为独立 `internal/codeintel/` 包接入 TeamForge，agent 工具 + REST API 共享内存索引，全项目编译通过。
>
> 阶段二目标：**把"集成期临时拼接"升级为"平台级能力"**——持久化、产品化、架构统一。所有改动遵循 TeamForge 的工程规范（`web/content/docs/development/rules/`）：spec-first API、sqlc 查询、goose 迁移、AGENTS.md 约定。

---

## 0. 阶段一的技术债（重构要还的）

| #  | 债                                                    | 影响                                |
| -- | ----------------------------------------------------- | ----------------------------------- |
| T1 | 索引在内存，进程重启即丢                              | 每次重启需重新 `code_index`         |
| T2 | HNSW 自管内存向量，未用 TeamForge 的 pgvector            | 与平台存储哲学冲突，无法跨实例/扩展 |
| T3 | 无符号图 / 影响分析                                   | agent 改文件前看不到依赖            |
| T4 | embedder 默认 Ollama，未接 TeamForge `embedding.Service` | 配置割裂，无法复用平台 API key/回退 |
| T5 | HTTP 端点手写，非 spec-first                          | 违反 api/CLAUDE.md 规范             |
| T6 | 无 DAG 委托 / 文件租约                                | 多 agent 并发改同一仓库有风险       |
| T7 | `code_search` 仅返回文本 chunk，无引用溯源/可视化     | 用户体验弱                          |

---

## 1. 重构原则（约束）

1. **存储统一走 PostgreSQL + pgvector**：TeamForge 已有 `vector(1536)` 表范式（`ctx_message_embedding` 等），代码智能向量复用同一模式，不引入第二套向量存储。
2. **embedder 复用 `embedding.Service`**：通过阶段一已写的 `TeamForgeEmbedder` 适配器，让 codeintel 直接吃 TeamForge 的 provider chain（API+local 回退、privacy 门控、配置热更新）。Ollama 仅作降级 fallback。
3. **检索抽象统一**：把"代码检索 / 知识检索 / 记忆检索"收敛到一个 `Retriever` 接口，按场景路由。阶段一 HNSW 内存索引降级为"热缓存层"，pgvector 为权威存储。
4. **所有 API 走 spec-first**：新端点先在 `api/spec/domain/codeintel/` 写 paths+schemas，再 `mise run generate:api`，最后实现生成的 `ServerInterface` 方法，删除 `routes.go` 里的手写块。
5. **迁移用 goose**：新增表走 `internal/db/migrations/` 的 goose 流程（见 `rules/goose.md`）。
6. **符号图产品化**：影响分析从"工具"升级为带 Web 可视化的平台能力。

---

## 2. 重构步骤（建议顺序，每步可独立验收）

### R1 — 持久化代码索引到 pgvector（还 T1/T2/T4）✅ **已完成**（2026-07-18，issue #750）

**目标**：索引落库，重启不丢，embedder 接 TeamForge。

- ✅ goose 迁移 `20260718111419_add_codeintel_pgvector.sql`：`code_repo` / `code_chunk` / `code_chunk_embedding`（`vector(1536)` + HNSW `vector_cosine_ops`，对齐 `ctx_message_embedding` 范式）
- ✅ sqlc `code_chunk.sql`：`UpsertCodeRepo` / `GetCodeRepoByPath` / `UpdateCodeRepoStats` / `DeleteCodeChunksByRepo` / `InsertCodeChunk` / `UpsertCodeChunkEmbedding` / `SearchCodeChunkEmbeddings` / `ListCodeChunksWithEmbedding` / `CountCodeChunksByRepo`
- ✅ `internal/codeintel/store.go`：`VectorStore` 接口 + `pgStore`（pgvector 实现，用 `embedding.ToStorageVector(v, true)` 对齐 1536）
- ✅ `Indexer` 增强：`NewIndexerWithStore(embedder, store, model)`；`IndexDir` 写 pgvector（best-effort，失败仅 warn）；`LoadRoot` 从 store 重建内存 HNSW（免重 embed）；`HybridSearcher.IndexFromStore` 新方法
- ✅ `TeamForgeEmbedder` 缓存 `Model()`（space key，作 store 的 model 列）；`Embedder` 接口加 `Model()`；`OllamaEmbedder` 补实现
- ✅ 组合根 `cmd/stellad/gateway.go`：`newCodeIntelIndexer(db, embeddingSvc)` 注入 `TeamForgeEmbedder` + `NewPGStore(db)` 替换 `codeintel.Default()`
- ✅ `Chunk` 加 `EndLine`；`chunker.go` 两路径填 EndLine
- ✅ 合规：`envReadAllowlist` 加 `indexer.go` 的 Ollama env 读（带注释）；gofumpt/dprint 格式化；`golangci-lint` 0 issues（含修 Huginn 移植代码的预存 gocritic/errcheck）
- ✅ 测试：`store_pg_test.go` 验证写入 + 重启恢复（dbtest 嵌入式 PG）；`codeintel`/`server`/`config`/`cmd` 包全绿
- **已知**：`internal/agent` 集成测试因 moonshot API 配额 429 失败（预存环境问题，与 R1 无关）

**R1 后状态**：代码索引持久化到 PostgreSQL；embedder 默认走 TeamForge `embedding.Service`（API/local 回退、配置热更新），Ollama 仅 `Default()` 单例的 fallback；进程重启后 `LoadRoot` 可从 pgvector 恢复内存索引，无需全量重 embed。内存 HNSW 仍作热查询缓存。

### R2 — 统一检索抽象（还 T2 架构债，铺垫 R3/R4）✅ **已完成**（2026-07-19）

**目标**：收敛代码/知识/记忆三类检索。

- 新增 `internal/retriever` 包，定义统一 `Retriever` 接口：`Kind()` / `Index(ctx, corpus)` / `Search(ctx, query, n) ([]Hit, error)`，以及统一命中结构 `Hit`（含 `Kind`/`ID`/`Title`/`Content`/`Score`/`Raw` 等）
- 三个 adapter 全接：
  - `CodeRetriever` 包 `codeintel.HybridSearcher`（真实 `Index`；`codeintel.Indexer` 新增 `Searcher()` 访问器）
  - `RecallyRetriever` 包 `recally.Service`（索引随写入自动维护，`Index` 为 no-op；userID 从 `authz.FromContext` 解析）
  - `MemoryRetriever` 包 `memory.Searcher`（索引随 append 自动维护；`Session` 从 `authz.FromContext` 解析）
- `MultiRetriever` 联邦检索器：fan-out 到三路并合并，单路失败不影响其余
- `cmd/stellad/gateway.go` 装配 `s.retriever = retriever.NewMultiRetriever(...)`，user/session 作用域由请求 ctx 解析
- 验收：`internal/retriever` 单测覆盖 `CodeRetriever` 真实检索 + `MultiRetriever` 合并/部分失败；`go build ./...` + 关键包测试全绿
- **注**：R2 仅交付抽象与装配，联邦检索尚未在 agent 工具层消费（消费点留待 R5 delegate 或独立检索工具）

### R3 — 符号图 + 影响分析（还 T3，Huginn 独家亮点）✅ **已完成**（2026-07-19）

**目标**：agent 改文件前能看到依赖。

- 新增 `internal/codeintel/symbol/`：纯 `go/ast` 抽取（无新依赖）
  - `ExtractFile` 抽 `Symbol{Kind/Name/Receiver/Signature/Path/DefLine}` + `Edge{Caller,Callee,CalleeName,Line}`（调用边解析到同文件符号 ID，未解析的外部调用保留 `CalleeName`）
  - `Graph` 内存符号图 + `ImpactSymbol`/`ImpactFile`（正向/反向 BFS，深度上限 12）
- 持久化：新增迁移 `20260719000000_add_codeintel_symbol_graph.sql`（`code_symbol` + `code_edge` 表，repo 作用域、replace-on-reindex）+ sqlc `code_symbol.sql`（`UpsertCodeSymbol`/`InsertCodeEdge`/`DeleteCodeSymbolsAndEdgesByRepo`/`List*`/`ListUpstreamEdges`/`ListDownstreamEdges`）
- `VectorStore` 接口加 `WriteSymbols`/`LoadSymbolGraph`（`pgStore` 实现；`LoadSymbolGraph` 直接读 `code_edge` 重建图）
- `Indexer` 在 `IndexDir` 同步建内存符号图并落库；`LoadRoot` 重启后从库恢复符号图
- agent 工具 `code_impact`（参数 path / 可选 symbol）→ 返回上下游（新增至 `codeintel.Tools`）
- REST `GET /api/codeintel/impact?path=&symbol=`（注册于 `routes.go`，handler 在 `codeintel.go`）
- 验收：
  - `internal/codeintel/symbol` 单测（抽取 + 影响分析）
  - `TestCodeIntelImpact`（REST 端点 Caller→Helper 上下游正确）
  - `TestPGStoreSymbolGraphPersistAndReload`（迁移 + 落库 + 重启恢复符号图）
  - `go build ./...` 通过

### R4 — spec-first API 迁移（还 T5）

**目标**：消除手写路由，符合平台规范。

- `api/spec/domain/codeintel/paths.yaml` + `schemas.yaml`：定义 `POST /api/codeintel/index`、`GET /api/codeintel/search`、`GET /api/codeintel/impact`
- `mise run generate:api` 生成 `api/server`/`api/types`
- 实现生成的 `ServerInterface` 方法（把现有 `CodeIntelIndex`/`CodeIntelSearch` 逻辑迁移过去）
- 删除 `routes.go` 里的手写 `codeintel` 块
- 验收：`mise run build` 通过；API 出现在 OpenAPI spec；文档自动生成

### R5 — delegate 增强：DAG + 文件租约（Huginn threadmgr 思想，非替换）

**目标**：多 agent 并发改仓库安全（还 T6）。

- 给 `internal/agent/delegate` 加可选的 **DAG 依赖**：delegate 任务的 `depends_on` 字段（参数已是 `[]task`），串行化有依赖的任务；无依赖的并行（复用现有 `maxConcurrency`）
- 加 **文件租约** `internal/agent/delegate/leases.go`（移植 Huginn 思想）：同一文件被多 delegate 写入时，按任务 DAG 顺序串行化写操作，避免并发写冲突
- 仅增强，不替换现有 delegate 运行模型（`SessionRunner.RunDelegateSession` 保持不变）
- 验收：多 delegate 并发写同一文件不冲突；`depends_on` 任务按序执行；单测覆盖租约+死锁防护

### R6 — 外部记忆插件（Huginn MuninnDB 思想，可选能力）

**目标**：跨项目/跨团队知识沉淀（还部分 T4 延伸）。

- 核心记忆保持 TeamForge 内建 per-user-per-agent（团队合规）
- 新增 `plugins/memory/muninn/`：通过 MCP 协议对接外部记忆服务（仿 Huginn MuninnDB 接入方式）
- 以 plugin 形式启用/禁用，不污染主干
- 验收：启用插件后 agent 可跨项目检索沉淀知识；禁用后零影响

### R7 — 代码依赖图可视化（产品化 T7）

**目标**：Web UI 展示代码关系。

- Web 新增 Code Intelligence 页面：触发索引、查看索引状态、搜索结果带文件跳转
- 依赖图：基于 `code_symbol`/`code_edge` 渲染（mermaid 或轻量 SVG），复用 TeamForge 已有的 mermaid/shiki 前端栈
- 验收：UI 可触发索引、展示检索结果溯源、可视化文件依赖

---

## 3. 执行顺序与依赖

```
R1 (持久化+embedder)  ──► R2 (检索抽象) ──► R3 (符号图)
   │                        │
   └── R4 (spec-first API)  ┘  （R1/R2 完成后即可做，独立）
   
R5 (delegate DAG+租约)         独立，可并行于 R1-R4
R6 (外部记忆插件)              独立，可并行
R7 (可视化) ── 依赖 R3 (符号图) + R4 (API)
```

**推荐批次**：

- 批次 A（存储地基）：R1 → R2 → R4
- 批次 B（代码智能产品化）：R3 → R7
- 批次 C（协作增强）：R5、R6（可并行）

---

## 4. 风险与缓解（更新自阶段一）

- **RK1 向量维度对齐**：TeamForge 固定 1536，`codeintel` embedder 输出经 `ToStorageVector` 零填充对齐（已有逻辑），新增表沿用 `vector(1536)`。✅ 已落地。
- **RK2 索引性能**：大仓库全量 chunk+embed 成本高 → R1 采用"全量替换"（DeleteCodeChunksByRepo + 重写），逻辑简单可靠；重启恢复走 `LoadRoot`（免重 embed，直接用存好的向量重建 HNSW）。后续如需增量可加 hash 跳过，但全量替换对代码仓库规模可接受。embed 异步化（River 队列）留待 R2/R3 优化。
- **RK3 delegate 死锁**：R5 租约须带超时 + 有序获取，单测覆盖（移植 Huginn `leases` 测试思想）。
- **RK4 spec-first 回归**：R4 迁移后跑 `mise run system-test` 门禁，确保现有 API 不受影响。
- **RK5 不破坏阶段一能力**：每步保持 `code_index`/`code_search` 行为兼容，agent 工具接口不变。✅ R1 已验证。

---

## 5. 验收门禁（阶段二完成标准）

- [x] 索引持久化 pgvector，重启不丢；embedder 复用 TeamForge `embedding.Service`（R1 ✅）
- [ ] 检索统一 `Retriever` 接口，三类检索可路由
- [ ] `code_impact` 可用，符号图落库，影响分析正确
- [ ] 所有 codeintel 端点 spec-first，手写路由删除
- [ ] 多 delegate 并发写同文件无冲突，DAG 依赖生效
- [ ] 外部记忆插件可独立启用/禁用
- [ ] Web UI 可索引/搜索/可视化依赖图
- [ ] `mise run format && mise run build && mise run test && mise run system-test` 全绿

---

## 6. 待确认

- [ ] R1 的 BM25 倒排是否也落库（pg 的 `tsvector`）还是保留内存？建议：**阶段二先保留内存 BM25 + pgvector 向量**，RRF 融合两者；后续如需跨实例再落 tsvector。
- [ ] R5 DAG 是否要在阶段二做，还是作为"协作增强"放到更晚？建议：R5 是团队平台刚需（多 agent 改代码），保留在阶段二。
- [ ] R6 外部记忆是否阶段二必做？建议：可作为可选批次 C，不与核心代码智能绑定。
