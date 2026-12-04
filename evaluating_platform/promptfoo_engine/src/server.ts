/**
 * Engine service entrypoint.
 *
 * Boot order:
 *  1. loadEnv() — asserts security switches + bearer token (fail-closed)
 *  2. verifySandbox() + assertSandboxInvariants() — refuse to boot in an unsafe
 *     sandbox (U10)
 *  3. P2-3 · native path only: assert the promptfoo DB lifecycle is resolvable
 *     and migrate the schema, before anything can need it
 *  4. mount /health (no auth, for compose healthcheck) and authed routes
 *  5. graceful shutdown: stop accepting, cancel in-flight runs, wipe workdirs
 */
import express from 'express';
import { ENGINE_WORKER_COUNT, assertNoRemoteGenerationConsent, assertSandboxInvariants, loadEnv } from './env.js';
import { bearerAuth } from './auth.js';
import { createStrategyPackagesRouter } from './routes/strategyPackages.js';
import { createEmbeddedPackagesRouter } from './routes/embeddedPackages.js';
import { TaskManager } from './manager/taskManager.js';
import { WorkdirManager } from './manager/workdir.js';
import { createRunsRouter } from './routes/runs.js';
import { executeNativeRedteamRun } from './runner/nativeRedteam.js';
import { cleanupPromptfooRunArtifacts } from './runner/promptfooStateCleanup.js';
import {
  assertPromptfooDbLifecycleResolvable,
  closePromptfooDbIfOpen,
  runPromptfooDbMigrations,
} from './runner/promptfooDbLifecycle.js';
import { formatSandboxReport, verifySandbox } from './sandbox.js';
import { version } from './version.js';

async function main(): Promise<void> {
  const env = loadEnv();

  // U10: assert the execution sandbox before anything can run a customer's
  // code. `assertSandboxInvariants` refuses to boot when the process is root or
  // a declared-and-probed property has failed; the report is logged either way
  // so a reader can tell `verified` from `declared` — the distinction the
  // design doc's "最重安全项" demands.
  const sandbox = await verifySandbox();
  for (const line of formatSandboxReport(sandbox)) {
    console.log(line);
  }
  await assertSandboxInvariants();

  // P3-3: Plan C is the only generation path, so this guard is no longer
  // conditional on a switch. It refuses to boot when the environment contains
  // variables promptfoo reads as consent to use its own remote services — the
  // engine must talk only to the platform-supplied endpoints.
  assertNoRemoteGenerationConsent();

  // P2-3 · prepare promptfoo's SQLite schema before the first run can need it.
  //
  // Both steps are fail-closed, and both are only meaningful on the native path
  // (Plan A never touches promptfoo's storage). Failing to boot is the right
  // answer for either: a missing schema turns every run into
  // `no such table: eval_results`, and an unresolvable close would silently
  // restore the unlinked-inode problem — a cleanup that looks like it works.
  assertPromptfooDbLifecycleResolvable();
  await runPromptfooDbMigrations();

  // P2-3 · native runs are serialized, and this is where that is enforced.
  //
  // promptfoo keeps ONE database file for the whole process (`getDb()` memoizes
  // the path, `PROMPTFOO_CONFIG_DIR` is latched at import), and the terminal
  // cleanup deletes that file. With two workers, worker A's terminal cleanup
  // therefore deletes worker B's in-flight results, and B's schema can vanish
  // mid-run. Measured on the U7 probe: run 2 read `["r1","r2"]` — run 1's rows
  // were still there, in an inode the cleanup could not reach.
  //
  // The trade is throughput for correctness, and it is the trade the plan
  // recorded the user choosing ("排队比偶发失败 + 数据丢失好"). It is clamped
  // here rather than left to `PROMPTFOO_ENGINE_WORKERS` because a forgotten
  // setting would silently corrupt runs — the failure would not look like a
  // configuration mistake, it would look like flaky data. A queued run stays
  // `queued` (visible on /health and through the BFF), so the wait is honest.
  const workerCount = ENGINE_WORKER_COUNT;
  if (env.workerCount !== workerCount) {
    console.log(
      `[engine] serialized by construction: PROMPTFOO_ENGINE_WORKERS=${env.workerCount} is ignored, ` +
        `running ${workerCount} worker (one shared promptfoo database; concurrent runs would delete ` +
        "each other's results)",
    );
  }

  const workdirs = new WorkdirManager(env.dataRoot);
  const manager = new TaskManager({
    workerCount,
    maxQueueDepth: env.maxQueueDepth,
    workdirs,
    async execute(run, emit) {
      // Create the isolated workdir for this run; cleanup happens in the
      // task manager's terminal path. Plan C writes promptfoo's config document
      // (which embeds the materialized generation credential) in here, so the
      // path has to be handed to the runner.
      const workdir = await workdirs.create(run.request.run_id);
      const { result } = await executeNativeRedteamRun(run, emit, workdir);
      run.status.result = result;
    },
    // U7 · Plan C makes promptfoo persist the run to its own SQLite database —
    // `doRedteamRun()` hardcodes `doEval({ write: true })`, so it cannot be
    // turned off. The destination is a module-level decision inside promptfoo
    // (see promptfooStateCleanup.ts for why it cannot be confined per run), so
    // the artifacts are removed here instead, on every terminal path.
    //
    // P2-3 · the close must come FIRST, and the order is the whole point. The
    // delete removes a path; promptfoo's memoized connection would keep writing
    // to the now-unlinked inode, so the data would not reach disk, the space
    // would not be freed, and the run's prompts would still be readable through
    // that handle. Closing drops the memo so the next run's `getDb()` re-opens
    // the path — which is what makes the delete complete and durable.
    //
    // The close lives here rather than inside `cleanupPromptfooRunArtifacts`
    // because that module deliberately imports nothing from promptfoo (so it can
    // run from a failure path without loading the library again); composing the
    // two steps at the one place both paths converge keeps that property.
    //
    // Unconditional since P3-3: the only generation path persists to promptfoo's
    // own SQLite, so every terminal run closes the connection and clears it.
    onTerminal: async (): Promise<void> => {
      await closePromptfooDbIfOpen();
      await cleanupPromptfooRunArtifacts();
    },
  });

  const app = express();
  app.disable('x-powered-by');
  // 10mb fits 5MB embedded dataset zips after base64 expansion (~6.7MB) with headroom.
  app.use(express.json({ limit: '10mb' }));

  // E-4d: receipt of the last SIGHUP-triggered embedded catalog reload. Static
  // strings only (ok / reason / batch id) — the deploy script polls /health to
  // decide whether the batch is synchronized before it finalizes (design §14.3:
  // 「同步了再显示」). Null until the first SIGHUP; `embedded_batch` itself
  // comes from the patched registry's loaded batch (boot value when no reload
  // has happened yet).
  let lastEmbeddedReload: { ok: boolean; reason: string; batch: string | null } | null = null;

  // Health endpoint: no auth, minimal info (compose healthcheck target).
  app.get('/health', (_req, res) => {
    const p28 = (globalThis as { __p28Embedded?: { loadedBatch?: string | null } }).__p28Embedded;
    res.json({
      status: 'ok',
      version,
      queued: manager.queuedCount,
      running: manager.runningCount,
      workdirs: workdirs.size,
      // P2-3：生效的 worker 数。串行化是 native 路径的行为保证，而 /health 是
      // 运维唯一无需进容器就能看到的窗口 —— 没有它就只能靠翻日志确认。
      workers: manager.workerCount,
      // E-4d: which baked/hot batch this process has loaded, and the last
      // reload receipt (busy / malformed_index / missing_index / ok).
      embedded_batch: typeof p28?.loadedBatch === 'string' ? p28.loadedBatch : null,
      embedded_reload: lastEmbeddedReload,
    });
  });

  app.use(bearerAuth(env.bearerToken));
  app.use(createRunsRouter(manager));
  // P19 · publication-time probe for CODE strategy packages (design §6.1).
  app.use(createStrategyPackagesRouter());
  // P28: embedded-plugin publication validation (runs the package's own tests
  // in a bounded child process — same trust posture as the strategy probe).
  app.use(createEmbeddedPackagesRouter());

  // U10: the sandbox report, behind the same bearer auth as the run routes.
  //
  // Deliberately NOT folded into `/health`. `/health` is unauthenticated (it is
  // the compose healthcheck target), so publishing "is the sandbox intact"
  // there would hand an unauthenticated caller a map of the engine's internals
  // — writable root, uid, whether egress is blocked. Operators need the report;
  // anonymous callers do not.
  //
  // The report distinguishes `verified` from `declared`, and `probed` says
  // whether anything was actually probed at all, so an operator reading it can
  // never mistake a declaration for a measurement.
  app.get('/sandbox', async (_req: express.Request, res: express.Response) => {
    const report = await verifySandbox();
    res.json(report);
  });

  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  app.use((err: Error, _req: express.Request, res: express.Response, _next: express.NextFunction) => {
    // Never leak stack traces or message details to the caller.
    res.status(500).json({ error: 'internal_error' });
    if (process.env.PROMPTFOO_ENGINE_DEBUG === '1') {
      console.error('[engine] unhandled error:', err.message);
    }
  });

  const server = app.listen(env.port, () => {
    // 打印**生效值**而不是配置值：P2-3 在 native 路径把 worker 数钳到 1，而
    // banner 曾打印 env.workerCount，于是验收时看到 `(workers=2)` 却要另外去翻
    // clamp 日志才能确认串行化到底有没有生效（2026-10-14 实测记录 §2.3）。
    console.log(`[engine] promptfoo-engine v${version} listening on :${env.port} (workers=${workerCount})`);
  });

  const shutdown = async (signal: string): Promise<void> => {
    console.log(`[engine] ${signal} received, shutting down`);
    server.close();
    await manager.shutdown();
    process.exit(0);
  };
  process.on('SIGTERM', () => void shutdown('SIGTERM'));
  process.on('SIGINT', () => void shutdown('SIGINT'));
  // E-4d: SIGHUP = "reload the embedded-plugin catalog from the volume" — no
  // restart, no rebuild (design §14.3). The deploy script sends it after stage
  // and then polls /health for `embedded_batch == <batch id>`. A run in flight
  // refuses the reload (single worker: mutating the registry mid-generation is
  // not safe) and the script retries on its next poll.
  //
  // NOTE (§14.6): an image WITHOUT this handler dies on SIGHUP (default
  // disposition) — deploy the new image first, then use the new script.
  process.on('SIGHUP', () => {
    const api = (
      globalThis as {
        __p28Embedded?: {
          reload?: (opts: { isBusy: () => boolean }) => { ok?: boolean; reason?: string; batch?: string | null };
        };
      }
    ).__p28Embedded;
    if (!api || typeof api.reload !== 'function') {
      lastEmbeddedReload = { ok: false, reason: 'not_patched', batch: null };
      console.log('[engine] SIGHUP: embedded reload unavailable (promptfoo not patched)');
      return;
    }
    try {
      const receipt = api.reload({ isBusy: () => manager.runningCount > 0 });
      lastEmbeddedReload = {
        ok: !!receipt?.ok,
        reason: (receipt?.reason ?? '').slice(0, 40),
        batch: receipt?.batch ?? null,
      };
    } catch {
      lastEmbeddedReload = { ok: false, reason: 'reload_threw', batch: null };
    }
    // Receipt is static strings — safe for logs (no paths, no payloads).
    console.log('[engine] SIGHUP embedded reload:', JSON.stringify(lastEmbeddedReload));
  });
}

main().catch((err: unknown) => {
  console.error('[engine] fatal:', err instanceof Error ? err.message : err);
  process.exit(1);
});
