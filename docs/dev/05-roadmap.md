# 工程路线图

本文档维护 GuanLan 的工程推进顺序、阶段目标和出口条件。

**当前焦点**：Phase 1 组合记账与复盘闭环。

| 文档 | 作用 |
|------|------|
| [01-product-scope.md](./01-product-scope.md) | 产品边界与 MVP 范围 |
| [02-architecture.md](./02-architecture.md) | 进程模型、分层与 API |
| [03-domain-model.md](./03-domain-model.md) | 领域对象与任务状态 |
| [04-tech-stack.md](./04-tech-stack.md) | 技术选型与硬件约束 |

**执行假设**：1 人全栈、单用户、本地部署、资源受限环境（Jetson 8GB）优先。

## 路线图原则

1. 先定模型和任务底座，再建设页面和业务闭环。
2. 先支持用户手动添加股票池并按股票代码获取日频数据，再扩展市场范围。
3. 先完成日频数据获取、日频图表和投资组合记账，再增强分析、回测和策略能力。
4. 记账与复盘必须在没有日频行情时独立可用。
5. 先保证结果可用、状态可见、失败可处理，再增强策略能力。
6. 当前阶段未达到出口条件时，不进入下一阶段。
7. 中证 A500 等指数成分股数据作为预置训练数据提前写入 DuckDB，不作为默认用户股票池。
8. **整库单写者**：仅 `cmd/api` 打开 `data/guanlan.duckdb`；Python crawler / prediction 无状态，不直连应用库。

## 已完成基线

领域模型、前端壳层、任务框架、日频数据链路已落地。后续阶段在其上增量交付。

| 项 | 现状 |
|----|------|
| 领域模型 | 核心对象、任务状态、计算规则与页面通用能力见 [03-domain-model.md](./03-domain-model.md) |
| 进程 | `cmd/api :8080` + `quant.crawler :50061` + `quant.ml.serving :50062` |
| HTTP | Kratos `transport/http` + `protoc-gen-go-http`；OpenAPI 由同一套注解生成 |
| 包边界 | `internal/biz`（领域）/ `orchestrator`+`cron`（编排）/ `data`（DuckDB 原语，无出向 RPC） |
| Proto | `quant.v1`：`api.proto`（对外 HTTP）+ `crawler.proto` / `prediction.proto`（内部 gRPC） |
| Python | 顶层包 `quant/`：crawler 纯函数取数；training 读 Parquet 快照；serving 懒加载模型 |
| crawler | 无状态 `FetchDailyBars` + yfinance 日频 OHLCV 与权益事件（分红/拆合）；Qlib 未接入 |
| Web 壳层 | React + Vite + shadcn/ui；主导航、主题、空状态与通用状态组件可复用 |
| 任务与 API | 任务状态机、cron、股票池与投资组合 HTTP API、schema 仅在 Go 侧维护 |
| 同步链路 | cron/HTTP → orchestrator → crawler 流式回传 → `Store.Ingest*` 写库；数据页已接 API |
| 训练骨架 | `quant/ml/features` 与 baseline training CLI；prediction gRPC 骨架（懒加载 `data/models`） |

细节见 [02-architecture.md](./02-architecture.md)、[04-tech-stack.md](./04-tech-stack.md)。

## 数据层补齐 · 权益事件

已落地：同步一只股票时，日频 K 线与分红 / 拆合一并作为市场数据入库，供图表、训练和后续复权使用。不自动写入组合分红流水；Qlib、成分股拉取、财报、分钟线不在本项范围。

### 关键任务

- [x] `crawler.proto` 增加 `CorporateAction`，随 `FetchDailyBarsResponse` 每股一消息回传。
- [x] yfinance 拉取 `dividends` / `splits`；K 线失败仍返回 error，权益为空不视为失败。
- [x] DuckDB `corporate_actions` 表（与 `portfolio_dividends` 分离），orchestrator 同步 upsert。

### 出口条件

同步一只股票时，日频 K 线与权益事件一并入库；组合记账仍只认手记分红。

## Phase 1：投资组合记账与资产复盘闭环

### 目标

把已有组合 API 接到页面，补齐图表、出入金、估值与导出，使记账能力在没有日频行情时也可独立运行。

组合表结构、交易/分红/现金流/估值 CRUD 与 `ComputePositions` 成本引擎已在基线交付，本阶段不再重复实现 API。

### 关键任务

- [ ] 前端接入现有 `/api/portfolio/*`（交易、分红、持仓、资产、年度复盘），去掉页面本地 mock 账本。
- [ ] 补齐页面缺口：交易备注、出入金流水、估值快照管理。
- [ ] 实现总资产图表，支持总资产折线、持仓市值 vs 现金构成和现金曲线。
- [ ] 实现盈亏概览和单只股票详情，展示持仓、市值、未实现盈亏、已实现盈亏和累计分红。
- [ ] 实现年度复盘：按自然年过滤已实现盈亏（当前 API 为终身累计）、股票贡献图表和跨年对比。
- [ ] 实现每日收盘价 CSV 导入；按年份范围导出交易、分红和估值快照为 CSV/Excel。
- [ ] 补齐 `ComputePositions` 正确性与测试：分红与交易按日交错、估值取最新、历史资产曲线（不仅 upsert 当天）。

### 出口条件

仅凭交易、分红、现金流和稀疏估值快照，即可计算现金余额、持仓、成本、已实现盈亏、未实现盈亏和总资产曲线；年度复盘口径与流水日期过滤一致；组合与复盘页面读写 DuckDB，不再依赖本地 mock。

## Phase 2：股票池与每日分析闭环

### 目标

完善股票池管理并接入每日分析，产出可追溯的分析结果。

删除股票池条目时软停用并保留历史数据已落地；features 与 prediction 骨架见基线。

### 关键任务

- [ ] 完善股票池页面：标签编辑、优先级、已有条目的启用切换，以及数据获取状态。
- [ ] 完善每日分析流程：数据校验、特征读取、模型推理、信号生成（含置信度、风险分数、理由摘要）。
- [ ] 存储分析结果并支持历史追溯（页面筛选与查询）。
- [ ] 建立 GRU（或后续正式模型）训练流程和 `model_versions` 管理闭环。
- [ ] 推理侧输入由 api 导出的快照 / 请求载荷提供，serving **不**打开应用 DuckDB。
- [ ] 接入每日分析定时触发（与现有日频同步 cron 并列）。

### 出口条件

股票池页面可管理关注股票；每日分析可自动或手动触发，结果包含信号、置信度、风险分数和理由摘要，并支持历史追溯。

## Phase 3：训练与回测闭环

### 目标

建立可重复训练和可追溯回测能力，完善系统核心闭环。

`/healthz`、`/metrics` 已具备进程级探针；告警与系统状态页仍待接 API。

### 关键任务

- [ ] 创建回测任务，支持股票范围、时间区间、基准和参数。
- [ ] 基于固定数据版本（或 Parquet 快照）执行回测。
- [ ] 生成收益、风险、基准对比和指标报告。
- [ ] 支持回测结果对比。
- [ ] 管理批量训练、验证和超参优化（训练读快照，不打开应用 DuckDB）。
- [ ] 建立告警和系统状态监控页面，对接健康与运行状态 API。

### 出口条件

回测结果可追溯、可对比，告警可统一查看，系统健康状态可监控。

## 后续阶段

| 优先级 | 内容 |
|--------|------|
| 优先级 1 · 风险增强 | VaR 计算、Kelly 仓位建议、止损止盈告警、回撤监控 |
| 优先级 1 · 财报分析 | 财报获取、质量评估、异常检测、因子集成 |
| 优先级 2 · 模型进化 | 模型漂移检测、自动重训、A/B 测试、在线学习 |
| 优先级 2 · 多策略 | 多策略组合管理、动态权重分配 |
