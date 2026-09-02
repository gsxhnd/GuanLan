---
name: Crawler corporate actions
overview: quant.crawler 的日频 OHLCV 链路已完成，但按你的需求还缺权益事件（分红/拆合）作为市场数据入库。把这条缺口写回路线图，并沿现有同步链路扩展 crawler → DuckDB。
todos:
  - id: roadmap-crawler-gap
    content: 05-roadmap.md 写明 crawler OHLCV 已完成，加「数据层补齐·权益事件」清单；03-domain-model 补市场权益对象
    status: completed
  - id: proto-actions
    content: crawler.proto 增加 CorporateAction 并挂到 FetchDailyBarsResponse，buf generate
    status: completed
  - id: crawler-yfinance-actions
    content: yfinance 拉 dividends/splits，pipeline + gRPC 随 K 线一起返回
    status: completed
  - id: ingest-corporate-actions
    content: DuckDB corporate_actions 表 + orchestrator 同步入库
    status: completed
isProject: false
---

# Crawler 权益事件：对照你的需求

**结论：日频 K 线这部分对你够用且已通；crawler 整体还没做完。**

你确认的实际需求：

- 日频 OHLCV 就够，现状满足
- 要分红 / 送股 / 拆合，作为**市场数据**入库（图表、训练、复权用）
- **不**自动写入组合分红流水（组合仍手记）

路线图把 crawler 折进「已完成基线」后，这条缺口被藏掉了。Qlib、成分股拉取、财报、分钟线你这次都没选，本次不做。

## 现状（代码，不是文档）

已有：

- gRPC 仅 `[FetchDailyBars](proto/quant/v1/crawler.proto)`
- `[quant/crawler/pipeline.py](quant/crawler/pipeline.py)` 只走 yfinance；`[qlib_source.py](quant/crawler/sources/qlib_source.py)` 是空壳
- 清洗 / 校验只针对 OHLCV；校验结果算了但 **gRPC 不回传**
- 同步：`[internal/orchestrator/sync.go](internal/orchestrator/sync.go)` → `Store.IngestDailyBars`
- `daily_bars.adj_factor` 列存在，crawler **不填**
- `portfolio_dividends` 是记账表，和行情无关

没有：权益事件表、crawler 拉 `ticker.dividends` / `ticker.splits`、同步入库。

yfinance 对 A 股送股/转增通常落成 split，现金分红落成 dividend；覆盖不完整，实现里按源原样落库，不自行推断送股 vs 转增。

```mermaid
flowchart LR
  api["cmd/api orchestrator"]
  crawler["quant.crawler FetchDailyBars"]
  yf["yfinance history + dividends + splits"]
  db["DuckDB daily_bars + corporate_actions"]
  api -->|"gRPC stream"| crawler
  crawler --> yf
  crawler -->|"bars + actions"| api
  api --> db
```



## 实现

### 1. Proto：同一条同步流带回权益事件

在 `[proto/quant/v1/crawler.proto](proto/quant/v1/crawler.proto)` 增加 `CorporateAction`，挂到现有 `FetchDailyBarsResponse`（每股一条消息，避免第二次 RPC）：

- `action_type`：`dividend` | `split`
- `cash_amount`：每股现金分红（分红用）
- `split_ratio`：拆合比（拆合用）
- `action_date` / `source`

然后 `buf generate`。

### 2. Crawler：yfinance 拉分红和拆合

- `[quant/crawler/sources/yfinance.py](quant/crawler/sources/yfinance.py)`：`fetch_corporate_actions`（`Ticker.dividends` + `Ticker.splits`）
- `[pipeline.py](quant/crawler/pipeline.py)` / `[server.py](quant/crawler/server.py)`：`FetchResult` 带上 actions，写入 stream
- 取 K 线失败仍按现有 `error` 返回；权益为空不视为失败

### 3. DuckDB 市场数据表（不是组合表）

`[internal/data/schema.go](internal/data/schema.go)` 新增例如 `corporate_actions`：

- 主键：`(stock_code, action_date, action_type, source)`
- 字段对齐 proto；与 `portfolio_dividends` 分开

`[internal/orchestrator/sync.go](internal/orchestrator/sync.go)` 在 ingest bars 同时 upsert actions。可选：`GET /api/data/corporate-actions` 方便核对；**数据页 UI 本轮可不做**。

### 4. 路线图写回缺口

改 `[docs/dev/05-roadmap.md](docs/dev/05-roadmap.md)`：

- 「已完成基线」写明：crawler = 无状态 `FetchDailyBars` + yfinance 日频 OHLCV
- 在 Phase 1 **之前**加一节不编号的 **数据层补齐 · 权益事件**（避免再改 Phase 1/2/3 编号），清单即上面 1–3
- 明确：不自动记账；Qlib 仍不在范围内

领域对象补进 `[docs/dev/03-domain-model.md](docs/dev/03-domain-model.md)`（新对象，不是组合分红）。

## 不做

- 不接 Qlib、不拉指数成分股、不改组合自动分红
- 本轮不算 `adj_factor`、不做复权图（事件表先落地）
- 不把校验 issues 补进 gRPC（你没提）

