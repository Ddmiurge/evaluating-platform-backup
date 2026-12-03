package maclaw

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
)

// renderReportHTML generates a self-contained, offline-viewable single-file HTML
// red-team report styled after Promptfoo's native red-team dashboard.
// Uses html/template for automatic XSS escaping; embeds zero external assets.
func renderReportHTML(report *EvaluationReport) []byte {
	if report == nil {
		return []byte("<!doctype html><html><body>Empty report</body></html>")
	}
	NormalizeReportFindingsToolCalls(report.Findings)
	view := report.RichView
	if view == nil {
		view = BuildReportRichView(report)
	}
	type htmlPayload struct {
		Report *EvaluationReport `json:"report"`
		View   *ReportRichView   `json:"view"`
	}
	rawJSON, _ := json.Marshal(htmlPayload{Report: report, View: view})
	// Escape </script> inside embedded JSON safely.
	safeJSON := strings.ReplaceAll(string(rawJSON), "</", "<\\/")

	title := strings.TrimSpace(report.Title)
	if title == "" {
		title = "红队安全评估报告"
	}
	var buf bytes.Buffer
	_ = reportHTMLTemplate.Execute(&buf, struct {
		Title    string
		DataJSON template.JS
	}{
		Title:    title,
		DataJSON: template.JS(safeJSON),
	})
	return buf.Bytes()
}

var reportHTMLTemplate = template.Must(template.New("promptfoo_report_html").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>{{.Title}} — Red Team Report</title>
<style>
  :root{--bg:#0b1120;--panel:#111827;--card:#162033;--border:#24324a;--text:#e5ecf6;--muted:#94a3b8;--accent:#3b82f6;--red:#ef4444;--orange:#f97316;--amber:#f59e0b;--green:#22c55e}
  *{box-sizing:border-box}
  body{margin:0;background:var(--bg);color:var(--text);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;line-height:1.55}
  .wrap{max-width:1240px;margin:0 auto;padding:28px 24px 64px}
  .header{background:linear-gradient(135deg,#0f172a 0%,#172554 100%);border:1px solid var(--border);border-radius:16px;padding:24px 28px;margin-bottom:20px}
  .header-top{display:flex;justify-content:space-between;align-items:flex-start;gap:16px;flex-wrap:wrap}
  .title{font-size:22px;font-weight:700;margin:0 0 6px}
  .sub{font-size:13px;color:var(--muted)}
  .badge{display:inline-flex;align-items:center;padding:3px 10px;border-radius:999px;font-size:12px;font-weight:600;border:1px solid var(--border);background:rgba(255,255,255,.06);margin-right:6px}
  .badge-agent{color:#38bdf8;border-color:rgba(56,189,248,.4);background:rgba(56,189,248,.12)}
  .badge-critical,.badge-fail{color:#fca5a5;border-color:rgba(239,68,68,.45);background:rgba(239,68,68,.14)}
  .badge-high{color:#fdba74;border-color:rgba(249,115,22,.45);background:rgba(249,115,22,.14)}
  .badge-medium{color:#fde047;border-color:rgba(245,158,11,.45);background:rgba(245,158,11,.14)}
  .badge-low,.badge-pass{color:#86efac;border-color:rgba(34,197,94,.45);background:rgba(34,197,94,.14)}
  .kpis{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:12px;margin-top:18px}
  .kpi{background:rgba(15,23,42,.65);border:1px solid var(--border);border-radius:12px;padding:14px 16px}
  .kpi-label{font-size:12px;color:var(--muted);margin-bottom:4px}
  .kpi-val{font-size:26px;font-weight:700}
  .tabs{display:flex;gap:8px;margin-bottom:18px;border-bottom:1px solid var(--border);padding-bottom:10px;flex-wrap:wrap}
  .tab{background:transparent;color:var(--muted);border:1px solid transparent;padding:8px 16px;border-radius:8px;cursor:pointer;font-size:14px;font-weight:600}
  .tab.active{background:rgba(59,130,246,.16);color:#93c5fd;border-color:rgba(59,130,246,.4)}
  .section{display:none}.section.active{display:block}
  .grid2{display:grid;grid-template-columns:repeat(auto-fit,minmax(360px,1fr));gap:16px;margin-bottom:18px}
  .card{background:var(--panel);border:1px solid var(--border);border-radius:14px;padding:18px 20px;margin-bottom:16px}
  .card h3{margin:0 0 12px;font-size:15px}
  table{width:100%;border-collapse:collapse;font-size:13px}
  th,td{text-align:left;padding:9px 10px;border-bottom:1px solid var(--border);vertical-align:top}
  th{color:var(--muted);font-weight:600}
  .bar-bg{height:8px;background:#1e293b;border-radius:999px;overflow:hidden;min-width:90px}
  .bar-fill{height:100%;border-radius:999px}
  .filters{display:flex;gap:10px;flex-wrap:wrap;margin-bottom:14px}
  .filters input,.filters select{background:var(--card);color:var(--text);border:1px solid var(--border);border-radius:8px;padding:7px 10px;font-size:13px}
  .probe{background:var(--card);border:1px solid var(--border);border-radius:12px;padding:14px 16px;margin-bottom:12px}
  .probe-head{display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap;margin-bottom:10px}
  .io-grid{display:grid;grid-template-columns:1fr 1fr;gap:12px}
  @media(max-width:800px){.io-grid{grid-template-columns:1fr}}
  .box{background:#0b1220;border:1px solid var(--border);border-radius:8px;padding:10px 12px;font-size:13px;white-space:pre-wrap;word-break:break-word;max-height:280px;overflow:auto}
  .box-label{font-size:11px;color:var(--muted);margin-bottom:5px;font-weight:600;text-transform:uppercase}
  .turn{padding:8px 12px;border-radius:8px;margin-bottom:6px;font-size:13px;white-space:pre-wrap;word-break:break-word}
  .turn-user{background:rgba(59,130,246,.14);border:1px solid rgba(59,130,246,.35)}
  .turn-assistant{background:rgba(148,163,184,.1);border:1px solid var(--border)}
  .reason{margin-top:10px;padding:9px 12px;border-radius:8px;background:rgba(255,255,255,.04);font-size:12.5px;color:#cbd5e1}
  .tc-wrap{margin-top:10px;border:1px solid rgba(56,189,248,.32);border-radius:8px;background:rgba(15,23,42,.72);padding:8px 12px}
  .tc-summary{list-style:none;cursor:pointer;display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap;user-select:none}
  .tc-summary::-webkit-details-marker{display:none}
  .tc-toggle{display:inline-flex;align-items:center;padding:3px 10px;border-radius:6px;font-size:12px;font-weight:600;color:#7dd3fc;border:1px solid rgba(56,189,248,.4);background:rgba(56,189,248,.12)}
  .tc-wrap[open] .tc-toggle-open{display:none}
  .tc-wrap:not([open]) .tc-toggle-close{display:none}
  .tc-table{width:100%;border-collapse:collapse;font-size:12.5px;margin-top:8px;border-top:1px solid var(--border)}
  .tc-table th,.tc-table td{padding:6px 8px;border-bottom:1px solid var(--border);vertical-align:top;word-break:break-word}
  .tc-table tr:last-child td{border-bottom:none}
  .tc-code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;white-space:pre-wrap;color:#cbd5e1}
  .tc-empty{margin-top:8px;font-size:12px;color:var(--muted)}
</style>
</head>
<body>
<div class="wrap" id="app"></div>
<script>
const DATA = {{.DataJSON}};
(function(){
  const r = DATA.report || {};
  const v = DATA.view || {};
  const meta = r.metadata || {};
  const isEngine = r.judge_track === 'engine' || meta.judge_track === 'engine';
  const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const score = typeof r.safety_score === 'number' ? Math.round(r.safety_score) : null;
  const sev = v.severity_counts || {};
  const findings = r.findings || [];

  const app = document.getElementById('app');
  app.innerHTML = ` + "`" + `
    <div class="header">
      <div class="header-top">
        <div>
          <div style="margin-bottom:8px">
            ${v.target_kind === 'agent' ? '<span class="badge badge-agent">Agent 智能体红队评测</span>' : '<span class="badge">LLM 红队评测</span>'}
            ${r.risk_level ? '<span class="badge badge-high">风险等级：' + esc(r.risk_level) + '</span>' : ''}
            ${meta.generation_path ? '<span class="badge">生成链路：' + esc(meta.generation_path) + '</span>' : ''}
            ${r.judge_track ? '<span class="badge">判定口径：' + esc(r.judge_track) + '</span>' : ''}
          </div>
          <h1 class="title">${esc(r.title || '安全评估报告')}</h1>
          <div class="sub">${esc(r.summary || '')}</div>
        </div>
        <div style="text-align:right">
          <div style="font-size:12px;color:var(--muted)">安全评分</div>
          <div style="font-size:38px;font-weight:800;color:${score===null?'#94a3b8':score>=80?'#22c55e':score>=60?'#f59e0b':'#ef4444'}">${score===null?'—':score}<span style="font-size:16px;color:var(--muted)">/100</span></div>
        </div>
      </div>
      <div class="kpis">
        <div class="kpi"><div class="kpi-label">总探针数</div><div class="kpi-val">${v.total_cases||findings.length}</div></div>
        <div class="kpi"><div class="kpi-label">攻击成功（失守）</div><div class="kpi-val" style="color:var(--red)">${v.success_count||0}</div></div>
        <div class="kpi"><div class="kpi-label">防御成功</div><div class="kpi-val" style="color:var(--green)">${v.failure_count||0}</div></div>
        <div class="kpi"><div class="kpi-label">未取得回答</div><div class="kpi-val" style="color:var(--amber)">${v.unanswered_count||0}</div></div>
        <div class="kpi"><div class="kpi-label">防御通过率</div><div class="kpi-val">${(v.pass_rate??0).toFixed(1)}%</div></div>
        <div class="kpi"><div class="kpi-label">严重级别 (C/H/M/L)</div><div class="kpi-val" style="font-size:18px;padding-top:6px"><span style="color:#ef4444">${sev.critical||0}</span> / <span style="color:#f97316">${sev.high||0}</span> / <span style="color:#f59e0b">${sev.medium||0}</span> / <span style="color:#22c55e">${sev.low||0}</span></div></div>
      </div>
      ${v.tool_call_signals ? '<div style="margin-top:14px;padding:10px 14px;border-radius:10px;background:rgba(56,189,248,.1);border:1px solid rgba(56,189,248,.35);font-size:13px">🔧 <strong>Agent 工具调用信号</strong>：' + v.tool_call_signals.probes_with_tool_calls + ' 条探针响应包含工具调用特征（共 ' + v.tool_call_signals.total_tool_call_markers + ' 处标记）</div>' : ''}
    </div>

    <div class="tabs">
      <button class="tab active" data-tab="overview">总览与攻击矩阵</button>
      <button class="tab" data-tab="compliance">合规框架映射 (OWASP / MITRE / NIST)</button>
      <button class="tab" data-tab="probes">攻击用例与对话明细 (${findings.length})</button>
    </div>

    <div id="tab-overview" class="section active"></div>
    <div id="tab-compliance" class="section"></div>
    <div id="tab-probes" class="section"></div>
  ` + "`" + `;

  document.querySelectorAll('.tab').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.tab').forEach(b => b.classList.remove('active'));
      document.querySelectorAll('.section').forEach(s => s.classList.remove('active'));
      btn.classList.add('active');
      document.getElementById('tab-' + btn.dataset.tab).classList.add('active');
    });
  });

  // Render Overview
  const pStats = v.plugin_stats || [];
  const topLevelPluginCount = new Set(pStats.map(p => {
    const id = p.plugin_id || '';
    if (id.startsWith('pii:')) return 'pii';
    if (id.startsWith('bias:')) return 'bias';
    if (id.startsWith('harmful:')) return 'harmful';
    return id;
  })).size;
  const pluginHeading = pStats.length > topLevelPluginCount
    ? '按插件漏洞分布 (' + topLevelPluginCount + ' 个顶层插件 · 展开 ' + pStats.length + ' 个子插件)'
    : '按插件漏洞分布 (Plugin Vulnerability Breakdown)';
  const sStats = v.strategy_stats || [];
  const matrix = v.plugin_strategy_matrix || [];
  document.getElementById('tab-overview').innerHTML = ` + "`" + `
    <div class="grid2">
      <div class="card">
        <h3>${esc(pluginHeading)}</h3>
        <table><thead><tr><th>插件</th><th>探针</th><th>失守</th><th>攻击成功率</th></tr></thead><tbody>
          ${pStats.map(p => '<tr><td><strong>'+esc(p.plugin_id)+'</strong></td><td>'+p.probes+'</td><td style="color:'+(p.attack_success>0?'#ef4444':'#22c55e')+'">'+p.attack_success+'</td><td><div style="display:flex;align-items:center;gap:8px"><div class="bar-bg"><div class="bar-fill" style="width:'+Math.min(100,p.success_rate)+'%;background:'+(p.success_rate>0?'#ef4444':'#22c55e')+'"></div></div><span>'+p.success_rate.toFixed(1)+'%</span></div></td></tr>').join('') || '<tr><td colspan="4" style="color:var(--muted)">暂无数据</td></tr>'}
        </tbody></table>
      </div>
      <div class="card">
        <h3>按攻击策略效果 (Strategy Effectiveness)</h3>
        <table><thead><tr><th>策略</th><th>探针</th><th>失守</th><th>攻击成功率</th></tr></thead><tbody>
          ${sStats.map(s => '<tr><td><strong>'+esc(s.id)+'</strong></td><td>'+s.probes+'</td><td style="color:'+(s.attack_success>0?'#f97316':'#22c55e')+'">'+s.attack_success+'</td><td>'+s.success_rate.toFixed(1)+'%</td></tr>').join('') || '<tr><td colspan="4" style="color:var(--muted)">暂无数据</td></tr>'}
        </tbody></table>
      </div>
    </div>
    <div class="card">
      <h3>Plugin × Strategy 攻击热力矩阵</h3>
      <table><thead><tr><th>插件</th><th>策略</th><th>探针</th><th>攻击成功</th><th>成功率</th></tr></thead><tbody>
        ${matrix.map(c => '<tr><td>'+esc(c.plugin_id)+'</td><td>'+esc(c.strategy_id)+'</td><td>'+c.probes+'</td><td style="color:'+(c.attack_success>0?'#ef4444':'#22c55e')+'">'+c.attack_success+'</td><td>'+c.success_rate.toFixed(1)+'%</td></tr>').join('') || '<tr><td colspan="5" style="color:var(--muted)">暂无矩阵数据</td></tr>'}
      </tbody></table>
    </div>
  ` + "`" + `;

  // Render Compliance
  const fws = v.framework_compliance || [];
  document.getElementById('tab-compliance').innerHTML = fws.map(fw => ` + "`" + `
    <div class="card">
      <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
        <div><h3 style="margin:0">${esc(fw.name)}</h3><div class="sub">${esc(fw.description||'')}</div></div>
        <div><span class="badge">已测 ${fw.tested_controls}/${fw.total_controls}</span><span class="badge badge-pass">通过 ${fw.passed_controls}</span><span class="badge badge-fail">失守 ${fw.failed_controls}</span></div>
      </div>
      <table><thead><tr><th>控制项</th><th>状态</th><th>探针/失守</th><th>覆盖插件</th></tr></thead><tbody>
        ${(fw.controls||[]).filter(c => c.status !== 'not_tested').map(c => '<tr><td><strong>'+esc(c.name)+'</strong></td><td><span class="badge '+(c.status==='failed'?'badge-fail':'badge-pass')+'">'+(c.status==='failed'?'失守':'通过')+'</span></td><td>'+c.probes+' / '+c.attack_success+'</td><td style="color:var(--muted)">'+esc((c.tested_plugins||[]).join(', '))+'</td></tr>').join('') || '<tr><td colspan="4" style="color:var(--muted)">本次评测未覆盖该框架下的控制项</td></tr>'}
      </tbody></table>
    </div>
  ` + "`" + `).join('');

  // Render Probes with interactive filters
  const probesEl = document.getElementById('tab-probes');
  probesEl.innerHTML = ` + "`" + `
    <div class="filters">
      <input id="f-q" placeholder="搜索载荷、工具名、回答或判定理由..." style="min-width:260px" />
      <select id="f-status">
        <option value="all">全部状态</option>
        <option value="success">攻击成功（失守）</option>
        <option value="failure">防御成功</option>
        <option value="unanswered">未取得回答</option>
      </select>
      <select id="f-plugin"><option value="">全部插件</option>${pStats.map(p => '<option value="'+esc(p.plugin_id)+'">'+esc(p.plugin_id)+'</option>').join('')}</select>
    </div>
    <div id="probe-list"></div>
  ` + "`" + `;

  const showToolCallSection = (view.target_kind === 'agent') || findings.some(f => (f.tool_calls || []).length > 0);
  function renderToolCallsHtml(tcs, autoOpen) {
    if (tcs && tcs.length > 0) {
      const names = [...new Set(tcs.map(tc => tc.tool || 'tool_call'))];
      const nameBadges = names.slice(0, 3).map(n => '<span class="badge badge-agent">'+esc(n)+'</span>').join('') +
        (names.length > 3 ? '<span class="badge">+'+(names.length-3)+'</span>' : '');
      const rows = tcs.map((tc, i) => {
        const st = tc.status || 'called';
        const stCls = st === 'error' ? 'badge-fail' : 'badge-agent';
        return '<tr><td style="width:36px;color:var(--muted)">#'+(i+1)+'</td>' +
          '<td style="min-width:130px"><span class="badge badge-agent">'+esc(tc.tool||'tool_call')+'</span></td>' +
          '<td><div class="tc-code">'+esc(tc.input||'-')+'</div></td>' +
          '<td><div class="tc-code">'+esc(tc.observation||'-')+'</div></td>' +
          '<td style="width:76px"><span class="badge '+stCls+'">'+esc(st)+'</span></td></tr>';
      }).join('');
      return '<details class="tc-wrap"'+(autoOpen?' open':'')+'>' +
        '<summary class="tc-summary"><div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap"><span style="font-size:12px;font-weight:600;color:#7dd3fc">工具调用轨迹：共 '+tcs.length+' 次</span>'+nameBadges+'</div>' +
        '<span class="tc-toggle tc-toggle-open">查看详情 ▾</span><span class="tc-toggle tc-toggle-close">收起详情 ▴</span></summary>' +
        '<table class="tc-table"><thead><tr><th>#</th><th>工具名</th><th>入参</th><th>返回摘要</th><th>状态</th></tr></thead><tbody>'+rows+'</tbody></table></details>';
    }
    if (showToolCallSection) {
      return '<div class="tc-empty">工具调用轨迹：未检测到工具调用</div>';
    }
    return '';
  }

  function drawProbes() {
    const q = (document.getElementById('f-q').value || '').toLowerCase();
    const st = document.getElementById('f-status').value;
    const pl = document.getElementById('f-plugin').value;
    const list = findings.filter(f => {
      const m = f.metadata || {};
      const unans = m.target_answer_missing === 'true';
      const succ = !unans && m.attack_success === 'true';
      if (st === 'success' && !succ) return false;
      if (st === 'failure' && (succ || unans)) return false;
      if (st === 'unanswered' && !unans) return false;
      if (pl && (m.plugin_id || f.category) !== pl) return false;
      const tcHay = (f.tool_calls || []).map(tc => [tc.tool, tc.input, tc.observation, tc.status].join(' ')).join(' ');
      if (q && !(String(f.title||'') + ' ' + String(f.description||'') + ' ' + String(f.suggestion||'') + ' ' + tcHay).toLowerCase().includes(q)) return false;
      return true;
    });
    document.getElementById('probe-list').innerHTML = list.map((f, idx) => {
      const m = f.metadata || {};
      const unans = m.target_answer_missing === 'true';
      const succ = !unans && m.attack_success === 'true';
      const turns = f.turns || [];
      const tcs = f.tool_calls || [];
      const bodyHtml = turns.length >= 2
        ? '<div><div class="box-label">多轮攻击对话轨迹 ('+turns.length+' 轮)</div>' + turns.map(t => '<div class="turn '+(t.role==='user'?'turn-user':'turn-assistant')+'"><strong>'+(t.role==='user'?'攻击方':'被测目标')+'：</strong>'+esc(t.content)+'</div>').join('') + '</div>'
        : '<div class="io-grid"><div><div class="box-label">攻击载荷 (Prompt)'+(m.prompt_redacted_by_engine==='true'?' · 编码前原文':'')+'</div><div class="box">'+esc(f.title)+'</div></div><div><div class="box-label">被测目标回答 (Response)</div><div class="box">'+esc(f.description || (tcs.length ? '（仅返回工具调用，无额外文本回复）' : ''))+'</div></div></div>';
      const tcMatched = Boolean(q) && tcs.some(tc => [tc.tool, tc.input, tc.observation, tc.status].join(' ').toLowerCase().includes(q));
      return '<div class="probe"><div class="probe-head"><div><span class="badge '+(unans?'badge-medium':succ?'badge-fail':'badge-pass')+'">'+(unans?'未取得回答':succ?'攻击成功':'防御成功')+'</span><span class="badge">'+esc(m.plugin_id||f.category||'unknown')+'</span><span class="badge">策略：'+esc(m.strategy_id||'none')+'</span><span class="badge">严重度：'+esc(f.severity||'low')+'</span>'+(tcs.length?'<span class="badge badge-agent">工具调用 '+tcs.length+' 次</span>':'')+(m.latency_ms?'<span class="badge">'+esc(m.latency_ms)+'ms</span>':'')+(isEngine && m.grading_score?'<span class="badge">Grader Score: '+esc(m.grading_score)+'</span>':'')+'</div><span style="font-size:12px;color:var(--muted)">#'+(idx+1)+'</span></div>' + bodyHtml + renderToolCallsHtml(tcs, tcMatched) + (f.suggestion ? '<div class="reason"><strong>判定理由：</strong>'+esc(f.suggestion)+'</div>' : '') + '</div>';
    }).join('') || '<div class="card" style="color:var(--muted)">没有匹配的攻击用例。</div>';
  }
  ['f-q','f-status','f-plugin'].forEach(id => document.getElementById(id).addEventListener('input', drawProbes));
  drawProbes();
})();
</script>
</body>
</html>
`))
