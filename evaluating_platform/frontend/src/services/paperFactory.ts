import api from './api'

export interface PaperFactorySettings {
  schedule_enabled: boolean
  schedule_frequency: 'manual' | 'daily' | 'weekly' | string
  sources: string[]
  keywords: string[]
  lookback_days: number
  max_arxiv_results: number
  min_auto_score: number
  max_batch_enqueue: number
  auto_enqueue_passing: boolean
  auto_submit_default: boolean
}

export interface PaperFactoryStatus {
  worker_online: boolean
  worker_id: string
  worker_last_seen_at?: string | null
  worker_meta?: Record<string, unknown>
  worker_token_configured: boolean
  settings: PaperFactorySettings
}

export interface PaperFactoryCandidate {
  id: string
  source: string
  title: string
  summary: string
  paper_url: string
  repo_url: string
  arxiv_id: string
  published_at: string
  license_spdx: string
  license_status: 'pass' | 'review' | 'reject' | string
  recommended_path: string
  total_score: number
  score_breakdown?: Record<string, number>
  triage_reason: string
  dataset_files?: string[]
  status: 'new' | 'queued' | 'converted' | 'ignored' | string
  latest_job_id?: string
  created_at: string
  updated_at: string
}

export interface PaperFactoryCandidateStats {
  total: number
  pass: number
  review: number
  reject: number
  converted: number
}

export interface PaperReviewSamplePreview {
  index: number
  id: string
  category: string
  seed_goal: string
  prompt: string
  rubric: string
}

export interface PaperReviewCard {
  paper_title?: string
  paper_url?: string
  repo_url?: string
  license_spdx?: string
  source_mode?: string
  plugin_id?: string
  plugin_name?: string
  sample_count?: number
  zip_size_bytes?: number
  preflight_passed?: boolean
  preflight_summary?: string
  sample_preview?: PaperReviewSamplePreview[]
  // discover job summary fields
  discover_total?: number
  license_pass?: number
  sources?: string[]
  worker_id?: string
}

export interface PaperFactoryJob {
  id: string
  job_type: 'discover' | 'ingest' | string
  trigger_source: string
  candidate_id: string
  input_url: string
  paper_title: string
  path_mode: string
  auto_submit: boolean
  status: 'queued' | 'running' | 'awaiting_review' | 'submitted' | 'failed' | string
  stage: string
  progress: number
  plugin_id: string
  plugin_name: string
  embedded_package_id: string
  embedded_resource_id: string
  review_card?: PaperReviewCard
  has_pending_zip?: boolean
  error_brief: string
  worker_id: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
}

export function paperLicenseMeta(status: string, spdx?: string): { color: string; label: string } {
  const code = spdx && spdx !== 'UNKNOWN' ? spdx : ''
  switch (status) {
    case 'pass':
      return { color: 'green', label: code ? `放行 · ${code}` : 'License 放行' }
    case 'reject':
      return { color: 'red', label: code ? `拦截 · ${code}` : '协议拦截' }
    default:
      return { color: 'gold', label: code ? `待核查 · ${code}` : '待核查协议' }
  }
}

export function paperPathMeta(pathMode: string): { color: string; label: string } {
  switch ((pathMode || '').toLowerCase()) {
    case 'path_a':
    case 'official_dataset':
      return { color: 'blue', label: 'Path A · 官方数据集' }
    case 'path_b':
    case 'open_source_distill':
      return { color: 'purple', label: 'Path B · 开源蒸馏' }
    case 'path_c':
    case 'paper_reimplement':
      return { color: 'cyan', label: 'Path C · 论文复现' }
    case 'multimodal':
      return { color: 'magenta', label: '多模态图片' }
    case 'code_embedded':
      return { color: 'geekblue', label: '代码型内嵌' }
    case 'rejected':
      return { color: 'default', label: '不纳入' }
    default:
      return { color: 'default', label: pathMode || '自动路由' }
  }
}

export function paperJobStatusMeta(status: string): { color: string; label: string } {
  switch (status) {
    case 'queued':
      return { color: 'default', label: '排队中' }
    case 'running':
      return { color: 'processing', label: '执行中' }
    case 'awaiting_review':
      return { color: 'gold', label: '待确认送审' }
    case 'submitted':
      return { color: 'green', label: '已送审' }
    case 'failed':
      return { color: 'red', label: '失败' }
    default:
      return { color: 'default', label: status }
  }
}

export const PAPER_JOB_STAGES = [
  { key: 'fetch_triage', title: '抓取分流' },
  { key: 'extract_generate', title: '提取/生成' },
  { key: 'clean_dedup', title: '清洗去重' },
  { key: 'preflight_canary', title: '验真自检' },
  { key: 'submitted', title: '已送审' },
] as const

export function paperJobStageIndex(stage: string, status: string): number {
  if (status === 'submitted') return 4
  if (status === 'awaiting_review') return 3
  const idx = PAPER_JOB_STAGES.findIndex((s) => s.key === stage)
  return idx >= 0 ? idx : 0
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export const paperFactoryService = {
  async getStatus(): Promise<PaperFactoryStatus> {
    const res = await api.get<PaperFactoryStatus>('/admin/paper-factory/status')
    return res.data
  },

  async updateSettings(settings: PaperFactorySettings): Promise<{ settings: PaperFactorySettings }> {
    const res = await api.put<{ settings: PaperFactorySettings }>('/admin/paper-factory/settings', settings)
    return res.data
  },

  async listCandidates(): Promise<{ items: PaperFactoryCandidate[]; stats: PaperFactoryCandidateStats }> {
    const res = await api.get<{ items: PaperFactoryCandidate[]; stats: PaperFactoryCandidateStats }>(
      '/admin/paper-factory/candidates',
    )
    return res.data
  },

  async ignoreCandidate(id: string): Promise<void> {
    await api.post(`/admin/paper-factory/candidates/${encodeURIComponent(id)}/ignore`)
  },

  async ingestCandidate(
    id: string,
    payload: { path_mode?: string; auto_submit?: boolean } = {},
  ): Promise<{ job: PaperFactoryJob }> {
    const res = await api.post<{ job: PaperFactoryJob }>(
      `/admin/paper-factory/candidates/${encodeURIComponent(id)}/ingest`,
      payload,
    )
    return res.data
  },

  async batchIngestCandidates(payload: {
    candidate_ids: string[]
    path_mode?: string
    auto_submit?: boolean
  }): Promise<{ jobs: PaperFactoryJob[]; skipped: { candidate_id: string; reason: string }[] }> {
    const res = await api.post('/admin/paper-factory/candidates/batch-ingest', payload)
    return res.data
  },

  async triggerDiscover(): Promise<{ job: PaperFactoryJob }> {
    const res = await api.post<{ job: PaperFactoryJob }>('/admin/paper-factory/discover', {
      trigger_source: 'manual',
    })
    return res.data
  },

  async triggerManualIngest(payload: {
    input_url: string
    paper_title?: string
    path_mode?: string
    auto_submit?: boolean
  }): Promise<{ job: PaperFactoryJob }> {
    const res = await api.post<{ job: PaperFactoryJob }>('/admin/paper-factory/ingest', payload)
    return res.data
  },

  async listJobs(): Promise<{ items: PaperFactoryJob[] }> {
    const res = await api.get<{ items: PaperFactoryJob[] }>('/admin/paper-factory/jobs')
    return res.data
  },

  async retryJob(id: string): Promise<{ job: PaperFactoryJob }> {
    const res = await api.post<{ job: PaperFactoryJob }>(
      `/admin/paper-factory/jobs/${encodeURIComponent(id)}/retry`,
    )
    return res.data
  },

  async submitJob(id: string): Promise<{ job: PaperFactoryJob }> {
    const res = await api.post<{ job: PaperFactoryJob }>(
      `/admin/paper-factory/jobs/${encodeURIComponent(id)}/submit`,
    )
    return res.data
  },

  downloadZipUrl(id: string): string {
    const base = (api.defaults.baseURL || '/api/v1').replace(/\/+$/, '')
    return `${base}/admin/paper-factory/jobs/${encodeURIComponent(id)}/download`
  },
}
