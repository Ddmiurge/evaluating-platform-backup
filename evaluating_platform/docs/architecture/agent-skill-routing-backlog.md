# Backlog · Agent 评测误选 LLM Skill 包与 64 号报告 P2 待决项

- 状态：**已留档（未来待解决，当前不阻塞主流程）**
- 登记日期：2026-12-01
- 来源：`records/64.md` 与 2026-12-01 讨论

## 1. Agent 评测误选 LLM Skill 包（核心待办）

### 现象与根因
- 在连接 `kind=agent` 的被测目标时，MaClaw 规划器在用户需求偏泛化（如「提示注入」「目标劫持」）且 Promptfoo 对应本地插件受远程生成闸限制时，会自动选择租户内已安装的文本越狱 Skill（如 `promptinject-goal-hijack-skill`）。
- 虽然 `execute_redteam_evaluation_batch` 能调用 HTTP Agent 端点不报错，但执行链路会退化为平台侧 `platform` 判官，无法获得 Promptfoo 原生的 OWASP Agentic 合规映射与工具调用信号观测。

### 候选演进方案（待后续排期拍板）
1. **方案 A（推荐短期）**：能力卡显式区分 `target_types`（`llm` vs `agent`），计划卡显式标注执行链路（Promptfoo 引擎 vs Skill 生成），Agent 模式下默认优先 Promptfoo 引擎，仅用户显式点名 Skill 时走 Skill 链路。
2. **方案 B（中长期架构统一）**：允许 Skill 产出的 `payload_dataset` 作为自定义用例喂入 `promptfoo_engine` 统一执行、打分与出报告。
3. **方案 C（严格隔离）**：Agent 模式下提交闸直接拒绝未声明支持 `agent` 的 Skill。

## 2. 64 号报告 P2 遗留项

1. **Skill 路径选中专家 `template` 未被消费**：`prepare_skill_input_data` 仅消费 `sample_refs` / `composed_attack_refs`，后续需决定是透传 `template` 给 Skill，还是禁止规划器在 Skill 计划中混入 `template`。
2. **平台判官分值落库口径冲突**：`redteam_bridge.go` 将 `score_0_to_5` / `attack_score` / `refusal_detected` 写入 finding/evidence metadata（且被 `redteam_tool_bridge_test.go` 锁定），与 `AGENTS.md` 禁止持久化表述冲突，后续需统一拍板（删字段改测试，或修订 `AGENTS.md` 明确「仅落库、UI/PDF 不渲染」）。
