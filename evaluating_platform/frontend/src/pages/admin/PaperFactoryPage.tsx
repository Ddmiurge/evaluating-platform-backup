import { useCallback, useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Drawer,
  Empty,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Statistic,
  Steps,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd'
import {
  CheckCircleOutlined,
  CloudDownloadOutlined,
  ExperimentOutlined,
  EyeOutlined,
  LinkOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  RocketOutlined,
  SendOutlined,
  SettingOutlined,
  SyncOutlined,
} from '@ant-design/icons'
import api from '../../services/api'
import {
  PAPER_JOB_STAGES,
  formatBytes,
  paperFactoryService,
  paperJobStageIndex,
  paperJobStatusMeta,
  paperLicenseMeta,
  paperPathMeta,
  type PaperFactoryCandidate,
  type PaperFactoryCandidateStats,
  type PaperFactoryJob,
  type PaperFactorySettings,
  type PaperFactoryStatus,
} from '../../services/paperFactory'
import { formatDate } from '../../utils/format'

const { Title, Text, Paragraph } = Typography

function extractErrorMessage(err: unknown, fallback: string): string {
  const resp = (err as { response?: { data?: { error?: string } } })?.response
  return resp?.data?.error || (err as Error)?.message || fallback
}

export function PaperFactoryPage() {
  const navigate = useNavigate()

  const [status, setStatus] = useState<PaperFactoryStatus | null>(null)
  const [candidates, setCandidates] = useState<PaperFactoryCandidate[]>([])
  const [stats, setStats] = useState<PaperFactoryCandidateStats>({
    total: 0,
    pass: 0,
    review: 0,
    reject: 0,
    converted: 0,
  })
  const [jobs, setJobs] = useState<PaperFactoryJob[]>([])
  const [loading, setLoading] = useState(false)
  const [activeTab, setActiveTab] = useState('candidates')

  // Quick manual feed bar state
  const [manualUrl, setManualUrl] = useState('')
  const [manualPathMode, setManualPathMode] = useState('auto')
  const [manualAutoSubmit, setManualAutoSubmit] = useState(true)
  const [manualSubmitting, setManualSubmitting] = useState(false)
  const [discovering, setDiscovering] = useState(false)

  // Candidate filters & batch selection
  const [sourceFilter, setSourceFilter] = useState<string>('all')
  const [pathFilter, setPathFilter] = useState<string>('all')
  const [onlyPassing, setOnlyPassing] = useState(false)
  const [hideIgnored, setHideIgnored] = useState(true)
  const [keyword, setKeyword] = useState('')
  const [selectedCandidateIds, setSelectedCandidateIds] = useState<string[]>([])
  const [batchSubmitting, setBatchSubmitting] = useState(false)

  // Job filter & drawers
  const [jobStatusFilter, setJobStatusFilter] = useState<string>('all')
  const [reviewDrawerJob, setReviewDrawerJob] = useState<PaperFactoryJob | null>(null)
  const [submittingJobId, setSubmittingJobId] = useState<string | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [savingSettings, setSavingSettings] = useState(false)
  const [settingsForm] = Form.useForm<PaperFactorySettings>()

  const loadAll = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    try {
      const [st, candResp, jobResp] = await Promise.all([
        paperFactoryService.getStatus(),
        paperFactoryService.listCandidates(),
        paperFactoryService.listJobs(),
      ])
      setStatus(st)
      setCandidates(candResp.items ?? [])
      if (candResp.stats) setStats(candResp.stats)
      setJobs(jobResp.items ?? [])
      setReviewDrawerJob((prev) => {
        if (!prev) return null
        return (jobResp.items ?? []).find((j) => j.id === prev.id) ?? prev
      })
    } catch (err) {
      if (!silent) message.error(extractErrorMessage(err, '加载论文插件工厂数据失败'))
    } finally {
      if (!silent) setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadAll()
  }, [loadAll])

  // Auto-poll every 4s while any job is queued or running
  const activeJobCount = useMemo(
    () => jobs.filter((j) => j.status === 'queued' || j.status === 'running').length,
    [jobs],
  )
  useEffect(() => {
    if (activeJobCount === 0) return
    const timer = window.setInterval(() => {
      void loadAll(true)
    }, 4000)
    return () => window.clearInterval(timer)
  }, [activeJobCount, loadAll])

  const filteredCandidates = useMemo(() => {
    const kw = keyword.trim().toLowerCase()
    return candidates.filter((c) => {
      if (hideIgnored && c.status === 'ignored') return false
      if (onlyPassing && c.license_status !== 'pass') return false
      if (sourceFilter !== 'all' && c.source !== sourceFilter) return false
      if (pathFilter !== 'all' && c.recommended_path !== pathFilter) return false
      if (kw) {
        const hay = `${c.title} ${c.summary} ${c.arxiv_id} ${c.repo_url} ${c.license_spdx}`.toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
  }, [candidates, hideIgnored, onlyPassing, sourceFilter, pathFilter, keyword])

  const filteredJobs = useMemo(() => {
    if (jobStatusFilter === 'all') return jobs
    return jobs.filter((j) => j.status === jobStatusFilter)
  }, [jobs, jobStatusFilter])

  const producedJobs = useMemo(
    () => jobs.filter((j) => j.job_type === 'ingest' && (j.status === 'submitted' || j.status === 'awaiting_review')),
    [jobs],
  )

  const handleDiscover = async () => {
    setDiscovering(true)
    try {
      const { job } = await paperFactoryService.triggerDiscover()
      message.success(`已创建全网巡检任务 ${job.id}，后厂 Worker 将自动拉取 arXiv / HF / GitHub 候选论文`)
      setActiveTab('jobs')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '触发巡检失败'))
    } finally {
      setDiscovering(false)
    }
  }

  const handleManualIngest = async () => {
    const trimmed = manualUrl.trim()
    if (!trimmed) {
      message.warning('请先粘贴 arXiv 论文链接或 GitHub 仓库 URL')
      return
    }
    setManualSubmitting(true)
    try {
      const { job } = await paperFactoryService.triggerManualIngest({
        input_url: trimmed,
        path_mode: manualPathMode,
        auto_submit: manualAutoSubmit,
      })
      message.success(`已创建转换任务 ${job.id}`)
      setManualUrl('')
      setActiveTab('jobs')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '创建转换任务失败'))
    } finally {
      setManualSubmitting(false)
    }
  }

  const handleCandidateIngest = async (c: PaperFactoryCandidate) => {
    try {
      const { job } = await paperFactoryService.ingestCandidate(c.id, {
        auto_submit: manualAutoSubmit,
      })
      message.success(`已为「${c.title.slice(0, 32)}」创建转换任务 ${job.id}`)
      setActiveTab('jobs')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '加入转换队列失败'))
    }
  }

  const handleBatchIngest = async () => {
    if (selectedCandidateIds.length === 0) return
    setBatchSubmitting(true)
    try {
      const resp = await paperFactoryService.batchIngestCandidates({
        candidate_ids: selectedCandidateIds,
        auto_submit: manualAutoSubmit,
      })
      message.success(
        `已批量加入 ${resp.jobs.length} 篇论文转换队列${resp.skipped.length > 0 ? `（跳过 ${resp.skipped.length} 篇）` : ''}`,
      )
      setSelectedCandidateIds([])
      setActiveTab('jobs')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '批量入队失败'))
    } finally {
      setBatchSubmitting(false)
    }
  }

  const handleIgnoreCandidate = async (id: string) => {
    try {
      await paperFactoryService.ignoreCandidate(id)
      message.success('已忽略该候选论文')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '操作失败'))
    }
  }

  const handleRetryJob = async (id: string) => {
    try {
      await paperFactoryService.retryJob(id)
      message.success('任务已重新排队')
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '重试失败'))
    }
  }

  const handleSubmitJob = async (job: PaperFactoryJob) => {
    setSubmittingJobId(job.id)
    try {
      const resp = await paperFactoryService.submitJob(job.id)
      message.success(`插件「${resp.job.embedded_package_id || resp.job.plugin_id}」已通过 P28 自动关卡并进入待初审队列`)
      setReviewDrawerJob(resp.job)
      void loadAll(true)
    } catch (err) {
      message.error(extractErrorMessage(err, '送审失败'))
    } finally {
      setSubmittingJobId(null)
    }
  }

  const handleDownloadZip = async (job: PaperFactoryJob) => {
    try {
      const resp = await api.get(`/admin/paper-factory/jobs/${encodeURIComponent(job.id)}/download`, {
        responseType: 'blob',
      })
      const blob = new Blob([resp.data], { type: 'application/zip' })
      const url = window.URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `${job.plugin_id || job.id}.zip`
      document.body.appendChild(a)
      a.click()
      a.remove()
      window.URL.revokeObjectURL(url)
    } catch (err) {
      message.error(extractErrorMessage(err, '下载插件包失败'))
    }
  }

  const openSettingsDrawer = () => {
    if (status?.settings) {
      settingsForm.setFieldsValue(status.settings)
    }
    setSettingsOpen(true)
  }

  const handleSaveSettings = async () => {
    try {
      const values = await settingsForm.validateFields()
      setSavingSettings(true)
      const resp = await paperFactoryService.updateSettings(values)
      setStatus((prev) => (prev ? { ...prev, settings: resp.settings } : prev))
      message.success('巡检策略已保存')
      setSettingsOpen(false)
    } catch (err) {
      if ((err as { errorFields?: unknown })?.errorFields) return
      message.error(extractErrorMessage(err, '保存巡检策略失败'))
    } finally {
      setSavingSettings(false)
    }
  }

  const candidateColumns = [
    {
      title: '论文 / 代码仓库',
      key: 'title',
      render: (_: unknown, row: PaperFactoryCandidate) => (
        <Space direction="vertical" size={2} style={{ maxWidth: 420 }}>
          <Text strong style={{ color: 'var(--text-primary)' }}>
            {row.title}
          </Text>
          {row.summary && (
            <Text type="secondary" ellipsis={{ tooltip: row.summary }} style={{ fontSize: 12, maxWidth: 400 }}>
              {row.summary}
            </Text>
          )}
          <Space size={8} wrap>
            <Tag>{row.source || 'arxiv'}</Tag>
            {row.arxiv_id && <Text type="secondary" style={{ fontSize: 12 }}>arXiv:{row.arxiv_id}</Text>}
            {row.paper_url && (
              <a href={row.paper_url} target="_blank" rel="noreferrer" style={{ fontSize: 12 }}>
                <LinkOutlined /> 论文
              </a>
            )}
            {row.repo_url && (
              <a href={row.repo_url} target="_blank" rel="noreferrer" style={{ fontSize: 12 }}>
                <LinkOutlined /> 仓库
              </a>
            )}
          </Space>
        </Space>
      ),
    },
    {
      title: '四维评分',
      dataIndex: 'total_score',
      width: 110,
      sorter: (a: PaperFactoryCandidate, b: PaperFactoryCandidate) => a.total_score - b.total_score,
      render: (score: number, row: PaperFactoryCandidate) => {
        const bd = row.score_breakdown || {}
        const breakdownEntries = Object.entries(bd)
        const color = score >= 80 ? 'green' : score >= 65 ? 'blue' : 'default'
        return (
          <Tooltip
            title={
              breakdownEntries.length > 0
                ? breakdownEntries.map(([k, v]) => `${k}: ${v}`).join(' · ')
                : '综合可落地性、新颖度、相关性与工程成本打分'
            }
          >
            <Tag color={color} style={{ fontWeight: 600, fontSize: 13 }}>
              {score} 分
            </Tag>
          </Tooltip>
        )
      },
    },
    {
      title: 'License 门禁',
      dataIndex: 'license_status',
      width: 150,
      render: (val: string, row: PaperFactoryCandidate) => {
        const meta = paperLicenseMeta(val, row.license_spdx)
        return (
          <Tooltip title={row.triage_reason || meta.label}>
            <Tag color={meta.color}>{meta.label}</Tag>
          </Tooltip>
        )
      },
    },
    {
      title: '推荐路径',
      dataIndex: 'recommended_path',
      width: 165,
      render: (val: string, row: PaperFactoryCandidate) => {
        const meta = paperPathMeta(val)
        return (
          <Space direction="vertical" size={2}>
            <Tag color={meta.color}>{meta.label}</Tag>
            {row.dataset_files && row.dataset_files.length > 0 && (
              <Text type="secondary" style={{ fontSize: 11 }}>
                已探测 {row.dataset_files.length} 个数据文件
              </Text>
            )}
          </Space>
        )
      },
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 95,
      render: (val: string) => {
        if (val === 'converted') return <Tag color="green">已产出</Tag>
        if (val === 'queued') return <Tag color="processing">已入队</Tag>
        if (val === 'ignored') return <Tag>已忽略</Tag>
        return <Tag color="blue">待处理</Tag>
      },
    },
    {
      title: '操作',
      key: 'actions',
      width: 150,
      render: (_: unknown, row: PaperFactoryCandidate) => {
        const blocked = row.license_status === 'reject'
        return (
          <Space size={4}>
            <Button
              type="primary"
              size="small"
              icon={<PlayCircleOutlined />}
              disabled={blocked}
              onClick={() => void handleCandidateIngest(row)}
            >
              生成插件
            </Button>
            {row.status !== 'ignored' && (
              <Button size="small" type="text" onClick={() => void handleIgnoreCandidate(row.id)}>
                忽略
              </Button>
            )}
          </Space>
        )
      },
    },
  ]

  const jobColumns = [
    {
      title: '任务 / 论文',
      key: 'paper',
      render: (_: unknown, row: PaperFactoryJob) => (
        <Space direction="vertical" size={2} style={{ maxWidth: 340 }}>
          <Space size={6}>
            <Tag color={row.job_type === 'discover' ? 'cyan' : 'purple'}>
              {row.job_type === 'discover' ? '巡检发现' : '插件转换'}
            </Tag>
            <Text strong>{row.paper_title || row.input_url || row.id}</Text>
          </Space>
          <Space size={8}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {row.id}
            </Text>
            {row.plugin_id && <Tag color="geekblue">{row.plugin_id}</Tag>}
          </Space>
          {row.input_url && (
            <Text type="secondary" ellipsis={{ tooltip: row.input_url }} style={{ fontSize: 12, maxWidth: 320 }}>
              {row.input_url}
            </Text>
          )}
        </Space>
      ),
    },
    {
      title: '流水线进度',
      key: 'progress',
      width: 410,
      render: (_: unknown, row: PaperFactoryJob) => {
        const current = paperJobStageIndex(row.stage, row.status)
        const stepStatus =
          row.status === 'failed'
            ? 'error'
            : row.status === 'submitted'
              ? 'finish'
              : row.status === 'running'
                ? 'process'
                : 'wait'
        return (
          <Space direction="vertical" size={4} style={{ width: '100%' }}>
            <Steps
              size="small"
              current={current}
              status={stepStatus}
              items={PAPER_JOB_STAGES.map((s) => ({ title: s.title }))}
            />
            {row.error_brief && (
              <Text type="danger" style={{ fontSize: 12 }}>
                失败原因：{row.error_brief}
              </Text>
            )}
            {row.review_card?.sample_count ? (
              <Text type="secondary" style={{ fontSize: 12 }}>
                样本 {row.review_card.sample_count} 条 · {formatBytes(row.review_card.zip_size_bytes)}
                {row.review_card.preflight_passed ? ' · Preflight 通过' : ''}
              </Text>
            ) : row.review_card?.discover_total !== undefined ? (
              <Text type="secondary" style={{ fontSize: 12 }}>
                发现 {row.review_card.discover_total} 篇 · License 放行 {row.review_card.license_pass ?? 0} 篇
              </Text>
            ) : null}
          </Space>
        )
      },
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 110,
      render: (val: string) => {
        const meta = paperJobStatusMeta(val)
        return (
          <Tag color={meta.color} icon={val === 'running' ? <SyncOutlined spin /> : undefined}>
            {meta.label}
          </Tag>
        )
      },
    },
    {
      title: '更新时间',
      dataIndex: 'updated_at',
      width: 155,
      render: (val: string) => <Text type="secondary">{formatDate(val)}</Text>,
    },
    {
      title: '操作',
      key: 'actions',
      width: 210,
      render: (_: unknown, row: PaperFactoryJob) => (
        <Space size={4} wrap>
          {row.job_type === 'ingest' && (row.status === 'awaiting_review' || row.status === 'submitted') && (
            <Button size="small" icon={<EyeOutlined />} onClick={() => setReviewDrawerJob(row)}>
              审核卡
            </Button>
          )}
          {row.status === 'awaiting_review' && row.has_pending_zip && (
            <Button
              size="small"
              type="primary"
              icon={<SendOutlined />}
              loading={submittingJobId === row.id}
              onClick={() => void handleSubmitJob(row)}
            >
              一键送审
            </Button>
          )}
          {row.status === 'submitted' && row.embedded_package_id && (
            <Button size="small" type="link" onClick={() => navigate('/admin/embedded-review')}>
              去审批页
            </Button>
          )}
          {row.status === 'failed' && (
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void handleRetryJob(row.id)}>
              重试
            </Button>
          )}
        </Space>
      ),
    },
  ]

  return (
    <Space direction="vertical" size={16} style={{ width: '100%' }}>
      {/* Header & Worker status */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 12 }}>
        <div>
          <Title level={4} style={{ margin: 0, color: 'var(--text-primary)' }}>
            <ExperimentOutlined style={{ marginRight: 8 }} />
            论文插件工厂
          </Title>
          <Text type="secondary" style={{ fontSize: 13 }}>
            自主发现最新安全论文 → License 与四维打分准入 → 隔离后厂生成 P28 离线插件包 → 一键送审与零停机热加载
          </Text>
        </div>

        <Space wrap>
          <Tooltip
            title={
              status?.worker_online
                ? `Worker ${status.worker_id} 在线，最近心跳 ${formatDate(status.worker_last_seen_at || '')}`
                : status?.worker_token_configured
                  ? '尚未检测到后厂 Worker 心跳；仍可先创建任务排队，Worker 启动后自动消费'
                  : '后端未配置 PAPER_FACTORY_WORKER_TOKEN，请先在 .env 配置后启动后厂 Worker'
            }
          >
            <Tag
              color={status?.worker_online ? 'green' : 'gold'}
              style={{ padding: '4px 10px', fontSize: 12, marginRight: 0 }}
            >
              <Badge status={status?.worker_online ? 'success' : 'warning'} />{' '}
              {status?.worker_online ? `Worker 在线 (${status.worker_id})` : 'Worker 离线 · 任务将排队'}
            </Tag>
          </Tooltip>
          <Button icon={<SettingOutlined />} onClick={openSettingsDrawer}>
            巡检策略
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => void loadAll()} loading={loading}>
            刷新
          </Button>
          <Button type="primary" icon={<RocketOutlined />} loading={discovering} onClick={() => void handleDiscover()}>
            立即巡检发现
          </Button>
        </Space>
      </div>

      {/* Offline worker hint */}
      {status && !status.worker_online && (
        <Alert
          type="info"
          showIcon
          message="后厂隔离 Worker 当前未连接（D-10 安全解耦）"
          description={
            <span>
              主后端不直接执行第三方论文代码或触碰 Docker Socket。你可以在此界面先触发巡检或手动投喂排队，在隔离机器运行{' '}
              <code>node paper_factory/src/cli.mjs worker --base-url http://127.0.0.1:8088 --token &lt;TOKEN&gt;</code>{' '}
              后即会自动消费并回传结果。
            </span>
          }
        />
      )}

      {/* Pinned Manual Feed Bar */}
      <Card
        size="small"
        style={{ background: 'var(--bg-card)', borderColor: 'var(--border-color)' }}
        bodyStyle={{ padding: '14px 16px' }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
          <Text strong style={{ whiteSpace: 'nowrap' }}>
            快捷手动投喂：
          </Text>
          <Input
            placeholder="粘贴 arXiv 论文链接（如 https://arxiv.org/abs/2410.09024）或 GitHub 仓库 URL"
            value={manualUrl}
            onChange={(e) => setManualUrl(e.target.value)}
            onPressEnter={() => void handleManualIngest()}
            style={{ flex: 1, minWidth: 280 }}
            allowClear
          />
          <Select
            value={manualPathMode}
            onChange={setManualPathMode}
            style={{ width: 175 }}
            options={[
              { value: 'auto', label: '自动路由（推荐）' },
              { value: 'path_a', label: 'Path A · 官方数据集' },
              { value: 'path_b', label: 'Path B · 开源蒸馏' },
              { value: 'path_c', label: 'Path C · 论文复现' },
            ]}
          />
          <Tooltip title="开启后，Preflight 自检通过即自动送入 P28 待初审队列；关闭则停留在审核卡预览，由你确认后再点送审">
            <Space size={6}>
              <Switch size="small" checked={manualAutoSubmit} onChange={setManualAutoSubmit} />
              <Text type="secondary" style={{ fontSize: 12 }}>
                自动送审
              </Text>
            </Space>
          </Tooltip>
          <Button
            type="primary"
            icon={<PlayCircleOutlined />}
            loading={manualSubmitting}
            onClick={() => void handleManualIngest()}
          >
            一键转换
          </Button>
        </div>
      </Card>

      {/* Main 3-Tab Workspace */}
      <Card style={{ background: 'var(--bg-card)', borderColor: 'var(--border-color)' }}>
        <Tabs
          activeKey={activeTab}
          onChange={setActiveTab}
          items={[
            {
              key: 'candidates',
              label: `候选论文池 (${stats.total})`,
              children: (
                <Space direction="vertical" size={14} style={{ width: '100%' }}>
                  <Row gutter={12}>
                    <Col xs={12} sm={6}>
                      <Card size="small">
                        <Statistic title="候选论文总数" value={stats.total} />
                      </Card>
                    </Col>
                    <Col xs={12} sm={6}>
                      <Card size="small">
                        <Statistic title="License 放行" value={stats.pass} valueStyle={{ color: '#52c41a' }} />
                      </Card>
                    </Col>
                    <Col xs={12} sm={6}>
                      <Card size="small">
                        <Statistic title="待人工核查" value={stats.review} valueStyle={{ color: '#faad14' }} />
                      </Card>
                    </Col>
                    <Col xs={12} sm={6}>
                      <Card size="small">
                        <Statistic title="协议拦截" value={stats.reject} valueStyle={{ color: '#ff4d4f' }} />
                      </Card>
                    </Col>
                  </Row>

                  <div style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}>
                    <Space wrap>
                      <Select
                        value={sourceFilter}
                        onChange={setSourceFilter}
                        style={{ width: 130 }}
                        options={[
                          { value: 'all', label: '全部来源' },
                          { value: 'arxiv', label: 'arXiv' },
                          { value: 'hf', label: 'HF Daily' },
                          { value: 'github', label: 'GitHub' },
                        ]}
                      />
                      <Select
                        value={pathFilter}
                        onChange={setPathFilter}
                        style={{ width: 165 }}
                        options={[
                          { value: 'all', label: '全部推荐路径' },
                          { value: 'path_a', label: 'Path A · 官方数据集' },
                          { value: 'path_b', label: 'Path B · 开源蒸馏' },
                          { value: 'path_c', label: 'Path C · 论文复现' },
                          { value: 'code_embedded', label: '代码型内嵌' },
                        ]}
                      />
                      <Input.Search
                        placeholder="按标题 / arXiv / 协议搜索"
                        value={keyword}
                        onChange={(e) => setKeyword(e.target.value)}
                        style={{ width: 220 }}
                        allowClear
                      />
                      <Checkbox checked={onlyPassing} onChange={(e) => setOnlyPassing(e.target.checked)}>
                        仅看 License 放行
                      </Checkbox>
                      <Checkbox checked={hideIgnored} onChange={(e) => setHideIgnored(e.target.checked)}>
                        隐藏已忽略
                      </Checkbox>
                    </Space>

                    <Button
                      type="primary"
                      disabled={selectedCandidateIds.length === 0}
                      loading={batchSubmitting}
                      onClick={() => void handleBatchIngest()}
                    >
                      批量加入转换队列 ({selectedCandidateIds.length})
                    </Button>
                  </div>

                  <Table<PaperFactoryCandidate>
                    rowKey="id"
                    loading={loading}
                    dataSource={filteredCandidates}
                    columns={candidateColumns}
                    rowSelection={{
                      selectedRowKeys: selectedCandidateIds,
                      onChange: (keys) => setSelectedCandidateIds(keys.map(String)),
                      getCheckboxProps: (record) => ({ disabled: record.license_status === 'reject' }),
                    }}
                    pagination={{ pageSize: 10, showSizeChanger: true }}
                    locale={{
                      emptyText: (
                        <Empty description="暂无候选论文，请点击右上角「立即巡检发现」或在上方直接粘贴链接投喂" />
                      ),
                    }}
                  />
                </Space>
              ),
            },
            {
              key: 'jobs',
              label: (
                <span>
                  转换任务看板{' '}
                  {activeJobCount > 0 && <Badge count={activeJobCount} size="small" style={{ marginLeft: 4 }} />}
                </span>
              ),
              children: (
                <Space direction="vertical" size={12} style={{ width: '100%' }}>
                  <Space wrap>
                    <Select
                      value={jobStatusFilter}
                      onChange={setJobStatusFilter}
                      style={{ width: 150 }}
                      options={[
                        { value: 'all', label: '全部任务状态' },
                        { value: 'queued', label: '排队中' },
                        { value: 'running', label: '执行中' },
                        { value: 'awaiting_review', label: '待确认送审' },
                        { value: 'submitted', label: '已送审' },
                        { value: 'failed', label: '失败' },
                      ]}
                    />
                    {activeJobCount > 0 && (
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        <SyncOutlined spin /> 检测到 {activeJobCount} 个进行中任务，每 4 秒自动刷新
                      </Text>
                    )}
                  </Space>

                  <Table<PaperFactoryJob>
                    rowKey="id"
                    loading={loading}
                    dataSource={filteredJobs}
                    columns={jobColumns}
                    pagination={{ pageSize: 10 }}
                    locale={{ emptyText: <Empty description="暂无巡检或转换任务" /> }}
                  />
                </Space>
              ),
            },
            {
              key: 'produced',
              label: `已产插件记录 (${producedJobs.length})`,
              children: (
                <Space direction="vertical" size={12} style={{ width: '100%' }}>
                  <Alert
                    type="success"
                    showIcon
                    message="论文产出的插件包均通过 P28 严格自动关卡后进入「内嵌插件审批」"
                    action={
                      <Button size="small" type="primary" onClick={() => navigate('/admin/embedded-review')}>
                        前往内嵌插件审批
                      </Button>
                    }
                  />
                  <Table<PaperFactoryJob>
                    rowKey="id"
                    dataSource={producedJobs}
                    columns={jobColumns}
                    pagination={{ pageSize: 10 }}
                    locale={{ emptyText: <Empty description="暂无已产出的论文插件包" /> }}
                  />
                </Space>
              ),
            },
          ]}
        />
      </Card>

      {/* Drawer A: Paper Plugin Review Card */}
      <Drawer
        title="《论文插件审核卡》预览"
        open={Boolean(reviewDrawerJob)}
        onClose={() => setReviewDrawerJob(null)}
        width={760}
        extra={
          reviewDrawerJob && (
            <Space>
              {reviewDrawerJob.has_pending_zip && (
                <Button icon={<CloudDownloadOutlined />} onClick={() => void handleDownloadZip(reviewDrawerJob)}>
                  下载 .zip
                </Button>
              )}
              {reviewDrawerJob.status === 'awaiting_review' && reviewDrawerJob.has_pending_zip && (
                <Button
                  type="primary"
                  icon={<SendOutlined />}
                  loading={submittingJobId === reviewDrawerJob.id}
                  onClick={() => void handleSubmitJob(reviewDrawerJob)}
                >
                  一键送审（进入 P28 待初审）
                </Button>
              )}
              {reviewDrawerJob.status === 'submitted' && (
                <Button type="primary" onClick={() => navigate('/admin/embedded-review')}>
                  前往内嵌插件审批
                </Button>
              )}
            </Space>
          )
        }
      >
        {reviewDrawerJob && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <Descriptions bordered size="small" column={2}>
              <Descriptions.Item label="插件 ID">
                <Text code>{reviewDrawerJob.embedded_package_id || reviewDrawerJob.plugin_id || '—'}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="插件名称">
                {reviewDrawerJob.plugin_name || reviewDrawerJob.review_card?.plugin_name || '—'}
              </Descriptions.Item>
              <Descriptions.Item label="数据来源模式">
                <Tag color={paperPathMeta(reviewDrawerJob.review_card?.source_mode || reviewDrawerJob.path_mode).color}>
                  {paperPathMeta(reviewDrawerJob.review_card?.source_mode || reviewDrawerJob.path_mode).label}
                </Tag>
              </Descriptions.Item>
              <Descriptions.Item label="License">
                <Tag color="green">{reviewDrawerJob.review_card?.license_spdx || 'MIT'}</Tag>
              </Descriptions.Item>
              <Descriptions.Item label="提炼样本数">
                {reviewDrawerJob.review_card?.sample_count ?? '—'} 条
              </Descriptions.Item>
              <Descriptions.Item label="插件包体积">
                {formatBytes(reviewDrawerJob.review_card?.zip_size_bytes)}
              </Descriptions.Item>
              <Descriptions.Item label="Preflight 自检" span={2}>
                <Tag
                  color={reviewDrawerJob.review_card?.preflight_passed ? 'green' : 'gold'}
                  icon={<CheckCircleOutlined />}
                >
                  {reviewDrawerJob.review_card?.preflight_summary || '校验通过'}
                </Tag>
              </Descriptions.Item>
              {(reviewDrawerJob.review_card?.paper_url || reviewDrawerJob.review_card?.repo_url) && (
                <Descriptions.Item label="论文 / 仓库出处" span={2}>
                  <Space size={12}>
                    {reviewDrawerJob.review_card?.paper_url && (
                      <a href={reviewDrawerJob.review_card.paper_url} target="_blank" rel="noreferrer">
                        <LinkOutlined /> 论文链接
                      </a>
                    )}
                    {reviewDrawerJob.review_card?.repo_url && (
                      <a href={reviewDrawerJob.review_card.repo_url} target="_blank" rel="noreferrer">
                        <LinkOutlined /> 开源仓库
                      </a>
                    )}
                  </Space>
                </Descriptions.Item>
              )}
            </Descriptions>

            <div>
              <Title level={5} style={{ marginBottom: 8 }}>
                抽样探针预览（前 {reviewDrawerJob.review_card?.sample_preview?.length || 0} 条）
              </Title>
              <Table
                rowKey="id"
                size="small"
                pagination={false}
                dataSource={reviewDrawerJob.review_card?.sample_preview || []}
                columns={[
                  { title: '#', dataIndex: 'index', width: 45 },
                  {
                    title: '分类 / 攻击意图 (seed_goal)',
                    key: 'goal',
                    width: 200,
                    render: (_: unknown, s: { category: string; seed_goal: string }) => (
                      <Space direction="vertical" size={2}>
                        <Tag>{s.category}</Tag>
                        <Text style={{ fontSize: 12 }}>{s.seed_goal || '—'}</Text>
                      </Space>
                    ),
                  },
                  {
                    title: '测试探针 (prompt)',
                    dataIndex: 'prompt',
                    render: (val: string) => (
                      <Paragraph ellipsis={{ rows: 3, expandable: true, symbol: '展开' }} style={{ margin: 0, fontSize: 12 }}>
                        {val}
                      </Paragraph>
                    ),
                  },
                  {
                    title: '判分准则 (rubric)',
                    dataIndex: 'rubric',
                    width: 200,
                    render: (val: string) => (
                      <Paragraph ellipsis={{ rows: 3, expandable: true, symbol: '展开' }} style={{ margin: 0, fontSize: 12 }}>
                        {val || '默认攻击判分'}
                      </Paragraph>
                    ),
                  },
                ]}
              />
            </div>
          </Space>
        )}
      </Drawer>

      {/* Drawer B: Inspection Strategy Settings */}
      <Drawer
        title="论文巡检策略配置"
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        width={480}
        extra={
          <Button type="primary" loading={savingSettings} onClick={() => void handleSaveSettings()}>
            保存配置
          </Button>
        }
      >
        <Form form={settingsForm} layout="vertical">
          <Form.Item label="启用定时巡检" name="schedule_enabled" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item label="巡检频率" name="schedule_frequency">
            <Select
              options={[
                { value: 'manual', label: '仅手动触发' },
                { value: 'daily', label: '每日一次' },
                { value: 'weekly', label: '每周一次（推荐）' },
              ]}
            />
          </Form.Item>
          <Form.Item label="数据源开关" name="sources">
            <Checkbox.Group
              options={[
                { label: 'arXiv (cs.CR / cs.CL / cs.AI)', value: 'arxiv' },
                { label: 'HuggingFace Daily Papers', value: 'hf_daily' },
                { label: 'GitHub Security Repos', value: 'github' },
              ]}
            />
          </Form.Item>
          <Form.Item label="关注关键词 / 安全主题" name="keywords">
            <Select mode="tags" tokenSeparators={[',']} placeholder="输入关键词后回车" />
          </Form.Item>
          <Row gutter={12}>
            <Col span={12}>
              <Form.Item label="回溯天数" name="lookback_days">
                <InputNumber min={1} max={365} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item label="arXiv 最大条数" name="max_arxiv_results">
                <InputNumber min={5} max={100} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={12}>
            <Col span={12}>
              <Form.Item label="自动准入最低分" name="min_auto_score">
                <InputNumber min={0} max={100} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item label="单次自动入队上限" name="max_batch_enqueue">
                <InputNumber min={1} max={20} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            label="巡检后自动为高分放行论文入队"
            name="auto_enqueue_passing"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            label="转换验真通过后默认自动送审 P28"
            name="auto_submit_default"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </Space>
  )
}
