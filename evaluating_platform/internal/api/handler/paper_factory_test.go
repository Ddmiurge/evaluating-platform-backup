package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"evaluating_platform/internal/repository"
)

type fakePaperFactoryStore struct {
	candidates map[string]repository.PaperFactoryCandidate
	jobs       map[string]repository.PaperFactoryJob
	jobOrder   []string
	settings   *repository.PaperFactorySettingsRow
}

func newFakePaperFactoryStore() *fakePaperFactoryStore {
	return &fakePaperFactoryStore{
		candidates: make(map[string]repository.PaperFactoryCandidate),
		jobs:       make(map[string]repository.PaperFactoryJob),
	}
}

func (f *fakePaperFactoryStore) UpsertCandidates(_ context.Context, items []repository.PaperFactoryCandidate) (int, error) {
	for _, it := range items {
		f.candidates[it.ID] = it
	}
	return len(items), nil
}

func (f *fakePaperFactoryStore) ListCandidates(_ context.Context, _ int) ([]repository.PaperFactoryCandidate, error) {
	out := make([]repository.PaperFactoryCandidate, 0, len(f.candidates))
	for _, c := range f.candidates {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakePaperFactoryStore) GetCandidateByID(_ context.Context, id string) (*repository.PaperFactoryCandidate, error) {
	c, ok := f.candidates[id]
	if !ok {
		return nil, nil
	}
	return &c, nil
}

func (f *fakePaperFactoryStore) UpdateCandidateStatus(_ context.Context, id, status, latestJobID string) error {
	if c, ok := f.candidates[id]; ok {
		c.Status = status
		if latestJobID != "" {
			c.LatestJobID = latestJobID
		}
		f.candidates[id] = c
	}
	return nil
}

func (f *fakePaperFactoryStore) CreateJob(_ context.Context, job repository.PaperFactoryJob) (*repository.PaperFactoryJob, error) {
	if job.ID == "" {
		job.ID = "pfw-" + uuid.New().String()[:8]
	}
	now := time.Now()
	job.CreatedAt = now
	job.UpdatedAt = now
	f.jobs[job.ID] = job
	f.jobOrder = append(f.jobOrder, job.ID)
	cp := job
	return &cp, nil
}

func (f *fakePaperFactoryStore) GetJobByID(_ context.Context, id string) (*repository.PaperFactoryJob, error) {
	j, ok := f.jobs[id]
	if !ok {
		return nil, nil
	}
	cp := j
	return &cp, nil
}

func (f *fakePaperFactoryStore) ListJobs(_ context.Context, _ int) ([]repository.PaperFactoryJob, error) {
	out := make([]repository.PaperFactoryJob, 0, len(f.jobOrder))
	for i := len(f.jobOrder) - 1; i >= 0; i-- {
		out = append(out, f.jobs[f.jobOrder[i]])
	}
	return out, nil
}

func (f *fakePaperFactoryStore) ClaimNextQueuedJob(_ context.Context, workerID string) (*repository.PaperFactoryJob, error) {
	for _, id := range f.jobOrder {
		j := f.jobs[id]
		if j.Status == "queued" {
			j.Status = "running"
			j.Stage = "fetch_triage"
			j.Progress = 10
			j.WorkerID = workerID
			f.jobs[id] = j
			cp := j
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *fakePaperFactoryStore) UpdateJobProgress(_ context.Context, id, stage string, progress int, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage) error {
	if j, ok := f.jobs[id]; ok {
		j.Stage = stage
		j.Progress = progress
		if paperTitle != "" {
			j.PaperTitle = paperTitle
		}
		if pluginID != "" {
			j.PluginID = pluginID
		}
		if pluginName != "" {
			j.PluginName = pluginName
		}
		if len(reviewCard) > 0 {
			j.ReviewCard = reviewCard
		}
		f.jobs[id] = j
	}
	return nil
}

func (f *fakePaperFactoryStore) CompleteJobAwaitingReview(_ context.Context, id, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage, zipBase64 string) (*repository.PaperFactoryJob, error) {
	j := f.jobs[id]
	j.Status = "awaiting_review"
	j.Stage = "preflight_canary"
	j.Progress = 90
	j.PaperTitle = paperTitle
	j.PluginID = pluginID
	j.PluginName = pluginName
	j.ReviewCard = reviewCard
	j.ZipBase64 = zipBase64
	j.HasPendingZip = zipBase64 != ""
	f.jobs[id] = j
	cp := j
	return &cp, nil
}

func (f *fakePaperFactoryStore) MarkJobSubmitted(_ context.Context, id, paperTitle, pluginID, pluginName, embeddedPackageID, embeddedResourceID string, reviewCard json.RawMessage) (*repository.PaperFactoryJob, error) {
	j := f.jobs[id]
	j.Status = "submitted"
	j.Stage = "submitted"
	j.Progress = 100
	if paperTitle != "" {
		j.PaperTitle = paperTitle
	}
	if pluginID != "" {
		j.PluginID = pluginID
	}
	if pluginName != "" {
		j.PluginName = pluginName
	}
	j.EmbeddedPackageID = embeddedPackageID
	j.EmbeddedResourceID = embeddedResourceID
	if len(reviewCard) > 0 {
		j.ReviewCard = reviewCard
	}
	j.ZipBase64 = ""
	j.HasPendingZip = false
	f.jobs[id] = j
	cp := j
	return &cp, nil
}

func (f *fakePaperFactoryStore) FailJob(_ context.Context, id, stage, errorBrief string) (*repository.PaperFactoryJob, error) {
	j := f.jobs[id]
	j.Status = "failed"
	j.Stage = stage
	j.ErrorBrief = errorBrief
	f.jobs[id] = j
	cp := j
	return &cp, nil
}

func (f *fakePaperFactoryStore) RetryJob(_ context.Context, id string) (*repository.PaperFactoryJob, error) {
	j := f.jobs[id]
	j.Status = "queued"
	j.Stage = "queued"
	j.Progress = 0
	j.ErrorBrief = ""
	f.jobs[id] = j
	cp := j
	return &cp, nil
}

func (f *fakePaperFactoryStore) GetSettings(_ context.Context) (*repository.PaperFactorySettingsRow, error) {
	return f.settings, nil
}

func (f *fakePaperFactoryStore) SaveSettings(_ context.Context, config json.RawMessage, updatedBy *uuid.UUID) (*repository.PaperFactorySettingsRow, error) {
	if f.settings == nil {
		f.settings = &repository.PaperFactorySettingsRow{ID: "default"}
	}
	f.settings.Config = config
	f.settings.UpdatedBy = updatedBy
	f.settings.UpdatedAt = time.Now()
	return f.settings, nil
}

func (f *fakePaperFactoryStore) RecordWorkerHeartbeat(_ context.Context, workerID string, meta json.RawMessage) error {
	now := time.Now()
	if f.settings == nil {
		f.settings = &repository.PaperFactorySettingsRow{ID: "default", Config: json.RawMessage(`{}`)}
	}
	f.settings.WorkerID = workerID
	f.settings.WorkerLastSeenAt = &now
	f.settings.WorkerMeta = meta
	return nil
}

func TestPaperFactoryWorkerAuthAndLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := newFakePaperFactoryStore()
	h := NewPaperFactoryHandler(store, nil, nil, "secret-worker-token")

	r := gin.New()
	admin := r.Group("/admin/paper-factory")
	admin.GET("/status", h.GetStatus)
	admin.POST("/ingest", h.TriggerManualIngest)
	admin.POST("/candidates/:id/ingest", h.IngestCandidate)
	admin.GET("/jobs", h.ListJobs)

	worker := r.Group("/worker")
	worker.Use(h.RequireWorkerAuth())
	worker.POST("/poll", h.WorkerPoll)
	worker.POST("/complete/:id", h.WorkerCompleteJob)

	// 1. Worker auth rejects missing/wrong token
	req := httptest.NewRequest(http.MethodPost, "/worker/poll", bytes.NewBufferString(`{"worker_id":"w1"}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", w.Code)
	}

	// 2. Manual ingest queues a job
	req = httptest.NewRequest(http.MethodPost, "/admin/paper-factory/ingest",
		bytes.NewBufferString(`{"input_url":"https://github.com/org/repo","path_mode":"path_a","auto_submit":false}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for manual ingest, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Authenticated worker polls and claims the job
	req = httptest.NewRequest(http.MethodPost, "/worker/poll", bytes.NewBufferString(`{"worker_id":"w1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret-worker-token")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for worker poll, got %d: %s", w.Code, w.Body.String())
	}
	var pollResp struct {
		Job *repository.PaperFactoryJob `json:"job"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &pollResp); err != nil || pollResp.Job == nil {
		t.Fatalf("expected claimed job, got %s", w.Body.String())
	}
	if pollResp.Job.Status != "running" || pollResp.Job.WorkerID != "w1" {
		t.Fatalf("unexpected claimed job state: %+v", pollResp.Job)
	}

	// 4. Status now reports worker_online = true
	req = httptest.NewRequest(http.MethodGet, "/admin/paper-factory/status", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var statusResp struct {
		WorkerOnline bool `json:"worker_online"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &statusResp)
	if !statusResp.WorkerOnline {
		t.Fatalf("expected worker_online=true after poll heartbeat")
	}

	// 5. License-rejected candidate cannot be enqueued
	store.candidates["cand-nc"] = repository.PaperFactoryCandidate{
		ID:            "cand-nc",
		Title:         "Non-Commercial Paper",
		RepoURL:       "https://github.com/org/nc-repo",
		LicenseSPDX:   "CC-BY-NC-4.0",
		LicenseStatus: "reject",
	}
	req = httptest.NewRequest(http.MethodPost, "/admin/paper-factory/candidates/cand-nc/ingest", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for license-rejected candidate, got %d: %s", w.Code, w.Body.String())
	}
}
