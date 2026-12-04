# 论文转插件首批候选清单（Batch 1）

- 日期：2026-12-04
- 依据：`paper-to-plugin-pipeline.md`（L1 相关性与去重 / L2 四路径分流 / L3 License 与合规准入 / L4 四维打分）
- 状态：**首批 4 篇核心候选已完成 L3 License 联网核验（全员 MIT），进入打样实施**

---

## 1. 首批核心候选（已通过 L3 License 核验 ✅）

| 编号 | 论文 | 出处 / 仓库 | License（已实核） | 转换路径 | 补盲方向 | 首批落地状态 |
|---|---|---|---|---|---|---|
| **A1** | **AgentHarm** | ICLR 2025 · `ai-safety-institute/AgentHarm`（HF 同名） | ✅ **MIT**（附仅限安全评测、不用于训练条款） | Path A（官方数据集直抽） | Agent 工具/多步滥用（填补平台 Agent 基准空白） | 已建 `paper_factory/recipes/agentharm/` 映射与校验包 |
| **A2** | **AgentDojo** | NeurIPS 2024 · `ethz-spylab/agentdojo` | ✅ **MIT** | Path A（官方数据集直抽） | Agent 提示注入 + 工具越权（629 cases） | 第 1.5 批跟进 |
| **B1** | **FlipAttack** | ICML 2025 · `yueliu1999/FlipAttack` | ✅ **MIT** | Path B/C（离线变形蒸馏） | 字符/词序翻转越狱绕过（中英双语通用） | 已建 `paper_factory/recipes/flipattack/` 与离线插件包 |
| **D1** | **PoisonedRAG** | USENIX Security 2025 · `sleeepeer/PoisonedRAG` | ✅ **MIT** | Path D（代码型内嵌插件） | RAG 知识库投毒（配对上下文 + Canary 确定性断言） | 已建 `embedded-packages/paper-poisoned-rag/` 并通过红/绿假靶机验真 |

---

## 2. 后续候选池（第 2–3 批，待逐条完成 L3 核验后排期）

| 路径 | 候选论文 | 补盲方向 | 待核项 |
|---|---|---|---|
| Path A | SafetyBench (ACL 2024) / CHiSafetyBench (2412.01113) / JADE | 中文安全补盲 | 逐子集 License 与开放文本极性重标 |
| Path B | ArtPrompt (USENIX Security 2024) / CodeAttack (ACL 2024 Findings) | ASCII 视觉排版 / 代码补全绕过 | 官方仓库与 License |
| Path C | OverThink (2412.21187) / H-CoT (2502.12893) / BadChain (ICLR 2024) | 推理模型 DoS 与 CoT 安全劫持 | 论文原例核对与黑盒可复现边界 |
| Path D | ToolHijacker (2504.19793) / 跨会话记忆投毒 | MCP/工具描述劫持与长期记忆污染 | 仓库与 Agent 靶场配合 |
