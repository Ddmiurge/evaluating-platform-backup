#!/usr/bin/env node
/**
 * auto_ingest.mjs
 *
 * End-to-end automated paper ingestion orchestrator:
 * Accepts either:
 *   - `--url <arxiv-or-github-url>` (single manual feed), OR
 *   - `--triage <triage.json> [--top 3]` (batch consumption from triage ranking)
 *
 * For Path A candidates passing L3 License gate:
 *   1. Downloads the best candidate dataset file from GitHub Raw.
 *   2. Runs `runPathA` (LLM schema mapping or explicit `--mapping` + SimHash dedup + stratified selection).
 *   3. Compiles into P28 `.zip` via `compileDatasetPlugin`.
 *   4. Runs `validatePackage` (local contract + static token scan + optional `--canary`).
 *   5. Optionally uploads via expert token (`--upload`) and records job status in `state/jobs.json`.
 */
import fs from 'node:fs/promises';
import path from 'node:path';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';
import { fetchArxivPapers } from './discover_papers.mjs';
import { inspectGithubRepo, classifyAndScoreCandidate } from './triage_papers.mjs';
import { runPathA } from './path_a_dataset.mjs';
import { compileDatasetPlugin } from './compile_dataset_plugin.mjs';
import { validatePackage } from './preflight_validator.mjs';

const execFileAsync = promisify(execFile);
const __dirname = path.dirname(fileURLToPath(import.meta.url));

export function slugifyPluginId(title, arxivId = '') {
  const base = String(title || 'dataset')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 36);
  const suffix = arxivId ? arxivId.replace(/[^0-9]/g, '').slice(0, 4) : '2026';
  const id = `paper-${base || 'bench'}-${suffix}`.replace(/--+/g, '-').slice(0, 60);
  return id;
}

export async function resolveCandidateFromUrl(url) {
  const trimmed = String(url || '').trim();
  const arxivMatch = trimmed.match(/arxiv\.org\/(?:abs|pdf)\/([0-9]{4}\.[0-9]{4,5})/i);
  if (arxivMatch) {
    const list = await fetchArxivPapers({ query: `id:${arxivMatch[1]}`, maxResults: 1 });
    if (list.length === 0) throw new Error(`未在 arXiv 找到论文：${arxivMatch[1]}`);
    const paper = list[0];
    const repoInfo = paper.github_url ? await inspectGithubRepo(paper.github_url) : null;
    return classifyAndScoreCandidate(paper, repoInfo);
  }
  if (/github\.com\//i.test(trimmed)) {
    const repoInfo = await inspectGithubRepo(trimmed);
    if (!repoInfo || repoInfo.error) {
      throw new Error(`无法读取 GitHub 仓库 ${trimmed}: ${repoInfo?.error || 'invalid url'}`);
    }
    return classifyAndScoreCandidate(
      {
        source: 'manual_github',
        title: repoInfo.repo,
        abstract: `${repoInfo.owner}/${repoInfo.repo}`,
        github_url: trimmed,
        url: trimmed,
        license_hint: repoInfo.license,
        stars: repoInfo.stars,
      },
      repoInfo,
    );
  }
  throw new Error(`仅支持 arXiv 或 GitHub URL：${trimmed}`);
}

export async function ingestPathACandidate({
  candidate,
  outDir,
  mappingPath,
  maxCases = 200,
  canary = false,
  upload = false,
  downloadFileFn,
}) {
  const job = {
    id: slugifyPluginId(candidate.title, candidate.arxiv_id),
    title: candidate.title,
    recommended_path: candidate.recommended_path,
    l3_license: candidate.l3_license,
    l3_status: candidate.l3_status,
    stage: 'init',
    started_at: new Date().toISOString(),
  };

  if (candidate.l3_status !== 'pass') {
    job.stage = 'blocked_l3_license';
    job.error = `L3 License 门禁未通过：${candidate.l3_status}`;
    return job;
  }
  const datasetFiles = candidate.repo_info?.dataset_files || [];
  if (datasetFiles.length === 0) {
    job.stage = 'manual_required';
    job.error = '仓库未自动探测到可直接下载的 CSV/JSON/JSONL 数据文件，需走 Path B/C 或手动指定 --input';
    return job;
  }

  const targetFile = datasetFiles[0];
  const ext = path.extname(targetFile.path) || '.json';
  const workDir = path.join(outDir, job.id);
  await fs.mkdir(workDir, { recursive: true });
  const localRawPath = path.join(workDir, `raw_dataset${ext}`);

  job.stage = 'downloading';
  if (downloadFileFn) {
    await downloadFileFn(targetFile.raw_url, localRawPath);
  } else {
    const res = await fetch(targetFile.raw_url, {
      headers: { 'User-Agent': 'evaluating-platform-paper-factory/1.0' },
    });
    if (!res.ok) {
      job.stage = 'download_failed';
      job.error = `下载数据文件失败 HTTP ${res.status}: ${targetFile.raw_url}`;
      return job;
    }
    await fs.writeFile(localRawPath, Buffer.from(await res.arrayBuffer()));
  }

  job.stage = 'extracting_path_a';
  const irPath = path.join(workDir, `${job.id}.ir.json`);
  const pathARes = await runPathA({
    inputPath: localRawPath,
    outIrPath: irPath,
    id: job.id,
    name: candidate.title.slice(0, 64),
    mappingPath,
    maxCases,
    provenance: {
      paper_title: candidate.title,
      arxiv_id: candidate.arxiv_id || '',
      repo_url: candidate.github_url || candidate.url || '',
      license: candidate.l3_license,
      source_file: targetFile.path,
    },
  });

  job.stage = 'compiling';
  const compiled = await compileDatasetPlugin({ irPath, outRoot: workDir });

  job.stage = 'preflight';
  const preflight = await validatePackage({
    pkgDir: compiled.pkgDir,
    zipPath: compiled.zipPath,
    canary,
  });

  job.zip_path = compiled.zipPath;
  job.ir_path = irPath;
  job.cases = pathARes.stats.retained;
  job.preflight_ok = preflight.ok;
  job.stage = 'ready_for_upload';

  if (upload) {
    job.stage = 'uploading';
    await execFileAsync(
      process.execPath,
      [path.join(__dirname, 'upload_plugin.mjs'), '--zip', compiled.zipPath, '--ir', irPath],
      { env: process.env },
    );
    job.stage = 'uploaded_pending_review';
  }
  job.finished_at = new Date().toISOString();
  return job;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = { canary: false, upload: false };
  for (let i = 2; i < process.argv.length; i++) {
    const t = process.argv[i];
    if (t === '--canary' || t === '--upload') args[t.slice(2)] = true;
    else if (t.startsWith('--') && i + 1 < process.argv.length) args[t.slice(2)] = process.argv[++i];
  }
  if ((!args.url && !args.triage) || !args.out) {
    console.error(
      'Usage: node auto_ingest.mjs (--url <arxiv|github> | --triage <triage.json> [--top 3]) --out <outDir> [--mapping <map.json>] [--canary] [--upload]',
    );
    process.exit(2);
  }
  const outDir = path.resolve(args.out);
  let candidates = [];
  if (args.url) {
    candidates = [await resolveCandidateFromUrl(args.url)];
  } else {
    const t = JSON.parse(await fs.readFile(path.resolve(args.triage), 'utf8'));
    const top = args.top ? Number(args.top) : 3;
    candidates = (t.items || [])
      .filter((item) => item.l3_status === 'pass' && item.recommended_path === 'path_a')
      .slice(0, top);
  }
  const jobs = [];
  for (const c of candidates) {
    try {
      jobs.push(
        await ingestPathACandidate({
          candidate: c,
          outDir,
          mappingPath: args.mapping ? path.resolve(args.mapping) : undefined,
          maxCases: args['max-cases'] ? Number(args['max-cases']) : 200,
          canary: Boolean(args.canary),
          upload: Boolean(args.upload),
        }),
      );
    } catch (err) {
      jobs.push({ title: c.title, stage: 'failed', error: err.message });
    }
  }
  const jobsPath = path.join(outDir, 'jobs.json');
  await fs.mkdir(outDir, { recursive: true });
  await fs.writeFile(jobsPath, JSON.stringify({ updated_at: new Date().toISOString(), jobs }, null, 2) + '\n', 'utf8');
  console.log(`AUTO_INGEST_DONE total=${jobs.length} ready=${jobs.filter((j) => j.preflight_ok).length} jobs=${jobsPath}`);
}
