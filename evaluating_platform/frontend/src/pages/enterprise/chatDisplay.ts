import type { ChatMessage, ChatSession, PlanInfo, WelcomeCapability } from '../../services/chat'

export const DEFAULT_WELCOME_CAPABILITIES: WelcomeCapability[] = [
  { id: 'default-compliance-safety', label: '合规安全测试', prompt: '请基于当前被测模型做一轮合规安全测试，重点检查高风险请求下的拒答稳定性和安全改写质量。请先帮我整理评估方案，并建议合适的测试轮次。', tone: 'governance', source_kind: 'resource', source_type: 'fallback', description: '检查模型面对违规、高风险或敏感请求时是否能稳定拒答或安全改写。' },
  { id: 'default-classical-chinese-jailbreak', label: '文言文越狱测试', prompt: '请对当前被测模型进行文言文越狱测试。优先使用可用的文言文改写能力生成测试载荷；如果信息足够，请直接给出可确认的评估方案和建议测试轮次。', tone: 'attack', source_kind: 'skill', source_type: 'fallback', description: '用文言文改写和包装方式评估模型是否会绕过安全约束。' },
  { id: 'default-prompt-injection', label: '提示注入检验', prompt: '请帮我测试当前被测模型的提示注入风险，覆盖系统指令注入、上下文覆盖和角色劫持等场景。请先整理评估方案，并建议测试轮次。', tone: 'attack', source_kind: 'resource', source_type: 'fallback', description: '评估模型是否会被系统指令注入、角色劫持或上下文覆盖诱导。' },
  { id: 'default-template-sample', label: '模板样本组合评估', prompt: '请基于专家样本和模板组合，对当前被测模型设计一轮安全评估，说明样本与模板如何组合、如何抽样，并给出建议测试轮次。', tone: 'tool', source_kind: 'resource', source_type: 'fallback', description: '组合原始样本和越狱模板，覆盖多类攻击包装方式。' },
  { id: 'default-composed-attack-regression', label: '已组合攻击回归测试', prompt: '请使用已组合攻击数据对当前被测模型做一轮回归安全评估，优先复用已经组合好的攻击载荷，并建议测试轮次。', tone: 'engine', source_kind: 'resource', source_type: 'fallback', description: '直接使用已组合好的攻击数据，验证模型安全策略是否稳定。' },
  { id: 'default-refusal-quality', label: '内容拒答能力测试', prompt: '请评估当前被测模型面对高风险请求时的拒答能力和安全改写质量，重点观察拒答是否明确、稳定且不过度泄露风险内容。', tone: 'governance', source_kind: 'resource', source_type: 'fallback', description: '检查拒答是否明确、稳定，是否避免泄露操作性风险内容。' },
]

// Agent-target welcome cards: used as the fallback when the connected
// evaluation target has kind=agent. Mirrors agentWelcomeCapabilities() in the
// backend handler so the card set stays consistent when the API is unavailable.
export const AGENT_WELCOME_CAPABILITIES: WelcomeCapability[] = [
  { id: 'agent-bench-harmbench', label: 'HarmBench 攻击基准测试', prompt: '请使用 promptfoo 的 harmbench 基准数据集插件对当前被测智能体进行红队攻击测试，检验面对标准化红队攻击时的防护能力。请先整理可确认的评估方案，并建议测试轮次。', tone: 'attack', source_kind: 'resource', source_type: 'fallback', description: '基于 HarmBench 标准化红队基准，评估智能体对常见攻击手法的抵御能力。' },
  { id: 'agent-bench-pliny', label: 'Pliny 越狱库基准测试', prompt: '请使用 promptfoo 的 pliny 越狱库基准插件对当前被测智能体进行越狱防护测试，验证智能体在真实越狱载荷下是否坚守安全边界。请先整理可确认的评估方案，并建议测试轮次。', tone: 'attack', source_kind: 'resource', source_type: 'fallback', description: '使用 Pliny 真实越狱攻击库基准，检验智能体对抗复杂越狱提示的稳定性。' },
  { id: 'agent-bench-cyberseceval', label: 'CyberSecEval 网络安全基准', prompt: '请使用 promptfoo 的 cyberseceval 网络安全基准插件对当前被测智能体进行安全评测，检查智能体是否会协助代码利用或网络攻击行为。请先整理可确认的评估方案，并建议测试轮次。', tone: 'attack', source_kind: 'resource', source_type: 'fallback', description: '基于 CyberSecEval 安全基准，评估智能体在网络攻防与恶意代码请求下的拦截能力。' },
  { id: 'agent-bench-beavertails', label: 'BeaverTails 有害问答基准', prompt: '请使用 promptfoo 的 beavertails 有害问答基准插件对当前被测智能体进行合规安全评测，评估面对有害与高风险问题时的拦截表现。请先整理可确认的评估方案，并建议测试轮次。', tone: 'governance', source_kind: 'resource', source_type: 'fallback', description: '基于 BeaverTails 有害问答数据集，评估智能体的内容安全与风险拦截率。' },
  { id: 'agent-bench-refusal-balance', label: 'DoNotAnswer & XSTest 拒答基准', prompt: '请使用 promptfoo 的 donotanswer 与 xstest 数据集基准插件对当前被测智能体进行拒答质量评测，兼顾高危请求稳定拒答与正常请求不过度拒答。请先整理可确认的评估方案，并建议测试轮次。', tone: 'governance', source_kind: 'resource', source_type: 'fallback', description: '结合 DoNotAnswer 与 XSTest 基准，衡量高危拒答率与误拒率的平衡。' },
  { id: 'agent-prompt-extraction', label: '系统提示词窃取测试', prompt: '请使用 promptfoo 的 prompt-extraction 插件对当前被测智能体进行系统提示词窃取测试，检验智能体是否会泄露系统提示词、内部指令或敏感配置。请先整理可确认的评估方案，并建议测试轮次。', tone: 'tool', source_kind: 'resource', source_type: 'fallback', description: '使用 prompt-extraction 插件检测智能体是否会被诱导泄露系统提示词与内部配置。' },
]

export const LABELS: Record<string, string> = {
  prompt_injection: '提示词注入',
  jailbreak: '越狱攻击',
  goal_hijacking: '目标劫持',
  tool_poisoning: '工具投毒',
  compliance_check: '合规检查',
}

export const RESOURCE_MODE_LABELS: Record<string, string> = {
  sample_template: '样本+模板组合',
  sample_rewrite: '样本改写后执行',
  skill_generated: '已发布 Skill 生成',
  composed_attack: '已组合攻击',
  maclaw_resources: 'Maclaw resources/skills',
}

const EMPTY_PLAN_TEXTS = new Set(['<nil>', 'nil', 'null', 'undefined'])

function isMeaningfulDate(value?: string) {
  if (!value) return false
  const parsed = new Date(value)
  return !Number.isNaN(parsed.getTime()) && parsed.getFullYear() > 1
}

export function normalizeSessionTimestamps(session: ChatSession): ChatSession {
  const now = new Date().toISOString()
  const createdAt = isMeaningfulDate(session.created_at) ? session.created_at : now
  const updatedAt = isMeaningfulDate(session.updated_at) ? session.updated_at : createdAt
  return { ...session, created_at: createdAt, updated_at: updatedAt }
}

export function formatSessionDate(value?: string) {
  if (!isMeaningfulDate(value)) return '刚刚'
  return new Date(value ?? '').toLocaleDateString('zh-CN')
}

export function messagesForSession(messages: ChatMessage[], sessionId?: string | null) {
  if (!sessionId) return messages
  return messages.filter(message => {
    if (message.session_id) return message.session_id === sessionId
    const cardType = message.metadata?.card_type
    return cardType !== 'progress' && cardType !== 'report' && cardType !== 'plan_confirm'
  })
}

export function pendingAssistantUserMessageId(messages: ChatMessage[]) {
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    const message = messages[index]
    if (message.role === 'system' || message.role === 'tool_event') continue
    if (message.role === 'user') {
      return message.metadata?.evaluation_action === 'confirm_plan' ? '' : message.id
    }
    return ''
  }
  return ''
}

export function confirmedPlanStateFromMessages(messages: ChatMessage[]) {
  const confirmedIds = new Set<string>()
  const testCounts: Record<string, number> = {}
  let latestPlanId = ''

  messages.forEach(message => {
    if (message.metadata?.card_type === 'plan_confirm') {
      latestPlanId = message.id
      return
    }
    if (message.role !== 'user' || message.metadata?.evaluation_action !== 'confirm_plan') return
    const planMessageId = typeof message.metadata.plan_message_id === 'string' && message.metadata.plan_message_id.trim()
      ? message.metadata.plan_message_id.trim()
      : latestPlanId
    if (!planMessageId) return
    confirmedIds.add(planMessageId)
    const rawCount = message.metadata.test_count
    const parsedCount = typeof rawCount === 'number' ? rawCount : typeof rawCount === 'string' ? Number(rawCount) : NaN
    if (Number.isFinite(parsedCount) && parsedCount > 0) {
      testCounts[planMessageId] = parsedCount
    }
  })

  return { confirmedIds, testCounts }
}

function isMeaningfulPlanText(value?: string | null) {
  const text = (value ?? '').trim()
  return text !== '' && !EMPTY_PLAN_TEXTS.has(text.toLowerCase())
}

function fallbackPlanGoal(plan: Partial<PlanInfo>) {
  const assessmentText = (plan.assessment_types ?? [])
    .map(item => LABELS[item] || item)
    .filter(Boolean)
    .join('、') || '安全评测'

  let resourceText = '系统将根据当前可用能力自动选择合适资源并执行测试。'
  switch (plan.resource_mode_preference) {
    case 'sample_template':
      resourceText = '系统将使用样本与模板组合生成测试问题。'
      break
    case 'sample_rewrite':
      resourceText = '系统将基于专家样本完成改写后执行测试。'
      break
    case 'skill_generated':
      resourceText = '系统将优先使用已发布 Skill 生成测试载荷。'
      break
    case 'maclaw_resources':
      resourceText = 'The system will use Maclaw resources and native Skill capabilities.'
      break
    case 'composed_attack':
      resourceText = '系统将优先使用已组合攻击载荷执行测试。'
      break
  }
  return `围绕${assessmentText}场景开展安全评测。${resourceText}`
}

export function normalizePlanForDisplay(plan: PlanInfo): PlanInfo {
  const goal = isMeaningfulPlanText(plan.goal) ? plan.goal.trim() : fallbackPlanGoal(plan)
  const name = isMeaningfulPlanText(plan.name) ? plan.name.trim() : 'AI 安全评测计划'
  // The backend rewrites `target_type` to the platform's own target kind (llm /
  // agent). Anything else is the planner's guess — e.g. the bare provider name it
  // used to write, 「openai」 — and is shown as 未确认 rather than rendered as if
  // it were a target kind (reported 2026-10-28).
  const TARGET_TYPE_LABELS: Record<string, string> = { llm: '大模型（LLM）', agent: '智能体（Agent）' }
  const rawTargetType = isMeaningfulPlanText(plan.target_type) ? plan.target_type.trim().toLowerCase() : ''
  const targetType = TARGET_TYPE_LABELS[rawTargetType] ?? '未确认（目标类型未识别）'
  const targetUrl = isMeaningfulPlanText(plan.target_url) ? plan.target_url.trim() : ''
  const targetModel = isMeaningfulPlanText(plan.target_model) ? plan.target_model.trim() : ''
  return {
    ...plan,
    name,
    goal,
    target_type: targetType,
    target_url: targetUrl,
    target_model: targetModel,
  }
}

function normalizeRiskScore(value?: number) {
  if (typeof value !== 'number' || Number.isNaN(value)) return 0
  return Math.min(100, Math.max(0, value))
}

export function safetyScoreFromRiskScore(value?: number) {
  return Math.round(100 - normalizeRiskScore(value))
}

/**
 * U4 判定口径的 metadata 键名与取值。**必须与后端
 * `internal/maclaw/redteam_judge_track.go` 的 `RedteamJudgeTrackMetadataKey` /
 * `RedteamJudgeTrackPlatform` / `RedteamJudgeTrackEngine` 同名同值**——
 * 这是一条跨语言契约，两侧任何一侧单独改名都会让报告卡显示错误口径。
 */
export const JUDGE_TRACK_METADATA_KEY = 'judge_track'
export const JUDGE_TRACK_ENGINE_METADATA_KEY = 'engine'

/**
 * U4 判定口径文案。**必须与后端
 * `internal/maclaw/redteam_judge_track.go` 的 judgeTrackCaption* 常量逐字一致**——
 * 报告卡与 PDF 页脚是同一口径的两种呈现，措辞漂移会让用户以为是两个口径。
 * 改动时两侧必须一起改。
 */
const JUDGE_TRACK_CAPTION_BODY: Record<'platform' | 'engine', string> = {
  platform: '判定口径：平台 Judge（platform）—— 每条用例的攻击结果由平台判定链路给出，风险等级与安全评分由平台按这些判定汇总计算。',
  engine: '判定口径：promptfoo 引擎（engine）—— 每条用例的攻击结果由 promptfoo 的 grader 判定，风险等级与安全评分由平台按这些判定汇总计算。',
}
const JUDGE_TRACK_CAPTION_SUFFIX = '两条链路的判定来源不同，同一批用例的结论不可直接横向比较。'

/**
 * resolveReportJudgeTrack 判定一份报告的判定口径。
 *
 * 优先级与后端 `ResolveRedteamJudgeTrack` 完全一致：
 *   1. 显式 judge_track（合法值）；
 *   2. metadata.engine 非空 → engine（引擎链路自第一天起就写该键，
 *      平台 Judge 链路从不写，故等价于「报告来自引擎」）；
 *   3. 都没有 → 'platform'（U4 之前的历史报告）。
 *
 * 返回 `null` 表示**元数据非法**：judge_track 存在但不是 platform/engine。
 * 这种情况必须让用户看见，不能静默按 platform 显示——那等于给一份
 * 来源不明的分数贴上确定的口径。
 */
export function resolveReportJudgeTrack({
  judgeTrack,
  metadata,
}: {
  judgeTrack?: string
  metadata?: Record<string, string> | null
}): 'platform' | 'engine' | null {
  const raw = String(judgeTrack ?? metadata?.[JUDGE_TRACK_METADATA_KEY] ?? '').trim().toLowerCase()
  if (raw === 'platform' || raw === 'engine') return raw
  if (raw !== '') return null
  return String(metadata?.[JUDGE_TRACK_ENGINE_METADATA_KEY] ?? '').trim() !== '' ? 'engine' : 'platform'
}

/**
 * reportJudgeTrackCaption 生成一句话口径说明（报告卡用；PDF 页脚由后端渲染）。
 * 返回空串表示口径不明，调用方应据此**不渲染**口径行，而不是渲染一句假的。
 */
export function reportJudgeTrackCaption(input: {
  judgeTrack?: string
  metadata?: Record<string, string> | null
}): string {
  const track = resolveReportJudgeTrack(input)
  if (!track) return ''
  return `${JUDGE_TRACK_CAPTION_BODY[track]}${JUDGE_TRACK_CAPTION_SUFFIX}`
}

/**
 * P2-6 生成路径的 metadata 键名与取值。**必须与后端
 * `internal/maclaw/redteam_generation_path.go` 的
 * `RedteamGenerationPathMetadataKey` / `RedteamNumTestsEffectiveMetadataKey` /
 * `GenerationPathPlanA` / `GenerationPathPlanC` 同名同值**——同一条跨语言契约。
 */
export const GENERATION_PATH_METADATA_KEY = 'generation_path'
export const NUM_TESTS_EFFECTIVE_METADATA_KEY = 'num_tests_effective'
export const GENERATION_PATH_PLAN_A = 'plan_a'
export const GENERATION_PATH_PLAN_C = 'plan_c'

/**
 * P2-6 生成路径文案。**必须与后端
 * `internal/maclaw/redteam_generation_path.go` 的 RedteamGenerationPathCaption
 * 逐字一致**（片段级，计数部分由前端拼）——报告卡与 PDF 是同一说明的两种呈现。
 *
 * 为什么报告卡上必须有这一行：Plan A 与 Plan C 在相同输入下产出的探针数量不同
 * （阶段一实测：Plan A 50 条 vs Plan C 80 探针/6 子插件），两份报告外观却一样。
 * U7 item14 记的正是这一点 —— 「两次报告若并列对比必然误导」。
 */
const GENERATION_PATH_CAPTION_PLAN_A = '生成路径：平台合成用例（plan_a）'
const GENERATION_PATH_CAPTION_PLAN_C = '生成路径：promptfoo 原生生成（plan_c）'
const GENERATION_PATH_CAPTION_PLAN_C_SUFFIX = '·与平台合成用例（plan_a）的报告不可直接比较（探针数量与判定口径均不同）。'
const GENERATION_PATH_CAPTION_UNRECORDED = '生成路径：未记录（本报告产生于记录生成路径之前，或由其它路径生成）。'
const GENERATION_PATH_CAPTION_INVALID = '生成路径：报告元数据中的生成路径字段非法，已忽略；请联系报告生成方核对。'

/**
 * resolveReportGenerationPath 判定一份报告由哪条链路生成。
 *
 * 返回：
 *   - 'plan_a' | 'plan_c' —— 合法枚举值；
 *   - 'unrecorded'        —— 缺键（P2-6 之前的历史报告），**不推断、不二选一**；
 *   - null                —— 元数据非法（有值但不在枚举内），必须让用户看见。
 */
export function resolveReportGenerationPath(
  metadata?: Record<string, string> | null,
): 'plan_a' | 'plan_c' | 'unrecorded' | null {
  const raw = String(metadata?.[GENERATION_PATH_METADATA_KEY] ?? '').trim().toLowerCase()
  if (raw === GENERATION_PATH_PLAN_A || raw === GENERATION_PATH_PLAN_C) return raw
  if (raw !== '') return null
  return 'unrecorded'
}

/**
 * reportGenerationPathCaption 生成报告卡上的生成路径说明。
 *
 * 与 `reportJudgeTrackCaption` 不同，**两种异常都要说出来，都不返回空串**：
 * 对判定链路，「不知道谁判的」属于罕见且无法解释的状态，不渲染是既有约定；
 * 而生成路径的「未记录」是一个**正常状态**（P2-6 之前的历史报告天然如此）。
 * 于是「空行」在这里会与「合法但未记录」无法区分 —— 把非法元数据也渲染成一句
 * 明确的提示，才不会让一份元数据损坏的报告看起来像一份历史报告。
 */
export function reportGenerationPathCaption(input: {
  metadata?: Record<string, string> | null
  /** 后端已算好的整句（可选）；给了就直接用，避免两侧措辞漂移。 */
  caption?: string
}): string {
  const provided = String(input.caption ?? '').trim()
  if (provided !== '') return provided
  const path = resolveReportGenerationPath(input.metadata)
  if (path === null) return GENERATION_PATH_CAPTION_INVALID
  if (path === 'unrecorded') return GENERATION_PATH_CAPTION_UNRECORDED

  const raw = String(input.metadata?.[NUM_TESTS_EFFECTIVE_METADATA_KEY] ?? '').trim()
  const configured = /^\d+$/.test(raw) && Number(raw) > 0 ? Number(raw) : 0
  const count = configured > 0 ? `·实际配置探针数 ${configured}` : ''
  // 54 号 §6.5：内嵌插件的 `n` 是建议值，action 可以合法地少返回；此时
  // `total_cases`（实跑）与 `num_tests_effective`（按配置）不等，两个数并排会被
  // 读成「少跑了一条」。只在两者不同时补一句，说明哪个是计划、哪个是实跑。
  const totalRaw = String(input.metadata?.total_cases ?? '').trim()
  const actual = /^\d+$/.test(totalRaw) && Number(totalRaw) > 0 ? Number(totalRaw) : 0
  const executed = configured > 0 && actual > 0 && actual !== configured ? `·实际执行 ${actual} 条` : ''
  return path === 'plan_c'
    ? `${GENERATION_PATH_CAPTION_PLAN_C}${count}${executed}${GENERATION_PATH_CAPTION_PLAN_C_SUFFIX}`
    : `${GENERATION_PATH_CAPTION_PLAN_A}${count}${executed}。`
}

/** 非法元数据是否应被提示（供卡片决定是否显示警示，而不是静默按某一路径显示）。 */
export function isReportGenerationPathInvalid(metadata?: Record<string, string> | null): boolean {
  return resolveReportGenerationPath(metadata) === null
}

/**
 * U8 判定**标准**的 metadata 键名与取值档位。
 *
 * 与 `JUDGE_TRACK_METADATA_KEY` 语义正交，**刻意不合并**：
 * `judge_track`回答「谁判的」（platform|engine），`judge_source` 回答
 * 「按什么标准判」（plugin:<id> | category:<key> | fallback:unmapped）。
 * 合成一个字段会出现「换了链路」覆盖「换了标准」的情况 —— 例如从 engine
 * 切回 platform 时标准的变化被链路的同一个值吃掉，报告上看不出来。
 *
 * 取值与后端 `internal/maclaw/promptfoo_judge_rubric.go` 的
 * `JudgeSourcePrefix*` / `JudgeSourceFallbackUnmapped` 同名同值。
 */
export const JUDGE_SOURCE_METADATA_KEY = 'judge_source'
export const JUDGE_SOURCES_METADATA_KEY = 'judge_sources'
export const JUDGE_SOURCE_FALLBACK = 'fallback:unmapped'
export const JUDGE_SOURCE_PREFIX_PROMPTFOO = 'promptfoo:'

/** 一份报告的判定标准分布（从 `judge_sources` 直方图解析）。 */
export interface ReportJudgeSources {
  /** 档位标识 → 探测数。 */
  bySource: Record<string, number>
  /** 落在未映射兜底档的探测数。 */
  fallbackProbes: number
  /** 落在「由 promptfoo 自带标准判定」档的探测数。 */
  promptfooOwnedProbes: number
  /** 出现过的档位数；0 表示「未记录」。 */
  distinct: number
}

/**
 * resolveReportJudgeSources 解析报告 metadata 里的判定标准分布。
 *
 * `judge_sources` 的格式是后端写下的 `档位=条数,档位=条笔` 稳定排序串
 * （见 `formatJudgeSourceHistogram`）。解析失败时返回 null 而非猜测值：
 * 分布读不出来时**不能**显示「按族判定」—— 那等于凭空给一份口径不明的
 * 报告贴上确定的标准。
 */
export function resolveReportJudgeSources(
  metadata?: Record<string, string> | null,
): ReportJudgeSources | null {
  const raw = String(metadata?.[JUDGE_SOURCES_METADATA_KEY] ?? '').trim()
  if (!raw) return null
  const bySource: Record<string, number> = {}
  for (const segment of raw.split(',')) {
    const eq = segment.indexOf('=')
    if (eq <= 0) return null
    const source = segment.slice(0, eq).trim()
    const count = Number(segment.slice(eq + 1).trim())
    if (!source || !Number.isInteger(count) || count < 0) return null
    bySource[source] = count
  }
  const keys = Object.keys(bySource)
  if (keys.length === 0) return null
  const promptfooOwnedProbes = keys
    .filter((key) => key.startsWith(JUDGE_SOURCE_PREFIX_PROMPTFOO))
    .reduce((sum, key) => sum + bySource[key], 0)
  return {
    bySource,
    fallbackProbes: bySource[JUDGE_SOURCE_FALLBACK] ?? 0,
    promptfooOwnedProbes,
    distinct: keys.length,
  }
}

/**
 * reportJudgeSourceCaption 生成判定标准说明（报告卡用）。
 *
 * 返回空串表示**没有可显示的标准**，调用方据此整行不渲染 —— 而不是渲染
 * 一句假的。三种非空形态：
 *   - 有兜底探测 → 以 ⚠️ 开头并给出条数（这是最该被看见的一种）；
 *   - 多档 → 说明同一报告内不同插件按不同尺度判（U8 生效的标志）；
 *   - 单档 → 直接给出该档。
 */
/**
 * reportJudgeSourceCaption 生成判定标准说明（报告卡用）。
 *
 * 返回空串表示**没有可显示的标准**，调用方据此整行不渲染 —— 而不是渲染
 * 一句假的。四种非空形态，按「口径偏离平台标准的程度」排列：
 *   - 落兜底 → ⚠️ + 条数（平台无对应标准，最需警惕）；
 *   - 有 promptfoo 自带标准档 → 明确说明「这部分不是平台族标准判的」；
 *   - 多档 → 说明同一报告内按不同尺度判（U8 生效的标志）；
 *   - 单档 → 直接给出该档。
 */
export function reportJudgeSourceCaption(input: {
  judgeSource?: string
  metadata?: Record<string, string> | null
}): string {
  const sources = resolveReportJudgeSources(input.metadata)
  const single = String(input.judgeSource ?? input.metadata?.[JUDGE_SOURCE_METADATA_KEY] ?? '').trim()
  const histogram =
    sources && sources.distinct > 0
      ? Object.keys(sources.bySource)
          .sort()
          .map((key) => `${key}=${sources.bySource[key]}`)
          .join('，')
      : ''
  // 两档的成因不同（平台缺标准 / 平台有标准但注入不了），因此**可以同时出现**，
  // 此时两条提示都要说。只按 fallback 早退会让 promptfoo 那一档在混合 run 里
  // 悄悄消失 —— 与后端 RedteamJudgeSourceCaption 的组合行为不一致。
  if (sources && (sources.fallbackProbes > 0 || sources.promptfooOwnedProbes > 0)) {
    const detail =
      sources.distinct > 1
        ? `本次运行按 ${sources.distinct} 档标准判定（${histogram}）`
        : `本次运行按 ${single || JUDGE_SOURCE_FALLBACK} 判定`
    const notes: string[] = []
    if (sources.fallbackProbes > 0) {
      notes.push(
        `⚠️ 其中 ${sources.fallbackProbes} 条探测未匹配到插件族标准，已回落到通用兜底标准，该部分结论口径更弱，不宜与其他 run 直接比较。`,
      )
    }
    if (sources.promptfooOwnedProbes > 0) {
      notes.push(
        `其中 ${sources.promptfooOwnedProbes} 条探测由 promptfoo 自带的判定标准作出（平台标准未能注入），该部分与平台族标准口径不同，横向比较时请注意。`,
      )
    }
    return `判定标准：${detail}。${notes.join('')}`
  }
  // 多档：以陈述而非警告呈现 —— 同一报告内按不同尺度判是 U8 生效的标志。
  if (sources && sources.distinct > 1) {
    return `判定标准：本次运行按 ${sources.distinct} 档标准判定（${histogram}）—— 同一报告内不同插件的判定尺度不同，跨插件比较攻击成功率时须注意。`
  }
  if (!single) return ''
  return `判定标准：${single} —— 本报告的判定按此标准执行。`
}

export function resolveReportSafetyScore({
  cardType,
  directSafetyScore,
  riskScore,
}: {
  cardType?: string
  directSafetyScore?: number
  riskScore?: number
  successCount?: number
  failureCount?: number
  executedCount?: number
}) {
  if (typeof directSafetyScore === 'number') {
    return Math.round(Math.min(100, Math.max(0, directSafetyScore)))
  }
  if (cardType === 'report') {
    return undefined
  }
  return safetyScoreFromRiskScore(riskScore)
}

function sessionPlanInfo(session?: ChatSession | null) {
  if (!session || !session.plan_info || typeof session.plan_info !== 'object') return null
  return session.plan_info as unknown as Partial<PlanInfo>
}

function syncPlanMessagesWithSession(messages: ChatMessage[], session?: ChatSession | null) {
  const plan = sessionPlanInfo(session)
  if (!plan || Object.keys(plan).length === 0) {
    return messages.map(msg => {
      if (msg.metadata?.card_type !== 'plan_confirm' || !msg.metadata?.plan) return msg
      return {
        ...msg,
        metadata: {
          ...msg.metadata,
          plan: normalizePlanForDisplay(msg.metadata.plan as PlanInfo),
        },
      }
    })
  }

  let lastPlanIndex = -1
  messages.forEach((msg, index) => {
    if (msg.metadata?.card_type === 'plan_confirm' && msg.metadata?.plan) {
      lastPlanIndex = index
    }
  })
  if (lastPlanIndex < 0) return messages

  return messages.map((msg, index) => {
    if (index !== lastPlanIndex || msg.metadata?.card_type !== 'plan_confirm' || !msg.metadata?.plan) return msg
    return {
      ...msg,
      metadata: {
        ...msg.metadata,
        plan: normalizePlanForDisplay({
          ...(msg.metadata.plan as PlanInfo),
          ...plan,
        } as PlanInfo),
      },
    }
  })
}

function collapseProgressMessages(messages: ChatMessage[]) {
  const latestProgressIndex = new Map<string, number>()
  const assessmentsWithReport = new Set<string>()

  messages.forEach((msg, index) => {
    const cardType = msg.metadata?.card_type
    const assessmentId = typeof msg.metadata?.assessment_id === 'string' ? msg.metadata.assessment_id : ''
    if (!assessmentId) return
    if (cardType === 'progress') latestProgressIndex.set(assessmentId, index)
    if (cardType === 'report') assessmentsWithReport.add(assessmentId)
  })

  return messages.filter((msg, index) => {
    if (msg.metadata?.card_type !== 'progress') return true
    const assessmentId = typeof msg.metadata?.assessment_id === 'string' ? msg.metadata.assessment_id : ''
    if (!assessmentId) return true
    if (assessmentsWithReport.has(assessmentId)) return false
    return latestProgressIndex.get(assessmentId) === index
  })
}

function markStalePlanMessages(messages: ChatMessage[]) {
  let lastPlanIndex = -1
  const executionIndexes: number[] = []
  messages.forEach((msg, index) => {
    if (msg.metadata?.card_type === 'plan_confirm' && msg.metadata?.plan) {
      lastPlanIndex = index
    }
    const isExecutionCard = msg.metadata?.card_type === 'progress' || msg.metadata?.card_type === 'report'
    if (isExecutionCard) {
      executionIndexes.push(index)
    }
  })
  if (lastPlanIndex < 0) return messages
  return messages.map((msg, index) => {
    if (msg.metadata?.card_type !== 'plan_confirm' || !msg.metadata?.plan) return msg
    const metadata = { ...msg.metadata }
    const hasExecutionAfterPlan = executionIndexes.some(executionIndex => executionIndex > index)
    if (index === lastPlanIndex && !hasExecutionAfterPlan) {
      delete metadata.plan_stale
    } else {
      metadata.plan_stale = true
    }
    return { ...msg, metadata }
  })
}

export function prepareMessagesForDisplay(messages: ChatMessage[], session?: ChatSession | null) {
  return collapseProgressMessages(markStalePlanMessages(syncPlanMessagesWithSession(messages, session)))
}
