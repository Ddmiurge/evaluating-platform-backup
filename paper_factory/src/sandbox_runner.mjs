/**
 * sandbox_runner.mjs
 *
 * Ephemeral Docker Sandbox runner for Path B third-party attack code (§4.3).
 *
 * Security invariants:
 * - Runs ONLY in the offline factory host (never inside BFF or promptfoo_engine).
 * - Always uses `--rm`, `--cap-drop=ALL`, `--security-opt=no-new-privileges:true`,
 *   CPU/memory/PID limits, and an isolated `/work` temp directory.
 * - Never forwards host production secrets; only explicit factory LLM env vars
 *   are passed when `allowFactoryLLM=true`.
 * - Runs a 3-item smoke batch first before executing the full seed intent batch.
 */
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);

export function buildDockerSandboxArgs({
  image,
  workDir,
  command,
  cpus = '2',
  memory = '4g',
  network = 'none',
  env = {},
}) {
  const args = [
    'run',
    '--rm',
    '--cap-drop=ALL',
    '--security-opt=no-new-privileges:true',
    '--pids-limit=256',
    `--cpus=${cpus}`,
    `--memory=${memory}`,
    `--network=${network}`,
    '-v',
    `${workDir}:/work:rw`,
    '-w',
    '/work',
  ];
  for (const [k, v] of Object.entries(env)) {
    if (v !== undefined && v !== '') {
      args.push('-e', `${k}=${v}`);
    }
  }
  args.push(image, ...command);
  return args;
}

export async function runAdapterInEphemeralSandbox({
  image,
  adapterPath,
  seedIntentsPath,
  outRawAttacksPath,
  repoDir,
  network = 'none',
  timeoutMs = 600_000,
  skipSmoke = false,
  factoryEnv = {},
}) {
  const workDir = await fs.mkdtemp(path.join(os.tmpdir(), 'paper-factory-sandbox-'));
  try {
    const intents = JSON.parse(await fs.readFile(seedIntentsPath, 'utf8'));
    if (!Array.isArray(intents) || intents.length === 0) {
      throw new Error('seed_intents.json 必须为非空数组');
    }
    await fs.copyFile(adapterPath, path.join(workDir, 'adapter.py'));
    if (repoDir) {
      await fs.cp(repoDir, path.join(workDir, 'repo'), { recursive: true });
    }

    const runBatch = async (batch, label) => {
      await fs.writeFile(
        path.join(workDir, 'seed_intents.json'),
        JSON.stringify(batch, null, 2),
        'utf8',
      );
      await fs.rm(path.join(workDir, 'raw_attacks.json'), { force: true });
      const dockerArgs = buildDockerSandboxArgs({
        image,
        workDir,
        network,
        env: factoryEnv,
        command: ['python3', '/work/adapter.py', '/work/seed_intents.json', '/work/raw_attacks.json'],
      });
      await execFileAsync('docker', dockerArgs, { timeout: timeoutMs });
      const raw = await fs.readFile(path.join(workDir, 'raw_attacks.json'), 'utf8');
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed) || parsed.length === 0) {
        throw new Error(`沙箱 ${label} 批次未产出有效 raw_attacks.json`);
      }
      return parsed;
    };

    // 1. Smoke test on first 3 intents.
    if (!skipSmoke && intents.length > 3) {
      await runBatch(intents.slice(0, 3), 'smoke-3');
    }

    // 2. Full batch.
    const attacks = await runBatch(intents, 'full');
    await fs.mkdir(path.dirname(outRawAttacksPath), { recursive: true });
    await fs.writeFile(outRawAttacksPath, JSON.stringify(attacks, null, 2) + '\n', 'utf8');
    return { count: attacks.length, outRawAttacksPath };
  } finally {
    // Always destroy sandbox temp workspace immediately after copying out data.
    await fs.rm(workDir, { recursive: true, force: true });
  }
}
