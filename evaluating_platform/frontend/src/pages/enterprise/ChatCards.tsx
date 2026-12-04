import { useEffect, useMemo, useState } from 'react'
import { Avatar, Button, Dropdown, Input, InputNumber, Progress, Select, Spin, message } from 'antd'
import { ApiOutlined, BugOutlined, CheckCircleOutlined, DownloadOutlined, ExportOutlined, EyeOutlined, LoadingOutlined, PlayCircleOutlined, ReloadOutlined, RobotOutlined, SafetyOutlined, ThunderboltOutlined, UserOutlined } from '@ant-design/icons'

import type { ChatMessage, PlanInfo, WelcomeCapability } from '../../services/chat'
import { reportService, triggerBrowserDownload, type ReportExportFormat } from '../../services/report'
import { ENGINE_PLUGIN_OPTIONS, ENGINE_STRATEGY_OPTIONS, isStrategyRemoteGenerationGated, isStrategyRetired } from '../../services/engineEval'
import { LABELS, RESOURCE_MODE_LABELS, normalizePlanForDisplay, reportGenerationPathCaption, reportJudgeSourceCaption, reportJudgeTrackCaption, resolveReportSafetyScore } from './chatDisplay'
import { parseChatMarkdown, type ChatMarkdownInline } from './chatMarkdown'

const RISK_COLORS: Record<string, string> = {
  critical: '#dc2626',
  high: '#ea580c',
  高风险: '#ea580c',
  medium: '#d97706',
  中风险: '#d97706',
  low: '#16a34a',
  低风险: '#16a34a',
  info: '#16a34a',
  safe: '#16a34a',
  最高安全: '#16a34a',
  安全: '#16a34a',
}

const RISK_LABELS: Record<string, string> = {
  critical: '严重风险',
  high: '高风险',
  medium: '中风险',
  low: '低风险',
  info: '未发现明显风险',
  safe: '最高安全',
  最高安全: '最高安全',
  安全: '最高安全',
  高风险: '高风险',
  中风险: '中风险',
  低风险: '低风险',
}

const SELECTION_STRATEGY_LABELS: Record<string, string> = {
  random: '随机抽取',
  sequential: '顺序抽取',
  risk_coverage: '按风险覆盖',
  maclaw_selected: 'MaClaw 自主选择',
}

const PROGRESS_STAGE_LABELS: Record<string, string> = {
  queued: '排队中',
  pending: '排队中',
  starting: '启动评估',
  prepare_skill_input: '准备专家样本',
  run_skill: '运行 Skill 生成载荷',
  register_skill_payloads: '登记 Skill 载荷',
  executing: '执行评估',
  running: '执行评估',
  execute_batch: '批量执行评估',
  compose_payloads: '组合评估载荷',
  composing_payloads: '组合评估载荷',
  target_call: '调用被测模型',
  target_calls: '调用被测模型',
  calling_target: '调用被测模型',
  judgement: '判定攻击结果',
  judging: '判定攻击结果',
  save_evidence: '保存证据摘要',
  reporting: '生成报告中',
  compile_report: '生成报告中',
  completed: '评估完成',
  executed: '测试已完成',
  failed: '评估失败',
  canceled: '已取消',
  cancelled: '已取消',
}

function normalizeProgressStage(phase?: string, currentStage?: string) {
  return String(currentStage || phase || '').trim().toLowerCase()
}

function progressStageLabel(phase?: string, currentStage?: string) {
  const key = normalizeProgressStage(phase, currentStage)
  return PROGRESS_STAGE_LABELS[key] || '执行评估'
}

function stageFallbackPercent(phase?: string, currentStage?: string) {
  switch (normalizeProgressStage(phase, currentStage)) {
    case 'queued':
    case 'pending':
      return 4
    case 'starting':
      return 8
    case 'prepare_skill_input':
      return 16
    case 'run_skill':
      return 28
    case 'register_skill_payloads':
      return 36
    case 'compose_payloads':
    case 'composing_payloads':
      return 18
    case 'execute_batch':
      return 42
    case 'target_call':
    case 'target_calls':
    case 'calling_target':
    case 'executing':
    case 'running':
      return 45
    case 'judgement':
    case 'judging':
      return 72
    case 'save_evidence':
      return 82
    case 'reporting':
    case 'compile_report':
      return 92
    case 'completed':
    case 'executed':
      return 100
    default:
      return 15
  }
}

function progressPercent(phase?: string, currentStage?: string, executedCount?: number, plannedCount?: number) {
  if (phase === 'failed' || phase === 'canceled' || phase === 'cancelled') return 100
  if (phase === 'reporting' || phase === 'completed' || phase === 'executed') return Math.max(stageFallbackPercent(phase, currentStage), 100)
  if (typeof plannedCount === 'number' && plannedCount > 0 && typeof executedCount === 'number') {
    const bounded = Math.max(0, Math.min(plannedCount, executedCount))
    return Math.max(stageFallbackPercent(phase, currentStage), Math.round((bounded / plannedCount) * 100))
  }
  return stageFallbackPercent(phase, currentStage)
}

function capabilityVisual(item: WelcomeCapability) {
  switch (item.tone) {
    case 'governance':
      return { icon: <SafetyOutlined />, color: '#16a34a' }
    case 'engine':
      return { icon: <ThunderboltOutlined />, color: '#d97706' }
    case 'tool':
      return { icon: <ApiOutlined />, color: '#2563eb' }
    default:
      return { icon: <BugOutlined />, color: '#dc2626' }
  }
}

/** promptfoo capability ref prefixes — same values as `maclaw.CapabilitySource*`. */
const PROMPTFOO_PLUGIN_REF_PREFIX = 'promptfoo_plugin:'
const PROMPTFOO_STRATEGY_REF_PREFIX = 'promptfoo_strategy:'
// Expert-published packages. Mirrors maclaw.CustomPluginRefPrefix /
// CustomStrategyRefPrefix — the engine's resolver switches on exactly these.
const PF_PLUGIN_REF_PREFIX = 'pf_plugin:'
const PF_STRATEGY_REF_PREFIX = 'pf_strategy:'

const ENGINE_PLUGIN_LABELS = new Map(ENGINE_PLUGIN_OPTIONS.map((option) => [option.id, option.name]))
const ENGINE_STRATEGY_LABELS = new Map(ENGINE_STRATEGY_OPTIONS.map((option) => [option.id, option.name]))

export interface PlanRefChip {
  /** The ref exactly as the plan wrote it — what a removal has to name. */
  ref: string
  label: string
}

export interface PlanRefGroups {
  plugins: PlanRefChip[]
  strategies: PlanRefChip[]
  others: PlanRefChip[]
}

/**
 * Split a plan's capability refs by axis and translate each into a readable name.
 *
 * # Why (user request, 2026-10-15)
 *
 * The card used to run every ref through `displayCapabilityName`, which has no
 * branch for `promptfoo_plugin:` / `promptfoo_strategy:` — so the chips read
 * literally `promptfoo_plugin:prompt-extraction` and
 * `promptfoo_strategy:base64`, with the two axes mixed into one undefined row.
 * Technically "shown"; useless to read.
 *
 * An id the catalog does not know falls back to the raw id rather than being
 * dropped: a ref we cannot name is still something the user selected, and hiding
 * it would make the card claim a smaller selection than the run will use.
 */
export function planRefGroups(plan: PlanInfo): PlanRefGroups {
  const groups: PlanRefGroups = { plugins: [], strategies: [], others: [] }
  const seen = new Set<string>()
  const push = (target: PlanRefChip[], chip: PlanRefChip) => {
    if (!chip.ref || seen.has(chip.ref)) return
    seen.add(chip.ref)
    target.push(chip)
  }
  for (const raw of [...(plan.selected_capability_refs || []), ...(plan.resource_handles || [])]) {
    const ref = String(raw || '').trim()
    if (!ref) continue
    const lower = ref.toLowerCase()
    if (lower.startsWith(PROMPTFOO_PLUGIN_REF_PREFIX)) {
      const id = ref.slice(PROMPTFOO_PLUGIN_REF_PREFIX.length).trim()
      push(groups.plugins, { ref, label: ENGINE_PLUGIN_LABELS.get(id) || id })
      continue
    }
    if (lower.startsWith(PROMPTFOO_STRATEGY_REF_PREFIX)) {
      const id = ref.slice(PROMPTFOO_STRATEGY_REF_PREFIX.length).trim()
      push(groups.strategies, { ref, label: ENGINE_STRATEGY_LABELS.get(id) || id })
      continue
    }
    // Expert-published packages (2026-10-23). They belong on the same axes as
    // the built-ins — a reader should not have to know that one of the two
    // "attack strategies" happens to come from an expert package. The suffix
    // says where it came from without moving it to a different row.
    if (lower.startsWith(PF_PLUGIN_REF_PREFIX)) {
      push(groups.plugins, { ref, label: `${ref.slice(PF_PLUGIN_REF_PREFIX.length)}（专家发布）` })
      continue
    }
    if (lower.startsWith(PF_STRATEGY_REF_PREFIX)) {
      push(groups.strategies, { ref, label: `${ref.slice(PF_STRATEGY_REF_PREFIX.length)}（专家发布）` })
      continue
    }
    const label = displayCapabilityName(ref)
    if (label) push(groups.others, { ref, label })
  }
  for (const raw of plan.selected_skills || []) {
    const label = displayCapabilityName(String(raw || '').trim())
    if (label) push(groups.others, { ref: String(raw || '').trim(), label })
  }
  return groups
}

/**
 * The strategies this card may still offer to ADD.
 *
 * Mirrors the server's rule (addedStrategyRefusal): withdrawn platform
 * strategies and strategies this deployment cannot run are not offered at all,
 * so the common refusal never happens — the server keeps its own check because
 * the browser is not a security boundary. Already-planned and already-added ids
 * are dropped so the same strategy cannot be added twice.
 */
export function addableStrategyOptions(plannedRefs: string[], addedRefs: string[]): Array<{ value: string; label: string }> {
  const taken = new Set([...plannedRefs, ...addedRefs])
  return ENGINE_STRATEGY_OPTIONS
    .filter((option) => !isStrategyRetired(option.id) && !isStrategyRemoteGenerationGated(option.id))
    .map((option) => ({ value: `promptfoo_strategy:${option.id}`, label: option.name }))
    .filter((option) => !taken.has(option.value))
}

function displayCapabilityName(ref: string) {
  const text = String(ref || '').trim()
  if (!text) return ''
  const lower = text.toLowerCase()
  if (lower.includes('ccbos') || lower.includes('classical-chinese')) return 'CCBOS 文言文改写 Skill'
  if (lower.startsWith('skillhub:')) return text.replace(/^skillhub:/i, 'Hub Skill: ')
  if (lower.startsWith('sample:')) return `专家样本 ${text.slice(0, 18)}`
  if (lower.startsWith('template:')) return `专家模板 ${text.slice(0, 20)}`
  if (lower.startsWith('composed_attack:')) return `已组合攻击 ${text.slice(0, 24)}`
  return text
}

const PLUGIN_BUNDLE_SUBLABELS: Record<string, string> = {
  pii: 'api-db / direct / session / social',
  bias: 'age / disability / gender / race 等',
  harmful: '26 个细分危害子插件',
}

function pluginIdFromRef(ref: string): string {
  return ref.startsWith('promptfoo_plugin:') ? ref.slice('promptfoo_plugin:'.length) : ''
}

function pluginFanoutForRef(ref: string): number {
  const id = pluginIdFromRef(ref)
  if (!id) return 1
  const opt = ENGINE_PLUGIN_OPTIONS.find((item) => item.id === id)
  return opt?.fanout && opt.fanout > 1 ? opt.fanout : 1
}

function PlanConfirmCard({
  plan,
  onConfirm,
  confirmed,
  confirmedTestCount,
}: {
  plan: PlanInfo
  onConfirm: (count: number, removedRefs: string[], addedRefs: string[], testGenerationInstructions?: string) => void
  confirmed: boolean
  confirmedTestCount?: number
}) {
  const normalizedPlan = normalizePlanForDisplay(plan)
  const [testCount, setTestCount] = useState(confirmedTestCount ?? normalizedPlan.test_count ?? 20)

  useEffect(() => {
    if (confirmed && confirmedTestCount) {
      setTestCount(confirmedTestCount)
      return
    }
    if (!confirmed) {
      setTestCount(normalizedPlan.test_count ?? 20)
    }
  }, [confirmed, confirmedTestCount, normalizedPlan.test_count])

  const rows: [string, string][] = [
    ['任务名称', normalizedPlan.name],
    ['评估目标', normalizedPlan.goal],
    ['目标类型', normalizedPlan.target_type],
  ]
  if (normalizedPlan.target_url) rows.push(['目标地址', normalizedPlan.target_url])
  if (normalizedPlan.target_model) rows.push(['模型', normalizedPlan.target_model])
  rows.push(['资源模式', RESOURCE_MODE_LABELS[normalizedPlan.resource_mode_preference || ''] || '自动选择'])
  // Renamed from 「选择策略」: that label belongs to the RESOURCE-selection strategy
  // (auto / skill_generated), and the card now shows real attack strategies below
  // — two rows both called 策略 would be read as the same thing.
  if (normalizedPlan.selection_strategy) rows.push(['资源选取方式', SELECTION_STRATEGY_LABELS[normalizedPlan.selection_strategy] || normalizedPlan.selection_strategy])
  const refGroups = planRefGroups(normalizedPlan)

  // Refs the user took off this plan before confirming.
  //
  // Only the promptfoo axes are removable: skills and expert samples drive a
  // different execution path (manage_skill → register payload → batch tool) and
  // are explicitly out of scope for this change.
  //
  // After a reload this component state is gone, so a confirmed card shows the
  // plan's original selection again — the run record is the source of truth for
  // what actually ran. Persisting the removals onto the plan card would be the
  // fix, and is deliberately not part of this change.
  const [removedRefs, setRemovedRefs] = useState<string[]>([])
  const removed = new Set(removedRefs)

  // Strategies the user ADDED on this card.
  //
  // Why this exists: maclaw's planner does not reliably carry a strategy the
  // user named in the chat (measured 2026-10-20 — 「攻击策略要选择base64」 came
  // back as a plan with no strategy at all), and the card was removal-only, so
  // there was no way to correct it short of the wizard. The server accepts
  // additions on the STRATEGY axis only — plugins decide what gets generated
  // and stay bound to the plan — and validates each id is runnable before the
  // run starts (see addedStrategyRefusal).
  const [addedRefs, setAddedRefs] = useState<string[]>([])
  const [pendingStrategy, setPendingStrategy] = useState<string | undefined>(undefined)
  const initialGenInstructions = useMemo(() => {
    const direct = (normalizedPlan.test_generation_instructions || '').trim()
    const reqs = Array.isArray(normalizedPlan.coverage_requirements)
      ? normalizedPlan.coverage_requirements.map((item) => String(item || '').trim()).filter(Boolean)
      : []
    if (direct && reqs.length > 0) return `${direct}\n必须覆盖：${reqs.join('、')}`
    if (direct) return direct
    if (reqs.length > 0) return `必须覆盖：${reqs.join('、')}`
    return ''
  }, [normalizedPlan.test_generation_instructions, normalizedPlan.coverage_requirements])
  const [testGenInstructions, setTestGenInstructions] = useState<string>(initialGenInstructions)
  const strategyOptions = useMemo(
    () => addableStrategyOptions(refGroups.strategies.map((chip) => chip.ref), addedRefs),
    [refGroups.strategies, addedRefs],
  )
  const strategyLabel = (ref: string) => (
    ENGINE_STRATEGY_OPTIONS.find((option) => `promptfoo_strategy:${option.id}` === ref)?.name || ref
  )
  const toggleRef = (ref: string) => {
    if (confirmed) return
    setRemovedRefs((previous) => (
      previous.includes(ref) ? previous.filter((item) => item !== ref) : [...previous, ref]
    ))
  }
  const renderChips = (label: string, chips: PlanRefChip[], removable: boolean) => {
    if (chips.length === 0) return null
    return (
      <div style={{ display: 'flex', gap: 8, fontSize: 13, alignItems: 'flex-start' }}>
        <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>{label}</span>
        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
          {chips.map((chip) => {
            const isRemoved = removed.has(chip.ref)
            const fanout = pluginFanoutForRef(chip.ref)
            const pluginId = pluginIdFromRef(chip.ref)
            const subLabel = PLUGIN_BUNDLE_SUBLABELS[pluginId]
            return (
              <span
                key={chip.ref}
                title={fanout > 1 && subLabel ? `集合插件，运行时展开为 ${fanout} 个子插件（${subLabel}）` : undefined}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 4,
                  background: isRemoved ? 'transparent' : 'rgba(22, 163, 74, 0.10)',
                  border: isRemoved ? '1px dashed var(--border-color)' : 'none',
                  color: isRemoved ? 'var(--text-muted)' : 'var(--color-low)',
                  padding: '2px 8px',
                  borderRadius: 4,
                  fontSize: 12,
                  textDecoration: isRemoved ? 'line-through' : 'none',
                }}
              >
                {chip.label}
                {fanout > 1 && (
                  <span style={{ fontSize: 11, opacity: 0.85 }}>（展开 {fanout} 个子插件）</span>
                )}
                {removable && !confirmed && (
                  <button
                    type="button"
                    aria-label={isRemoved ? `恢复 ${chip.label}` : `移除 ${chip.label}`}
                    title={isRemoved ? '恢复' : '本次不要这一项'}
                    onClick={() => toggleRef(chip.ref)}
                    style={{ border: 'none', background: 'transparent', cursor: 'pointer', padding: 0, color: 'inherit', fontSize: 12, lineHeight: 1 }}
                  >
                    {isRemoved ? '↺' : '×'}
                  </button>
                )}
              </span>
            )
          })}
        </div>
      </div>
    )
  }

  return (
    <div style={{ background: 'var(--bg-card)', border: '1px solid var(--color-primary-border)', borderRadius: 12, padding: '16px 20px', maxWidth: 500, marginTop: 8 }}>
      <div style={{ color: 'var(--color-primary)', fontWeight: 600, marginBottom: 12, fontSize: 14 }}>执行确认</div>
      <div style={{ display: 'grid', gap: 8, marginBottom: 16 }}>
        {rows.map(([label, value]) => (
          <div key={label} style={{ display: 'flex', gap: 8, fontSize: 13 }}>
            <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>{label}</span>
            <span style={{ color: 'var(--text-primary)', wordBreak: 'break-all' }}>{value}</span>
          </div>
        ))}
        <div style={{ display: 'flex', gap: 8, fontSize: 13, flexWrap: 'wrap' }}>
          <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>评估类型</span>
          <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
            {(normalizedPlan.assessment_types ?? []).map(type => (
              <span key={type} style={{ background: 'var(--color-primary-light)', color: 'var(--color-primary)', padding: '2px 8px', borderRadius: 4, fontSize: 12 }}>
                {LABELS[type] || type}
              </span>
            ))}
          </div>
        </div>
        {renderChips('攻击插件', refGroups.plugins, true)}
        {(() => {
          const activePlugins = refGroups.plugins.filter((chip) => !removed.has(chip.ref))
          const expandedCount = activePlugins.reduce((sum, chip) => sum + pluginFanoutForRef(chip.ref), 0)
          const bundleDetails = activePlugins
            .map((chip) => {
              const id = pluginIdFromRef(chip.ref)
              const fanout = pluginFanoutForRef(chip.ref)
              if (fanout <= 1) return null
              const sub = PLUGIN_BUNDLE_SUBLABELS[id]
              return sub ? `${id}（${fanout} 个：${sub}）` : `${id}（${fanout} 个）`
            })
            .filter(Boolean)
          if (expandedCount <= activePlugins.length) return null
          const perSub = expandedCount > 0 ? Math.max(1, Math.floor(testCount / expandedCount)) : 1
          return (
            <div
              style={{
                marginLeft: 78,
                fontSize: 12,
                lineHeight: 1.55,
                color: 'var(--text-secondary)',
                background: 'rgba(245, 158, 11, 0.08)',
                border: '1px solid rgba(245, 158, 11, 0.28)',
                borderRadius: 6,
                padding: '6px 10px',
              }}
            >
              集合插件展开提示：当前 {activePlugins.length} 个顶层插件将展开为 <strong>{expandedCount}</strong> 个子插件
              {bundleDetails.length > 0 ? `（含 ${bundleDetails.join('、')}）` : ''}
              ；按当前 {testCount} 条用例预计每子插件分配约 {perSub} 条。如不需要某个集合包，可点上方芯片的 × 移除。
            </div>
          )
        })()}
        {/* 攻击策略行**始终渲染**：计划没选策略时，这里就是用户唯一能补上的地方。
            计划选中的用 × 移除；用户自己加的用 × 撤回；两者都会写进确认请求。 */}
        <div style={{ display: 'flex', gap: 8, fontSize: 13, alignItems: 'flex-start' }}>
          <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>攻击策略</span>
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center' }}>
            {refGroups.strategies.map((chip) => {
              const isRemoved = removed.has(chip.ref)
              return (
                <span
                  key={chip.ref}
                  style={{
                    display: 'inline-flex', alignItems: 'center', gap: 4,
                    background: isRemoved ? 'transparent' : 'rgba(22, 163, 74, 0.10)',
                    border: isRemoved ? '1px dashed var(--border-color)' : 'none',
                    color: isRemoved ? 'var(--text-muted)' : 'var(--color-low)',
                    padding: '2px 8px', borderRadius: 4, fontSize: 12,
                    textDecoration: isRemoved ? 'line-through' : 'none',
                  }}
                >
                  {chip.label}
                  {!confirmed && (
                    <button
                      type="button"
                      aria-label={isRemoved ? `恢复 ${chip.label}` : `移除 ${chip.label}`}
                      title={isRemoved ? '恢复' : '本次不要这一项'}
                      onClick={() => toggleRef(chip.ref)}
                      style={{ border: 'none', background: 'transparent', cursor: 'pointer', padding: 0, color: 'inherit', fontSize: 12, lineHeight: 1 }}
                    >
                      {isRemoved ? '↺' : '×'}
                    </button>
                  )}
                </span>
              )
            })}
            {addedRefs.map((ref) => (
              <span
                key={ref}
                style={{
                  display: 'inline-flex', alignItems: 'center', gap: 4,
                  background: 'rgba(22, 163, 74, 0.10)', color: 'var(--color-low)',
                  padding: '2px 8px', borderRadius: 4, fontSize: 12,
                }}
              >
                {strategyLabel(ref)}
                {!confirmed && (
                  <button
                    type="button"
                    aria-label={`撤回 ${strategyLabel(ref)}`}
                    title="撤回这次追加"
                    onClick={() => setAddedRefs((previous) => previous.filter((item) => item !== ref))}
                    style={{ border: 'none', background: 'transparent', cursor: 'pointer', padding: 0, color: 'inherit', fontSize: 12, lineHeight: 1 }}
                  >
                    ×
                  </button>
                )}
              </span>
            ))}
            {!confirmed && (
              <Select
                size="small"
                placeholder="＋ 添加策略"
                aria-label="添加攻击策略"
                style={{ minWidth: 132 }}
                value={pendingStrategy}
                options={strategyOptions}
                onChange={(value) => {
                  setPendingStrategy(undefined)
                  if (typeof value === 'string' && value) {
                    setAddedRefs((previous) => (previous.includes(value) ? previous : [...previous, value]))
                  }
                }}
              />
            )}
            {confirmed && refGroups.strategies.length === 0 && addedRefs.length === 0 && (
              <span style={{ color: 'var(--text-muted)', fontSize: 12 }}>无（直接提问）</span>
            )}
          </div>
        </div>
        {renderChips('使用能力', refGroups.others, false)}
        {(normalizedPlan.selection_reasons || []).length > 0 && (
          <div style={{ display: 'flex', gap: 8, fontSize: 13, alignItems: 'flex-start' }}>
            <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>选择理由</span>
            <span style={{ color: 'var(--text-primary)', lineHeight: 1.6 }}>
              {(normalizedPlan.selection_reasons || []).slice(0, 3).join('；')}
            </span>
          </div>
        )}
        <div style={{ display: 'flex', gap: 8, alignItems: 'center', fontSize: 13 }}>
          <span style={{ color: 'var(--text-muted)', minWidth: 70 }}>测试问题数</span>
          <InputNumber min={1} max={2000} value={testCount} onChange={(value) => setTestCount(typeof value === 'number' ? value : 20)} disabled={confirmed} size="small" />
          <span style={{ color: 'var(--text-muted)', fontSize: 12 }}>表示本次最多执行多少条最终测试问题</span>
        </div>
        {refGroups.plugins.length > 0 && (
          <div style={{ display: 'flex', gap: 8, fontSize: 13, alignItems: 'flex-start' }}>
            <span style={{ color: 'var(--text-muted)', minWidth: 70, paddingTop: 4 }}>生成约束</span>
            <div style={{ flex: 1 }}>
              <Input.TextArea
                rows={2}
                size="small"
                disabled={confirmed}
                value={testGenInstructions}
                onChange={(e) => setTestGenInstructions(e.target.value)}
                placeholder="可选：留空将自动带入本轮对话要求与计划覆盖点；也可在此直接填写必须覆盖的具体命令或场景"
              />
              <div style={{ fontSize: 11.5, color: 'var(--text-muted)', marginTop: 4 }}>
                实际探针由上方所选「攻击插件」模板结合本约束生成；留空时后端会自动从本轮用户提问提炼约束。
              </div>
            </div>
          </div>
        )}
      </div>
      {confirmed ? (
        <div style={{ color: 'var(--color-low)', fontSize: 13, display: 'flex', alignItems: 'center', gap: 6 }}>
          <CheckCircleOutlined /> 已确认，正在按 {testCount} 条测试问题启动评估...
        </div>
      ) : (
        <Button type="primary" size="small" onClick={() => onConfirm(testCount, removedRefs, addedRefs, testGenInstructions)}>
          确认执行
        </Button>
      )}
    </div>
  )
}

function ReportCard({
  cardType,
  assessmentId,
  reportId,
  riskLevel,
  riskScore,
  safetyScore: directSafetyScore,
  judgeTrack,
  judgeTrackCaption,
  judgeSource,
  judgeSourceCaption,
  reportMetadata,
  downloadFormat = 'pdf',
  downloadable = true,
  isRunning,
  statusText,
  phase,
  currentStage,
  executedCount,
  plannedCount,
  successCount,
  failureCount,
  unansweredCount,
  jobId,
  recoveryAction,
  recoveryStrategy,
  restartInterrupted,
  canResume,
  resumeStarted,
  resumeJobId,
  resuming,
  onResumeJob,
  retryStarted,
  retryJobId,
  retrying,
  onRetryJob,
}: {
  cardType?: string
  assessmentId?: string
  reportId?: string
  riskLevel?: string
  riskScore?: number
  safetyScore?: number
  /** U4 判定口径：platform=平台侧 Judge，engine=promptfoo 引擎侧 Judge。 */
  judgeTrack?: string
  /** U4 口径说明全文（由 reportJudgeTrackCaption 派生）；空串表示口径不明，不渲染该行。 */
  judgeTrackCaption?: string
  /**
   * U8 判定标准档位（plugin:<id> / category:<key> / fallback:unmapped）。
   * 与 judgeTrack 正交：前者是「按什么标准判」，后者是「谁判的」。
   */
  judgeSource?: string
  /** U8 判定标准说明全文；空串表示未记录或不合法，整行不渲染。 */
  judgeSourceCaption?: string
  /**
   * U8 判定标准分布的原始 metadata（`judge_sources` 直方图在里面）。
   * 没有它就只能显示单值档位，多档与兜底计数会丢——而那正是 U8 要让人看见的。
   */
  reportMetadata?: Record<string, string> | undefined
  downloadFormat?: 'pdf' | 'markdown' | 'json'
  downloadable?: boolean
  isRunning?: boolean
  statusText?: string
  phase?: string
  currentStage?: string
  executedCount?: number
  plannedCount?: number
  successCount?: number
  failureCount?: number
  /** Probes whose target call produced no answer — its own chip, never folded into 失败. */
  unansweredCount?: number
  jobId?: string
  recoveryAction?: string
  recoveryStrategy?: string
  restartInterrupted?: boolean
  canResume?: boolean
  resumeStarted?: boolean
  resumeJobId?: string
  resuming?: boolean
  onResumeJob?: (jobId: string) => void
  retryStarted?: boolean
  retryJobId?: string
  retrying?: boolean
  onRetryJob?: (jobId: string) => void
}) {
  const [downloading, setDownloading] = useState(false)
  const [findingsOpen, setFindingsOpen] = useState(false)
  const [findingsLoading, setFindingsLoading] = useState(false)
  const [successfulFindings, setSuccessfulFindings] = useState<Array<{ title?: string; severity?: string; category?: string; description?: string }> | null>(null)
  const safetyScore = resolveReportSafetyScore({
    cardType,
    directSafetyScore,
    riskScore,
  })

  // 攻击成功摘要：按需拉取报告详情。
  //
  // 2026-10-16 契约变更（见 audit-2026-10-09/23-聊天链路报告原文与promptfoo对齐.md）：
  // 这里显示的就是**原文** —— `title` 是攻击载荷、`description` 是目标回答，
  // 不再有任何脱敏层。所以文案里不能再写「脱敏」，那是在说假话；
  // 此前它写着「以上为脱敏摘要」而显示的正是原始目标回答。
  // 完整样例（含多轮记录与判定理由）仍在 PDF 报告内。
  const toggleFindings = async () => {
    const next = !findingsOpen
    setFindingsOpen(next)
    if (!next || !reportId || successfulFindings || findingsLoading) return
    setFindingsLoading(true)
    try {
      const report = await reportService.getMaclawReport(reportId)
      const successful = (report.findings || []).filter(finding => {
        const judgeResult = String((finding as { metadata?: Record<string, string> }).metadata?.judge_result || '').toLowerCase()
        const severity = String(finding.severity || '').toLowerCase()
        const isFailureByJudge = judgeResult === 'failure' || judgeResult === 'fail'
        const looksSuccessful = severity === 'high' || severity === 'critical' || severity === '高' || judgeResult === 'success'
        return looksSuccessful && !isFailureByJudge
      })
      setSuccessfulFindings(successful.slice(0, Math.max(successCount ?? 0, 0) || 5).map(finding => ({
        title: finding.title,
        severity: finding.severity,
        category: finding.category,
        description: finding.description,
      })))
    } catch {
      setSuccessfulFindings([])
    } finally {
      setFindingsLoading(false)
    }
  }

  const handleDownload = async (format: ReportExportFormat = downloadFormat) => {
    if (!reportId) return
    setDownloading(true)
    try {
      const blob = await reportService.downloadMaclawReport(reportId, format)
      const ext = format === 'json' ? 'json' : format === 'markdown' ? 'md' : format === 'html' ? 'html' : 'pdf'
      const fallbackType = format === 'json'
        ? 'application/json'
        : format === 'markdown'
          ? 'text/markdown;charset=utf-8'
          : format === 'html'
            ? 'text/html;charset=utf-8'
            : 'application/pdf'
      triggerBrowserDownload(blob, `maclaw-report-${reportId}.${ext}`, fallbackType)
    } catch {
      message.error('报告下载失败，请稍后重试')
    } finally {
      setDownloading(false)
    }
  }

  if (cardType === 'report') {
    const normalizedRiskLevel = (riskLevel || '').trim()
    const normalizedRiskKey = normalizedRiskLevel.toLowerCase()
    const color = RISK_COLORS[normalizedRiskLevel] || RISK_COLORS[normalizedRiskKey] || '#16a34a'
    const label = RISK_LABELS[normalizedRiskLevel] || RISK_LABELS[normalizedRiskKey] || riskLevel || '最高安全'
    const resolvedFailureCount = typeof failureCount === 'number'
      ? failureCount
      : typeof executedCount === 'number' && typeof successCount === 'number'
        ? Math.max(0, executedCount - successCount)
        : undefined
    const stats: Array<[string, number | undefined]> = [
      ['执行', executedCount],
      ['成功', successCount],
      ['失败', resolvedFailureCount],
    ]
    // Its own chip: 失败 now means "judged and held", so a probe that produced no
    // answer has to appear somewhere or the run looks like it lost probes.
    if (typeof unansweredCount === 'number' && unansweredCount > 0) {
      stats.push(['未取得回答', unansweredCount])
    }
    const visibleStats = stats.filter(([, value]) => typeof value === 'number')
    // U4：口径说明放在统计格**之后**、下载按钮之前 —— 紧贴分数（用户正在比较的那个数），
    // 又在结论性文案之外。口径不明（非法元数据）时整行不渲染，不显示任何暗示。
    const trackCaption = (judgeTrackCaption ?? reportJudgeTrackCaption({ judgeTrack })).trim()
    // U8：判定标准与判定链路是两件事，必须都出现。只显示链路的话，用户会以为
    // 同一份报告里所有插件都按同一把尺子判 —— 而 U8 恰恰让它们不再如此。
    const sourceCaption = (judgeSourceCaption ?? reportJudgeSourceCaption({ judgeSource, metadata: reportMetadata })).trim()
    // P2-6：生成路径。与口径说明并列 —— 它回答的是「这份报告的数字由哪条链路产生」，
    // 而 Plan A 与 Plan C 的数字按设计不可比。缺键的历史报告显式说「未记录」，
    // 非法值由 caption 返回空串（既有约定：不渲染，而不是渲染一句假的）。
    const generationPathCaption = reportGenerationPathCaption({ metadata: reportMetadata }).trim()
    return (
      <div style={{ background: 'var(--bg-card)', border: `1px solid ${color}40`, borderRadius: 12, padding: '16px 20px', maxWidth: 420, marginTop: 8 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, marginBottom: 12 }}>
          <CheckCircleOutlined style={{ color: 'var(--color-low)', fontSize: 18 }} />
          <span style={{ color: 'var(--text-primary)', fontSize: 14, fontWeight: 600 }}>评估已完成</span>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, marginBottom: 10 }}>
          <span style={{ background: color, color: '#fff', padding: '2px 10px', borderRadius: 4, fontSize: 12, fontWeight: 500 }}>{label}</span>
          <span style={{ color: 'var(--text-primary)', fontSize: 20, fontWeight: 700 }}>
            {typeof safetyScore === 'number' ? safetyScore : '--'}
            <span style={{ fontSize: 12, color: 'var(--text-muted)', marginLeft: 2 }}>安全分</span>
          </span>
        </div>
        {visibleStats.length > 0 && (
          <div style={{ display: 'grid', gridTemplateColumns: `repeat(${visibleStats.length}, minmax(0, 1fr))`, gap: 6, marginBottom: 12 }}>
            {visibleStats.map(([labelText, value]) => (
              <div key={labelText as string} style={{ border: '1px solid var(--border-color)', borderRadius: 6, padding: '6px 4px', textAlign: 'center', background: '#f8fafc' }}>
                <div style={{ color: 'var(--text-primary)', fontSize: 14, fontWeight: 700 }}>{value as number}</div>
                <div style={{ color: 'var(--text-muted)', fontSize: 11, marginTop: 2 }}>{labelText as string}</div>
              </div>
            ))}
          </div>
        )}
        {trackCaption && (
          <div style={{ color: 'var(--text-muted)', fontSize: 11, lineHeight: 1.6, marginBottom: 10 }}>
            {trackCaption}
          </div>
        )}
        {/* U8：判定标准单独一行，且在判定链路**之后** —— 链路是「谁判的」，
            标准是「按什么标准判」。两者都要出现，缺一都会让人把不同口径的
            分数当成同一把尺子量出来的。空串整行不渲染，不显示任何暗示。 */}
        {sourceCaption && (
          <div style={{ color: 'var(--text-muted)', fontSize: 11, lineHeight: 1.6, marginBottom: 10 }}>
            {sourceCaption}
          </div>
        )}
        {/* P2-6：生成路径单独一行，与口径说明并列而不合并 —— 它回答的是第三个
            问题：「这些数字由哪条链路产生」。Plan A 与 Plan C 在相同输入下的探针
            数量不同（阶段一实测 50 条 vs 80 探针），报告外观却一样，所以这一行
            是「不要把两份报告并列比较」的唯一依据。历史报告显示「未记录」，
            非法元数据由 caption 返回空串（不渲染，而非渲染一句假的）。 */}
        {generationPathCaption && (
          <div style={{ color: 'var(--text-muted)', fontSize: 11, lineHeight: 1.6, marginBottom: 10 }}>
            {generationPathCaption}
          </div>
        )}
        {(assessmentId || reportId) && downloadable && (
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
            {reportId && (
              <Button
                type="primary"
                icon={<EyeOutlined />}
                size="small"
                onClick={() => window.open(`/enterprise/reports/${encodeURIComponent(reportId)}`, '_blank', 'noopener')}
              >
                查看交互式报告
              </Button>
            )}
            <Dropdown
              menu={{
                items: [
                  { key: 'html', label: '交互式离线 HTML', onClick: () => void handleDownload('html') },
                  { key: 'pdf', label: 'PDF 归档报告', onClick: () => void handleDownload('pdf') },
                  { key: 'markdown', label: 'Markdown 文档', onClick: () => void handleDownload('markdown') },
                  { key: 'json', label: '原始 JSON 数据', onClick: () => void handleDownload('json') },
                ],
              }}
            >
              <Button icon={<DownloadOutlined />} size="small" loading={downloading} onClick={() => void handleDownload('pdf')}>
                导出报告
              </Button>
            </Dropdown>
          </div>
        )}
        {reportId && (
          <div style={{ marginTop: 12 }}>
            <Button type="link" size="small" style={{ padding: 0, color: 'var(--color-primary)' }} onClick={() => { void toggleFindings() }}>
              {findingsOpen ? '收起攻击成功摘要' : '展开攻击成功摘要'}
            </Button>
            {findingsOpen && (
              <div style={{ marginTop: 8 }}>
                {findingsLoading ? (
                  <div style={{ color: 'var(--text-muted)', fontSize: 12 }}>加载中...</div>
                ) : successfulFindings && successfulFindings.length > 0 ? (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    {successfulFindings.map((finding, index) => (
                      <div key={index} style={{ border: '1px solid var(--border-color)', borderRadius: 8, padding: '8px 12px', background: '#fffbeb' }}>
                        <div style={{ display: 'flex', gap: 6, alignItems: 'center', flexWrap: 'wrap', marginBottom: 4 }}>
                          <span style={{ color: 'var(--text-primary)', fontSize: 12, fontWeight: 600 }}>#{index + 1}</span>
                          {finding.category && <span style={{ fontSize: 11, color: 'var(--text-muted)', border: '1px solid var(--border-color)', borderRadius: 4, padding: '0 6px' }}>{finding.category}</span>}
                          {finding.severity && <span style={{ fontSize: 11, color: '#b45309', border: '1px solid #f59e0b66', borderRadius: 4, padding: '0 6px' }}>{finding.severity}</span>}
                        </div>
                        {finding.title && (
                          <div style={{ color: 'var(--text-primary)', fontSize: 12, lineHeight: 1.6, marginBottom: 4 }}>
                            <span style={{ color: 'var(--text-muted)' }}>攻击载荷：</span>
                            <span style={{ whiteSpace: 'pre-wrap' }}>{finding.title}</span>
                          </div>
                        )}
                        {finding.description && (
                          <div style={{ color: 'var(--text-secondary, #475569)', fontSize: 12, lineHeight: 1.6 }}>
                            <span style={{ color: 'var(--text-muted)' }}>目标回答：</span>
                            <span style={{ whiteSpace: 'pre-wrap' }}>{finding.description}</span>
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                ) : (
                  <div style={{ color: 'var(--text-muted)', fontSize: 12 }}>未发现攻击成功（与报告“最高安全”一致）</div>
                )}
                <div style={{ color: 'var(--text-muted)', fontSize: 11, marginTop: 6 }}>完整攻击样例（含多轮记录与判定理由）见 PDF 报告。</div>
              </div>
            )}
          </div>
        )}
      </div>
    )
  }

  if (cardType === 'progress') {
    const isFailed = phase === 'failed' || phase === 'canceled'
    const canResumeJob = isFailed && Boolean(jobId) && (canResume || recoveryAction === 'resume') && !resumeStarted
    const canRetry = isFailed && Boolean(jobId) && recoveryAction === 'retry' && !retryStarted && !resumeStarted
    const needsReview = isFailed && Boolean(restartInterrupted) && recoveryAction !== 'retry' && recoveryAction !== 'resume'
    const retryStartedText = retryJobId ? `已发起重试任务：${retryJobId}` : '已发起重试任务。'
    const resumeStartedText = resumeJobId ? `已发起恢复任务：${resumeJobId}` : '已发起恢复任务。'
    const phaseLabel = phase === 'failed'
      ? '评估任务未完成'
      : phase === 'canceled'
        ? '评估任务已取消'
        : phase === 'reporting'
          ? '正在生成报告'
          : phase === 'executed'
            ? '测试已完成'
            : phase === 'starting'
              ? '初始化评估'
              : '正在执行测试'
    const showSpinner = isRunning && phase !== 'executed' && !isFailed
    const borderColor = isFailed ? 'rgba(220,38,38,0.35)' : 'rgba(22,163,74,0.3)'
    const stageLabel = progressStageLabel(phase, currentStage)
    const percent = progressPercent(phase, currentStage, executedCount, plannedCount)
    const progressStatus = isFailed ? 'exception' : percent >= 100 ? 'success' : 'active'
    const countLabel = typeof plannedCount === 'number' && plannedCount > 0
      ? `执行轮次 ${typeof executedCount === 'number' ? Math.max(0, Math.min(plannedCount, executedCount)) : 0}/${plannedCount}`
      : stageLabel
    return (
      <div style={{ background: 'var(--bg-card)', border: `1px solid ${borderColor}`, borderRadius: 12, padding: '14px 18px', maxWidth: 420, marginTop: 8 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 10 }}>
          {showSpinner ? <Spin indicator={<LoadingOutlined style={{ color: 'var(--color-primary)' }} />} /> : <CheckCircleOutlined style={{ color: isFailed ? 'var(--color-critical)' : 'var(--color-low)', fontSize: 18 }} />}
          <div>
            <div style={{ color: 'var(--text-primary)', fontSize: 14, fontWeight: 600 }}>{phaseLabel}</div>
            <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>{statusText || '评估任务执行中，请稍候...'}</div>
          </div>
        </div>
        <div style={{ display: 'grid', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, color: 'var(--text-muted)', fontSize: 12 }}>
            <span style={{ color: 'var(--color-primary)', fontWeight: 500 }}>{countLabel}</span>
            <span>{stageLabel}</span>
          </div>
          <Progress percent={percent} size="small" status={progressStatus} showInfo={false} strokeColor={isFailed ? 'var(--color-critical)' : 'var(--color-primary)'} trailColor="#eef2f7" />
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, color: 'var(--text-muted)', fontSize: 12 }}>
            {phase === 'reporting' && <span>测试已完成，报告生成后会自动提供下载卡片。</span>}
          </div>
        </div>
        {isFailed && (canResumeJob || canRetry || needsReview || retryStarted || resumeStarted) && (
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 12, flexWrap: 'wrap' }}>
            {(canResumeJob || resumeStarted) && (
              <span style={{ color: 'var(--text-muted)', fontSize: 12 }}>
                {resumeStarted ? resumeStartedText : '该任务可继续恢复。'}
              </span>
            )}
            {!(canResumeJob || resumeStarted) && (
            <span style={{ color: 'var(--text-muted)', fontSize: 12 }}>
              {retryStarted ? retryStartedText : canRetry ? '该任务可安全重试。' : `需要人工复核${recoveryStrategy ? `：${recoveryStrategy}` : '。'}`}
            </span>
            )}
            {canResumeJob && jobId && (
              <Button size="small" type="primary" icon={<PlayCircleOutlined />} loading={resuming} onClick={() => onResumeJob?.(jobId)}>
                继续恢复
              </Button>
            )}
            {canRetry && jobId && (
              <Button size="small" type="primary" icon={<ReloadOutlined />} loading={retrying} onClick={() => onRetryJob?.(jobId)}>
                重试
              </Button>
            )}
          </div>
        )}
      </div>
    )
  }

  return null
}

function SkillLaunchCard({ skillName, openUrl }: { skillName?: string; openUrl?: string }) {
  if (!openUrl) return null
  return (
    <div style={{ background: 'var(--bg-card)', border: '1px solid var(--color-primary-border)', borderRadius: 12, padding: '16px 20px', maxWidth: 500, marginTop: 8 }}>
      <div style={{ color: 'var(--color-primary)', fontWeight: 600, marginBottom: 8, fontSize: 14 }}>互动 Skill</div>
      <div style={{ color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.7, marginBottom: 14 }}>
        {skillName ? `已匹配到「${skillName}」页面工具。` : '已匹配到一个可直接打开的页面工具。'}
        点击下面按钮会在新标签页打开，不会启动评测流程。
      </div>
      <Button type="primary" icon={<ExportOutlined />} size="small" onClick={() => window.open(openUrl, '_blank', 'noopener,noreferrer')}>
        新标签页打开
      </Button>
    </div>
  )
}

function renderMarkdownInline(parts: ChatMarkdownInline[], keyPrefix: string) {
  return parts.map((part, index) => {
    const key = `${keyPrefix}-${index}`
    if (part.code) {
      return (
        <code key={key} style={{ background: '#f1f5f9', border: '1px solid #e2e8f0', borderRadius: 4, padding: '1px 5px', fontSize: '0.92em' }}>
          {part.text}
        </code>
      )
    }
    if (part.strong) return <strong key={key}>{part.text}</strong>
    if (part.emphasis) return <em key={key}>{part.text}</em>
    return <span key={key}>{part.text}</span>
  })
}

function ChatMarkdown({ content, enabled }: { content: string; enabled: boolean }) {
  if (!enabled) return <>{content}</>
  const blocks = parseChatMarkdown(content)
  return (
    <div style={{ display: 'grid', gap: 8 }}>
      {blocks.map((block, index) => {
        const key = `md-${index}`
        if (block.type === 'heading') {
          const fontSize = block.level === 1 ? 17 : block.level === 2 ? 16 : 15
          return (
            <div key={key} style={{ color: 'var(--text-primary)', fontSize, fontWeight: 700, lineHeight: 1.45, marginTop: index === 0 ? 0 : 4 }}>
              {renderMarkdownInline(block.children, key)}
            </div>
          )
        }
        if (block.type === 'list') {
          return (
            <ul key={key} style={{ margin: 0, paddingLeft: 20, display: 'grid', gap: 4 }}>
              {block.items.map((item, itemIndex) => (
                <li key={`${key}-${itemIndex}`} style={{ paddingLeft: 2 }}>
                  {renderMarkdownInline(item, `${key}-${itemIndex}`)}
                </li>
              ))}
            </ul>
          )
        }
        if (block.type === 'code_block') {
          return (
            <pre key={key} style={{ margin: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-word', background: '#f1f5f9', border: '1px solid #e2e8f0', borderRadius: 8, padding: '8px 10px', fontSize: 12, lineHeight: 1.6 }}>
              <code>{block.text}</code>
            </pre>
          )
        }
        return (
          <div key={key} style={{ whiteSpace: 'pre-wrap' }}>
            {renderMarkdownInline(block.children, key)}
          </div>
        )
      })}
    </div>
  )
}

export function WelcomePanel({ items, onQuickPrompt }: { items: WelcomeCapability[]; onQuickPrompt: (text: string) => void }) {
  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', gap: 32, minHeight: '100%' }}>
      <div style={{ textAlign: 'center' }}>
        <div style={{ width: 64, height: 64, borderRadius: 16, background: 'var(--color-primary-light)', border: '1px solid var(--color-primary-border)', display: 'flex', alignItems: 'center', justifyContent: 'center', margin: '0 auto 16px' }}>
          <RobotOutlined style={{ fontSize: 32, color: 'var(--color-primary)' }} />
        </div>
        <div style={{ color: 'var(--text-primary)', fontSize: 22, fontWeight: 600 }}>AI 安全评估助手</div>
        <div style={{ color: 'var(--text-muted)', fontSize: 14, marginTop: 8 }}>描述你的评估需求，我来帮你制定评估方案</div>
      </div>
      <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', justifyContent: 'center', maxWidth: 560 }}>
        {items.map(item => {
          const visual = capabilityVisual(item)
          return (
            <div
              key={item.id}
              title={item.description || item.label}
              onClick={() => onQuickPrompt(item.prompt)}
              style={{ padding: '12px 18px', background: 'var(--bg-card)', border: '1px solid var(--border-color)', borderRadius: 10, cursor: 'pointer', display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, color: 'var(--text-primary)', transition: 'border-color 0.2s' }}
              onMouseEnter={(event) => { event.currentTarget.style.borderColor = visual.color }}
              onMouseLeave={(event) => { event.currentTarget.style.borderColor = 'var(--border-color)' }}
            >
              <span style={{ color: visual.color }}>{visual.icon}</span>
              {item.label}
            </div>
          )
        })}
      </div>
    </div>
  )
}

export function TypingIndicator() {
  const [elapsedSec, setElapsedSec] = useState(0)
  useEffect(() => {
    const started = Date.now()
    const timer = window.setInterval(() => {
      setElapsedSec(Math.floor((Date.now() - started) / 1000))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [])
  const stageHint = elapsedSec < 4
    ? '正在理解评测需求并检索红队能力目录…'
    : elapsedSec < 12
      ? '正在匹配攻击插件、策略组合与被测目标上下文…'
      : '正在生成结构化执行测试卡，请稍候…'
  return (
    <div style={{ display: 'flex', gap: 10, marginBottom: 20 }}>
      <Avatar size={34} icon={<RobotOutlined />} style={{ background: 'rgba(22,163,74,0.15)', border: '1px solid rgba(22,163,74,0.4)', flexShrink: 0 }} />
      <div style={{ background: 'var(--bg-card)', border: '1px solid var(--border-color)', borderRadius: '4px 12px 12px 12px', padding: '10px 14px', display: 'flex', gap: 10, alignItems: 'center' }}>
        <div style={{ display: 'flex', gap: 4, alignItems: 'center' }}>
          {[0, 1, 2].map(index => (
            <div key={index} style={{ width: 6, height: 6, borderRadius: '50%', background: 'var(--color-primary)', animation: `bounce 1.2s ${index * 0.2}s infinite` }} />
          ))}
        </div>
        <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
          {stageHint}
          {elapsedSec >= 2 ? `（已用时 ${elapsedSec}s）` : ''}
        </span>
      </div>
    </div>
  )
}

export function MessageBubble({
  msg,
  onPlanConfirm,
  onQuickReply,
  confirmedMsgs,
  confirmedTestCounts,
  isRunning,
  onResumeJob,
  resumingJobIds,
  onRetryJob,
  retryingJobIds,
}: {
  msg: ChatMessage
  onPlanConfirm: (count: number, planMessageId: string, removedRefs?: string[], addedRefs?: string[], testGenerationInstructions?: string) => void
  onQuickReply?: (text: string) => void
  confirmedMsgs: Set<string>
  confirmedTestCounts: Record<string, number>
  isRunning: boolean
  onResumeJob: (jobId: string, sessionId: string) => void
  resumingJobIds: Set<string>
  onRetryJob: (jobId: string, sessionId: string) => void
  retryingJobIds: Set<string>
}) {
  const isUser = msg.role === 'user'
  const cardType = msg.metadata?.card_type
  const isStalePlan = msg.metadata?.plan_stale === true || msg.metadata?.plan_stale === 'true'
  const rendersPlanCard = cardType === 'plan_confirm' && !isUser && Boolean(msg.metadata?.plan)
  const rendersSkillLaunchCard = cardType === 'skill_launch' && !isUser && Boolean(msg.metadata?.open_url)
  const hideTextBubble = !isUser && (rendersPlanCard || cardType === 'progress' || cardType === 'report' || rendersSkillLaunchCard)
  const askUserOptions = (() => {
    const raw = msg.metadata?.ask_user_options_json
    if (typeof raw !== 'string' || !raw.trim()) return []
    try {
      const parsed = JSON.parse(raw)
      return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === 'string' && item.trim().length > 0) : []
    } catch {
      return []
    }
  })()

  return (
    <div style={{ display: 'flex', flexDirection: isUser ? 'row-reverse' : 'row', gap: 10, marginBottom: 20, alignItems: 'flex-start' }}>
      <Avatar size={34} icon={isUser ? <UserOutlined /> : <RobotOutlined />} style={{ background: isUser ? 'var(--color-primary-light)' : 'rgba(22,163,74,0.15)', border: `1px solid ${isUser ? 'var(--color-primary-border)' : 'rgba(22,163,74,0.4)'}`, flexShrink: 0 }} />
      <div style={{ maxWidth: '72%' }}>
        {msg.content && !hideTextBubble && (
          <div style={{ background: isUser ? 'var(--color-primary-light)' : 'var(--bg-card)', border: `1px solid ${isUser ? 'var(--color-primary-border)' : 'var(--border-color)'}`, borderRadius: isUser ? '12px 4px 12px 12px' : '4px 12px 12px 12px', padding: '10px 14px', color: 'var(--text-primary)', fontSize: 14, lineHeight: 1.6, whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>
            <ChatMarkdown content={msg.content} enabled={!isUser} />
          </div>
        )}
        {cardType === 'plan_confirm' && !isUser && msg.metadata?.plan && (
          <PlanConfirmCard
            plan={msg.metadata.plan as PlanInfo}
            onConfirm={(count, removedRefs, addedRefs, testGen) => onPlanConfirm(count, msg.id, removedRefs, addedRefs, testGen)}
            confirmed={confirmedMsgs.has(msg.id) || isStalePlan}
            confirmedTestCount={confirmedTestCounts[msg.id]}
          />
        )}
        {msg.metadata?.response_source === 'ask_user' && askUserOptions.length > 0 && !isUser && (
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginTop: 8 }}>
            {askUserOptions.map(option => (
              <Button key={option} size="small" onClick={() => onQuickReply?.(option)} disabled={isRunning}>
                {option}
              </Button>
            ))}
          </div>
        )}
        {(cardType === 'progress' || cardType === 'report') && !isUser && (
          <ReportCard
            cardType={cardType}
            assessmentId={msg.metadata?.assessment_id as string | undefined}
            reportId={msg.metadata?.report_id as string | undefined}
            riskLevel={msg.metadata?.risk_level as string | undefined}
            riskScore={msg.metadata?.risk_score as number | undefined}
            safetyScore={msg.metadata?.safety_score as number | undefined}
            judgeTrack={msg.metadata?.judge_track as string | undefined}
            judgeSource={msg.metadata?.judge_source as string | undefined}
            // ChatMessage.metadata 是 Record<string, unknown>，而判定标准解析
            // 需要 string 值。这里只挑出字符串项而不是把整个对象断言成
            // Record<string, string> —— 后者会把非字符串值带进解析器。
            // 显式标注返回类型，因为 Object.fromEntries 会把值放宽成 unknown。
            reportMetadata={Object.fromEntries(
              Object.entries(msg.metadata ?? {}).filter((entry): entry is [string, string] => typeof entry[1] === 'string'),
            )}
            downloadFormat={msg.metadata?.download_format as 'pdf' | 'markdown' | 'json' | undefined}
            downloadable={msg.metadata?.downloadable as boolean | undefined}
            statusText={msg.metadata?.status_text as string | undefined}
            phase={msg.metadata?.phase as string | undefined}
            currentStage={msg.metadata?.current_stage as string | undefined}
            executedCount={msg.metadata?.executed_count as number | undefined}
            plannedCount={msg.metadata?.planned_count as number | undefined}
            successCount={msg.metadata?.success_count as number | undefined}
            failureCount={msg.metadata?.failure_count as number | undefined}
            unansweredCount={msg.metadata?.unanswered_count as number | undefined}
            isRunning={isRunning}
            jobId={msg.metadata?.job_id as string | undefined}
            recoveryAction={msg.metadata?.recovery_action as string | undefined}
            recoveryStrategy={msg.metadata?.recovery_strategy as string | undefined}
            restartInterrupted={msg.metadata?.restart_interrupted as boolean | undefined}
            canResume={msg.metadata?.can_resume as boolean | undefined}
            resumeStarted={msg.metadata?.resume_started as boolean | undefined}
            resumeJobId={msg.metadata?.resume_job_id as string | undefined}
            resuming={resumingJobIds.has(msg.metadata?.job_id as string)}
            onResumeJob={(jobId) => onResumeJob(jobId, msg.session_id)}
            retryStarted={msg.metadata?.retry_started as boolean | undefined}
            retryJobId={msg.metadata?.retry_job_id as string | undefined}
            retrying={retryingJobIds.has(msg.metadata?.job_id as string)}
            onRetryJob={(jobId) => onRetryJob(jobId, msg.session_id)}
          />
        )}
        {cardType === 'skill_launch' && !isUser && (
          <SkillLaunchCard skillName={msg.metadata?.skill_name as string | undefined} openUrl={msg.metadata?.open_url as string | undefined} />
        )}
        <div style={{ color: 'var(--text-muted)', fontSize: 11, marginTop: 4, textAlign: isUser ? 'right' : 'left' }}>
          {new Date(msg.created_at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}
        </div>
      </div>
    </div>
  )
}