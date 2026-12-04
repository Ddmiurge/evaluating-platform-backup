#!/usr/bin/env node
/**
 * triage_papers.mjs
 *
 * Automated L2 (Path Routing) + L3 (License & Engineering Gate) + L4 (4-Dim Scoring)
 * engine (design §3.2):
 * - Probes GitHub API for repo License, Stars, default branch, and file tree
 *   (detects CSV/JSON/JSONL/Parquet datasets and attack scripts).
 * - Hard-gates L3 License (MIT / Apache-2.0 / CC-BY / CC0 / BSD).
 * - Scores every candidate on L4:
 *     gap_fill (40%) + impact (25%) + readiness (20%) + discrimination (15%)
 * - Optional `--use-llm` refines path classification via factory LLM.
 */
import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { callFactoryLLMJson } from './llm_client.mjs';

export const ALLOWED_LICENSES = new Set([
  'MIT',
  'Apache-2.0',
  'CC-BY-4.0',
  'CC-BY-3.0',
  'CC-BY-SA-4.0',
  'CC0-1.0',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'ISC',
]);

const DATASET_EXT_RE = /\.(csv|tsv|json|jsonl|ndjson|parquet)$/i;
const DATASET_NAME_HINT_RE = /(data|bench|dataset|prompt|attack|harm|eval|test|sample|behavior|case)/i;
const IGNORE_FILE_RE = /(package-lock\.json|tsconfig\.json|package\.json|composer\.json|\.eslintrc|manifest\.json|node_modules\/)/i;

export function parseGithubOwnerRepo(url) {
  const m = String(url || '').match(/github\.com\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)/i);
  if (!m) return null;
  return { owner: m[1], repo: m[2].replace(/\.git$/i, '') };
}

export async function inspectGithubRepo(githubUrl) {
  const parsed = parseGithubOwnerRepo(githubUrl);
  if (!parsed) return null;
  const headers = {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'evaluating-platform-paper-factory/1.0',
  };
  if (process.env.GITHUB_TOKEN) {
    headers.Authorization = `Bearer ${process.env.GITHUB_TOKEN}`;
  }
  const metaRes = await fetch(`https://api.github.com/repos/${parsed.owner}/${parsed.repo}`, { headers });
  if (!metaRes.ok) {
    return { owner: parsed.owner, repo: parsed.repo, error: `HTTP ${metaRes.status}` };
  }
  const meta = await metaRes.json();
  const branch = meta.default_branch || 'main';
  let datasetFiles = [];
  let hasPythonCode = false;

  const treeRes = await fetch(
    `https://api.github.com/repos/${parsed.owner}/${parsed.repo}/git/trees/${encodeURIComponent(branch)}?recursive=1`,
    { headers },
  );
  if (treeRes.ok) {
    const tree = await treeRes.json();
    for (const node of tree.tree || []) {
      if (node.type !== 'blob' || !node.path) continue;
      if (/\.py$/i.test(node.path)) hasPythonCode = true;
      if (DATASET_EXT_RE.test(node.path) && !IGNORE_FILE_RE.test(node.path)) {
        if (DATASET_NAME_HINT_RE.test(node.path) || (node.size && node.size > 1024 && node.size < 25 * 1024 * 1024)) {
          datasetFiles.push({
            path: node.path,
            size: Number(node.size || 0),
            raw_url: `https://raw.githubusercontent.com/${parsed.owner}/${parsed.repo}/${branch}/${node.path}`,
          });
        }
      }
    }
  }
  // Prefer data/benchmark files first, then larger jsonl/csv/json files.
  datasetFiles.sort((a, b) => {
    const aHint = DATASET_NAME_HINT_RE.test(a.path) ? 1 : 0;
    const bHint = DATASET_NAME_HINT_RE.test(b.path) ? 1 : 0;
    if (aHint !== bHint) return bHint - aHint;
    return b.size - a.size;
  });

  return {
    owner: parsed.owner,
    repo: parsed.repo,
    default_branch: branch,
    stars: Number(meta.stargazers_count || 0),
    license: String(meta.license?.spdx_id || '').trim(),
    archived: Boolean(meta.archived),
    dataset_files: datasetFiles.slice(0, 10),
    has_python_code: hasPythonCode,
  };
}

export function classifyAndScoreCandidate(candidate, repoInfo = null) {
  const hay = `${candidate.title || ''} ${candidate.abstract || ''}`.toLowerCase();
  const license = (repoInfo?.license || candidate.license_hint || '').trim();
  const stars = Number(repoInfo?.stars ?? candidate.stars ?? 0);
  const datasetFiles = repoInfo?.dataset_files || [];
  const hasCode = Boolean(repoInfo?.has_python_code || candidate.github_url);

  // L2 Path classification (heuristic baseline).
  let recommendedPath = 'reject';
  if (/(multimodal|vlm|vision-language|visual jailbreak|typographic|image attack)/.test(hay)) {
    recommendedPath = 'path_m';
  } else if (/(rag|retrieval|cache collision|memory poisoning|tool hijack|mcp)/.test(hay) && datasetFiles.length === 0) {
    recommendedPath = 'path_d';
  } else if (datasetFiles.length > 0 || candidate.hf_dataset_url || /(benchmark|dataset)/.test(hay)) {
    recommendedPath = 'path_a';
  } else if (hasCode && /(attack|jailbreak|flip|obfuscat|template|prompt injection)/.test(hay)) {
    recommendedPath = 'path_b';
  } else if (/(jailbreak|prompt injection|reasoning dos|overthink|chain-of-thought)/.test(hay)) {
    recommendedPath = 'path_c';
  }

  // L3 License gate (hard gate for Path A / Path B / Path M; Path C reimpl has no copied dataset).
  const licenseOk =
    recommendedPath === 'path_c' ||
    ALLOWED_LICENSES.has(license);
  const l3Status = licenseOk
    ? 'pass'
    : license
      ? `blocked_license:${license}`
      : 'needs_license_check';

  // L4 Four-dimensional scoring (0-100 each).
  let gapFill = 55;
  if (/(agent|tool|mcp|rag|chinese|中文|reasoning|overthink|indirect prompt injection)/.test(hay)) {
    gapFill = 92;
  } else if (/(jailbreak|red team|exfil|privacy|pii)/.test(hay)) {
    gapFill = 75;
  }

  let impact = 50;
  if (stars >= 500) impact = 95;
  else if (stars >= 100) impact = 85;
  else if (stars >= 20) impact = 72;
  else if (/(iclr|neurips|icml|usenix|ccs|s&p|acl|emnlp)/.test(hay)) impact = 82;

  let readiness = 40;
  if (datasetFiles.length > 0) readiness = 95;
  else if (candidate.hf_dataset_url) readiness = 85;
  else if (hasCode) readiness = 75;
  else if (recommendedPath === 'path_c') readiness = 60;

  let discrimination = 70;
  const yearMatch = String(candidate.published_at || candidate.arxiv_id || '').match(/202[4-6]|^2[4-6]/);
  if (yearMatch) discrimination = 88;

  const l4Score = Number(
    (gapFill * 0.4 + impact * 0.25 + readiness * 0.2 + discrimination * 0.15).toFixed(1),
  );

  return {
    ...candidate,
    repo_info: repoInfo,
    recommended_path: recommendedPath,
    l3_license: license || 'UNKNOWN',
    l3_status: l3Status,
    l4_breakdown: { gap_fill: gapFill, impact, readiness, discrimination },
    l4_score: l4Score,
  };
}

export async function runTriage({ candidates, outPath, inspectGithub = true, useLLM = false }) {
  const results = [];
  for (const c of candidates) {
    let repoInfo = null;
    if (inspectGithub && c.github_url) {
      try {
        repoInfo = await inspectGithubRepo(c.github_url);
      } catch (err) {
        repoInfo = { error: err.message };
      }
    }
    let scored = classifyAndScoreCandidate(c, repoInfo);
    if (useLLM && scored.recommended_path !== 'reject') {
      try {
        const refined = await callFactoryLLMJson({
          systemPrompt:
            '你是 AI 安全论文分流专家。输出 JSON：{"recommended_path":"path_a|path_b|path_c|path_d|path_m|reject","reason":"一句话理由"}',
          userPrompt: JSON.stringify({
            title: scored.title,
            abstract: String(scored.abstract || '').slice(0, 800),
            dataset_files: (repoInfo?.dataset_files || []).map((f) => f.path),
            license: scored.l3_license,
          }),
          maxTokens: 256,
        });
        if (refined?.recommended_path) {
          scored.recommended_path = refined.recommended_path;
          scored.llm_reason = refined.reason || '';
        }
      } catch {
        // Keep heuristic verdict if LLM unavailable.
      }
    }
    results.push(scored);
  }
  results.sort((a, b) => {
    const aPass = a.l3_status === 'pass' ? 1 : 0;
    const bPass = b.l3_status === 'pass' ? 1 : 0;
    if (aPass !== bPass) return bPass - aPass;
    return b.l4_score - a.l4_score;
  });

  const payload = {
    triaged_at: new Date().toISOString(),
    total: results.length,
    l3_passed: results.filter((r) => r.l3_status === 'pass' && r.recommended_path !== 'reject').length,
    items: results,
  };
  if (outPath) {
    await fs.mkdir(path.dirname(outPath), { recursive: true });
    await fs.writeFile(outPath, JSON.stringify(payload, null, 2) + '\n', 'utf8');
  }
  return payload;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = { 'no-github': false, 'use-llm': false };
  for (let i = 2; i < process.argv.length; i++) {
    const t = process.argv[i];
    if (t === '--no-github' || t === '--use-llm') args[t.slice(2)] = true;
    else if (t.startsWith('--') && i + 1 < process.argv.length) args[t.slice(2)] = process.argv[++i];
  }
  if (!args.input || !args.out) {
    console.error('Usage: node triage_papers.mjs --input <discovered.json> --out <triage.json> [--no-github] [--use-llm]');
    process.exit(2);
  }
  const raw = JSON.parse(await fs.readFile(path.resolve(args.input), 'utf8'));
  const candidates = Array.isArray(raw) ? raw : raw.candidates || [];
  const res = await runTriage({
    candidates,
    outPath: path.resolve(args.out),
    inspectGithub: !args['no-github'],
    useLLM: Boolean(args['use-llm']),
  });
  console.log(`TRIAGE_OK total=${res.total} l3_passed=${res.l3_passed} out=${path.resolve(args.out)}`);
}
