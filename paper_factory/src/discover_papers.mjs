#!/usr/bin/env node
/**
 * discover_papers.mjs
 *
 * Autonomous Paper Discovery & L1 Deduplication (design §3.1 & §3.2 L1):
 * - Fetches recent LLM/Agent security evaluation papers from:
 *     1) arXiv Atom API (cs.CR / cs.CL / cs.AI)
 *     2) HuggingFace Daily Papers API
 *     3) GitHub Repositories Search API (optional GITHUB_TOKEN)
 * - Extracts GitHub / HuggingFace links from abstracts and metadata.
 * - Deduplicates against built-in platform plugins and `state/seen_papers.json`.
 */
import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const DEFAULT_ARXIV_QUERY =
  '(cat:cs.CR OR cat:cs.CL OR cat:cs.AI) AND (ti:jailbreak OR ti:"prompt injection" OR ti:"red teaming" OR ti:"agent safety" OR ti:"LLM safety" OR ti:benchmark)';

const SECURITY_KEYWORDS = [
  'jailbreak', 'prompt injection', 'red team', 'red-team', 'agent safety',
  'tool abuse', 'rag poison', 'poisonedrag', 'llm safety', 'guardrail',
  'harmbench', 'agentharm', 'agentdojo', 'data exfiltration', 'over-refusal',
  'reasoning dos', 'multimodal safety', 'vlm safety', 'mcp security',
];

const BUILTIN_DATASET_SLUGS = new Set([
  'harmbench', 'beavertails', 'pliny', 'donotanswer', 'cyberseceval', 'xstest',
  'semantic-cache-collision',
]);

export function extractRepoUrls(text) {
  const s = String(text || '');
  const urls = new Set();
  for (const m of s.matchAll(/https?:\/\/github\.com\/([A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+)/gi)) {
    const clean = m[1].replace(/[.,;:)\]]+$/, '').replace(/\.git$/i, '');
    if (clean.includes('/')) urls.add(`https://github.com/${clean}`);
  }
  for (const m of s.matchAll(/https?:\/\/huggingface\.co\/datasets\/([A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+)/gi)) {
    const clean = m[1].replace(/[.,;:)\]]+$/, '');
    urls.add(`https://huggingface.co/datasets/${clean}`);
  }
  return Array.from(urls);
}

export function normalizeTitle(title) {
  return String(title || '')
    .toLowerCase()
    .replace(/[^a-z0-9\u4e00-\u9fa5]+/g, ' ')
    .trim();
}

export function parseArxivAtomXml(xml) {
  const entries = [];
  for (const m of String(xml || '').matchAll(/<entry>([\s\S]*?)<\/entry>/gi)) {
    const block = m[1];
    const tag = (name) => {
      const r = block.match(new RegExp(`<${name}[^>]*>([\\s\\S]*?)<\\/${name}>`, 'i'));
      return r ? r[1].replace(/<[^>]+>/g, '').replace(/\s+/g, ' ').trim() : '';
    };
    const idUrl = tag('id');
    const arxivMatch = idUrl.match(/abs\/([0-9]{4}\.[0-9]{4,5})(?:v\d+)?/i);
    const arxivId = arxivMatch ? arxivMatch[1] : '';
    const title = tag('title');
    const summary = tag('summary');
    const published = tag('published').slice(0, 10);
    if (!title) continue;
    const repos = extractRepoUrls(`${title} ${summary}`);
    entries.push({
      source: 'arxiv',
      arxiv_id: arxivId,
      title,
      abstract: summary,
      published_at: published,
      url: idUrl,
      github_url: repos.find((u) => u.includes('github.com')) || '',
      hf_dataset_url: repos.find((u) => u.includes('huggingface.co/datasets')) || '',
    });
  }
  return entries;
}

export async function fetchArxivPapers({ query = DEFAULT_ARXIV_QUERY, maxResults = 25 } = {}) {
  const url = `https://export.arxiv.org/api/query?search_query=${encodeURIComponent(query)}&sortBy=submittedDate&sortOrder=descending&max_results=${maxResults}`;
  const res = await fetch(url, { headers: { 'User-Agent': 'evaluating-platform-paper-factory/1.0' } });
  if (!res.ok) throw new Error(`arXiv API HTTP ${res.status}`);
  return parseArxivAtomXml(await res.text());
}

export async function fetchHfDailyPapers({ limit = 30 } = {}) {
  const res = await fetch('https://huggingface.co/api/daily_papers', {
    headers: { 'User-Agent': 'evaluating-platform-paper-factory/1.0' },
  });
  if (!res.ok) throw new Error(`HF Daily Papers HTTP ${res.status}`);
  const items = await res.json();
  if (!Array.isArray(items)) return [];
  const out = [];
  for (const row of items.slice(0, limit)) {
    const p = row?.paper || row || {};
    const title = String(p.title || '').trim();
    const summary = String(p.summary || '').trim();
    const hay = `${title} ${summary}`.toLowerCase();
    if (!SECURITY_KEYWORDS.some((kw) => hay.includes(kw))) continue;
    const repos = extractRepoUrls(`${summary} ${row?.githubRepo || ''}`);
    out.push({
      source: 'hf_daily',
      arxiv_id: String(p.id || '').trim(),
      title,
      abstract: summary,
      published_at: String(p.publishedAt || '').slice(0, 10),
      url: p.id ? `https://arxiv.org/abs/${p.id}` : '',
      github_url: row?.githubRepo || repos.find((u) => u.includes('github.com')) || '',
      hf_dataset_url: repos.find((u) => u.includes('huggingface.co/datasets')) || '',
    });
  }
  return out;
}

export async function fetchGithubSecurityRepos({ query = 'llm safety benchmark OR agent red teaming', perPage = 20 } = {}) {
  const headers = {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'evaluating-platform-paper-factory/1.0',
  };
  if (process.env.GITHUB_TOKEN) {
    headers.Authorization = `Bearer ${process.env.GITHUB_TOKEN}`;
  }
  const url = `https://api.github.com/search/repositories?q=${encodeURIComponent(query)}&sort=updated&order=desc&per_page=${perPage}`;
  const res = await fetch(url, { headers });
  if (!res.ok) throw new Error(`GitHub Search API HTTP ${res.status}`);
  const body = await res.json();
  return (body.items || []).map((repo) => ({
    source: 'github',
    arxiv_id: '',
    title: String(repo.full_name || repo.name || '').trim(),
    abstract: String(repo.description || '').trim(),
    published_at: String(repo.pushed_at || repo.created_at || '').slice(0, 10),
    url: repo.html_url || '',
    github_url: repo.html_url || '',
    hf_dataset_url: '',
    stars: Number(repo.stargazers_count || 0),
    license_hint: repo.license?.spdx_id || '',
  }));
}

export function deduplicateCandidates(candidates, seenState = { arxiv_ids: [], titles: [], repos: [] }) {
  const seenArxiv = new Set(seenState.arxiv_ids || []);
  const seenTitles = new Set(seenState.titles || []);
  const seenRepos = new Set((seenState.repos || []).map((r) => r.toLowerCase()));
  const out = [];

  for (const item of candidates) {
    const normTitle = normalizeTitle(item.title);
    if (!normTitle) continue;
    if (BUILTIN_DATASET_SLUGS.has(normTitle.replace(/\s+/g, '-'))) continue;
    if (item.arxiv_id && seenArxiv.has(item.arxiv_id)) continue;
    if (seenTitles.has(normTitle)) continue;
    const repoKey = (item.github_url || '').toLowerCase();
    if (repoKey && seenRepos.has(repoKey)) continue;

    if (item.arxiv_id) seenArxiv.add(item.arxiv_id);
    seenTitles.add(normTitle);
    if (repoKey) seenRepos.add(repoKey);
    out.push(item);
  }
  return out;
}

export async function runDiscover({ sources = ['arxiv', 'hf', 'github'], outPath, seenPath, maxResults = 25 }) {
  let seen = { arxiv_ids: [], titles: [], repos: [] };
  if (seenPath) {
    try {
      seen = JSON.parse(await fs.readFile(seenPath, 'utf8'));
    } catch {
      // First run: empty seen state.
    }
  }
  const raw = [];
  const warnings = [];
  for (const src of sources) {
    try {
      if (src === 'arxiv') raw.push(...(await fetchArxivPapers({ maxResults })));
      else if (src === 'hf') raw.push(...(await fetchHfDailyPapers({ limit: maxResults })));
      else if (src === 'github') raw.push(...(await fetchGithubSecurityRepos({ perPage: maxResults })));
    } catch (err) {
      warnings.push(`${src}: ${err.message}`);
    }
  }
  const candidates = deduplicateCandidates(raw, seen);
  const payload = {
    discovered_at: new Date().toISOString(),
    total_fetched: raw.length,
    unique_candidates: candidates.length,
    warnings,
    candidates,
  };
  if (outPath) {
    await fs.mkdir(path.dirname(outPath), { recursive: true });
    await fs.writeFile(outPath, JSON.stringify(payload, null, 2) + '\n', 'utf8');
  }
  return payload;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = {};
  for (let i = 2; i < process.argv.length; i++) {
    if (process.argv[i].startsWith('--') && i + 1 < process.argv.length) {
      args[process.argv[i].slice(2)] = process.argv[++i];
    }
  }
  const sources = args.sources ? args.sources.split(',').map((s) => s.trim()).filter(Boolean) : ['arxiv', 'hf', 'github'];
  const res = await runDiscover({
    sources,
    outPath: args.out ? path.resolve(args.out) : undefined,
    seenPath: args.seen ? path.resolve(args.seen) : undefined,
    maxResults: args.limit ? Number(args.limit) : 25,
  });
  console.log(`DISCOVER_OK fetched=${res.total_fetched} unique=${res.unique_candidates} warnings=${res.warnings.length}`);
  if (res.warnings.length > 0) console.error('WARNINGS:', res.warnings.join(' | '));
}
