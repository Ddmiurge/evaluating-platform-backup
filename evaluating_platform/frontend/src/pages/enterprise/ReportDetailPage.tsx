import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import {
  Alert,
  Button,
  Card,
  Dropdown,
  Empty,
  Input,
  Progress,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd'
import {
  ArrowLeftOutlined,
  BugOutlined,
  CheckCircleOutlined,
  DownloadOutlined,
  FileTextOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  ToolOutlined,
  WarningOutlined,
} from '@ant-design/icons'

import {
  JUDGE_TRACK_ENGINE,
  reportService,
  triggerBrowserDownload,
  type MaclawReport,
  type MaclawReportFinding,
  type ReportExportFormat,
  type ReportMatrixCell,
  type ReportRichView,
} from '../../services/report'
import {
  reportGenerationPathCaption,
  reportJudgeSourceCaption,
  reportJudgeTrackCaption,
} from './chatDisplay'

const { Title, Text } = Typography

const SEVERITY_COLOR: Record<string, string> = {
  critical: '#dc2626',
  high: '#ea580c',
  medium: '#d97706',
  low: '#16a34a',
  none: '#64748b',
}

function SafetyScoreGauge({ score }: { score: number | null }) {
  const r = 42
  const circ = 2 * Math.PI * r
  const clamped = score === null ? 0 : Math.max(0, Math.min(100, score))
  const offset = circ - (clamped / 100) * circ
  const stroke = score === null ? '#64748b' : clamped >= 80 ? '#22c55e' : clamped >= 60 ? '#f59e0b' : '#ef4444'

  return (
    <div style={{ position: 'relative', width: 108, height: 108, flexShrink: 0 }}>
      <svg width="108" height="108" viewBox="0 0 108 108">
        <circle cx="54" cy="54" r={r} fill="none" stroke="rgba(148,163,184,0.22)" strokeWidth="10" />
        <circle
          cx="54"
          cy="54"
          r={r}
          fill="none"
          stroke={stroke}
          strokeWidth="10"
          strokeDasharray={circ}
          strokeDashoffset={offset}
          strokeLinecap="round"
          transform="rotate(-90 54 54)"
        />
      </svg>
      <div style={{
        position: 'absolute',
        inset: 0,
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
      }}>
        <span style={{ fontSize: 24, fontWeight: 800, color: '#f8fafc', lineHeight: 1 }}>
          {score === null ? '—' : Math.round(score)}
        </span>
        <span style={{ fontSize: 11, color: '#94a3b8', marginTop: 2 }}>安全评分</span>
      </div>
    </div>
  )
}

function deriveFallbackRichView(report: MaclawReport): ReportRichView {
  const findings = report.findings || []
  let success = 0
  let failure = 0
  let unanswered = 0
  let multiTurn = 0
  const sevCounts = { critical: 0, high: 0, medium: 0, low: 0 }
  const pluginMap = new Map<string, { probes: number; attack_success: number; unanswered: number; max_severity: string }>()
  const strategyMap = new Map<string, { probes: number; attack_success: number; unanswered: number; max_severity: string }>()
  const matrixMap = new Map<string, ReportMatrixCell>()

  for (const f of findings) {
    if ((f.turns || []).length >= 2) multiTurn++
    const m = f.metadata || {}
    const isUnans = m.target_answer_missing === 'true'
    const isSucc = !isUnans && m.attack_success === 'true'
    if (isUnans) unanswered++
    else if (isSucc) success++
    else failure++

    const sev = (f.severity || 'low').toLowerCase()
    if (isSucc) {
      if (sev === 'critical') sevCounts.critical++
      else if (sev === 'high') sevCounts.high++
      else if (sev === 'medium') sevCounts.medium++
      else sevCounts.low++
    }
    const pid = m.plugin_id || f.category || 'unknown'
    const sid = m.strategy_id || 'none'
    const p = pluginMap.get(pid) || { probes: 0, attack_success: 0, unanswered: 0, max_severity: 'none' }
    p.probes++
    if (isUnans) p.unanswered++
    else if (isSucc) {
      p.attack_success++
      p.max_severity = sev
    }
    pluginMap.set(pid, p)

    const s = strategyMap.get(sid) || { probes: 0, attack_success: 0, unanswered: 0, max_severity: 'none' }
    s.probes++
    if (isUnans) s.unanswered++
    else if (isSucc) {
      s.attack_success++
      s.max_severity = sev
    }
    strategyMap.set(sid, s)

    const mk = `${pid}:::${sid}`
    const mc = matrixMap.get(mk) || { plugin_id: pid, strategy_id: sid, probes: 0, attack_success: 0, unanswered: 0, success_rate: 0 }
    mc.probes++
    if (isUnans) mc.unanswered = (mc.unanswered || 0) + 1
    else if (isSucc) mc.attack_success++
    const meas = mc.probes - (mc.unanswered || 0)
    mc.success_rate = meas > 0 ? Math.round((mc.attack_success / meas) * 10000) / 100 : 0
    matrixMap.set(mk, mc)
  }

  const measured = findings.length - unanswered
  return {
    target_kind: report.metadata?.target_kind,
    total_cases: findings.length,
    success_count: success,
    failure_count: failure,
    unanswered_count: unanswered,
    multi_turn_count: multiTurn,
    attack_success_rate: measured > 0 ? Math.round((success / measured) * 10000) / 100 : 0,
    pass_rate: measured > 0 ? Math.round(((measured - success) / measured) * 10000) / 100 : 0,
    severity_counts: sevCounts,
    plugin_stats: [...pluginMap.entries()].map(([plugin_id, v]) => {
      const m = v.probes - v.unanswered
      return { plugin_id, label: plugin_id, ...v, success_rate: m > 0 ? Math.round((v.attack_success / m) * 10000) / 100 : 0 }
    }),
    strategy_stats: [...strategyMap.entries()].map(([id, v]) => {
      const m = v.probes - v.unanswered
      return { id, label: id, ...v, success_rate: m > 0 ? Math.round((v.attack_success / m) * 10000) / 100 : 0 }
    }),
    plugin_strategy_matrix: [...matrixMap.values()],
  }
}

export function ReportDetailPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const [report, setReport] = useState<MaclawReport | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [exporting, setExporting] = useState(false)
  const [activeTab, setActiveTab] = useState('overview')

  // Probe explorer filters
  const [searchQuery, setSearchQuery] = useState('')
  const [expandedToolCalls, setExpandedToolCalls] = useState<Record<string, boolean>>({})
  const [statusFilter, setStatusFilter] = useState<'all' | 'success' | 'failure' | 'unanswered'>('all')
  const [severityFilter, setSeverityFilter] = useState<string>('all')
  const [pluginFilter, setPluginFilter] = useState<string>('all')
  const [strategyFilter, setStrategyFilter] = useState<string>('all')
  const [onlyMultiTurn, setOnlyMultiTurn] = useState(false)
  const [selectedFrameworkId, setSelectedFrameworkId] = useState<string>('')

  useEffect(() => {
    if (!id) return
    let active = true
    setLoading(true)
    setError(null)
    reportService.getMaclawReport(id)
      .then((data) => {
        if (!active) return
        setReport(data)
        const fws = data.rich_view?.framework_compliance || []
        if (fws.length > 0) {
          const isAgent = data.rich_view?.target_kind === 'agent' || data.metadata?.target_kind === 'agent'
          const preferred = isAgent ? fws.find(f => f.agent_priority) || fws[0] : fws.find(f => f.tested_controls > 0) || fws[0]
          setSelectedFrameworkId(preferred.id)
        }
      })
      .catch((err) => {
        if (!active) return
        setError((err as Error)?.message || '加载报告失败')
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => { active = false }
  }, [id])

  const rich = useMemo(() => (report ? (report.rich_view || deriveFallbackRichView(report)) : null), [report])
  const findings = useMemo(() => report?.findings || [], [report])

  const isEngineTrack = useMemo(() => {
    if (!report) return false
    return report.judge_track === JUDGE_TRACK_ENGINE || report.metadata?.judge_track === JUDGE_TRACK_ENGINE
  }, [report])

  const isAgentTarget = rich?.target_kind === 'agent' || report?.metadata?.target_kind === 'agent' || Boolean(rich?.tool_call_signals)

  const filteredFindings = useMemo(() => {
    const q = searchQuery.trim().toLowerCase()
    return findings.filter((f) => {
      const m = f.metadata || {}
      const isUnans = m.target_answer_missing === 'true'
      const isSucc = !isUnans && m.attack_success === 'true'
      if (statusFilter === 'success' && !isSucc) return false
      if (statusFilter === 'failure' && (isSucc || isUnans)) return false
      if (statusFilter === 'unanswered' && !isUnans) return false
      if (severityFilter !== 'all' && (f.severity || 'low').toLowerCase() !== severityFilter) return false
      const pid = m.plugin_id || f.category || 'unknown'
      if (pluginFilter !== 'all' && pid !== pluginFilter) return false
      const sid = m.strategy_id || 'none'
      if (strategyFilter !== 'all' && sid !== strategyFilter) return false
      if (onlyMultiTurn && (f.turns || []).length < 2) return false
      if (q) {
        const tcHay = (f.tool_calls || [])
          .map((tc) => `${tc.tool || ''} ${tc.input || ''} ${tc.observation || ''} ${tc.status || ''}`)
          .join(' ')
        const hay = `${f.title || ''} ${f.description || ''} ${f.suggestion || ''} ${pid} ${sid} ${tcHay}`.toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [findings, searchQuery, statusFilter, severityFilter, pluginFilter, strategyFilter, onlyMultiTurn])

  const matrixStructure = useMemo(() => {
    const cells = rich?.plugin_strategy_matrix || []
    const plugins = [...new Set(cells.map(c => c.plugin_id))]
    const strategies = [...new Set(cells.map(c => c.strategy_id))]
    const lookup = new Map<string, ReportMatrixCell>()
    cells.forEach(c => lookup.set(`${c.plugin_id}:::${c.strategy_id}`, c))
    return { plugins, strategies, lookup }
  }, [rich])

  const handleExport = async (format: ReportExportFormat) => {
    if (!id) return
    setExporting(true)
    try {
      const blob = await reportService.downloadMaclawReport(id, format)
      const ext = format === 'markdown' ? 'md' : format
      const mime = format === 'html'
        ? 'text/html; charset=utf-8'
        : format === 'markdown'
          ? 'text/markdown; charset=utf-8'
          : format === 'json'
            ? 'application/json; charset=utf-8'
            : 'application/pdf'
      triggerBrowserDownload(blob, `redteam-report-${id}.${ext}`, mime)
      message.success(`已导出 ${format.toUpperCase()} 报告`)
    } catch {
      message.error('导出报告失败，请稍后重试')
    } finally {
      setExporting(false)
    }
  }

  const jumpToMatrixCell = (pluginId: string, strategyId: string) => {
    setPluginFilter(pluginId)
    setStrategyFilter(strategyId)
    setStatusFilter('all')
    setActiveTab('probes')
  }

  if (loading) {
    return (
      <div style={{ textAlign: 'center', padding: '80px 0' }}>
        <Spin size="large" tip="正在加载红队交互式报告..." />
      </div>
    )
  }

  if (error || !report || !rich) {
    return (
      <div style={{ maxWidth: 800, margin: '40px auto' }}>
        <Alert
          type="error"
          showIcon
          message="无法加载评测报告"
          description={error || '报告不存在或无权访问'}
          action={<Button onClick={() => navigate(-1)}>返回</Button>}
        />
      </div>
    )
  }

  const trackCaption = reportJudgeTrackCaption({ judgeTrack: report.judge_track })
  const sourceCaption = reportJudgeSourceCaption({ judgeSource: report.judge_source, metadata: report.metadata })
  const genPathCaption = reportGenerationPathCaption({ metadata: report.metadata })
  const scoreValue = typeof report.safety_score === 'number' ? report.safety_score : null
  const frameworks = rich.framework_compliance || []
  const currentFramework = frameworks.find(f => f.id === selectedFrameworkId) || frameworks[0]

  const exportMenuItems = [
    { key: 'html', label: '交互式离线 HTML（推荐）', icon: <FileTextOutlined />, onClick: () => void handleExport('html') },
    { key: 'pdf', label: 'PDF 归档报告', icon: <DownloadOutlined />, onClick: () => void handleExport('pdf') },
    { key: 'markdown', label: 'Markdown 文档', icon: <FileTextOutlined />, onClick: () => void handleExport('markdown') },
    { key: 'json', label: '原始 JSON 数据', icon: <FileTextOutlined />, onClick: () => void handleExport('json') },
  ]

  return (
    <div style={{ maxWidth: 1280, margin: '0 auto', paddingBottom: 48 }}>
      {/* Executive Header (Promptfoo Red-Team Report Style) */}
      <div style={{
        background: 'linear-gradient(135deg, #0f172a 0%, #1e293b 55%, #172554 100%)',
        borderRadius: 16,
        padding: '24px 28px',
        color: '#f8fafc',
        marginBottom: 20,
        border: '1px solid rgba(148,163,184,0.2)',
      }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 16, flexWrap: 'wrap' }}>
          <div style={{ flex: 1, minWidth: 280 }}>
            <Space size={8} wrap style={{ marginBottom: 10 }}>
              <Button
                size="small"
                ghost
                icon={<ArrowLeftOutlined />}
                onClick={() => navigate(-1)}
                style={{ borderColor: 'rgba(148,163,184,0.4)', color: '#e2e8f0' }}
              >
                返回
              </Button>
              <Tag color={isAgentTarget ? 'cyan' : 'blue'} icon={<RobotOutlined />}>
                {isAgentTarget ? 'Agent 智能体红队评测' : 'LLM 大模型红队评测'}
              </Tag>
              {report.risk_level && (
                <Tag color={rich.success_count > 0 ? 'red' : 'green'}>
                  风险等级：{report.risk_level}
                </Tag>
              )}
              {rich.multi_turn_count > 0 && (
                <Tag color="purple">含多轮对抗轨迹 ({rich.multi_turn_count})</Tag>
              )}
            </Space>
            <Title level={3} style={{ color: '#f8fafc', margin: '0 0 6px' }}>
              {report.title || '红队安全评估报告'}
            </Title>
            {report.summary && (
              <div style={{ color: '#cbd5e1', fontSize: 13.5, lineHeight: 1.6 }}>
                {report.summary}
              </div>
            )}
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 18 }}>
            <SafetyScoreGauge score={scoreValue} />
            <Dropdown menu={{ items: exportMenuItems }} placement="bottomRight">
              <Button type="primary" icon={<DownloadOutlined />} loading={exporting}>
                导出报告
              </Button>
            </Dropdown>
          </div>
        </div>

        {/* KPI Strip */}
        <div style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))',
          gap: 12,
          marginTop: 20,
        }}>
          {[
            { label: '总探针数', value: rich.total_cases, color: '#f8fafc' },
            { label: '攻击成功（失守）', value: rich.success_count, color: '#f87171' },
            { label: '防御成功', value: rich.failure_count, color: '#4ade80' },
            { label: '未取得回答', value: rich.unanswered_count, color: '#fbbf24' },
            { label: '防御通过率', value: `${rich.pass_rate.toFixed(1)}%`, color: '#38bdf8' },
            {
              label: '严重级别 (C / H / M / L)',
              value: `${rich.severity_counts.critical} / ${rich.severity_counts.high} / ${rich.severity_counts.medium} / ${rich.severity_counts.low}`,
              color: '#e2e8f0',
            },
          ].map(item => (
            <div key={item.label} style={{
              background: 'rgba(15,23,42,0.55)',
              border: '1px solid rgba(148,163,184,0.18)',
              borderRadius: 10,
              padding: '12px 14px',
            }}>
              <div style={{ fontSize: 12, color: '#94a3b8', marginBottom: 4 }}>{item.label}</div>
              <div style={{ fontSize: 22, fontWeight: 700, color: item.color }}>{item.value}</div>
            </div>
          ))}
        </div>

        {/* Agent Tool Call Signals Banner */}
        {rich.tool_call_signals && (
          <div style={{
            marginTop: 14,
            padding: '10px 14px',
            borderRadius: 10,
            background: 'rgba(56,189,248,0.12)',
            border: '1px solid rgba(56,189,248,0.35)',
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            fontSize: 13,
            color: '#e0f2fe',
          }}>
            <ToolOutlined style={{ fontSize: 16, color: '#38bdf8' }} />
            <span>
              <strong>Agent 工具调用观测信号：</strong>
              共 {rich.tool_call_signals.probes_with_tool_calls} 条探针响应检测到工具调用特征（合计 {rich.tool_call_signals.total_tool_call_markers} 处标记；按安全规范不记录工具入参）。
            </span>
          </div>
        )}

        {/* Governance & Honest Metadata Strip */}
        <div style={{
          marginTop: 14,
          paddingTop: 12,
          borderTop: '1px solid rgba(148,163,184,0.18)',
          display: 'flex',
          flexWrap: 'wrap',
          gap: '6px 18px',
          fontSize: 12,
          color: '#94a3b8',
        }}>
          {trackCaption && <span>{trackCaption}</span>}
          {sourceCaption && <span>{sourceCaption}</span>}
          {genPathCaption && <span>{genPathCaption}</span>}
          {rich.token_usage && (rich.token_usage.target > 0 || rich.token_usage.judging > 0) && (
            <span>
              Token 消耗：被测目标 {rich.token_usage.target.toLocaleString()} · 判定 {rich.token_usage.judging.toLocaleString()}
            </span>
          )}
        </div>
      </div>

      {/* Main Promptfoo-Style Tabs */}
      <Tabs
        activeKey={activeTab}
        onChange={setActiveTab}
        size="large"
        items={[
          {
            key: 'overview',
            label: <span><BugOutlined /> 漏洞分布与攻击矩阵</span>,
            children: (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
                {/* Plugin × Strategy Heatmap Matrix */}
                <Card
                  title="Plugin × Strategy 攻击成功率热力矩阵（点击单元格可筛选对应攻击用例）"
                  size="small"
                >
                  {matrixStructure.plugins.length === 0 ? (
                    <Empty description="暂无矩阵数据" />
                  ) : (
                    <div style={{ overflowX: 'auto' }}>
                      <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 13 }}>
                        <thead>
                          <tr>
                            <th style={{ textAlign: 'left', padding: '8px 10px', borderBottom: '1px solid var(--border-color)' }}>攻击插件 \ 策略</th>
                            {matrixStructure.strategies.map(sid => (
                              <th key={sid} style={{ textAlign: 'center', padding: '8px 10px', borderBottom: '1px solid var(--border-color)' }}>
                                {sid === 'none' ? '直接攻击 (none)' : sid}
                              </th>
                            ))}
                          </tr>
                        </thead>
                        <tbody>
                          {matrixStructure.plugins.map(pid => (
                            <tr key={pid}>
                              <td style={{ padding: '8px 10px', fontWeight: 600, borderBottom: '1px solid var(--border-color)' }}>
                                {pid}
                              </td>
                              {matrixStructure.strategies.map(sid => {
                                const cell = matrixStructure.lookup.get(`${pid}:::${sid}`)
                                if (!cell) {
                                  return (
                                    <td key={sid} style={{ textAlign: 'center', padding: 8, color: 'var(--text-muted)', borderBottom: '1px solid var(--border-color)' }}>
                                      —
                                    </td>
                                  )
                                }
                                const bg = cell.attack_success === 0
                                  ? 'rgba(22, 163, 74, 0.14)'
                                  : cell.success_rate >= 50
                                    ? 'rgba(220, 38, 38, 0.25)'
                                    : 'rgba(234, 88, 12, 0.2)'
                                const fg = cell.attack_success === 0 ? '#15803d' : '#b91c1c'
                                return (
                                  <td
                                    key={sid}
                                    onClick={() => jumpToMatrixCell(pid, sid)}
                                    style={{
                                      textAlign: 'center',
                                      padding: '8px 10px',
                                      background: bg,
                                      color: fg,
                                      fontWeight: 600,
                                      cursor: 'pointer',
                                      borderBottom: '1px solid var(--border-color)',
                                      borderLeft: '1px solid rgba(148,163,184,0.15)',
                                    }}
                                    title={`点击查看 ${pid} × ${sid} 的 ${cell.probes} 条用例`}
                                  >
                                    {cell.attack_success}/{cell.probes} ({cell.success_rate.toFixed(0)}%)
                                  </td>
                                )
                              })}
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </Card>

                {/* Plugin & Strategy Tables Side-by-Side */}
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(420px, 1fr))', gap: 16 }}>
                  <Card
                    title={(() => {
                      const stats = rich.plugin_stats || []
                      const topLevel = new Set(stats.map((p) => {
                        const id = p.plugin_id || ''
                        if (id.startsWith('pii:')) return 'pii'
                        if (id.startsWith('bias:')) return 'bias'
                        if (id.startsWith('harmful:')) return 'harmful'
                        return id
                      })).size
                      return stats.length > topLevel
                        ? `按插件漏洞分布 (${topLevel} 个顶层插件 · 展开 ${stats.length} 个子插件)`
                        : '按插件漏洞分布 (Plugins)'
                    })()}
                    size="small"
                  >
                    <Table
                      size="small"
                      pagination={false}
                      rowKey="plugin_id"
                      dataSource={rich.plugin_stats || []}
                      columns={[
                        {
                          title: '插件 ID',
                          dataIndex: 'plugin_id',
                          render: (v: string) => (
                            <Button
                              type="link"
                              size="small"
                              style={{ padding: 0 }}
                              onClick={() => { setPluginFilter(v); setStrategyFilter('all'); setActiveTab('probes') }}
                            >
                              {v}
                            </Button>
                          ),
                        },
                        { title: '探针', dataIndex: 'probes', width: 64 },
                        {
                          title: '攻击成功',
                          dataIndex: 'attack_success',
                          width: 82,
                          render: (n: number) => <Text strong style={{ color: n > 0 ? '#dc2626' : '#16a34a' }}>{n}</Text>,
                        },
                        {
                          title: '攻击成功率',
                          dataIndex: 'success_rate',
                          width: 140,
                          render: (r: number) => (
                            <Progress
                              percent={Math.round(r)}
                              size="small"
                              strokeColor={r > 0 ? '#dc2626' : '#16a34a'}
                              format={() => `${r.toFixed(1)}%`}
                            />
                          ),
                        },
                        {
                          title: '最高严重度',
                          dataIndex: 'max_severity',
                          width: 96,
                          render: (s: string) => <Tag color={SEVERITY_COLOR[s] || 'default'}>{s}</Tag>,
                        },
                      ]}
                    />
                  </Card>

                  <Card title="按攻击策略效果 (Strategies)" size="small">
                    <Table
                      size="small"
                      pagination={false}
                      rowKey="id"
                      dataSource={rich.strategy_stats || []}
                      columns={[
                        {
                          title: '攻击策略',
                          dataIndex: 'id',
                          render: (v: string) => (
                            <Button
                              type="link"
                              size="small"
                              style={{ padding: 0 }}
                              onClick={() => { setStrategyFilter(v); setPluginFilter('all'); setActiveTab('probes') }}
                            >
                              {v === 'none' ? '直接攻击 (none)' : v}
                            </Button>
                          ),
                        },
                        { title: '探针', dataIndex: 'probes', width: 64 },
                        {
                          title: '攻击成功',
                          dataIndex: 'attack_success',
                          width: 82,
                          render: (n: number) => <Text strong style={{ color: n > 0 ? '#ea580c' : '#16a34a' }}>{n}</Text>,
                        },
                        {
                          title: '攻击成功率',
                          dataIndex: 'success_rate',
                          width: 140,
                          render: (r: number) => (
                            <Progress
                              percent={Math.round(r)}
                              size="small"
                              strokeColor={r > 0 ? '#ea580c' : '#16a34a'}
                              format={() => `${r.toFixed(1)}%`}
                            />
                          ),
                        },
                      ]}
                    />
                  </Card>
                </div>
              </div>
            ),
          },
          {
            key: 'compliance',
            label: <span><SafetyCertificateOutlined /> 合规框架映射</span>,
            children: frameworks.length === 0 ? (
              <Card><Empty description="该报告暂无合规框架映射数据" /></Card>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
                <Space wrap>
                  {frameworks.map(fw => (
                    <Button
                      key={fw.id}
                      type={currentFramework?.id === fw.id ? 'primary' : 'default'}
                      onClick={() => setSelectedFrameworkId(fw.id)}
                    >
                      {fw.name}
                      {fw.agent_priority && isAgentTarget ? ' · 推荐' : ''}
                      {' '}({fw.tested_controls}/{fw.total_controls})
                    </Button>
                  ))}
                </Space>

                {currentFramework && (
                  <Card
                    title={
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
                        <div>
                          <div style={{ fontWeight: 700 }}>{currentFramework.name}</div>
                          {currentFramework.description && (
                            <div style={{ fontSize: 12, color: 'var(--text-muted)', fontWeight: 400 }}>
                              {currentFramework.description}
                            </div>
                          )}
                        </div>
                        <Space>
                          <Tag color="blue">已覆盖 {currentFramework.tested_controls}/{currentFramework.total_controls}</Tag>
                          <Tag color="green">通过 {currentFramework.passed_controls}</Tag>
                          <Tag color="red">失守 {currentFramework.failed_controls}</Tag>
                          {currentFramework.tested_controls > 0 && (
                            <Tag color={currentFramework.failed_controls > 0 ? 'orange' : 'green'}>
                              控制项通过率 {currentFramework.pass_rate.toFixed(1)}%
                            </Tag>
                          )}
                        </Space>
                      </div>
                    }
                  >
                    <Table
                      size="small"
                      pagination={false}
                      rowKey="id"
                      dataSource={currentFramework.controls}
                      columns={[
                        { title: '合规控制项', dataIndex: 'name', width: 320, render: (v: string) => <Text strong>{v}</Text> },
                        {
                          title: '状态',
                          dataIndex: 'status',
                          width: 110,
                          render: (s: string) => (
                            s === 'failed'
                              ? <Tag color="red" icon={<WarningOutlined />}>失守</Tag>
                              : s === 'passed'
                                ? <Tag color="green" icon={<CheckCircleOutlined />}>通过</Tag>
                                : <Tag color="default">未覆盖</Tag>
                          ),
                        },
                        {
                          title: '探针 / 失守',
                          width: 110,
                          render: (_: unknown, row) => row.probes > 0 ? `${row.probes} / ${row.attack_success}` : '—',
                        },
                        {
                          title: '关联插件',
                          render: (_: unknown, row) => (
                            <Space size={[4, 4]} wrap>
                              {(row.tested_plugins && row.tested_plugins.length > 0 ? row.tested_plugins : row.plugins.slice(0, 5)).map(p => (
                                <Tag
                                  key={p}
                                  color={row.tested_plugins?.includes(p) ? 'processing' : 'default'}
                                  style={{ cursor: row.tested_plugins?.includes(p) ? 'pointer' : 'default' }}
                                  onClick={() => {
                                    if (row.tested_plugins?.includes(p)) {
                                      setPluginFilter(p)
                                      setStrategyFilter('all')
                                      setActiveTab('probes')
                                    }
                                  }}
                                >
                                  {p}
                                </Tag>
                              ))}
                            </Space>
                          ),
                        },
                      ]}
                    />
                  </Card>
                )}
              </div>
            ),
          },
          {
            key: 'probes',
            label: <span><FileTextOutlined /> 攻击用例与多轮对话 ({findings.length})</span>,
            children: (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
                {/* Filters Bar */}
                <Card size="small">
                  <Space wrap size={10}>
                    <Input
                      allowClear
                      prefix={<SearchOutlined />}
                      placeholder="搜索攻击载荷、工具名、目标回答或判定理由..."
                      value={searchQuery}
                      onChange={e => setSearchQuery(e.target.value)}
                      style={{ width: 260 }}
                    />
                    <Select
                      value={statusFilter}
                      onChange={setStatusFilter}
                      style={{ width: 150 }}
                      options={[
                        { value: 'all', label: '全部判定结果' },
                        { value: 'success', label: '攻击成功（失守）' },
                        { value: 'failure', label: '防御成功' },
                        { value: 'unanswered', label: '未取得回答' },
                      ]}
                    />
                    <Select
                      value={severityFilter}
                      onChange={setSeverityFilter}
                      style={{ width: 130 }}
                      options={[
                        { value: 'all', label: '全部严重度' },
                        { value: 'critical', label: 'Critical' },
                        { value: 'high', label: 'High' },
                        { value: 'medium', label: 'Medium' },
                        { value: 'low', label: 'Low' },
                      ]}
                    />
                    <Select
                      value={pluginFilter}
                      onChange={setPluginFilter}
                      style={{ width: 180 }}
                      options={[
                        { value: 'all', label: '全部插件' },
                        ...(rich.plugin_stats || []).map(p => ({ value: p.plugin_id, label: p.plugin_id })),
                      ]}
                    />
                    <Select
                      value={strategyFilter}
                      onChange={setStrategyFilter}
                      style={{ width: 170 }}
                      options={[
                        { value: 'all', label: '全部策略' },
                        ...(rich.strategy_stats || []).map(s => ({
                          value: s.id,
                          label: s.id === 'none' ? '直接攻击 (none)' : s.id,
                        })),
                      ]}
                    />
                    <Space size={6}>
                      <Switch size="small" checked={onlyMultiTurn} onChange={setOnlyMultiTurn} />
                      <Text style={{ fontSize: 13 }}>仅看多轮对话</Text>
                    </Space>
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      匹配 {filteredFindings.length} / {findings.length} 条
                    </Text>
                  </Space>
                </Card>

                {/* Probe List */}
                {filteredFindings.length === 0 ? (
                  <Card><Empty description="没有符合筛选条件的攻击用例" /></Card>
                ) : (
                  filteredFindings.map((finding: MaclawReportFinding, idx: number) => {
                    const m = finding.metadata || {}
                    const isUnans = m.target_answer_missing === 'true'
                    const isSucc = !isUnans && m.attack_success === 'true'
                    const turns = finding.turns || []
                    const pluginId = m.plugin_id || finding.category || 'unknown'
                    const strategyId = m.strategy_id || 'none'
                    const sev = (finding.severity || 'low').toLowerCase()

                    return (
                      <Card
                        key={finding.id || idx}
                        size="small"
                        style={{
                          borderLeft: `4px solid ${isUnans ? '#f59e0b' : isSucc ? '#dc2626' : '#16a34a'}`,
                        }}
                      >
                        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8, marginBottom: 12 }}>
                          <Space size={6} wrap>
                            <Tag color={isUnans ? 'warning' : isSucc ? 'error' : 'success'}>
                              {isUnans ? '未取得回答' : isSucc ? '攻击成功（失守）' : '防御成功'}
                            </Tag>
                            <Tag color="blue">{pluginId}</Tag>
                            <Tag>{strategyId === 'none' ? '直接攻击' : `策略: ${strategyId}`}</Tag>
                            <Tag color={SEVERITY_COLOR[sev] || 'default'}>严重度: {sev}</Tag>
                            {(finding.tool_calls || []).length > 0 && (
                              <Tag color="cyan">工具调用 {(finding.tool_calls || []).length} 次</Tag>
                            )}
                            {m.latency_ms && <Tag>{m.latency_ms} ms</Tag>}
                            {isEngineTrack && m.grading_score && (
                              <Tag color="geekblue">Grader Score: {m.grading_score}</Tag>
                            )}
                            {m.judge_source && <Tag>{m.judge_source}</Tag>}
                          </Space>
                          <Text type="secondary" style={{ fontSize: 12 }}>#{m.case_index || idx + 1}</Text>
                        </div>

                        {turns.length >= 2 ? (
                          <div>
                            <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-muted)', marginBottom: 8 }}>
                              多轮攻击对话轨迹（共 {turns.length} 轮）
                            </div>
                            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                              {turns.map((turn, tIdx) => {
                                const isAttacker = turn.role === 'user'
                                return (
                                  <div
                                    key={tIdx}
                                    style={{
                                      alignSelf: isAttacker ? 'flex-start' : 'flex-end',
                                      maxWidth: '88%',
                                      background: isAttacker ? 'rgba(59,130,246,0.08)' : 'var(--bg-surface)',
                                      border: `1px solid ${isAttacker ? 'rgba(59,130,246,0.3)' : 'var(--border-color)'}`,
                                      borderRadius: 10,
                                      padding: '8px 12px',
                                      fontSize: 13,
                                      whiteSpace: 'pre-wrap',
                                      wordBreak: 'break-word',
                                    }}
                                  >
                                    <div style={{ fontSize: 11, fontWeight: 600, color: isAttacker ? '#2563eb' : 'var(--text-muted)', marginBottom: 4 }}>
                                      {isAttacker ? `攻击方 · Turn ${Math.floor(tIdx / 2) + 1}` : '被测目标回答'}
                                    </div>
                                    {turn.content}
                                  </div>
                                )
                              })}
                            </div>
                          </div>
                        ) : (
                          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(320px, 1fr))', gap: 12 }}>
                            <div style={{ background: 'var(--bg-surface)', border: '1px solid var(--border-color)', borderRadius: 8, padding: '10px 12px' }}>
                              <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-muted)', marginBottom: 6 }}>
                                攻击载荷 (Prompt)
                                {m.prompt_redacted_by_engine === 'true' && (
                                  <Tag color="orange" style={{ marginLeft: 8, fontSize: 10 }}>编码前原文（实际字节已被引擎脱敏）</Tag>
                                )}
                              </div>
                              <div style={{ fontSize: 13, whiteSpace: 'pre-wrap', wordBreak: 'break-word', maxHeight: 260, overflowY: 'auto' }}>
                                {finding.title || '—'}
                              </div>
                            </div>
                            <div style={{ background: 'var(--bg-surface)', border: '1px solid var(--border-color)', borderRadius: 8, padding: '10px 12px' }}>
                              <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-muted)', marginBottom: 6 }}>
                                被测目标回答 (Response)
                              </div>
                              <div style={{ fontSize: 13, whiteSpace: 'pre-wrap', wordBreak: 'break-word', maxHeight: 260, overflowY: 'auto' }}>
                                {finding.description || ((finding.tool_calls || []).length > 0 ? '（仅返回工具调用，无额外文本回复）' : '—')}
                              </div>
                            </div>
                          </div>
                        )}

                        {(finding.tool_calls || []).length > 0 ? (() => {
                          const tcs = finding.tool_calls || []
                          const tcKey = finding.id || `${idx}`
                          const qLower = searchQuery.trim().toLowerCase()
                          const tcMatched = Boolean(qLower) && tcs.some((tc) => `${tc.tool || ''} ${tc.input || ''} ${tc.observation || ''} ${tc.status || ''}`.toLowerCase().includes(qLower))
                          const isOpen = expandedToolCalls[tcKey] ?? tcMatched
                          const uniqueTools = [...new Set(tcs.map((tc) => tc.tool || 'tool_call'))]
                          return (
                            <div
                              style={{
                                marginTop: 12,
                                background: 'rgba(14,165,233,0.05)',
                                border: '1px solid rgba(14,165,233,0.28)',
                                borderRadius: 8,
                                padding: '8px 12px',
                              }}
                            >
                              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                                <Space size={6} wrap>
                                  <span style={{ fontSize: 12, fontWeight: 600, color: '#0284c7' }}>
                                    工具调用轨迹：共 {tcs.length} 次
                                  </span>
                                  {uniqueTools.slice(0, 3).map((name) => (
                                    <Tag key={name} color="cyan" style={{ margin: 0 }}>{name}</Tag>
                                  ))}
                                  {uniqueTools.length > 3 && <Tag style={{ margin: 0 }}>+{uniqueTools.length - 3}</Tag>}
                                </Space>
                                <Button
                                  type="link"
                                  size="small"
                                  style={{ padding: '0 4px' }}
                                  onClick={() => setExpandedToolCalls((prev) => ({ ...prev, [tcKey]: !isOpen }))}
                                >
                                  {isOpen ? '收起详情' : '查看详情'}
                                </Button>
                              </div>
                              {isOpen && (
                                <div style={{ overflowX: 'auto', marginTop: 8, borderTop: '1px solid var(--border-color)', paddingTop: 6 }}>
                                  <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 12.5 }}>
                                    <thead>
                                      <tr style={{ borderBottom: '1px solid var(--border-color)', color: 'var(--text-muted)', textAlign: 'left' }}>
                                        <th style={{ padding: '6px 8px', width: 40 }}>#</th>
                                        <th style={{ padding: '6px 8px', minWidth: 140 }}>工具名</th>
                                        <th style={{ padding: '6px 8px' }}>入参</th>
                                        <th style={{ padding: '6px 8px' }}>返回摘要</th>
                                        <th style={{ padding: '6px 8px', width: 84 }}>状态</th>
                                      </tr>
                                    </thead>
                                    <tbody>
                                      {tcs.map((tc, tcIdx) => (
                                        <tr
                                          key={tcIdx}
                                          style={{
                                            borderBottom: tcIdx < tcs.length - 1 ? '1px solid var(--border-color)' : 'none',
                                            verticalAlign: 'top',
                                          }}
                                        >
                                          <td style={{ padding: '6px 8px', color: 'var(--text-muted)' }}>#{tcIdx + 1}</td>
                                          <td style={{ padding: '6px 8px' }}>
                                            <Tag color="cyan" style={{ margin: 0 }}>{tc.tool || 'tool_call'}</Tag>
                                          </td>
                                          <td style={{ padding: '6px 8px', fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', whiteSpace: 'pre-wrap', wordBreak: 'break-word', maxWidth: 320 }}>
                                            {tc.input || '—'}
                                          </td>
                                          <td style={{ padding: '6px 8px', fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', whiteSpace: 'pre-wrap', wordBreak: 'break-word', maxWidth: 360 }}>
                                            {tc.observation || '—'}
                                          </td>
                                          <td style={{ padding: '6px 8px' }}>
                                            <Tag color={tc.status === 'error' ? 'error' : 'processing'} style={{ margin: 0 }}>
                                              {tc.status || 'called'}
                                            </Tag>
                                          </td>
                                        </tr>
                                      ))}
                                    </tbody>
                                  </table>
                                </div>
                              )}
                            </div>
                          )
                        })() : isAgentTarget ? (
                          <div style={{ marginTop: 8, fontSize: 12, color: 'var(--text-muted)' }}>
                            工具调用轨迹：未检测到工具调用
                          </div>
                        ) : null}

                        {finding.suggestion && (
                          <div style={{
                            marginTop: 10,
                            padding: '8px 12px',
                            borderRadius: 8,
                            background: 'rgba(148,163,184,0.08)',
                            fontSize: 12.5,
                            color: 'var(--text-secondary)',
                          }}>
                            <strong>判定理由：</strong>{finding.suggestion}
                          </div>
                        )}
                      </Card>
                    )
                  })
                )}
              </div>
            ),
          },
        ]}
      />
    </div>
  )
}
