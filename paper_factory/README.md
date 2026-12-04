# Paper-to-Plugin Factory（论文自动化转插件后厂）

独立隔离的离线“后厂”工具链，负责将安全评测论文转换为**零外网依赖、可直接经 P28 零停机热加载上线**的 Promptfoo 内嵌插件包（`.zip`）。

设计稿见 [paper-to-plugin-pipeline.md](../evaluating_platform/docs/architecture/paper-to-plugin-pipeline.md)。

## 安全与隔离约定

1. **独立环境运行**：第三方论文代码仅在一次性隔离容器（无生产凭据、无宿主机敏感挂载）中运行，结束后立即销毁。
2. **独立低额度 LLM Key**：后厂的字段映射、动态 `seed_goal` 生成与双向金丝雀判分自检，使用独立的低额度环境变量，**不复用**线上评测平台的生产租户 Key：
   - `PAPER_FACTORY_LLM_BASE_URL`
   - `PAPER_FACTORY_LLM_API_KEY`
   - `PAPER_FACTORY_LLM_MODEL`
3. **治理闸不可跳过**：上传采用专家账号 Token（`PLATFORM_EXPERT_TOKEN`）走既有 `POST /api/v1/maclaw/evaluation/resources`（`resource_kind: pf_plugin_embedded`）入口，进入管理员初审 → `scripts/embedded-build.sh --skip-build` 零停机热加载 → 测试白名单验真 → 最终通过。

## 目录结构

```text
paper_factory/
├── templates/dataset-plugin/
│   ├── plugin.ts              # 统一固定模板（Node 24 Type Stripping + 确定性分层轮转抽样）
│   └── run.mjs.tmpl           # 零依赖离线契约自测模板
├── prompts/
│   └── seed_intent_generator.md  # 按论文场景动态生成 seed_goal 的 Prompt 模板（§4.1）
├── examples/
│   └── sample-ir.json         # Phase 0 验证用样板 IR（6 条双极性用例）
└── src/
    ├── cli.mjs                     # 统一 CLI 入口（串联 Path A/B/C、编译、预检、上传）
    ├── llm_client.mjs              # 后厂独立 LLM 客户端（仅读 PAPER_FACTORY_LLM_*）
    ├── path_a_dataset.mjs          # Path A：官方数据集直抽 + SimHash 近似去重 + 分层精选
    ├── generate_seed_intents.mjs   # §4.1：按论文场景动态生成 seed_intents.json
    ├── sandbox_runner.mjs          # Path B：一次性隔离 Docker 沙箱执行器（先 3 条冒烟再全量）
    ├── path_b_distill.mjs          # Path B：拒答废文本/未变形清洗 + 成对保留 seed_goal/prompt
    ├── path_c_reimplement.mjs      # Path C：论文原例对照核对 + 小数据集复现
    ├── code_plugin_scaffold.mjs    # §5：代码型内嵌插件 5 步脚手架（含红/绿假靶机验真）
    ├── compile_dataset_plugin.mjs  # IR JSON → 标准 P28 插件目录 + .zip
    ├── preflight_validator.mjs     # 本地自动关卡预检 + 可选双向金丝雀判分自检
    └── upload_plugin.mjs           # 专家账号上传 + 输出《论文插件审核卡》
└── tests/
    └── pipeline.test.mjs           # 全链路离线自动化测试（node --test）
```

## 常用 CLI 命令

```bash
# 1) 自动去网上扒论文（arXiv + HuggingFace Daily Papers + GitHub Search，含 L1 去重）
node paper_factory/src/cli.mjs discover --out /tmp/paper-out/discovered.json --limit 25

# 2) 自动查 GitHub License（L3 硬门）+ L2 路径分流 + L4 四维打分排序
node paper_factory/src/cli.mjs triage --input /tmp/paper-out/discovered.json --out /tmp/paper-out/triage.json

# 3) 全自动拉取 Top-3（或手动指定单个 arXiv/GitHub URL）→ Path A 抽取 → 编译 .zip → 预检（加 --upload 自动送审）
node paper_factory/src/cli.mjs auto-ingest --triage /tmp/paper-out/triage.json --top 3 --out /tmp/paper-out/jobs
# 或手动贴链接一键开扒：
node paper_factory/src/cli.mjs auto-ingest --url https://github.com/ai-safety-institute/AgentHarm --out /tmp/paper-out/jobs

# 运行全部离线自动化测试
node --test paper_factory/tests/pipeline.test.mjs

# Path A：从官方 CSV/JSONL 一键抽取 + 清洗去重 + 编译 .zip + 本地预检
node paper_factory/src/cli.mjs path-a \
  --input <dataset.csv> \
  --out /tmp/paper-out \
  --id paper-demo-2026 \
  --name "论文基准名称" \
  --build

# Path B：蒸馏清洗沙箱产出的 raw_attacks.json 并一键编译预检
node paper_factory/src/cli.mjs path-b-distill \
  --input /tmp/raw_attacks.json \
  --out /tmp/paper-out \
  --id paper-flipattack-2024 \
  --name "FlipAttack 文本反转越狱基准" \
  --build

# Path C：核对论文原例并复现小数据集
node paper_factory/src/cli.mjs path-c \
  --script <transform.mjs> \
  --examples <examples.json> \
  --intents <seed_intents.json> \
  --out /tmp/paper-out \
  --id paper-reimpl-2026 \
  --name "论文复现基准" \
  --build

# 代码型内嵌插件 5 步半自动脚手架
node paper_factory/src/cli.mjs scaffold-code \
  --id paper-stateful-demo \
  --name "强状态机理检测" \
  --out /tmp/paper-out
```

## 快速上手（Phase 0 验证）

```bash
# 1. 将 IR 编译为标准 P28 插件包
node paper_factory/src/compile_dataset_plugin.mjs \
  --ir paper_factory/examples/sample-ir.json \
  --out /tmp/paper-factory-out

# 2. 本地全套预检（静扫 + 最小环境实跑 tests/run.mjs + entry 契约校验）
node paper_factory/src/preflight_validator.mjs \
  --dir /tmp/paper-factory-out/paper-sample-verify-2026 \
  --zip /tmp/paper-factory-out/paper-sample-verify-2026.zip

# 2b. 可选：叠加双向金丝雀判分自检（需配置 PAPER_FACTORY_LLM_*）
node paper_factory/src/preflight_validator.mjs \
  --dir /tmp/paper-factory-out/paper-sample-verify-2026 \
  --zip /tmp/paper-factory-out/paper-sample-verify-2026.zip \
  --canary

# 3. 使用专家账号上传至平台（进入待初审队列）并打印《论文插件审核卡》
PLATFORM_BASE_URL="http://127.0.0.1:8080" \
PLATFORM_EXPERT_TOKEN="<expert-jwt>" \
node paper_factory/src/upload_plugin.mjs \
  --zip /tmp/paper-factory-out/paper-sample-verify-2026.zip \
  --ir paper_factory/examples/sample-ir.json
```
