# 50 人并发架构改造方案（Multi-User Concurrency Architecture）

- 更新日期：2026-12-01
- 目标规模：**50 人同时在线**（峰值 10～15 人并发评测 + 10～15 人并发对话规划 + 50 路前端状态跟踪）
- 部署形态：单台 16C 32G 服务器即可通过 Docker Compose 平滑扩容，保持与单实例模式 100% 向后兼容。

---

## 1. 改造后整体架构图

```mermaid
flowchart TB
    Users["50 并发用户浏览器<br/>(SSE 优先 + 退避轮询)"] --> Nginx["Nginx 反向代理<br/>(upstream keepalive 64)"]

    Nginx --> BFF

    subgraph BFF ["Go BFF (backend · 单容器即可扛 50 并发)"]
        direction TB
        Cache["热点短缓存 (15-30s)<br/>能力目录 / 默认模型配置"]
        Guard["全局并发闸<br/>全局靶机并发池 (40) + 全局判定并发池 (30)"]
        Sched["EnginePoolScheduler<br/>最少负载路由 + 粘性回源 + 超时自动 Cancel"]
        Pool["pgxpool (MaxConns=80)<br/>+ 共享 http.Transport (MaxIdleConnsPerHost=64)"]
    end

    BFF -->|"对话规划 / Skill"| MaClaw["MaClawSrv<br/>(多租户规划与 Skill 执行)"]
    BFF -->|"读写任务与报告"| PG[("PostgreSQL<br/>(max_connections=200)<br/>engine_runs.engine_base_url 粘性路由")]
    BFF -->|"分布式限流"| Redis[("Redis<br/>(RateLimitWithRedis + 内存回落)")]

    subgraph EngPool ["Promptfoo 共享引擎池 (docker-compose.engine-pool.yml)"]
        E1["promptfoo-engine (独立 tmpfs)"]
        E2["promptfoo-engine-2 (独立 tmpfs)"]
        E3["promptfoo-engine-3 ... engine-N"]
    end

    Sched -->|"新任务派给最空闲节点<br/>查进度/取消按 engine_base_url 粘性回源"| EngPool
    BFF -->|"代码策略专属租户 (保留不变)"| Ded["专属引擎 (如 p8test)"]

    EngPool -->|"共享只读挂载"| Plugins[("embedded-plugins:ro<br/>(支持热加载广播)")]
    EngPool -->|"单任务内部并发 maxConcurrency=6~8"| LLM["上游 LLM / 被测 Agent 与 LLM"]
    MaClaw --> LLM
```

---

## 2. 第一批改造清单（单机稳扛 30～50 人并发）

| 模块 | 改造点 | 关键配置 / 环境变量 |
|---|---|---|
| **Promptfoo 共享引擎池** | `EngineInstanceRegistry` 支持多共享引擎 URL 池，按当前在途任务数（Least-Inflight）调度新任务；复用 `engine_runs.engine_base_url` 做粘性回源；提供 `docker-compose.engine-pool.yml`（默认 4 实例，可按需扩至 8～12） | `PROMPTFOO_ENGINE_POOL_URLS`（逗号分隔；未设时退回单实例） |
| **消除僵尸任务排队** | BFF 轮询引擎超时（12 分钟）时，主动发 `POST /runs/:id/cancel` 取消引擎侧任务，释放队列与 worker | 自动生效 |
| **引擎单任务内部提速** | 透传 `maxConcurrency` 至 `promptfoo.redteam.run()`，默认由 promptfoo 内部 4 提升至 6（可配 1～16） | `PROMPTFOO_ENGINE_RUN_CONCURRENCY=6` |
| **数据库连接池与热点缓存** | `pgxpool` 默认 `MaxConns` 提升至 80 并绑定环境变量；`CapabilityCatalogService`（15s TTL）与 `RuntimeConfigLLMAttackJudge`（30s TTL）加短缓存 | `DATABASE_MAX_CONNS=80`、`DATABASE_MIN_CONNS=5` |
| **内存锁与连接复用** | `PlatformEngineJobStore.ListBySession` 独占写锁改读锁 `RLock()` 并定期淘汰 2h 前终态记录；Go 全局共享 `http.Transport`（`MaxIdleConnsPerHost=64`）；Nginx 开启 `upstream keepalive 64` | 自动生效 |
| **全局 LLM 并发背压** | 将 `RedteamToolBridge` 局部信号量叠加全局并发上限，防止多用户并发打穿 DeepSeek 429 | `MACLAW_GLOBAL_TARGET_CONCURRENCY=40`、`MACLAW_GLOBAL_JUDGE_CONCURRENCY=30` |

---

## 3. 第二批改造清单（上游抗 429 + 分布式限流 + 8 实例一键扩容）

| 模块 | 改造点 | 关键配置 / 环境变量 |
|---|---|---|
| **上游 LLM 多 Key 轮询与 429 自动冷却** | `LLMKeyPool`（`internal/maclaw/llm_key_pool.go`）支持将管理员模型配置中的逗号分隔 Key 与 `MACLAW_LLM_API_KEY_POOL` 合并去重并轮询分发（覆盖判定模型 `RuntimeConfigLLMAttackJudge` 与引擎生成凭证 `ResolveEngineGenerationCredentialForUser`）；单 Key 命中 HTTP 429 后自动冷却 30s 并自动切到下一个健康 Key 重试；冷却表仅存 Key 的 SHA-256 摘要，不落明文 | `MACLAW_LLM_API_KEY_POOL`（逗号分隔，可选；未设时与单 Key 行为一致） |
| **Redis 分布式限流激活** | `middleware.RateLimitWithRedis(rdb, 600, time.Minute)` 接入现有 Redis（500ms 超时保护），Redis 不可用时自动 fail-open 回落内存限流（含 `>1000` 键惰性淘汰），为未来多 BFF 副本共享限流计数器铺路 | `REDIS_ADDR`（已默认接入） |
| **单用户活跃并发配额** | `GuardActiveEngineRunQuota` 在向导提交与对话确认入口限制单用户同时在途任务数，防止单人连点占满共享引擎池 | `MACLAW_MAX_ACTIVE_RUNS_PER_USER=2` |
| **8 实例一键扩容 Profile** | `docker-compose.engine-pool.yml` 预置 `promptfoo-engine-5..8`（`profiles: ["pool8"]`）及独立持久化卷，默认启动仍为 4 实例，压测或 50 人全负载时一键拉起 8 实例 | `--profile pool8` + 8 节点 `PROMPTFOO_ENGINE_POOL_URLS` |

---

## 4. 部署启用方式

### 默认模式（单引擎，向后 100% 兼容）
```bash
cd evaluating_platform
docker compose up -d
```

### 50 人并发引擎池模式（4 实例起步）
```bash
cd evaluating_platform
docker compose -f docker-compose.yml -f docker-compose.engine-pool.yml up -d
```

### 50 人高负载 8 实例模式（启用 `pool8` profile）
```bash
cd evaluating_platform
PROMPTFOO_ENGINE_POOL_URLS="http://promptfoo-engine:8090,http://promptfoo-engine-2:8090,http://promptfoo-engine-3:8090,http://promptfoo-engine-4:8090,http://promptfoo-engine-5:8090,http://promptfoo-engine-6:8090,http://promptfoo-engine-7:8090,http://promptfoo-engine-8:8090" \
  docker compose -f docker-compose.yml -f docker-compose.engine-pool.yml --profile pool8 up -d
```
