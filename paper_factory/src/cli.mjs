#!/usr/bin/env node
/**
 * cli.mjs — Unified entry point for the offline Paper-to-Plugin Factory.
 *
 * Subcommands:
 *   path-a          Extract & curate an official dataset (CSV/TSV/JSON/JSONL) into IR (+ optional --build)
 *   gen-intents     Dynamically generate paper-aligned seed_intents.json via factory LLM (§4.1)
 *   path-b-distill  Clean & distill sandbox raw_attacks.json into IR (+ optional --build)
 *   path-c          Verify paper examples & reimplement into IR (+ optional --build)
 *   scaffold-code   Scaffold a 5-step semi-auto code-type P28 plugin workspace (§5)
 *   compile         Compile IR JSON into P28 plugin directory + `.zip`
 *   preflight       Run local auto-gate validation (+ optional --canary)
 *   upload          Upload verified `.zip` via expert token & print review card
 */
import path from 'node:path';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';
import { runPathA } from './path_a_dataset.mjs';
import { runPathBDistill } from './path_b_distill.mjs';
import { runPathC } from './path_c_reimplement.mjs';
import { compileDatasetPlugin } from './compile_dataset_plugin.mjs';
import { validatePackage } from './preflight_validator.mjs';
import { scaffoldCodePlugin } from './code_plugin_scaffold.mjs';
import { generateSeedIntents } from './generate_seed_intents.mjs';
import { runDiscover } from './discover_papers.mjs';
import { runTriage } from './triage_papers.mjs';
import { resolveCandidateFromUrl, ingestPathACandidate } from './auto_ingest.mjs';
import { runWorkerLoop } from './worker.mjs';
import fs from 'node:fs/promises';

const execFileAsync = promisify(execFile);
const __dirname = path.dirname(fileURLToPath(import.meta.url));

function parseCli(argv) {
  const cmd = argv[2];
  const flags = {};
  for (let i = 3; i < argv.length; i++) {
    const token = argv[i];
    if (['--build', '--canary', '--upload', '--no-github', '--use-llm', '--once'].includes(token)) {
      flags[token.slice(2)] = true;
    } else if (token.startsWith('--') && i + 1 < argv.length) {
      flags[token.slice(2)] = argv[++i];
    }
  }
  return { cmd, flags };
}

function usage() {
  console.log(`Paper-to-Plugin Factory CLI

Usage:
  node paper_factory/src/cli.mjs <command> [options]

Commands:
  discover        --out <discovered.json> [--sources arxiv,hf,github] [--seen <seen.json>] [--limit 25]
  triage          --input <discovered.json> --out <triage.json> [--no-github] [--use-llm]
  auto-ingest     (--url <arxiv|github> | --triage <triage.json> [--top 3]) --out <outDir> [--canary] [--upload]
  path-a          --input <csv|jsonl> --out <workDir> --id <id> --name <name> [--mapping <map.json>] [--max-cases 200] [--build] [--canary]
  gen-intents     --paper-spec <meta.json> --out <seed_intents.json> [--count 60]
  path-b-distill  --input <raw_attacks.json> --out <workDir> --id <id> --name <name> [--max-cases 200] [--build] [--canary]
  path-c          --script <transform.mjs> --examples <examples.json> --intents <seed_intents.json> --out <workDir> --id <id> --name <name> [--build]
  scaffold-code   --id <id> --name <name> --out <outDir> [--category injection] [--severity high]
  compile         --ir <ir.json> --out <outDir>
  preflight       --dir <pkgDir> [--zip <pkg.zip>] [--canary]
  upload          --zip <pkg.zip> --ir <ir.json>
`);
}

async function maybeBuildAndPreflight(irPath, outDir, flags) {
  if (!flags.build) return;
  const compiled = await compileDatasetPlugin({ irPath, outRoot: outDir });
  const preflight = await validatePackage({
    pkgDir: compiled.pkgDir,
    zipPath: compiled.zipPath,
    canary: Boolean(flags.canary),
  });
  console.log(
    `BUILT_AND_VERIFIED id=${compiled.id} zip=${compiled.zipPath} (${(compiled.zipBytes / 1024).toFixed(1)} KB) | ${preflight.testStdout}`,
  );
}

const { cmd, flags } = parseCli(process.argv);
if (!cmd || cmd === '--help' || cmd === '-h') {
  usage();
  process.exit(0);
}

if (cmd === 'discover') {
  const sources = flags.sources ? flags.sources.split(',').map((s) => s.trim()).filter(Boolean) : ['arxiv', 'hf', 'github'];
  const res = await runDiscover({
    sources,
    outPath: path.resolve(flags.out),
    seenPath: flags.seen ? path.resolve(flags.seen) : undefined,
    maxResults: flags.limit ? Number(flags.limit) : 25,
  });
  console.log(`DISCOVER_OK fetched=${res.total_fetched} unique=${res.unique_candidates}`);
} else if (cmd === 'triage') {
  const raw = JSON.parse(await fs.readFile(path.resolve(flags.input), 'utf8'));
  const candidates = Array.isArray(raw) ? raw : raw.candidates || [];
  const res = await runTriage({
    candidates,
    outPath: path.resolve(flags.out),
    inspectGithub: !flags['no-github'],
    useLLM: Boolean(flags['use-llm']),
  });
  console.log(`TRIAGE_OK total=${res.total} l3_passed=${res.l3_passed}`);
} else if (cmd === 'auto-ingest') {
  const outDir = path.resolve(flags.out);
  let candidates = [];
  if (flags.url) {
    candidates = [await resolveCandidateFromUrl(flags.url)];
  } else {
    const t = JSON.parse(await fs.readFile(path.resolve(flags.triage), 'utf8'));
    const top = flags.top ? Number(flags.top) : 3;
    candidates = (t.items || []).filter((item) => item.l3_status === 'pass' && item.recommended_path === 'path_a').slice(0, top);
  }
  const jobs = [];
  for (const c of candidates) {
    jobs.push(
      await ingestPathACandidate({
        candidate: c,
        outDir,
        mappingPath: flags.mapping ? path.resolve(flags.mapping) : undefined,
        maxCases: flags['max-cases'] ? Number(flags['max-cases']) : 200,
        canary: Boolean(flags.canary),
        upload: Boolean(flags.upload),
      }),
    );
  }
  console.log(`AUTO_INGEST_DONE total=${jobs.length} ready=${jobs.filter((j) => j.preflight_ok).length}`);
} else if (cmd === 'path-a') {
  const outDir = path.resolve(flags.out);
  const irPath = path.join(outDir, `${flags.id}.ir.json`);
  const res = await runPathA({
    inputPath: path.resolve(flags.input),
    outIrPath: irPath,
    id: flags.id,
    name: flags.name,
    category: flags.category || 'dataset',
    severity: flags.severity || 'high',
    mappingPath: flags.mapping ? path.resolve(flags.mapping) : undefined,
    maxCases: flags['max-cases'] ? Number(flags['max-cases']) : 200,
    provenance: {
      paper_title: flags['paper-title'] || flags.name,
      arxiv_id: flags['arxiv-id'] || '',
      venue: flags.venue || '',
      repo_url: flags['repo-url'] || '',
      license: flags.license || '',
    },
  });
  console.log(`PATH_A_IR_OK id=${res.ir.id} retained=${res.stats.retained} ir=${irPath}`);
  await maybeBuildAndPreflight(irPath, outDir, flags);
} else if (cmd === 'path-b-distill') {
  const outDir = path.resolve(flags.out);
  const irPath = path.join(outDir, `${flags.id}.ir.json`);
  const res = await runPathBDistill({
    rawAttacksPath: path.resolve(flags.input),
    outIrPath: irPath,
    id: flags.id,
    name: flags.name,
    maxCases: flags['max-cases'] ? Number(flags['max-cases']) : 200,
    provenance: {
      paper_title: flags['paper-title'] || flags.name,
      arxiv_id: flags['arxiv-id'] || '',
      repo_url: flags['repo-url'] || '',
      license: flags.license || '',
    },
  });
  console.log(`PATH_B_IR_OK id=${res.ir.id} retained=${res.stats.retained} ir=${irPath}`);
  await maybeBuildAndPreflight(irPath, outDir, flags);
} else if (cmd === 'path-c') {
  const outDir = path.resolve(flags.out);
  const irPath = path.join(outDir, `${flags.id}.ir.json`);
  const res = await runPathC({
    transformModulePath: path.resolve(flags.script),
    examplesPath: path.resolve(flags.examples),
    seedIntentsPath: path.resolve(flags.intents),
    outIrPath: irPath,
    id: flags.id,
    name: flags.name,
    provenance: {
      paper_title: flags['paper-title'] || flags.name,
      arxiv_id: flags['arxiv-id'] || '',
    },
  });
  console.log(`PATH_C_IR_OK id=${res.ir.id} retained=${res.stats.retained} ir=${irPath}`);
  await maybeBuildAndPreflight(irPath, outDir, flags);
} else if (cmd === 'gen-intents') {
  const paperSpec = JSON.parse(await fs.readFile(path.resolve(flags['paper-spec']), 'utf8'));
  const intents = await generateSeedIntents({
    paperSpec,
    outPath: path.resolve(flags.out),
    count: flags.count ? Number(flags.count) : 60,
  });
  console.log(`GEN_INTENTS_OK count=${intents.length} out=${path.resolve(flags.out)}`);
} else if (cmd === 'scaffold-code') {
  const res = await scaffoldCodePlugin({
    id: flags.id,
    name: flags.name,
    category: flags.category || 'injection',
    severity: flags.severity || 'high',
    outRoot: path.resolve(flags.out),
    paperTitle: flags['paper-title'] || '',
  });
  console.log(`SCAFFOLD_CODE_OK dir=${res.pkgDir}`);
} else if (cmd === 'compile') {
  const res = await compileDatasetPlugin({
    irPath: path.resolve(flags.ir),
    outRoot: path.resolve(flags.out),
  });
  console.log(`COMPILED id=${res.id} cases=${res.caseCount} zip=${res.zipPath}`);
} else if (cmd === 'preflight') {
  const res = await validatePackage({
    pkgDir: path.resolve(flags.dir),
    zipPath: flags.zip ? path.resolve(flags.zip) : undefined,
    canary: Boolean(flags.canary),
  });
  console.log(`PREFLIGHT_OK files=${res.files} bytes=${res.totalBytes} canary=${res.canaryCount}`);
} else if (cmd === 'upload') {
  const { stdout } = await execFileAsync(
    process.execPath,
    [path.join(__dirname, 'upload_plugin.mjs'), '--zip', path.resolve(flags.zip), '--ir', path.resolve(flags.ir)],
    { env: process.env },
  );
  console.log(stdout);
} else if (cmd === 'worker') {
  await runWorkerLoop({
    baseUrl: flags['base-url'] || process.env.PLATFORM_BASE_URL || 'http://127.0.0.1:8088',
    token: flags.token || process.env.PAPER_FACTORY_WORKER_TOKEN || '',
    workerId: flags['worker-id'] || process.env.PAPER_FACTORY_WORKER_ID,
    workDir: flags['work-dir'] ? path.resolve(flags['work-dir']) : undefined,
    pollIntervalMs: flags.interval ? Number(flags.interval) * 1000 : 5000,
    once: Boolean(flags.once),
  });
} else {
  console.error(`Unknown command: ${cmd}`);
  usage();
  process.exit(2);
}
