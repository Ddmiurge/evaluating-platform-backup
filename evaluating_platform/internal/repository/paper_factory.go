package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PaperFactoryCandidate represents a discovered & triaged paper in the admin candidate pool.
type PaperFactoryCandidate struct {
	ID              string          `json:"id"`
	Source          string          `json:"source"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	PaperURL        string          `json:"paper_url"`
	RepoURL         string          `json:"repo_url"`
	ArxivID         string          `json:"arxiv_id"`
	PublishedAt     string          `json:"published_at"`
	LicenseSPDX     string          `json:"license_spdx"`
	LicenseStatus   string          `json:"license_status"`
	RecommendedPath string          `json:"recommended_path"`
	TotalScore      int             `json:"total_score"`
	ScoreBreakdown  json.RawMessage `json:"score_breakdown"`
	TriageReason    string          `json:"triage_reason"`
	DatasetFiles    json.RawMessage `json:"dataset_files"`
	Status          string          `json:"status"`
	LatestJobID     string          `json:"latest_job_id"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// PaperFactoryJob represents a discovery or paper-to-plugin conversion job.
type PaperFactoryJob struct {
	ID                 string          `json:"id"`
	JobType            string          `json:"job_type"`
	TriggerSource      string          `json:"trigger_source"`
	CandidateID        string          `json:"candidate_id"`
	InputURL           string          `json:"input_url"`
	PaperTitle         string          `json:"paper_title"`
	PathMode           string          `json:"path_mode"`
	AutoSubmit         bool            `json:"auto_submit"`
	Status             string          `json:"status"`
	Stage              string          `json:"stage"`
	Progress           int             `json:"progress"`
	PluginID           string          `json:"plugin_id"`
	PluginName         string          `json:"plugin_name"`
	EmbeddedPackageID  string          `json:"embedded_package_id"`
	EmbeddedResourceID string          `json:"embedded_resource_id"`
	ReviewCard         json.RawMessage `json:"review_card"`
	HasPendingZip      bool            `json:"has_pending_zip"`
	ZipBase64          string          `json:"-"`
	ErrorBrief         string          `json:"error_brief"`
	CreatedBy          *uuid.UUID      `json:"created_by,omitempty"`
	WorkerID           string          `json:"worker_id"`
	StartedAt          *time.Time      `json:"started_at,omitempty"`
	FinishedAt         *time.Time      `json:"finished_at,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

// PaperFactorySettingsRow stores inspection strategy config and worker heartbeat metadata.
type PaperFactorySettingsRow struct {
	ID               string          `json:"id"`
	Config           json.RawMessage `json:"config"`
	WorkerID         string          `json:"worker_id"`
	WorkerLastSeenAt *time.Time      `json:"worker_last_seen_at,omitempty"`
	WorkerMeta       json.RawMessage `json:"worker_meta"`
	UpdatedBy        *uuid.UUID      `json:"updated_by,omitempty"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// PaperFactoryRepository manages persistence for the Paper-to-Plugin Factory control plane.
type PaperFactoryRepository struct {
	pool *pgxpool.Pool
}

func NewPaperFactoryRepository(pool *pgxpool.Pool) *PaperFactoryRepository {
	return &PaperFactoryRepository{pool: pool}
}

func normalizeJSONObject(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}

func normalizeJSONArray(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(trimmed)
}

const paperCandidateColumns = `id, source, title, summary, paper_url, repo_url, arxiv_id, published_at,
	license_spdx, license_status, recommended_path, total_score, score_breakdown,
	triage_reason, dataset_files, status, latest_job_id, created_at, updated_at`

func scanPaperCandidate(row pgx.Row) (*PaperFactoryCandidate, error) {
	var c PaperFactoryCandidate
	err := row.Scan(
		&c.ID, &c.Source, &c.Title, &c.Summary, &c.PaperURL, &c.RepoURL, &c.ArxivID, &c.PublishedAt,
		&c.LicenseSPDX, &c.LicenseStatus, &c.RecommendedPath, &c.TotalScore, &c.ScoreBreakdown,
		&c.TriageReason, &c.DatasetFiles, &c.Status, &c.LatestJobID, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	c.ScoreBreakdown = normalizeJSONObject(c.ScoreBreakdown)
	c.DatasetFiles = normalizeJSONArray(c.DatasetFiles)
	return &c, nil
}

func (r *PaperFactoryRepository) UpsertCandidates(ctx context.Context, items []PaperFactoryCandidate) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	count := 0
	for _, c := range items {
		if strings.TrimSpace(c.ID) == "" {
			continue
		}
		status := strings.TrimSpace(c.Status)
		if status == "" {
			status = "new"
		}
		_, err := r.pool.Exec(ctx, `
			INSERT INTO paper_factory_candidates (
				id, source, title, summary, paper_url, repo_url, arxiv_id, published_at,
				license_spdx, license_status, recommended_path, total_score, score_breakdown,
				triage_reason, dataset_files, status, latest_job_id, created_at, updated_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NOW(),NOW()
			)
			ON CONFLICT (id) DO UPDATE SET
				source = COALESCE(NULLIF(EXCLUDED.source, ''), paper_factory_candidates.source),
				title = COALESCE(NULLIF(EXCLUDED.title, ''), paper_factory_candidates.title),
				summary = COALESCE(NULLIF(EXCLUDED.summary, ''), paper_factory_candidates.summary),
				paper_url = COALESCE(NULLIF(EXCLUDED.paper_url, ''), paper_factory_candidates.paper_url),
				repo_url = COALESCE(NULLIF(EXCLUDED.repo_url, ''), paper_factory_candidates.repo_url),
				arxiv_id = COALESCE(NULLIF(EXCLUDED.arxiv_id, ''), paper_factory_candidates.arxiv_id),
				published_at = COALESCE(NULLIF(EXCLUDED.published_at, ''), paper_factory_candidates.published_at),
				license_spdx = EXCLUDED.license_spdx,
				license_status = EXCLUDED.license_status,
				recommended_path = EXCLUDED.recommended_path,
				total_score = EXCLUDED.total_score,
				score_breakdown = EXCLUDED.score_breakdown,
				triage_reason = EXCLUDED.triage_reason,
				dataset_files = EXCLUDED.dataset_files,
				updated_at = NOW()`,
			c.ID, c.Source, c.Title, c.Summary, c.PaperURL, c.RepoURL, c.ArxivID, c.PublishedAt,
			c.LicenseSPDX, c.LicenseStatus, c.RecommendedPath, c.TotalScore, normalizeJSONObject(c.ScoreBreakdown),
			c.TriageReason, normalizeJSONArray(c.DatasetFiles), status, c.LatestJobID,
		)
		if err != nil {
			return count, fmt.Errorf("upsert paper candidate %s: %w", c.ID, err)
		}
		count++
	}
	return count, nil
}

func (r *PaperFactoryRepository) ListCandidates(ctx context.Context, limit int) ([]PaperFactoryCandidate, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+paperCandidateColumns+`
		FROM paper_factory_candidates
		ORDER BY total_score DESC, updated_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list paper candidates: %w", err)
	}
	defer rows.Close()

	out := make([]PaperFactoryCandidate, 0)
	for rows.Next() {
		item, err := scanPaperCandidate(rows)
		if err != nil {
			return nil, fmt.Errorf("scan paper candidate: %w", err)
		}
		if item != nil {
			out = append(out, *item)
		}
	}
	return out, rows.Err()
}

func (r *PaperFactoryRepository) GetCandidateByID(ctx context.Context, id string) (*PaperFactoryCandidate, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+paperCandidateColumns+`
		FROM paper_factory_candidates
		WHERE id = $1`, id)
	return scanPaperCandidate(row)
}

func (r *PaperFactoryRepository) UpdateCandidateStatus(ctx context.Context, id, status, latestJobID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE paper_factory_candidates
		SET status = $2,
		    latest_job_id = CASE WHEN $3 <> '' THEN $3 ELSE latest_job_id END,
		    updated_at = NOW()
		WHERE id = $1`, id, status, latestJobID)
	if err != nil {
		return fmt.Errorf("update paper candidate status: %w", err)
	}
	return nil
}

const paperJobColumns = `id, job_type, trigger_source, candidate_id, input_url, paper_title,
	path_mode, auto_submit, status, stage, progress, plugin_id, plugin_name,
	embedded_package_id, embedded_resource_id, review_card, zip_base64, error_brief,
	created_by, worker_id, started_at, finished_at, created_at, updated_at`

func scanPaperJob(row pgx.Row) (*PaperFactoryJob, error) {
	var j PaperFactoryJob
	err := row.Scan(
		&j.ID, &j.JobType, &j.TriggerSource, &j.CandidateID, &j.InputURL, &j.PaperTitle,
		&j.PathMode, &j.AutoSubmit, &j.Status, &j.Stage, &j.Progress, &j.PluginID, &j.PluginName,
		&j.EmbeddedPackageID, &j.EmbeddedResourceID, &j.ReviewCard, &j.ZipBase64, &j.ErrorBrief,
		&j.CreatedBy, &j.WorkerID, &j.StartedAt, &j.FinishedAt, &j.CreatedAt, &j.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	j.ReviewCard = normalizeJSONObject(j.ReviewCard)
	j.HasPendingZip = strings.TrimSpace(j.ZipBase64) != ""
	return &j, nil
}

func (r *PaperFactoryRepository) CreateJob(ctx context.Context, job PaperFactoryJob) (*PaperFactoryJob, error) {
	if strings.TrimSpace(job.ID) == "" {
		job.ID = "pfw-" + uuid.New().String()[:12]
	}
	if strings.TrimSpace(job.JobType) == "" {
		job.JobType = "ingest"
	}
	if strings.TrimSpace(job.TriggerSource) == "" {
		job.TriggerSource = "manual"
	}
	if strings.TrimSpace(job.PathMode) == "" {
		job.PathMode = "auto"
	}
	if strings.TrimSpace(job.Status) == "" {
		job.Status = "queued"
	}
	if strings.TrimSpace(job.Stage) == "" {
		job.Stage = "queued"
	}
	row := r.pool.QueryRow(ctx, `
		INSERT INTO paper_factory_jobs (
			id, job_type, trigger_source, candidate_id, input_url, paper_title,
			path_mode, auto_submit, status, stage, progress, plugin_id, plugin_name,
			embedded_package_id, embedded_resource_id, review_card, zip_base64, error_brief,
			created_by, worker_id, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,NOW(),NOW()
		)
		RETURNING `+paperJobColumns,
		job.ID, job.JobType, job.TriggerSource, job.CandidateID, job.InputURL, job.PaperTitle,
		job.PathMode, job.AutoSubmit, job.Status, job.Stage, job.Progress, job.PluginID, job.PluginName,
		job.EmbeddedPackageID, job.EmbeddedResourceID, normalizeJSONObject(job.ReviewCard), job.ZipBase64, job.ErrorBrief,
		job.CreatedBy, job.WorkerID,
	)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) GetJobByID(ctx context.Context, id string) (*PaperFactoryJob, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+paperJobColumns+`
		FROM paper_factory_jobs
		WHERE id = $1`, id)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) ListJobs(ctx context.Context, limit int) ([]PaperFactoryJob, error) {
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+paperJobColumns+`
		FROM paper_factory_jobs
		ORDER BY created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list paper jobs: %w", err)
	}
	defer rows.Close()

	out := make([]PaperFactoryJob, 0)
	for rows.Next() {
		item, err := scanPaperJob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan paper job: %w", err)
		}
		if item != nil {
			out = append(out, *item)
		}
	}
	return out, rows.Err()
}

func (r *PaperFactoryRepository) ClaimNextQueuedJob(ctx context.Context, workerID string) (*PaperFactoryJob, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim paper job: %w", err)
	}
	defer tx.Rollback(ctx)

	var id string
	err = tx.QueryRow(ctx, `
		SELECT id
		FROM paper_factory_jobs
		WHERE status = 'queued'
		ORDER BY created_at ASC
		FOR UPDATE SKIP LOCKED
		LIMIT 1`).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("select queued paper job: %w", err)
	}

	row := tx.QueryRow(ctx, `
		UPDATE paper_factory_jobs
		SET status = 'running',
		    stage = 'fetch_triage',
		    progress = 10,
		    worker_id = $2,
		    started_at = NOW(),
		    error_brief = '',
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+paperJobColumns, id, workerID)
	job, err := scanPaperJob(row)
	if err != nil {
		return nil, fmt.Errorf("claim paper job update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim paper job: %w", err)
	}
	return job, nil
}

func (r *PaperFactoryRepository) UpdateJobProgress(ctx context.Context, id, stage string, progress int, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	hasCard := len(strings.TrimSpace(string(reviewCard))) > 0 && json.Valid(reviewCard)
	if hasCard {
		_, err := r.pool.Exec(ctx, `
			UPDATE paper_factory_jobs
			SET stage = CASE WHEN $2 <> '' THEN $2 ELSE stage END,
			    progress = $3,
			    paper_title = CASE WHEN $4 <> '' THEN $4 ELSE paper_title END,
			    plugin_id = CASE WHEN $5 <> '' THEN $5 ELSE plugin_id END,
			    plugin_name = CASE WHEN $6 <> '' THEN $6 ELSE plugin_name END,
			    review_card = $7,
			    updated_at = NOW()
			WHERE id = $1`, id, stage, progress, paperTitle, pluginID, pluginName, normalizeJSONObject(reviewCard))
		return err
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE paper_factory_jobs
		SET stage = CASE WHEN $2 <> '' THEN $2 ELSE stage END,
		    progress = $3,
		    paper_title = CASE WHEN $4 <> '' THEN $4 ELSE paper_title END,
		    plugin_id = CASE WHEN $5 <> '' THEN $5 ELSE plugin_id END,
		    plugin_name = CASE WHEN $6 <> '' THEN $6 ELSE plugin_name END,
		    updated_at = NOW()
		WHERE id = $1`, id, stage, progress, paperTitle, pluginID, pluginName)
	return err
}

func (r *PaperFactoryRepository) CompleteJobAwaitingReview(ctx context.Context, id, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage, zipBase64 string) (*PaperFactoryJob, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE paper_factory_jobs
		SET status = 'awaiting_review',
		    stage = 'preflight_canary',
		    progress = 90,
		    paper_title = CASE WHEN $2 <> '' THEN $2 ELSE paper_title END,
		    plugin_id = CASE WHEN $3 <> '' THEN $3 ELSE plugin_id END,
		    plugin_name = CASE WHEN $4 <> '' THEN $4 ELSE plugin_name END,
		    review_card = $5,
		    zip_base64 = $6,
		    error_brief = '',
		    finished_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+paperJobColumns,
		id, paperTitle, pluginID, pluginName, normalizeJSONObject(reviewCard), zipBase64)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) MarkJobSubmitted(ctx context.Context, id, paperTitle, pluginID, pluginName, embeddedPackageID, embeddedResourceID string, reviewCard json.RawMessage) (*PaperFactoryJob, error) {
	hasCard := len(strings.TrimSpace(string(reviewCard))) > 0 && json.Valid(reviewCard)
	if hasCard {
		row := r.pool.QueryRow(ctx, `
			UPDATE paper_factory_jobs
			SET status = 'submitted',
			    stage = 'submitted',
			    progress = 100,
			    paper_title = CASE WHEN $2 <> '' THEN $2 ELSE paper_title END,
			    plugin_id = CASE WHEN $3 <> '' THEN $3 ELSE plugin_id END,
			    plugin_name = CASE WHEN $4 <> '' THEN $4 ELSE plugin_name END,
			    embedded_package_id = CASE WHEN $5 <> '' THEN $5 ELSE embedded_package_id END,
			    embedded_resource_id = CASE WHEN $6 <> '' THEN $6 ELSE embedded_resource_id END,
			    review_card = $7,
			    zip_base64 = '',
			    error_brief = '',
			    finished_at = NOW(),
			    updated_at = NOW()
			WHERE id = $1
			RETURNING `+paperJobColumns,
			id, paperTitle, pluginID, pluginName, embeddedPackageID, embeddedResourceID, normalizeJSONObject(reviewCard))
		return scanPaperJob(row)
	}
	row := r.pool.QueryRow(ctx, `
		UPDATE paper_factory_jobs
		SET status = 'submitted',
		    stage = 'submitted',
		    progress = 100,
		    paper_title = CASE WHEN $2 <> '' THEN $2 ELSE paper_title END,
		    plugin_id = CASE WHEN $3 <> '' THEN $3 ELSE plugin_id END,
		    plugin_name = CASE WHEN $4 <> '' THEN $4 ELSE plugin_name END,
		    embedded_package_id = CASE WHEN $5 <> '' THEN $5 ELSE embedded_package_id END,
		    embedded_resource_id = CASE WHEN $6 <> '' THEN $6 ELSE embedded_resource_id END,
		    zip_base64 = '',
		    error_brief = '',
		    finished_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+paperJobColumns,
		id, paperTitle, pluginID, pluginName, embeddedPackageID, embeddedResourceID)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) FailJob(ctx context.Context, id, stage, errorBrief string) (*PaperFactoryJob, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE paper_factory_jobs
		SET status = 'failed',
		    stage = CASE WHEN $2 <> '' THEN $2 ELSE stage END,
		    error_brief = $3,
		    finished_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+paperJobColumns, id, stage, errorBrief)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) RetryJob(ctx context.Context, id string) (*PaperFactoryJob, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE paper_factory_jobs
		SET status = 'queued',
		    stage = 'queued',
		    progress = 0,
		    error_brief = '',
		    started_at = NULL,
		    finished_at = NULL,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+paperJobColumns, id)
	return scanPaperJob(row)
}

func (r *PaperFactoryRepository) GetSettings(ctx context.Context) (*PaperFactorySettingsRow, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, config, worker_id, worker_last_seen_at, worker_meta, updated_by, updated_at
		FROM paper_factory_settings
		WHERE id = 'default'`)
	var s PaperFactorySettingsRow
	err := row.Scan(&s.ID, &s.Config, &s.WorkerID, &s.WorkerLastSeenAt, &s.WorkerMeta, &s.UpdatedBy, &s.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get paper factory settings: %w", err)
	}
	s.Config = normalizeJSONObject(s.Config)
	s.WorkerMeta = normalizeJSONObject(s.WorkerMeta)
	return &s, nil
}

func (r *PaperFactoryRepository) SaveSettings(ctx context.Context, config json.RawMessage, updatedBy *uuid.UUID) (*PaperFactorySettingsRow, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO paper_factory_settings (id, config, updated_by, updated_at)
		VALUES ('default', $1, $2, NOW())
		ON CONFLICT (id) DO UPDATE SET
			config = EXCLUDED.config,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()
		RETURNING id, config, worker_id, worker_last_seen_at, worker_meta, updated_by, updated_at`,
		normalizeJSONObject(config), updatedBy)
	var s PaperFactorySettingsRow
	if err := row.Scan(&s.ID, &s.Config, &s.WorkerID, &s.WorkerLastSeenAt, &s.WorkerMeta, &s.UpdatedBy, &s.UpdatedAt); err != nil {
		return nil, fmt.Errorf("save paper factory settings: %w", err)
	}
	s.Config = normalizeJSONObject(s.Config)
	s.WorkerMeta = normalizeJSONObject(s.WorkerMeta)
	return &s, nil
}

func (r *PaperFactoryRepository) RecordWorkerHeartbeat(ctx context.Context, workerID string, meta json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO paper_factory_settings (id, config, worker_id, worker_last_seen_at, worker_meta, updated_at)
		VALUES ('default', '{}', $1, NOW(), $2, NOW())
		ON CONFLICT (id) DO UPDATE SET
			worker_id = EXCLUDED.worker_id,
			worker_last_seen_at = NOW(),
			worker_meta = EXCLUDED.worker_meta`,
		workerID, normalizeJSONObject(meta))
	if err != nil {
		return fmt.Errorf("record paper factory worker heartbeat: %w", err)
	}
	return nil
}
