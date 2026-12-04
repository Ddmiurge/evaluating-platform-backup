-- 032 · 论文插件工厂（docs/architecture/paper-to-plugin-pipeline.md §8）
-- 严格遵守 D-10 安全红线：主 BFF 仅做候选池、任务队列、审核卡摘要与巡检策略的持久化；
-- 真正的外网论文拉取、隔离沙箱执行与插件打包全部由独立后厂 Worker 轮询消费完成。

CREATE TABLE IF NOT EXISTS paper_factory_candidates (
    id TEXT PRIMARY KEY,
    source TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    paper_url TEXT NOT NULL DEFAULT '',
    repo_url TEXT NOT NULL DEFAULT '',
    arxiv_id TEXT NOT NULL DEFAULT '',
    published_at TEXT NOT NULL DEFAULT '',
    license_spdx TEXT NOT NULL DEFAULT '',
    license_status TEXT NOT NULL DEFAULT 'review',
    recommended_path TEXT NOT NULL DEFAULT 'path_a',
    total_score INT NOT NULL DEFAULT 0,
    score_breakdown JSONB NOT NULL DEFAULT '{}',
    triage_reason TEXT NOT NULL DEFAULT '',
    dataset_files JSONB NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'new',
    latest_job_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_paper_factory_candidates_score
    ON paper_factory_candidates(status, total_score DESC, updated_at DESC);

CREATE TABLE IF NOT EXISTS paper_factory_jobs (
    id TEXT PRIMARY KEY,
    job_type TEXT NOT NULL DEFAULT 'ingest',
    trigger_source TEXT NOT NULL DEFAULT 'manual',
    candidate_id TEXT NOT NULL DEFAULT '',
    input_url TEXT NOT NULL DEFAULT '',
    paper_title TEXT NOT NULL DEFAULT '',
    path_mode TEXT NOT NULL DEFAULT 'auto',
    auto_submit BOOLEAN NOT NULL DEFAULT TRUE,
    status TEXT NOT NULL DEFAULT 'queued',
    stage TEXT NOT NULL DEFAULT 'queued',
    progress INT NOT NULL DEFAULT 0,
    plugin_id TEXT NOT NULL DEFAULT '',
    plugin_name TEXT NOT NULL DEFAULT '',
    embedded_package_id TEXT NOT NULL DEFAULT '',
    embedded_resource_id TEXT NOT NULL DEFAULT '',
    review_card JSONB NOT NULL DEFAULT '{}',
    zip_base64 TEXT NOT NULL DEFAULT '',
    error_brief TEXT NOT NULL DEFAULT '',
    created_by UUID,
    worker_id TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_paper_factory_jobs_status_created
    ON paper_factory_jobs(status, created_at DESC);

CREATE TABLE IF NOT EXISTS paper_factory_settings (
    id TEXT PRIMARY KEY,
    config JSONB NOT NULL DEFAULT '{}',
    worker_id TEXT NOT NULL DEFAULT '',
    worker_last_seen_at TIMESTAMPTZ,
    worker_meta JSONB NOT NULL DEFAULT '{}',
    updated_by UUID,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
