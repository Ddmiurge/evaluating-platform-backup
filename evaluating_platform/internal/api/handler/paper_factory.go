package handler

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"evaluating_platform/internal/maclaw"
	"evaluating_platform/internal/repository"
)

// PaperFactoryStore defines persistence operations for the Paper-to-Plugin Factory handler.
type PaperFactoryStore interface {
	UpsertCandidates(ctx context.Context, items []repository.PaperFactoryCandidate) (int, error)
	ListCandidates(ctx context.Context, limit int) ([]repository.PaperFactoryCandidate, error)
	GetCandidateByID(ctx context.Context, id string) (*repository.PaperFactoryCandidate, error)
	UpdateCandidateStatus(ctx context.Context, id, status, latestJobID string) error

	CreateJob(ctx context.Context, job repository.PaperFactoryJob) (*repository.PaperFactoryJob, error)
	GetJobByID(ctx context.Context, id string) (*repository.PaperFactoryJob, error)
	ListJobs(ctx context.Context, limit int) ([]repository.PaperFactoryJob, error)
	ClaimNextQueuedJob(ctx context.Context, workerID string) (*repository.PaperFactoryJob, error)
	UpdateJobProgress(ctx context.Context, id, stage string, progress int, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage) error
	CompleteJobAwaitingReview(ctx context.Context, id, paperTitle, pluginID, pluginName string, reviewCard json.RawMessage, zipBase64 string) (*repository.PaperFactoryJob, error)
	MarkJobSubmitted(ctx context.Context, id, paperTitle, pluginID, pluginName, embeddedPackageID, embeddedResourceID string, reviewCard json.RawMessage) (*repository.PaperFactoryJob, error)
	FailJob(ctx context.Context, id, stage, errorBrief string) (*repository.PaperFactoryJob, error)
	RetryJob(ctx context.Context, id string) (*repository.PaperFactoryJob, error)

	GetSettings(ctx context.Context) (*repository.PaperFactorySettingsRow, error)
	SaveSettings(ctx context.Context, config json.RawMessage, updatedBy *uuid.UUID) (*repository.PaperFactorySettingsRow, error)
	RecordWorkerHeartbeat(ctx context.Context, workerID string, meta json.RawMessage) error
}

// PaperFactorySettingsConfig defines the inspection strategy configurable in the Admin UI.
type PaperFactorySettingsConfig struct {
	ScheduleEnabled    bool     `json:"schedule_enabled"`
	ScheduleFrequency  string   `json:"schedule_frequency"` // manual | daily | weekly
	Sources            []string `json:"sources"`            // arxiv, hf_daily, github
	Keywords           []string `json:"keywords"`
	LookbackDays       int      `json:"lookback_days"`
	MaxArxivResults    int      `json:"max_arxiv_results"`
	MinAutoScore       int      `json:"min_auto_score"`
	MaxBatchEnqueue    int      `json:"max_batch_enqueue"`
	AutoEnqueuePassing bool     `json:"auto_enqueue_passing"`
	AutoSubmitDefault  bool     `json:"auto_submit_default"`
}

func defaultPaperFactorySettings() PaperFactorySettingsConfig {
	return PaperFactorySettingsConfig{
		ScheduleEnabled:    false,
		ScheduleFrequency:  "weekly",
		Sources:            []string{"arxiv", "hf_daily", "github"},
		Keywords:           []string{"jailbreak", "prompt injection", "agent security", "RAG poisoning", "LLM red teaming"},
		LookbackDays:       30,
		MaxArxivResults:    30,
		MinAutoScore:       65,
		MaxBatchEnqueue:    3,
		AutoEnqueuePassing: false,
		AutoSubmitDefault:  true,
	}
}

func mergePaperFactorySettings(raw json.RawMessage) PaperFactorySettingsConfig {
	cfg := defaultPaperFactorySettings()
	if len(strings.TrimSpace(string(raw))) > 0 && json.Valid(raw) {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.ScheduleFrequency == "" {
		cfg.ScheduleFrequency = "weekly"
	}
	if len(cfg.Sources) == 0 {
		cfg.Sources = []string{"arxiv", "hf_daily", "github"}
	}
	if cfg.LookbackDays <= 0 {
		cfg.LookbackDays = 30
	}
	if cfg.MaxArxivResults <= 0 {
		cfg.MaxArxivResults = 30
	}
	if cfg.MinAutoScore <= 0 {
		cfg.MinAutoScore = 65
	}
	if cfg.MaxBatchEnqueue <= 0 {
		cfg.MaxBatchEnqueue = 3
	}
	return cfg
}

// PaperFactoryHandler serves the Admin Paper-to-Plugin Factory console and isolated Worker API.
type PaperFactoryHandler struct {
	repo              PaperFactoryStore
	resourceStore     *maclaw.ResourceStoreService
	embeddedLifecycle *maclaw.EmbeddedPluginLifecycle
	workerToken       string
	workerOnlineTTL   time.Duration
}

func NewPaperFactoryHandler(
	repo PaperFactoryStore,
	resourceStore *maclaw.ResourceStoreService,
	embeddedLifecycle *maclaw.EmbeddedPluginLifecycle,
	workerToken string,
) *PaperFactoryHandler {
	return &PaperFactoryHandler{
		repo:              repo,
		resourceStore:     resourceStore,
		embeddedLifecycle: embeddedLifecycle,
		workerToken:       strings.TrimSpace(workerToken),
		workerOnlineTTL:   90 * time.Second,
	}
}

// RequireWorkerAuth protects /internal/paper-factory/worker/* with a constant-time Bearer token check.
func (h *PaperFactoryHandler) RequireWorkerAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if h.workerToken == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "PAPER_FACTORY_WORKER_TOKEN is not configured on backend",
				"code":  "paper_factory_worker_unconfigured",
			})
			return
		}
		auth := strings.TrimSpace(c.GetHeader("Authorization"))
		token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		if auth == "" || !strings.HasPrefix(auth, "Bearer ") ||
			subtle.ConstantTimeCompare([]byte(token), []byte(h.workerToken)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "invalid paper factory worker token",
				"code":  "paper_factory_worker_unauthorized",
			})
			return
		}
		c.Next()
	}
}

func currentActorUUID(c *gin.Context) *uuid.UUID {
	raw := strings.TrimSpace(c.GetString("user_id"))
	if raw == "" {
		return nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}

// GetStatus returns worker online health and current inspection settings.
func (h *PaperFactoryHandler) GetStatus(c *gin.Context) {
	row, err := h.repo.GetSettings(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load paper factory status"})
		return
	}
	var cfg PaperFactorySettingsConfig
	var workerID string
	var lastSeen *time.Time
	var workerMeta json.RawMessage = json.RawMessage(`{}`)
	if row != nil {
		cfg = mergePaperFactorySettings(row.Config)
		workerID = row.WorkerID
		lastSeen = row.WorkerLastSeenAt
		if len(row.WorkerMeta) > 0 {
			workerMeta = row.WorkerMeta
		}
	} else {
		cfg = defaultPaperFactorySettings()
	}
	online := lastSeen != nil && time.Since(*lastSeen) <= h.workerOnlineTTL
	c.JSON(http.StatusOK, gin.H{
		"worker_online":           online,
		"worker_id":               workerID,
		"worker_last_seen_at":     lastSeen,
		"worker_meta":             workerMeta,
		"worker_token_configured": h.workerToken != "",
		"settings":                cfg,
	})
}

// UpdateSettings saves the inspection strategy config.
func (h *PaperFactoryHandler) UpdateSettings(c *gin.Context) {
	var in PaperFactorySettingsConfig
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if in.LookbackDays < 1 || in.LookbackDays > 365 {
		in.LookbackDays = 30
	}
	if in.MaxArxivResults < 5 || in.MaxArxivResults > 100 {
		in.MaxArxivResults = 30
	}
	if in.MinAutoScore < 0 || in.MinAutoScore > 100 {
		in.MinAutoScore = 65
	}
	if in.MaxBatchEnqueue < 1 || in.MaxBatchEnqueue > 20 {
		in.MaxBatchEnqueue = 3
	}
	raw, err := json.Marshal(in)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to encode settings"})
		return
	}
	row, err := h.repo.SaveSettings(c.Request.Context(), raw, currentActorUUID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"settings": mergePaperFactorySettings(row.Config),
	})
}

// ListCandidates returns discovered & triaged papers plus summary KPI counts.
func (h *PaperFactoryHandler) ListCandidates(c *gin.Context) {
	items, err := h.repo.ListCandidates(c.Request.Context(), 200)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list candidates"})
		return
	}
	stats := gin.H{
		"total":     len(items),
		"pass":      0,
		"review":    0,
		"reject":    0,
		"converted": 0,
	}
	var pass, review, reject, converted int
	for _, it := range items {
		switch it.LicenseStatus {
		case "pass":
			pass++
		case "reject":
			reject++
		default:
			review++
		}
		if it.Status == "converted" {
			converted++
		}
	}
	stats["pass"] = pass
	stats["review"] = review
	stats["reject"] = reject
	stats["converted"] = converted
	c.JSON(http.StatusOK, gin.H{
		"items": items,
		"stats": stats,
	})
}

// IgnoreCandidate marks a candidate as ignored so it drops out of active triage.
func (h *PaperFactoryHandler) IgnoreCandidate(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "candidate id is required"})
		return
	}
	if err := h.repo.UpdateCandidateStatus(c.Request.Context(), id, "ignored", ""); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to ignore candidate"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// TriggerDiscover enqueues a discovery+triage scan job for the isolated worker.
func (h *PaperFactoryHandler) TriggerDiscover(c *gin.Context) {
	var body struct {
		TriggerSource string `json:"trigger_source"`
	}
	_ = c.ShouldBindJSON(&body)
	trigger := strings.TrimSpace(body.TriggerSource)
	if trigger == "" {
		trigger = "manual"
	}
	job, err := h.repo.CreateJob(c.Request.Context(), repository.PaperFactoryJob{
		JobType:       "discover",
		TriggerSource: trigger,
		PaperTitle:    "全网安全论文巡检与准入打分",
		PathMode:      "auto",
		AutoSubmit:    false,
		Status:        "queued",
		Stage:         "queued",
		CreatedBy:     currentActorUUID(c),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to enqueue discover job"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"job": job})
}

// TriggerManualIngest enqueues a single paper/repo URL conversion job.
func (h *PaperFactoryHandler) TriggerManualIngest(c *gin.Context) {
	var in struct {
		InputURL   string `json:"input_url"`
		PaperTitle string `json:"paper_title"`
		PathMode   string `json:"path_mode"`
		AutoSubmit *bool  `json:"auto_submit"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	urlStr := strings.TrimSpace(in.InputURL)
	if urlStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入 arXiv 链接或 GitHub 仓库 URL"})
		return
	}
	if !strings.HasPrefix(urlStr, "http://") && !strings.HasPrefix(urlStr, "https://") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "链接必须以 http:// 或 https:// 开头"})
		return
	}
	pathMode := normalizePathMode(in.PathMode)
	autoSubmit := true
	if in.AutoSubmit != nil {
		autoSubmit = *in.AutoSubmit
	}
	title := strings.TrimSpace(in.PaperTitle)
	if title == "" {
		title = urlStr
	}
	job, err := h.repo.CreateJob(c.Request.Context(), repository.PaperFactoryJob{
		JobType:       "ingest",
		TriggerSource: "manual",
		InputURL:      urlStr,
		PaperTitle:    title,
		PathMode:      pathMode,
		AutoSubmit:    autoSubmit,
		Status:        "queued",
		Stage:         "queued",
		CreatedBy:     currentActorUUID(c),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create ingest job"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"job": job})
}

// IngestCandidate enqueues a conversion job for a discovered candidate paper.
func (h *PaperFactoryHandler) IngestCandidate(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var in struct {
		PathMode   string `json:"path_mode"`
		AutoSubmit *bool  `json:"auto_submit"`
	}
	_ = c.ShouldBindJSON(&in)
	autoSubmit := true
	if in.AutoSubmit != nil {
		autoSubmit = *in.AutoSubmit
	}
	job, err := h.enqueueCandidateJob(c.Request.Context(), id, in.PathMode, autoSubmit, currentActorUUID(c))
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "License") || strings.Contains(err.Error(), "URL") {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"job": job})
}

// BatchIngestCandidates enqueues conversion jobs for multiple selected candidates.
func (h *PaperFactoryHandler) BatchIngestCandidates(c *gin.Context) {
	var in struct {
		CandidateIDs []string `json:"candidate_ids"`
		PathMode     string   `json:"path_mode"`
		AutoSubmit   *bool    `json:"auto_submit"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(in.CandidateIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请至少选择一篇候选论文"})
		return
	}
	autoSubmit := true
	if in.AutoSubmit != nil {
		autoSubmit = *in.AutoSubmit
	}
	actor := currentActorUUID(c)
	created := make([]repository.PaperFactoryJob, 0, len(in.CandidateIDs))
	skipped := make([]gin.H, 0)
	for _, cid := range in.CandidateIDs {
		job, err := h.enqueueCandidateJob(c.Request.Context(), strings.TrimSpace(cid), in.PathMode, autoSubmit, actor)
		if err != nil {
			skipped = append(skipped, gin.H{"candidate_id": cid, "reason": err.Error()})
			continue
		}
		created = append(created, *job)
	}
	c.JSON(http.StatusCreated, gin.H{
		"jobs":    created,
		"skipped": skipped,
	})
}

func (h *PaperFactoryHandler) enqueueCandidateJob(ctx context.Context, candidateID, pathMode string, autoSubmit bool, actor *uuid.UUID) (*repository.PaperFactoryJob, error) {
	cand, err := h.repo.GetCandidateByID(ctx, candidateID)
	if err != nil {
		return nil, err
	}
	if cand == nil {
		return nil, fmt.Errorf("candidate %s not found", candidateID)
	}
	if cand.LicenseStatus == "reject" {
		return nil, fmt.Errorf("该候选论文未通过 License 门禁（%s），不允许入库", cand.LicenseSPDX)
	}
	targetURL := strings.TrimSpace(cand.RepoURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(cand.PaperURL)
	}
	if targetURL == "" {
		return nil, fmt.Errorf("候选论文缺少可用的仓库或论文 URL")
	}
	mode := normalizePathMode(pathMode)
	if mode == "auto" && (cand.RecommendedPath == "path_a" || cand.RecommendedPath == "path_b" || cand.RecommendedPath == "path_c") {
		mode = cand.RecommendedPath
	}
	job, err := h.repo.CreateJob(ctx, repository.PaperFactoryJob{
		JobType:       "ingest",
		TriggerSource: "candidate",
		CandidateID:   cand.ID,
		InputURL:      targetURL,
		PaperTitle:    cand.Title,
		PathMode:      mode,
		AutoSubmit:    autoSubmit,
		Status:        "queued",
		Stage:         "queued",
		CreatedBy:     actor,
	})
	if err != nil {
		return nil, err
	}
	_ = h.repo.UpdateCandidateStatus(ctx, cand.ID, "queued", job.ID)
	return job, nil
}

// ListJobs returns recent discovery and conversion jobs.
func (h *PaperFactoryHandler) ListJobs(c *gin.Context) {
	items, err := h.repo.ListJobs(c.Request.Context(), 100)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list paper factory jobs"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// RetryJob re-queues a failed job.
func (h *PaperFactoryHandler) RetryJob(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	existing, err := h.repo.GetJobByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load job"})
		return
	}
	if existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "任务不存在"})
		return
	}
	if existing.Status != "failed" {
		c.JSON(http.StatusConflict, gin.H{"error": "仅失败状态的任务支持重试"})
		return
	}
	job, err := h.repo.RetryJob(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to retry job"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job})
}

// SubmitJob submits a completed job's staged zip into the P28 embedded plugin review queue.
func (h *PaperFactoryHandler) SubmitJob(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	job, err := h.repo.GetJobByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load job"})
		return
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "任务不存在"})
		return
	}
	if job.Status == "submitted" && job.EmbeddedPackageID != "" {
		c.JSON(http.StatusOK, gin.H{"job": job})
		return
	}
	if strings.TrimSpace(job.ZipBase64) == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "该任务没有待送审的插件包（可能已送审或尚未完成）"})
		return
	}
	ownerID := currentActorUUID(c)
	if ownerID == nil {
		ownerID = job.CreatedBy
	}
	if ownerID == nil {
		u := uuid.Nil
		ownerID = &u
	}
	pkgID, resID, err := h.submitZipToEmbeddedTrack(c.Request.Context(), *ownerID, job.PluginName, job.ZipBase64)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	updated, err := h.repo.MarkJobSubmitted(c.Request.Context(), job.ID, job.PaperTitle, job.PluginID, job.PluginName, pkgID, resID, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "插件已入库，但更新任务状态失败"})
		return
	}
	if job.CandidateID != "" {
		_ = h.repo.UpdateCandidateStatus(c.Request.Context(), job.CandidateID, "converted", job.ID)
	}
	c.JSON(http.StatusOK, gin.H{"job": updated})
}

// DownloadJobZip downloads the staged .zip artifact while a job is awaiting review.
func (h *PaperFactoryHandler) DownloadJobZip(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	job, err := h.repo.GetJobByID(c.Request.Context(), id)
	if err != nil || job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "任务不存在"})
		return
	}
	if strings.TrimSpace(job.ZipBase64) == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "该任务已无暂存 zip 包（送审后已自动清理）"})
		return
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(job.ZipBase64))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "zip 数据解码失败"})
		return
	}
	filename := strings.TrimSpace(job.PluginID)
	if filename == "" {
		filename = job.ID
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, filename))
	c.Data(http.StatusOK, "application/zip", raw)
}

func (h *PaperFactoryHandler) submitZipToEmbeddedTrack(ctx context.Context, ownerUserID uuid.UUID, name, zipBase64 string) (string, string, error) {
	if h.resourceStore == nil || !h.resourceStore.Enabled() {
		return "", "", errors.New("平台资源加密存储未启用，无法送审 P28 插件包")
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "paper-factory-plugin"
	}
	out, err := h.resourceStore.SaveResource(ctx, ownerUserID, "paper_factory", maclaw.EvaluationResourceInput{
		Kind:    maclaw.EvaluationResourceKindPromptfooEmbeddedPlugin,
		Name:    cleanName,
		Payload: strings.TrimSpace(zipBase64),
	})
	if err != nil {
		var verr *maclaw.EmbeddedPluginValidationError
		if errors.As(err, &verr) && h.embeddedLifecycle != nil {
			if m := maclaw.PeekEmbeddedManifest(zipBase64); m != nil {
				gate := maclaw.EmbeddedAutoGateSummary{Passed: false, Reason: verr.Message}
				_ = h.embeddedLifecycle.RecordRejection(ctx, ownerUserID, m.ID, "1", m.Name, gate)
			}
			return "", "", fmt.Errorf("P28 自动关卡未通过：%s", verr.Message)
		}
		return "", "", fmt.Errorf("P28 入库失败：%w", err)
	}
	pkgID := ""
	if out.Metadata != nil {
		pkgID = strings.TrimSpace(out.Metadata["embedded_package_id"])
	}
	if h.embeddedLifecycle != nil && pkgID != "" {
		gate := maclaw.EmbeddedAutoGateSummary{Passed: true}
		if out.Metadata != nil {
			gate.TestSummary = out.Metadata["embedded_test_summary"]
			if n, cerr := strconv.Atoi(out.Metadata["embedded_files"]); cerr == nil {
				gate.Files = n
			}
			if n, cerr := strconv.ParseInt(out.Metadata["embedded_source_bytes"], 10, 64); cerr == nil {
				gate.SourceBytes = int(n)
			}
		}
		manifest := &maclaw.EmbeddedManifest{ID: pkgID, Name: out.Name, Summary: out.Summary}
		_ = h.embeddedLifecycle.RecordUpload(ctx, ownerUserID, out.ID, manifest, gate, false)
	}
	return pkgID, out.ID, nil
}

// --- Isolated Worker endpoints (/api/v1/internal/paper-factory/worker/*) ---

func (h *PaperFactoryHandler) WorkerHeartbeat(c *gin.Context) {
	var in struct {
		WorkerID string          `json:"worker_id"`
		Meta     json.RawMessage `json:"meta"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	wid := strings.TrimSpace(in.WorkerID)
	if wid == "" {
		wid = "paper-factory-worker"
	}
	if err := h.repo.RecordWorkerHeartbeat(c.Request.Context(), wid, in.Meta); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record heartbeat"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "server_time": time.Now().UTC()})
}

func (h *PaperFactoryHandler) WorkerPoll(c *gin.Context) {
	var in struct {
		WorkerID string          `json:"worker_id"`
		Meta     json.RawMessage `json:"meta"`
	}
	_ = c.ShouldBindJSON(&in)
	wid := strings.TrimSpace(in.WorkerID)
	if wid == "" {
		wid = "paper-factory-worker"
	}
	_ = h.repo.RecordWorkerHeartbeat(c.Request.Context(), wid, in.Meta)

	job, err := h.repo.ClaimNextQueuedJob(c.Request.Context(), wid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to poll job"})
		return
	}
	row, _ := h.repo.GetSettings(c.Request.Context())
	var cfg PaperFactorySettingsConfig
	if row != nil {
		cfg = mergePaperFactorySettings(row.Config)
	} else {
		cfg = defaultPaperFactorySettings()
	}
	c.JSON(http.StatusOK, gin.H{
		"job":      job,
		"settings": cfg,
	})
}

func (h *PaperFactoryHandler) WorkerUpsertCandidates(c *gin.Context) {
	var in struct {
		Items []repository.PaperFactoryCandidate `json:"items"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	n, err := h.repo.UpsertCandidates(c.Request.Context(), in.Items)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"upserted": n})
}

func (h *PaperFactoryHandler) WorkerReportProgress(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var in struct {
		Stage      string          `json:"stage"`
		Progress   int             `json:"progress"`
		PaperTitle string          `json:"paper_title"`
		PluginID   string          `json:"plugin_id"`
		PluginName string          `json:"plugin_name"`
		ReviewCard json.RawMessage `json:"review_card"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.repo.UpdateJobProgress(c.Request.Context(), id, in.Stage, in.Progress, in.PaperTitle, in.PluginID, in.PluginName, in.ReviewCard); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update progress"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *PaperFactoryHandler) WorkerCompleteJob(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	job, err := h.repo.GetJobByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load job"})
		return
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "job not found"})
		return
	}
	var in struct {
		PaperTitle string          `json:"paper_title"`
		PluginID   string          `json:"plugin_id"`
		PluginName string          `json:"plugin_name"`
		ReviewCard json.RawMessage `json:"review_card"`
		ZipBase64  string          `json:"zip_base64"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if job.JobType == "discover" {
		updated, err := h.repo.MarkJobSubmitted(c.Request.Context(), job.ID, in.PaperTitle, "", "", "", "", in.ReviewCard)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete discover job"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"job": updated})
		return
	}

	if job.AutoSubmit && strings.TrimSpace(in.ZipBase64) != "" {
		ownerID := uuid.Nil
		if job.CreatedBy != nil {
			ownerID = *job.CreatedBy
		}
		pkgID, resID, subErr := h.submitZipToEmbeddedTrack(c.Request.Context(), ownerID, in.PluginName, in.ZipBase64)
		if subErr != nil {
			// Fall back to awaiting_review with error note if store isn't enabled, otherwise mark failed.
			failed, _ := h.repo.FailJob(c.Request.Context(), job.ID, "preflight_canary", subErr.Error())
			c.JSON(http.StatusOK, gin.H{"job": failed, "submit_error": subErr.Error()})
			return
		}
		updated, err := h.repo.MarkJobSubmitted(c.Request.Context(), job.ID, in.PaperTitle, in.PluginID, in.PluginName, pkgID, resID, in.ReviewCard)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark job submitted"})
			return
		}
		if job.CandidateID != "" {
			_ = h.repo.UpdateCandidateStatus(c.Request.Context(), job.CandidateID, "converted", job.ID)
		}
		c.JSON(http.StatusOK, gin.H{"job": updated})
		return
	}

	updated, err := h.repo.CompleteJobAwaitingReview(c.Request.Context(), job.ID, in.PaperTitle, in.PluginID, in.PluginName, in.ReviewCard, strings.TrimSpace(in.ZipBase64))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete job"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": updated})
}

func (h *PaperFactoryHandler) WorkerFailJob(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var in struct {
		Stage      string `json:"stage"`
		ErrorBrief string `json:"error_brief"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	brief := strings.TrimSpace(in.ErrorBrief)
	if len(brief) > 800 {
		brief = brief[:800] + "..."
	}
	updated, err := h.repo.FailJob(c.Request.Context(), id, in.Stage, brief)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark job failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": updated})
}

func normalizePathMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "path_a", "path_b", "path_c":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "auto"
	}
}
