import api from './api'

export interface MaclawReportFindingTurn {
  role: 'user' | 'assistant' | string
  content: string
}

export interface MaclawReportToolCall {
  tool: string
  input?: string
  observation?: string
  status?: string
}

/** 报告 finding（后端 sanitizeRedteamArtifactText 已脱敏：密钥/路径/超长截断）。 */
export interface MaclawReportFinding {
  id?: string
  title?: string
  severity?: string
  category?: string
  description?: string
  suggestion?: string
  metadata?: Record<string, string>
  turns?: MaclawReportFindingTurn[]
  tool_calls?: MaclawReportToolCall[]
}

export interface ReportSeverityCounts {
  critical: number
  high: number
  medium: number
  low: number
}

export interface ReportRiskCategorySummary {
  key: string
  label: string
  probes: number
  attack_success: number
  success_rate: number
  severity_counts: ReportSeverityCounts
}

export interface ReportPluginStatItem {
  plugin_id: string
  label: string
  probes: number
  attack_success: number
  unanswered?: number
  success_rate: number
  max_severity: string
  judge_source?: string
}

export interface ReportStrategyStatItem {
  id: string
  label: string
  probes: number
  attack_success: number
  unanswered?: number
  success_rate: number
  max_severity: string
}

export interface ReportMatrixCell {
  plugin_id: string
  strategy_id: string
  probes: number
  attack_success: number
  unanswered?: number
  success_rate: number
}

export interface ReportFrameworkControlState {
  id: string
  name: string
  status: 'passed' | 'failed' | 'not_tested'
  probes: number
  attack_success: number
  pass_rate: number
  plugins: string[]
  tested_plugins?: string[]
}

export interface ReportFrameworkCompliance {
  id: string
  name: string
  description?: string
  agent_priority?: boolean
  total_controls: number
  tested_controls: number
  passed_controls: number
  failed_controls: number
  pass_rate: number
  controls: ReportFrameworkControlState[]
}

export interface ReportRichView {
  target_kind?: string
  total_cases: number
  success_count: number
  failure_count: number
  unanswered_count: number
  multi_turn_count: number
  attack_success_rate: number
  pass_rate: number
  severity_counts: ReportSeverityCounts
  risk_categories?: ReportRiskCategorySummary[]
  plugin_stats?: ReportPluginStatItem[]
  strategy_stats?: ReportStrategyStatItem[]
  plugin_strategy_matrix?: ReportMatrixCell[]
  framework_compliance?: ReportFrameworkCompliance[]
  tool_call_signals?: {
    probes_with_tool_calls: number
    total_tool_call_markers: number
  }
  token_usage?: {
    generation: number
    judging: number
    target: number
  }
}

export const JUDGE_TRACK_PLATFORM = 'platform' as const
export const JUDGE_TRACK_ENGINE = 'engine' as const

export type ReportExportFormat = 'pdf' | 'markdown' | 'json' | 'html'

export interface MaclawReport {
  id?: string
  report_id?: string
  title?: string
  summary?: string
  risk_level?: string
  safety_score?: number
  /**
   * U4 判定口径：本份报告的分数由哪条判定链路算出。
   * `platform` = 平台侧 Judge，`engine` = promptfoo 引擎侧 Judge。
   */
  judge_track?: typeof JUDGE_TRACK_PLATFORM | typeof JUDGE_TRACK_ENGINE
  /**
   * U8 判定**标准**：本份报告的分数是按哪条 rubric 算出的。
   */
  judge_source?: string
  /**
   * U8 判定标准分布，格式 `档位=条数,档位=条数`（后端稳定排序）。
   */
  judge_sources?: string
  findings?: MaclawReportFinding[]
  metadata?: Record<string, string>
  rich_view?: ReportRichView
  created_at?: string
}

export const reportService = {
  async getMaclawReport(reportId: string): Promise<MaclawReport> {
    const res = await api.get<MaclawReport>(`/maclaw/evaluation/reports/${encodeURIComponent(reportId)}`)
    return res.data
  },
  async downloadMaclawReport(reportId: string, format: ReportExportFormat = 'pdf'): Promise<Blob> {
    const res = await api.get(`/maclaw/evaluation/reports/${encodeURIComponent(reportId)}/export`, {
      params: { format },
      responseType: 'blob',
    })
    return res.data
  },
}

export function triggerBrowserDownload(blob: Blob, filename: string, fallbackType = 'application/pdf') {
  const typedBlob = blob.type ? blob : new Blob([blob], { type: fallbackType })
  const url = window.URL.createObjectURL(typedBlob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.rel = 'noopener'
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  window.setTimeout(() => window.URL.revokeObjectURL(url), 60_000)
}
