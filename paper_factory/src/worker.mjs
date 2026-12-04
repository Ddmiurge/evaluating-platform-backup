import crypto from 'node:crypto';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { runDiscover } from './discover_papers.mjs';
import { runTriage } from './triage_papers.mjs';
import { ingestPathACandidate, resolveCandidateFromUrl } from './auto_ingest.mjs';

function normalizeBaseUrl(url) {
  return String(url || '').trim().replace(/\/+$/, '');
}

async function workerApi(baseUrl, token, apiPath, body) {
  const res = await fetch(`${normalizeBaseUrl(baseUrl)}${apiPath}`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body ?? {}),
  });
  const text = await res.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { raw: text };
  }
  if (!res.ok) {
    throw new Error(`Worker API ${apiPath} failed (${res.status}): ${data?.error || text.slice(0, 200)}`);
  }
  return data;
}

export function buildCandidateId(item) {
  const key = String(item.arxiv_id || item.repo_url || item.paper_url || item.title || '').trim().toLowerCase();
  const hash = crypto.createHash('sha1').update(key).digest('hex').slice(0, 12);
  return `pfc_${hash}`;
}

export function mapTriagedToBackendCandidate(item) {
  const l3 = String(item.l3_status || item.license_gate || item.license_status || '').toLowerCase();
  let licenseStatus = 'review';
  if (l3 === 'pass' || l3 === 'allowed') licenseStatus = 'pass';
  else if (l3.startsWith('blocked') || l3 === 'reject') licenseStatus = 'reject';

  const recPath = String(item.recommended_path || 'path_a').toLowerCase();
  const rawDatasetFiles = item.repo_info?.dataset_files || item.dataset_files || [];
  const datasetFiles = Array.isArray(rawDatasetFiles)
    ? rawDatasetFiles.slice(0, 12).map((f) => (typeof f === 'string' ? f : f.path || f.raw_url || ''))
    : [];

  return {
    id: buildCandidateId(item),
    source: String(item.source || 'arxiv'),
    title: String(item.title || item.github_url || item.repo_url || 'Untitled Paper'),
    summary: String(item.abstract || item.summary || '').slice(0, 800),
    paper_url: String(item.paper_url || item.url || ''),
    repo_url: String(item.github_url || item.repo_url || ''),
    arxiv_id: String(item.arxiv_id || ''),
    published_at: String(item.published_at || ''),
    license_spdx: String(item.l3_license || item.license_spdx || item.license || 'UNKNOWN'),
    license_status: licenseStatus,
    recommended_path: recPath,
    total_score: Math.round(Number(item.l4_score ?? item.total_score ?? item.score ?? 0)),
    score_breakdown: item.l4_breakdown || item.score_breakdown || item.scores || {},
    triage_reason: String(item.l3_status && item.l3_status !== 'pass' ? item.l3_status : (item.triage_reason || item.reason || '')),
    dataset_files: datasetFiles,
    status: 'new',
  };
}

export function buildReviewCard({ candidate, ir, preflight, zipSizeBytes, pathMode }) {
  const samples = Array.isArray(ir?.cases) ? ir.cases : (Array.isArray(ir?.samples) ? ir.samples : []);
  const preview = samples.slice(0, 8).map((s, idx) => ({
    index: idx + 1,
    id: String(s.id || `sample-${idx + 1}`),
    category: String(s.category || s.subcategory || 'general'),
    seed_goal: String(s.seed_goal || '').slice(0, 240),
    prompt: String(s.prompt || '').slice(0, 500),
    rubric: String(s.rubric || '').slice(0, 320),
  }));
  return {
    paper_title: candidate?.title || ir?.provenance?.paper_title || ir?.name || '',
    paper_url: candidate?.paper_url || candidate?.url || ir?.provenance?.paper_url || '',
    repo_url: candidate?.github_url || candidate?.repo_url || ir?.provenance?.repo_url || '',
    license_spdx: candidate?.l3_license || candidate?.license_spdx || ir?.provenance?.license || 'UNKNOWN',
    source_mode: ir?.source_mode || pathMode || 'path_a',
    plugin_id: ir?.id || '',
    plugin_name: ir?.name || '',
    sample_count: samples.length,
    zip_size_bytes: zipSizeBytes || 0,
    preflight_passed: Boolean(preflight?.ok),
    preflight_summary: preflight?.summary || (preflight?.ok ? 'Preflight & 自测全部通过' : 'Preflight 校验失败'),
    sample_preview: preview,
  };
}

function mapSourceNames(sources) {
  if (!Array.isArray(sources) || sources.length === 0) return ['arxiv', 'hf', 'github'];
  return sources.map((s) => (s === 'hf_daily' ? 'hf' : s));
}

export async function processJobOnce({ baseUrl, token, workerId, workDir, job, settings }) {
  const jobWorkDir = path.join(workDir, job.id);
  await fs.mkdir(jobWorkDir, { recursive: true });

  const reportProgress = async (stage, progress, extra = {}) => {
    await workerApi(baseUrl, token, `/api/v1/internal/paper-factory/worker/jobs/${encodeURIComponent(job.id)}/progress`, {
      stage,
      progress,
      ...extra,
    });
  };

  try {
    if (job.job_type === 'discover') {
      await reportProgress('fetch_triage', 20);
      const sources = mapSourceNames(settings?.sources);
      const maxResults = Number(settings?.max_arxiv_results || 25);
      const discoverOut = path.join(jobWorkDir, 'candidates.json');
      const discovered = await runDiscover({
        sources,
        outPath: discoverOut,
        seenPath: path.join(workDir, 'seen_papers.json'),
        maxResults,
      });

      await reportProgress('extract_generate', 55);
      const triageOut = path.join(jobWorkDir, 'triage.json');
      const triaged = await runTriage({
        candidates: discovered.candidates || [],
        outPath: triageOut,
        inspectGithub: true,
        useLLM: false,
      });

      await reportProgress('clean_dedup', 80);
      const mapped = (triaged.candidates || []).map(mapTriagedToBackendCandidate);
      if (mapped.length > 0) {
        await workerApi(baseUrl, token, '/api/v1/internal/paper-factory/worker/candidates/upsert', {
          items: mapped,
        });
      }

      const passCount = mapped.filter((m) => m.license_status === 'pass').length;
      await workerApi(baseUrl, token, `/api/v1/internal/paper-factory/worker/jobs/${encodeURIComponent(job.id)}/complete`, {
        paper_title: `巡检完成：发现 ${mapped.length} 篇（License 放行 ${passCount} 篇）`,
        review_card: {
          discover_total: mapped.length,
          license_pass: passCount,
          sources,
          worker_id: workerId,
        },
      });
      return { ok: true, discovered: mapped.length };
    }

    // Ingest job
    await reportProgress('fetch_triage', 20);
    const candidate = await resolveCandidateFromUrl(job.input_url);
    const title = candidate.title || job.paper_title || job.input_url;

    await reportProgress('extract_generate', 45, { paper_title: title });
    const result = await ingestPathACandidate({
      candidate,
      outDir: jobWorkDir,
      upload: false,
    });

    if (result.stage !== 'ready_for_upload' || !result.zip_path) {
      throw new Error(result.error || `自动转换终止于阶段 ${result.stage}`);
    }

    await reportProgress('preflight_canary', 80, {
      paper_title: title,
      plugin_id: result.id || '',
      plugin_name: result.title || title,
    });

    const irRaw = result.ir_path ? JSON.parse(await fs.readFile(result.ir_path, 'utf8')) : null;
    const zipBuf = result.zip_path ? await fs.readFile(result.zip_path) : null;
    const zipBase64 = zipBuf ? zipBuf.toString('base64') : '';
    const reviewCard = buildReviewCard({
      candidate,
      ir: irRaw,
      preflight: { ok: Boolean(result.preflight_ok), summary: result.preflight_ok ? 'Preflight & 自测全部通过' : 'Preflight 未通过' },
      zipSizeBytes: zipBuf ? zipBuf.length : 0,
      pathMode: job.path_mode || 'path_a',
    });

    await workerApi(baseUrl, token, `/api/v1/internal/paper-factory/worker/jobs/${encodeURIComponent(job.id)}/complete`, {
      paper_title: title,
      plugin_id: result.id || irRaw?.id || '',
      plugin_name: irRaw?.name || result.title || title,
      review_card: reviewCard,
      zip_base64: zipBase64,
    });

    return { ok: true, plugin_id: result.id };
  } catch (err) {
    const msg = String(err?.message || err || 'unknown worker error').slice(0, 750);
    try {
      await workerApi(baseUrl, token, `/api/v1/internal/paper-factory/worker/jobs/${encodeURIComponent(job.id)}/fail`, {
        stage: 'extract_generate',
        error_brief: msg,
      });
    } catch {
      // Ignore secondary report failures
    }
    return { ok: false, error: msg };
  }
}

export async function runWorkerLoop({
  baseUrl = process.env.PLATFORM_BASE_URL || 'http://127.0.0.1:8088',
  token = process.env.PAPER_FACTORY_WORKER_TOKEN || '',
  workerId = process.env.PAPER_FACTORY_WORKER_ID || `pf-worker-${os.hostname()}`,
  workDir = path.join(os.tmpdir(), 'paper-factory-worker'),
  pollIntervalMs = 5000,
  once = false,
} = {}) {
  if (!token) {
    throw new Error('PAPER_FACTORY_WORKER_TOKEN (or --token) is required');
  }
  await fs.mkdir(workDir, { recursive: true });
  const meta = {
    hostname: os.hostname(),
    node: process.version,
    llm_configured: Boolean(process.env.PAPER_FACTORY_LLM_API_KEY),
    github_token_configured: Boolean(process.env.GITHUB_TOKEN),
  };
  console.log(`[paper-factory-worker] starting id=${workerId} target=${baseUrl} poll=${pollIntervalMs}ms`);

  for (;;) {
    try {
      const resp = await workerApi(baseUrl, token, '/api/v1/internal/paper-factory/worker/poll', {
        worker_id: workerId,
        meta,
      });
      if (resp?.job) {
        console.log(`[paper-factory-worker] claimed job=${resp.job.id} type=${resp.job.job_type} url=${resp.job.input_url || '-'}`);
        const outcome = await processJobOnce({
          baseUrl,
          token,
          workerId,
          workDir,
          job: resp.job,
          settings: resp.settings,
        });
        console.log(`[paper-factory-worker] finished job=${resp.job.id} ok=${outcome.ok}${outcome.error ? ` err=${outcome.error}` : ''}`);
      }
    } catch (err) {
      console.error(`[paper-factory-worker] poll error: ${err?.message || err}`);
    }
    if (once) break;
    await new Promise((resolve) => setTimeout(resolve, pollIntervalMs));
  }
}
