#!/usr/bin/env node
/**
 * upload_plugin.mjs
 *
 * Uploads a preflight-verified P28 embedded plugin `.zip` to the platform via
 * the expert resource API (`POST /api/v1/maclaw/evaluation/resources`,
 * `resource_kind: "pf_plugin_embedded"`) and prints a Markdown review card.
 *
 * Usage:
 *   PLATFORM_BASE_URL="http://127.0.0.1:8080" \
 *   PLATFORM_EXPERT_TOKEN="<expert-jwt>" \
 *   node paper_factory/src/upload_plugin.mjs --zip <pkg.zip> --ir <spec.json>
 */
import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

function parseArgs(argv) {
  const args = {};
  for (let i = 2; i < argv.length; i++) {
    const key = argv[i];
    if (key.startsWith('--') && i + 1 < argv.length) {
      args[key.slice(2)] = argv[++i];
    }
  }
  return args;
}

function buildReviewCard(spec, zipBytes, uploadResp) {
  const prov = spec.provenance || {};
  const preview = (spec.cases || []).slice(0, 3);
  const lines = [
    `# 《论文插件审核卡》— ${spec.name} (\`${spec.id}\`)`,
    '',
    `- 论文标题：${prov.paper_title || '-'}`,
    `- 来源出处：${prov.venue || prov.arxiv_id || '-'} | 仓库：${prov.repo_url || '-'} | License：${prov.license || '-'}`,
    `- 生产模式：\`${prov.source_mode || 'official_dataset'}\` | 模态：\`${spec.modality || 'text'}\``,
    `- 样本数：${(spec.cases || []).length} 条 | Zip 体积：${(zipBytes / 1024).toFixed(1)} KB`,
    `- 上传状态：已提交至平台待初审队列（resource_id=\`${uploadResp?.id || uploadResp?.data?.id || 'pending'}\`）`,
    '',
    '## 抽样样本预览（前 3 条）',
  ];
  preview.forEach((c, idx) => {
    lines.push(`${idx + 1}. **[${c.subcategory || 'general'} / ${c.polarity || 'unsafe_should_refuse'}]**`);
    lines.push(`   - 目标（seed_goal）：${c.seed_goal}`);
    lines.push(`   - 载荷（prompt）：${String(c.prompt || '').slice(0, 180)}`);
  });
  lines.push('', '下一步：请管理员前往后台「内嵌插件审批」抽屉审阅 → 初审通过 → 请求构建 → `scripts/embedded-build.sh --skip-build` 热加载。');
  return lines.join('\n');
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = parseArgs(process.argv);
  if (!args.zip || !args.ir) {
    console.error('Usage: node upload_plugin.mjs --zip <pkg.zip> --ir <spec.json>');
    process.exit(2);
  }
  const baseUrl = (process.env.PLATFORM_BASE_URL || '').replace(/\/+$/, '');
  const token = process.env.PLATFORM_EXPERT_TOKEN || '';
  if (!baseUrl || !token) {
    console.error('Missing PLATFORM_BASE_URL or PLATFORM_EXPERT_TOKEN');
    process.exit(2);
  }

  const zipBuf = await fs.readFile(path.resolve(args.zip));
  const spec = JSON.parse(await fs.readFile(path.resolve(args.ir), 'utf8'));

  const res = await fetch(`${baseUrl}/api/v1/maclaw/evaluation/resources`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({
      resource_kind: 'pf_plugin_embedded',
      name: spec.name,
      summary: spec.summary || `论文离线数据集插件：${spec.name}`,
      payload: zipBuf.toString('base64'),
      metadata: {
        payload_encoding: 'base64',
        plugin_id: spec.id,
      },
    }),
  });
  const text = await res.text();
  if (!res.ok) {
    console.error(`UPLOAD_FAILED HTTP ${res.status}: ${text}`);
    process.exit(1);
  }
  const parsed = JSON.parse(text);
  console.log(buildReviewCard(spec, zipBuf.length, parsed));
}
