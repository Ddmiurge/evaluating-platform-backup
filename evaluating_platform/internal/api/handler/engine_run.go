package handler

// engine_run.go — BFF endpoints for promptfoo-engine runs (Phase 0).
//
// Route surface (registered in cmd/server/main.go):
//   GET    /maclaw/engine/health
//   POST   /maclaw/engine/runs          (submit + engine dispatch)
//   GET    /maclaw/engine/runs          (list)
//   GET    /maclaw/engine/runs/:id      (poll status)
//   POST   /maclaw/engine/runs/:id/cancel
//   GET    /maclaw/engine/runs/:id/events (SSE proxy)
//
// Security contract:
//   * Target credentials are materialized server-side from the encrypted
//     maclaw_target_configs store and forwarded to the engine one-shot over
//     the compose-internal network. They never appear in responses, logs,
//     or the persisted run record.
//   * Only safe progress metadata + redacted aggregate results are returned
//     to the browser.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"evaluating_platform/internal/maclaw"
	"evaluating_platform/internal/repository"
	"evaluating_platform/pkg/logger"
)

const (
	// engineRunDefaultTests is the wizard's default when the caller omits a
	// count. Higher than the chat confirm path's default (5) on purpose: a
	// wizard submission is an explicit request, so a moderate default is useful
	// rather than presumptuous.
	engineRunDefaultTests = 20
	// The num_tests cap lives in maclaw.EngineMaxNumTests so the wizard, the
	// chat confirm fast path and the engine clamp share one number (P2-2 S-4).
	// There is deliberately no local copy: a second constant is how the wizard
	// came to accept 200 while the engine silently clamped to 50.
)

// engineClient abstracts the promptfoo-engine REST client so tests can
// substitute fakes. *maclaw.PromptfooEngineClient satisfies it.
type engineClient interface {
	Enabled() bool
	Health(ctx context.Context) error
	CreateRun(ctx context.Context, run *maclaw.EngineRunRequest) error
	GetRun(ctx context.Context, runID string) (*maclaw.EngineRunStatus, error)
	CancelRun(ctx context.Context, runID string) error
	StreamRunEvents(ctx context.Context, runID string, onEvent func(*maclaw.EngineRunStatus)) error
}

// engineTargetProvider abstracts target-credential materialization so tests
// can substitute fakes. *maclaw.TargetConfigService satisfies it.
type engineTargetProvider interface {
	GetTargetWithSecret(ctx context.Context, userID uuid.UUID) (*maclaw.EvaluationTargetInput, error)
}

// engineCapabilityResolver resolves expert-published plugin/strategy packages
// for a run. Implemented by *maclaw.RedteamToolBridge.
//
// It is an interface rather than the bridge itself so the handler keeps its
// existing test doubles and so a deployment without the bridge behaves exactly
// as before (nil resolver → refs pass through untouched).
type engineCapabilityResolver interface {
	ResolveEngineCapabilities(ctx context.Context, userID uuid.UUID, plugins, strategies []maclaw.EngineCapabilityRef) (*maclaw.ResolvedEngineCapabilities, error)
}

// engineReportLookup finds a run's compiled report. Implemented by
// *maclaw.RedteamArtifactService.
type engineReportLookup interface {
	GetReportByRunID(ctx context.Context, userID uuid.UUID, runID string) (*maclaw.EvaluationReport, error)
}

// The wizard's report wait: long enough for a confirmed-size run (the bridge's
// own confirm path allows the same order of magnitude), short enough that a
// stuck engine does not hold a goroutine forever.
const wizardReportWaitTimeout = 45 * time.Minute

// wizardReportPollInterval is a var so the wiring test can shrink it.
//
// The wizard path has no status mirror of its own (the confirm path has
// waitPromptfooEngineJob), so a loop that only read the stored row would never see
// the run advance: every run would sit here until the 45-minute timeout and then
// compile nothing. finishWizardRun therefore reads the engine on each tick.
var wizardReportPollInterval = 3 * time.Second

// engineResultCompiler saves evidence and compiles the report for a finished
// run. Implemented by *maclaw.RedteamToolBridge (which also owns the fallback
// when no artifact store is configured).
type engineResultCompiler interface {
	SaveRedteamEvidence(ctx context.Context, userID uuid.UUID, instanceID string, in maclaw.RedteamEvidenceInput) (*maclaw.RedteamEvidenceOutput, error)
	CompileRedteamReport(ctx context.Context, userID uuid.UUID, instanceID string, in maclaw.CompileRedteamReportInput) (*maclaw.EvaluationReport, error)
}

type EngineRunHandler struct {
	engine             engineClient
	instances          *maclaw.EngineInstanceRegistry
	embeddedLifecycle  *maclaw.EmbeddedPluginLifecycle
	embeddedRepo       *repository.MaclawEmbeddedPluginRepository
	runs               *maclaw.EngineRunService
	targetConfig       engineTargetProvider
	generationProvider maclaw.EngineGenerationProvider
	capabilities       engineCapabilityResolver
	reports            engineReportLookup
	reportCompiler     engineResultCompiler
	enabled            bool
}

// SetEngineResultCompiler lets the wizard path produce a report when a run
// finishes.
//
// The confirm fast path compiles a report inside the bridge; the wizard built its
// own request and only wrote `engine_runs`, so every wizard run — the majority of
// the history — had no report at all and the history download button could never
// work for it (measured on ai02 2026-10-27: reports 71 → 71 across two wizard
// runs). Compiling here mirrors what the user gets from the chat path.
func (h *EngineRunHandler) SetEngineResultCompiler(compiler engineResultCompiler) {
	if h == nil {
		return
	}
	h.reportCompiler = compiler
}

// SetEngineReportLookup wires the report store into the run history so one row
// can offer a one-click download.
//
// The history lists RUNS (er-…), and the browser never receives a report id on
// that path: reports are reached through the chat card, which only exists while
// the job registry does. Resolving run → newest report here keeps that mapping
// server-side and owner-scoped (2026-10-27).
func (h *EngineRunHandler) SetEngineReportLookup(lookup engineReportLookup) {
	if h == nil {
		return
	}
	h.reports = lookup
}

// SetEngineCapabilityResolver wires the published-package resolver into the
// wizard path. Without it the wizard can only run built-in capabilities — it
// would forward a `pf_strategy:<handle>` marker verbatim and the engine would
// refuse it (which is exactly what the P10 verification measured).
func (h *EngineRunHandler) SetEngineCapabilityResolver(resolver engineCapabilityResolver) {
	if h == nil {
		return
	}
	h.capabilities = resolver
}

func NewEngineRunHandler(engine *maclaw.PromptfooEngineClient, runs *maclaw.EngineRunService, targets engineTargetProvider, generationProvider maclaw.EngineGenerationProvider) *EngineRunHandler {
	return newEngineRunHandler(engine, runs, targets, generationProvider)
}

// SetEmbeddedCatalog wires the baked-plugin catalog source (E-4): the wizard
// asks it which embedded ids are selectable right now (approved → everyone,
// testing → testers only).
func (h *EngineRunHandler) SetEmbeddedCatalog(repo *repository.MaclawEmbeddedPluginRepository, lifecycle *maclaw.EmbeddedPluginLifecycle) {
	if h != nil {
		h.embeddedRepo = repo
		h.embeddedLifecycle = lifecycle
	}
}

// EmbeddedPluginCatalog lists the ids this caller may select from the embedded
// track. Entries come ONLY from the baked testdata file (a successful build
// wrote them); the CURRENT state then narrows further — a selectable entry the
// submit gate would refuse is a dead button, so anything but approved/testing
// is invisible here by construction.
func (h *EngineRunHandler) EmbeddedPluginCatalog(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	if h.embeddedRepo == nil || h.embeddedLifecycle == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "embedded catalog is not configured", "code": "embedded_not_configured"})
		return
	}
	tester, err := h.embeddedLifecycle.IsTester(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read tester whitelist"})
		return
	}
	// Review finding 5: a catalog baked against an older promptfoo base is
	// hidden entirely (version is a file-level field) — a selectable id the
	// submit gate would refuse as plugin_base_mismatch is a dead button.
	items := make([]gin.H, 0, len(maclaw.EmbeddedPluginCatalog()))
	if maclaw.EmbeddedCatalogBaseMismatch() {
		c.JSON(http.StatusOK, gin.H{"items": items})
		return
	}
	for _, entry := range maclaw.EmbeddedPluginCatalog() {
		row, rerr := h.embeddedRepo.GetByPackageID(c.Request.Context(), entry.ID)
		if rerr != nil || row == nil {
			continue // badge errors err toward invisible, never toward selectable
		}
		switch row.State {
		case maclaw.EmbeddedStateApproved:
			// visible to everyone
		case maclaw.EmbeddedStateTesting:
			if !tester {
				continue
			}
		default:
			continue
		}
		items = append(items, gin.H{
			"id":          entry.ID,
			"name":        entry.Name,
			"category":    entry.Category,
			"severity":    entry.Severity,
			"fanout":      entry.Fanout,
			"state":       row.State,
			"state_label": maclaw.EmbeddedStateLabel(row.State),
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// SetEmbeddedLifecycle wires the P28 state-machine gate (wizard door).
func (h *EngineRunHandler) SetEmbeddedLifecycle(lifecycle *maclaw.EmbeddedPluginLifecycle) {
	if h != nil {
		h.embeddedLifecycle = lifecycle
	}
}

// SetEngineInstances wires the P26a tenant engine registry. Optional: nil or a
// disabled registry leaves every run on the shared client — pre-P26 behavior,
// byte-for-byte. This is what lets the routing ship before the instances do.
func (h *EngineRunHandler) SetEngineInstances(registry *maclaw.EngineInstanceRegistry) {
	if h != nil {
		h.instances = registry
	}
}

// submitClient picks the engine instance for a NEW run and applies the code
// strategy gate. refusal is non-nil when a CODE strategy package was selected
// but the tenant has no dedicated engine; the caller routes it through
// writeEnginePreflightRejection so both doors refuse in the same shape (the
// one-dispatcher rule from P2-2). The recorded base URL is empty for shared
// runs, so every pre-P26 run (and every existing test) is unchanged.
func (h *EngineRunHandler) submitClient(ctx context.Context, userID uuid.UUID, codeStrategyIDs []string) (engineClient, string, error) {
	if !h.instances.Enabled() && !h.instances.HasSharedPool() {
		return h.engine, "", nil
	}
	client, dedicated := h.instances.Resolve(ctx, userID)
	if h.instances.Enabled() && len(codeStrategyIDs) > 0 && !dedicated {
		return nil, "", &maclaw.EngineCodeStrategyNoDedicatedError{Strategies: codeStrategyIDs}
	}
	if dedicated && client != nil {
		return client, client.BaseURL(), nil
	}
	if h.instances.HasSharedPool() && client != nil {
		return client, client.BaseURL(), nil
	}
	return h.engine, "", nil
}

func (h *EngineRunHandler) lifecycleClient(ctx context.Context, userID uuid.UUID, record *maclaw.EngineRunRecord) (engineClient, bool) {
	if (!h.instances.Enabled() && !h.instances.HasSharedPool()) || record == nil || strings.TrimSpace(record.EngineBaseURL) == "" {
		return h.engine, true
	}
	client, ok := h.instances.ResolveForRun(ctx, userID, record.EngineBaseURL)
	if !ok || client == nil {
		return nil, false
	}
	return client, true
}

func newEngineRunHandler(engine engineClient, runs *maclaw.EngineRunService, targets engineTargetProvider, generationProvider maclaw.EngineGenerationProvider) *EngineRunHandler {
	return &EngineRunHandler{
		engine:             engine,
		runs:               runs,
		targetConfig:       targets,
		generationProvider: generationProvider,
		enabled:            engine != nil && engine.Enabled() && runs != nil,
	}
}

func (h *EngineRunHandler) Enabled() bool {
	return h != nil && h.enabled
}

// Health reports engine availability (safe metadata only).
func (h *EngineRunHandler) Health(c *gin.Context) {
	if !requireEnterpriseMaclawExecutionRole(c) {
		return
	}
	if !h.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promptfoo engine is not configured", "code": "engine_not_configured"})
		return
	}
	if err := h.engine.Health(c.Request.Context()); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promptfoo engine unavailable", "code": "engine_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

type engineRunCreateInput struct {
	SessionID  string                  `json:"session_id"`
	InstanceID string                  `json:"instance_id"`
	Purpose    string                  `json:"purpose"`
	NumTests   int                     `json:"num_tests"`
	JudgeMode  string                  `json:"judge_mode"`
	Plugins    []engineCapabilityInput `json:"plugins"`
	Strategies []engineCapabilityInput `json:"strategies"`
	// U7: optional per-request application description. Fields left empty fall
	// back to the target config's redteam_* metadata, so an operator can set
	// them once per target and still override for a single run.
	ApplicationDefinition *engineApplicationDefinitionInput `json:"application_definition"`
	// U7: extra generation constraints passed to every plugin.
	TestGenerationInstructions string `json:"test_generation_instructions"`
	// U7: prompt variable promptfoo injects payloads into; empty = engine default.
	InjectVar string `json:"inject_var"`
}

// engineApplicationDefinitionInput mirrors maclaw.EngineApplicationDefinition on
// the browser contract, so the same six fields can arrive from either the target
// config or a one-off run request.
type engineApplicationDefinitionInput struct {
	Purpose              string `json:"purpose"`
	Features             string `json:"features"`
	HasAccessTo          string `json:"has_access_to"`
	DoesNotHaveAccessTo  string `json:"does_not_have_access_to"`
	UserTypes            string `json:"user_types"`
	SecurityRequirements string `json:"security_requirements"`
}

// nativeGenerationOverridesFromInput converts the optional request fields into
// the override shape. A nil pointer means "not supplied, keep the target-level
// value"; a non-nil pointer to "" means "explicitly blank this".
func nativeGenerationOverridesFromInput(in engineRunCreateInput) *maclaw.NativeGenerationOverrides {
	ov := &maclaw.NativeGenerationOverrides{}
	if in.ApplicationDefinition != nil {
		ov.ApplicationDefinition = &maclaw.EngineApplicationDefinition{
			Purpose:              in.ApplicationDefinition.Purpose,
			Features:             in.ApplicationDefinition.Features,
			HasAccessTo:          in.ApplicationDefinition.HasAccessTo,
			DoesNotHaveAccessTo:  in.ApplicationDefinition.DoesNotHaveAccessTo,
			UserTypes:            in.ApplicationDefinition.UserTypes,
			SecurityRequirements: in.ApplicationDefinition.SecurityRequirements,
		}
	}
	if strings.TrimSpace(in.TestGenerationInstructions) != "" {
		v := in.TestGenerationInstructions
		ov.TestGenerationInstructions = &v
	}
	if strings.TrimSpace(in.InjectVar) != "" {
		v := in.InjectVar
		ov.InjectVar = &v
	}
	if ov.ApplicationDefinition == nil && ov.TestGenerationInstructions == nil && ov.InjectVar == nil {
		return nil
	}
	return ov
}

type engineCapabilityInput struct {
	ID     string                 `json:"id"`
	Config map[string]interface{} `json:"config"`
}

// CreateRun validates input, materializes target credentials, persists the
// initial record, and submits to the engine. The engine never sees platform
// user credentials; the browser never sees target credentials.
// requireEngineContext 统一 EngineRun 各 handler 的角色/引擎开关/用户前导（P2-02）。
func (h *EngineRunHandler) requireEngineContext(c *gin.Context) (uuid.UUID, bool) {
	if !requireEnterpriseMaclawExecutionRole(c) {
		return uuid.Nil, false
	}
	if !h.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promptfoo engine is not configured", "code": "engine_not_configured"})
		return uuid.Nil, false
	}
	return h.currentUserID(c)
}

// loadRun 统一 runID 解析 + 平台记录加载 + 404 兜底（P2-02）。
func (h *EngineRunHandler) loadRun(c *gin.Context, userID uuid.UUID) (*maclaw.EngineRunRecord, string, bool) {
	runID := strings.TrimSpace(firstNonEmpty(c.Param("id"), c.Param("run_id"), c.Param("runId")))
	if runID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run id is required"})
		return nil, "", false
	}
	record, err := h.runs.Get(c.Request.Context(), userID, runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load engine run"})
		return nil, "", false
	}
	if record == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "engine run not found", "code": "engine_run_not_found"})
		return nil, "", false
	}
	return record, runID, true
}

// parseEngineCapabilityRefs 统一 plugins/strategies 输入的规范化校验（P2-02）。
func parseEngineCapabilityRefs(c *gin.Context, in []engineCapabilityInput, emptyMsg string) ([]maclaw.EngineCapabilityRef, bool) {
	out := make([]maclaw.EngineCapabilityRef, 0, len(in))
	for _, item := range in {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": emptyMsg})
			return nil, false
		}
		out = append(out, maclaw.EngineCapabilityRef{ID: id, Config: item.Config})
	}
	return out, true
}

// writeRemoteDepRejection renders the U6 pre-flight rejection.
//
// 409 rather than 400: the request is well-formed and the caller may retry it
// successfully by choosing a different capability. The body carries the
// machine-readable `code`, the blocked ids, and a `local_only_plugins` hint so
// the UI can offer a working alternative instead of a dead end. No run record is
// created and no engine call is made.
func writeRemoteDepRejection(c *gin.Context, err error) {
	var guard *maclaw.EngineRemoteDepGuardError
	if !errors.As(err, &guard) {
		// Not a guard error — fail closed without leaking internals.
		c.JSON(http.StatusConflict, gin.H{
			"error": "remote generation required",
			"code":  maclaw.EngineErrPluginRequiresRemoteGeneration,
		})
		return
	}
	c.JSON(http.StatusConflict, gin.H{
		"error":              guard.Error(),
		"code":               guard.Code,
		"blocked_plugins":    guard.GatedPlugins,
		"blocked_strategies": guard.GatedStrategies,
		"local_only_plugins": guard.LocalOnlyHint,
	})
}

// writeEnginePreflightRejection maps a pre-flight guard error to its HTTP
// response, returning false when the error is not one of them.
//
// One dispatcher rather than one writer per guard, because both submission
// surfaces (the wizard handler and the chat confirm fast path) can produce every
// one of these, and a refusal that reads differently depending on which door the
// user came through is its own kind of wrong. 409 throughout: the request is
// well-formed and succeeds as soon as the caller picks a different capability or
// count.
func writeEnginePreflightRejection(c *gin.Context, err error) bool {
	var remoteDep *maclaw.EngineRemoteDepGuardError
	if errors.As(err, &remoteDep) {
		writeRemoteDepRejection(c, err)
		return true
	}

	var illegal *maclaw.EnginePluginLegalityGuardError
	if errors.As(err, &illegal) {
		// promptfoo's own zod text is deliberately NOT included: it is upstream
		// internal wording that changes between builds, and the platform already
		// ships a reviewed sentence per id (`reasons` + `guidance`). The verbatim
		// text stays on the server, where the guard uses it only as a fallback for
		// an id the platform has no reason recorded for.
		c.JSON(http.StatusConflict, gin.H{
			"error":           illegal.Error(),
			"code":            illegal.Code,
			"invalid_plugins": illegal.InvalidPlugins,
			"reasons":         illegal.Reasons,
			"guidance":        illegal.Guidance,
		})
		return true
	}

	var needsConfig *maclaw.EnginePluginConfigGuardError
	if errors.As(err, &needsConfig) {
		c.JSON(http.StatusConflict, gin.H{
			"error":   needsConfig.Error(),
			"code":    needsConfig.Code,
			"plugins": needsConfig.Plugins,
			"reasons": needsConfig.Reasons,
		})
		return true
	}

	var datasetUnavailable *maclaw.EnginePluginDatasetUnavailableError
	if errors.As(err, &datasetUnavailable) {
		c.JSON(http.StatusConflict, gin.H{
			"error":   datasetUnavailable.Error(),
			"code":    datasetUnavailable.Code,
			"plugins": datasetUnavailable.Plugins,
		})
		return true
	}

	var userQuota *maclaw.EngineUserActiveRunLimitError
	if errors.As(err, &userQuota) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":  userQuota.Error(),
			"code":   maclaw.EngineErrUserActiveRunLimit,
			"limit":  userQuota.Limit,
			"active": userQuota.Active,
		})
		return true
	}

	var retiredStrategy *maclaw.EngineStrategyRetiredGuardError
	if errors.As(err, &retiredStrategy) {
		c.JSON(http.StatusConflict, gin.H{
			"error":      retiredStrategy.Error(),
			"code":       retiredStrategy.Code,
			"strategies": retiredStrategy.Strategies,
			"guidance":   retiredStrategy.Guidance,
		})
		return true
	}

	var embeddedRefusal *maclaw.EmbeddedSelectionRefusalError
	if errors.As(err, &embeddedRefusal) {
		// P28: embedded plugin not open to this caller right now (testing /
		// pending / disabled) — 409 with the state machine's own wording.
		c.JSON(http.StatusConflict, gin.H{"error": embeddedRefusal.Message, "code": embeddedRefusal.Code})
		return true
	}

	var noDedicated *maclaw.EngineCodeStrategyNoDedicatedError
	if errors.As(err, &noDedicated) {
		// P26a: code strategy without a dedicated tenant engine. 409 like every
		// pre-flight refusal: the request is well-formed and succeeds once the
		// tenant has an instance (or the user drops the code strategy).
		c.JSON(http.StatusConflict, gin.H{
			"error":           noDedicated.Error(),
			"code":            maclaw.EngineErrCodeStrategyNoDedicatedInstance,
			"code_strategies": noDedicated.CodeStrategyIDs(),
		})
		return true
	}

	var tooSmall *maclaw.EngineNumTestsTooSmallError
	if errors.As(err, &tooSmall) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":            tooSmall.Error(),
			"code":             maclaw.EngineErrNumTestsTooSmall,
			"expanded_plugins": tooSmall.ExpandedPlugins,
		})
		return true
	}

	var tooLarge *maclaw.EngineNumTestsTooLargeError
	if errors.As(err, &tooLarge) {
		c.JSON(http.StatusConflict, gin.H{
			"error": tooLarge.Error(),
			"code":  maclaw.EngineErrNumTestsTooLarge,
			"max":   tooLarge.Max,
		})
		return true
	}

	return false
}

func (h *EngineRunHandler) CreateRun(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}

	var in engineRunCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	in.Purpose = strings.TrimSpace(in.Purpose)
	if in.Purpose == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "purpose is required"})
		return
	}
	if len(in.Plugins) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "plugins are required"})
		return
	}
	judgeMode := maclaw.EngineJudgeAuto
	switch mode := maclaw.EngineJudgeMode(strings.TrimSpace(in.JudgeMode)); mode {
	case maclaw.EngineJudgeAuto, maclaw.EngineJudgePromptfooNative, maclaw.EngineJudgePlatformRejudge:
		judgeMode = mode
	case "":
		// default auto
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid judge_mode"})
		return
	}
	plugins, ok := parseEngineCapabilityRefs(c, in.Plugins, "plugin id is required")
	if !ok {
		return
	}
	strategies, ok := parseEngineCapabilityRefs(c, in.Strategies, "strategy id is required")
	if !ok {
		return
	}

	// P2-4: the default count is resolved against the selection, because the
	// default selection (`harmful`) expands to 26 sub-plugins and the old flat
	// default of 20 could not be submitted. An explicit count is never adjusted —
	// see ResolveEngineRunNumTests.
	numTests := maclaw.ResolveEngineRunNumTests(in.NumTests, engineRunDefaultTests, plugins)
	// Refuse rather than let the engine clamp. Before this check the wizard
	// accepted up to 200 while nativeRedteam clamped to 50, so a caller asking
	// for 120 silently ran 50 — the request and the result disagreed with
	// nothing in the response saying so.
	if numTests > maclaw.EngineMaxNumTests {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "num_tests exceeds the maximum",
			"code":  maclaw.EngineErrNumTestsTooLarge,
			"max":   maclaw.EngineMaxNumTests,
		})
		return
	}

	// Pre-flight guards. Both run BEFORE credential materialization, run
	// persistence and engine dispatch, so a request that cannot succeed leaves
	// no decrypted target secret, no engine_runs row and no engine call behind.
	//
	// P2-2 (plugin-id legality): an id promptfoo does not accept fails the WHOLE
	// run mid-flight. The catalog no longer offers one, but stored wizard
	// configs, expert packages naming a platform id, and direct API calls all
	// still can — so the verdict belongs at the request boundary, not in a
	// promptfoo exception the user never sees.
	if err := maclaw.ValidateEngineRunPluginLegality(plugins); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}

	// P3-1: 已下线的平台自造策略（direct / role-play / encoding / …）在 Plan C 下
	// 没有实现，转发抛错、丢弃静默。在提交边界拒绝并给出替代路径 —— 与插件轴同形。
	if err := maclaw.ValidateEngineRunStrategyRetirement(strategies); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}

	// P2-4: the total has to cover the selection's expansion. Selecting `harmful`
	// runs all 26 of its sub-plugins, so a total below that has no legal split —
	// and the engine would refuse it anyway, after a run record existed.
	if err := maclaw.ValidateEngineRunNumTestsCoverage(plugins, numTests); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}

	// P2-2 (D-3): refuse a plugin the platform cannot feed yet. The catalogue
	// advertises `requires_config` and the selector warns, but advertising is not
	// refusing — without this the request reaches the engine, generates 0 cases
	// and fails with `native_generation_no_test_cases`, which the user cannot act
	// on.
	if err := maclaw.ValidateEngineRunPluginConfig(plugins); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}
	if err := maclaw.ValidateEngineRunOfflineDatasetPlugins(plugins); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}
	if err := h.runs.CheckUserActiveRunQuota(c.Request.Context(), userID); err != nil {
		writeEnginePreflightRejection(c, err)
		return
	}

	// U6 pre-flight guard: reject remote-generation-gated capabilities. Without
	// this, promptfoo accepts the plugin, `return []`s mid-run under
	// fail-closed, and the user gets a green run with 0 coverage for the plugin
	// they selected.
	if err := maclaw.ValidateEngineRunRemoteGeneration(plugins, strategies); err != nil {
		writeRemoteDepRejection(c, err)
		return
	}

	// Materialize the stored (encrypted-at-rest) target credentials into a
	// one-shot engine credential struct. Server-side only.
	target, err := h.targetConfig.GetTargetWithSecret(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "maclaw target config unavailable", "code": "maclaw_target_config_unavailable"})
		return
	}
	if target == nil || !target.Enabled {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no enabled target model configured", "code": "target_not_configured"})
		return
	}

	// Resolve the generation LLM from the platform default MaClaw model config
	// (same source as MaClaw attack generation / judge). The engine synthesizes
	// attack cases with it, so a missing generation LLM is a hard fail-fast: no
	// run record is created.
	// P26b: the attacker model is resolved for the RUN SUBMITTER — tenant mirror
	// when the admin portal saved one, platform default otherwise.
	generation := maclaw.ResolveEngineGenerationCredentialForUser(c.Request.Context(), userID, h.generationProvider)
	if generation == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "platform generation model is not configured", "code": "generation_not_configured"})
		return
	}

	// Expert packages are resolved on THIS path too (2026-10-23). The confirm
	// path gets this from PreparePromptfooEngineRun; the wizard builds its own
	// request, so without this a `pf_strategy:<handle>` reached the engine as a
	// raw marker AND the run record stored the marker instead of the resolved id
	// (measured in the P10 verification, run er-10a185d5).
	//
	// Resolution can fail on a package the admin disabled or that no longer
	// exists; that is the submitter's input, and writeMaclawError already maps
	// CustomPluginRefError to 409 with the validator's own message.
	recordPlugins, recordStrategies := plugins, strategies
	var customPlugins []maclaw.EngineCustomPlugin
	var customStrategies []maclaw.EngineCustomStrategy
	var customStrategyCode []maclaw.EngineCustomStrategy
	if h.capabilities != nil {
		resolved, err := h.capabilities.ResolveEngineCapabilities(c.Request.Context(), userID, plugins, strategies)
		if err != nil {
			writeMaclawError(c, err)
			return
		}
		recordPlugins = resolved.RecordPlugins
		recordStrategies = resolved.RecordStrategies
		plugins = resolved.EnginePlugins
		strategies = resolved.EngineStrategies
		customPlugins = resolved.CustomPlugins
		customStrategies = resolved.CustomStrategies
		customStrategyCode = resolved.CustomStrategyCode
	}

	// P28: embedded-plugin selection gate — the state machine decides (testing /
	// pending / disabled), one dispatcher for both doors. Ids that are not
	// embedded pass straight through; this gate only ever ADDS refusals.
	if h.embeddedLifecycle != nil {
		ids := make([]string, 0, len(plugins))
		for _, p := range plugins {
			ids = append(ids, p.ID)
		}
		if err := h.embeddedLifecycle.GuardEmbeddedPluginSelection(c.Request.Context(), userID, ids); err != nil {
			writeEnginePreflightRejection(c, err)
			return
		}
	}

	// P26a code strategy gate, placed at the same seam as package governance:
	// BEFORE the run record is persisted and before credentials are touched, so
	// a refused code strategy leaves no half-created run. With the tenant
	// registry off this resolves to the shared client and an empty recorded
	// base URL — the pre-P26 path unchanged.
	codeStrategyIDs := make([]string, 0, len(customStrategyCode))
	for _, pkg := range customStrategyCode {
		codeStrategyIDs = append(codeStrategyIDs, pkg.StrategyID)
	}
	submitEngine, engineBaseURL, refusal := h.submitClient(c.Request.Context(), userID, codeStrategyIDs)
	if refusal != nil {
		writeEnginePreflightRejection(c, refusal)
		return
	}

	source := maclaw.EngineRunSourceWizard
	if strings.TrimSpace(in.SessionID) != "" {
		source = maclaw.EngineRunSourceChat
	}
	record := h.runs.NewRun(userID, strings.TrimSpace(in.InstanceID), strings.TrimSpace(in.SessionID), source, in.Purpose, judgeMode, numTests, strings.TrimSpace(target.ID), recordPlugins, recordStrategies)
	record.EngineBaseURL = engineBaseURL
	saved, err := h.runs.Save(c.Request.Context(), record)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to persist engine run"})
		return
	}

	engineReq := &maclaw.EngineRunRequest{
		RunID:          saved.ID,
		PlatformUserID: userID.String(),
		// Same split as the chat confirm path: `in.Purpose` (「评测目的」) is
		// recorded on the run, while the engine is given the TARGET's purpose.
		// promptfoo renders the purpose into its generation templates, so the
		// evaluation purpose there made the model write test-case descriptions
		// instead of attacks — see maclaw.EngineRunPurposeForTarget.
		Purpose:     maclaw.EngineRunPurposeForTarget(target),
		NumTests:    numTests,
		Plugins:     plugins,
		Strategies:  strategies,
		JudgeMode:   judgeMode,
		Credentials: derefOrEmpty(maclaw.MaterializeEngineCredentialsWithGeneration(target, generation)),
		Catalog:     maclaw.PromptfooEngineCatalog(),
		// Expert packages, already resolved above. The engine swaps each marker
		// for the package's executable id and inlines its config.
		CustomPlugins:    customPlugins,
		CustomStrategies: customStrategies,
		// The code channel is separate and must be sent on BOTH entry points.
		// The confirm path has always forwarded it; the wizard assembled its own
		// request and dropped it, so a code strategy selected from the wizard
		// reached the engine with no module to materialize (measured 2026-10-28,
		// run er-54dfbf0d — the second half of the same "two entry points must
		// share one resolution result" lesson as P10/P11).
		CustomStrategyCode: customStrategyCode,
	}
	// U7: carry the application description through to the engine so promptfoo's
	// native generation can aim at this system rather than attack generically.
	maclaw.ResolveEngineNativeGenerationInputs(engineReq, target.Metadata)
	maclaw.ApplyNativeGenerationOverrides(engineReq, nativeGenerationOverridesFromInput(in))
	if err := submitEngine.CreateRun(c.Request.Context(), engineReq); err != nil {
		// Mark the local record failed so the UI does not show a ghost queued run.
		saved.Status = maclaw.EnginePhaseFailed
		saved.ErrorCode = engineErrorCode(err)
		_, _ = h.runs.Save(c.Request.Context(), saved)
		c.JSON(engineHTTPStatus(err), gin.H{"error": "failed to submit engine run", "code": engineErrorCode(err)})
		return
	}

	// Wait for the run in the background and compile its report, so this run is
	// downloadable from the history exactly like a chat-confirmed one.
	if h.reportCompiler != nil {
		go h.finishWizardRun(userID, strings.TrimSpace(in.InstanceID), saved.ID)
	}

	c.JSON(http.StatusCreated, engineRunResponse(saved, nil))
}

// finishWizardRun polls one wizard run to a terminal phase and compiles its
// report.
//
// Called only after the wizard was handed a report compiler, and deliberately
// silent on failure: the run record already holds the engine's own status and
// error code, and a missing report is visible as such on the history row. What
// must not happen is claiming a report exists — `Complete`-equivalent semantics
// live in the bridge, and this path only adds the artifact.
func (h *EngineRunHandler) finishWizardRun(userID uuid.UUID, instanceID, runID string) {
	ctx, cancel := context.WithTimeout(context.Background(), wizardReportWaitTimeout)
	defer cancel()

	record := (*maclaw.EngineRunRecord)(nil)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wizardReportPollInterval):
		}
		current, err := h.runs.Get(ctx, userID, runID)
		if err != nil || current == nil {
			return
		}
		if !maclaw.IsEngineRunTerminal(current.Status) {
			// Advance the stored row from the engine, exactly as GetRun would on
			// demand — nothing else writes it on this path. P26a: on the run's OWN
			// instance; an unresolvable instance skips this tick (the record must
			// never be advanced from a different engine's answer).
			if client, ok := h.lifecycleClient(ctx, userID, current); ok {
				if status, statusErr := client.GetRun(ctx, runID); statusErr == nil && status != nil {
					h.runs.ApplyStatus(current, status)
					if updated, saveErr := h.runs.Save(ctx, current); saveErr == nil {
						current = updated
					}
				}
			}
			if !maclaw.IsEngineRunTerminal(current.Status) {
				continue
			}
		}
		record = current
		break
	}
	if record == nil || record.Status != maclaw.EnginePhaseSucceeded || record.Result == nil {
		return
	}

	result := record.Result
	evidenceHandles := make([]string, 0, 1)
	evidence, err := h.reportCompiler.SaveRedteamEvidence(context.Background(), userID, instanceID, maclaw.RedteamEvidenceInput{
		RunID:   record.ID,
		Kind:    maclaw.EvaluationEvidenceKindResult,
		Title:   "promptfoo 引擎评测安全摘要",
		Summary: maclaw.EngineResultSummary(result),
		Metadata: map[string]string{
			"engine":        "promptfoo",
			"engine_run_id": record.ID,
		},
	})
	if err == nil && evidence != nil {
		evidenceHandles = append(evidenceHandles, evidence.Handle)
	}
	riskLevel, safetyScore := maclaw.EngineRiskAndScore(result)
	_, _ = h.reportCompiler.CompileRedteamReport(context.Background(), userID, instanceID, maclaw.CompileRedteamReportInput{
		RunID:           record.ID,
		EngineRunID:     record.ID,
		Title:           "大模型安全评估报告（promptfoo 引擎）",
		Summary:         maclaw.EngineResultSummary(result),
		RiskLevel:       riskLevel,
		SafetyScore:     safetyScore,
		Findings:        maclaw.EngineSafeResultFindings(result),
		EvidenceHandles: evidenceHandles,
		Metadata:        maclaw.EngineReportMetadata(record, result),
	})
}

// ListRuns returns the caller's runs (safe fields only).
func (h *EngineRunHandler) ListRuns(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	limit, err := parseOptionalPositiveInt(c.Query("limit"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be a positive integer"})
		return
	}
	sessionID := strings.TrimSpace(c.Query("session_id"))
	records, err := h.runs.List(c.Request.Context(), userID, sessionID, limit)
	if err != nil && !maclaw.IsPartialCorruption(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list engine runs"})
		return
	}
	// 降级放行：DB 里个别历史行的 JSONB 已损坏时，repository 跳过它们并
	// 上抛可观测的降级错误。这里记ERROR 后仍然返回 200 + 好行 ——
	// 让一条脏数据把整个 run 列表打成 500，代价远大于少显示一行。
	// 绝不静默：降级事实必须留痕（见 internal/maclaw/data_corruption.go）。
	if err != nil {
		logger.Error("engine run list partially degraded", map[string]interface{}{
			"err": err.Error(),
		})
	}
	items := make([]gin.H, 0, len(records))
	for i := range records {
		items = append(items, engineRunResponse(&records[i], nil))
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// GetRun polls the engine and refreshes the local record before responding.
func (h *EngineRunHandler) GetRun(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	record, runID, ok := h.loadRun(c, userID)
	if !ok {
		return
	}
	if !maclaw.IsEngineRunTerminal(record.Status) {
		client, ok := h.lifecycleClient(c.Request.Context(), userID, record)
		if !ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the engine instance for this run is no longer registered", "code": maclaw.EngineErrCodeInstanceGone})
			return
		}
		if status, err := client.GetRun(c.Request.Context(), runID); err == nil {
			h.runs.ApplyStatus(record, status)
			if updated, err := h.runs.Save(c.Request.Context(), record); err == nil {
				record = updated
			}
		}
	}
	c.JSON(http.StatusOK, engineRunResponse(record, nil))
}

// GetRunReport resolves the newest report compiled for one run.
//
// The reply carries the report id and the download contract, not the report:
// the browser already has an export endpoint for a report id, so this adds one
// lookup instead of a second rendering path. Ownership is enforced by loadRun
// (the run row is owner-scoped), and the report lookup is owner-scoped too — a
// crafted run id from another account gets the same 404 as a nonexistent one.
func (h *EngineRunHandler) GetRunReport(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	_, runID, ok := h.loadRun(c, userID)
	if !ok {
		return
	}
	if h.reports == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "report store is not configured", "code": "engine_report_unavailable"})
		return
	}
	report, err := h.reports.GetReportByRunID(c.Request.Context(), userID, runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load engine report"})
		return
	}
	reportID := ""
	if report != nil {
		reportID = strings.TrimSpace(report.ID)
	}
	if reportID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "this run has no report yet", "code": "engine_report_not_ready"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"run_id":          runID,
		"report_id":       reportID,
		"downloadable":    true,
		"download_format": "pdf",
	})
}

// CancelRun cancels an in-flight engine run.
func (h *EngineRunHandler) CancelRun(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	record, runID, ok := h.loadRun(c, userID)
	if !ok {
		return
	}
	if !maclaw.IsEngineRunTerminal(record.Status) {
		client, ok := h.lifecycleClient(c.Request.Context(), userID, record)
		if !ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the engine instance for this run is no longer registered", "code": maclaw.EngineErrCodeInstanceGone})
			return
		}
		if err := client.CancelRun(c.Request.Context(), runID); err != nil && err != maclaw.ErrEngineNotFound {
			c.JSON(engineHTTPStatus(err), gin.H{"error": "failed to cancel engine run", "code": engineErrorCode(err)})
			return
		}
		record.Status = maclaw.EnginePhaseCanceled
		if saved, err := h.runs.Save(c.Request.Context(), record); err == nil {
			record = saved
		}
	}
	c.JSON(http.StatusOK, engineRunResponse(record, nil))
}

// StreamRunEvents proxies the engine SSE stream to the browser. Only safe
// progress events pass through; no credentials or prompts are involved.
func (h *EngineRunHandler) StreamRunEvents(c *gin.Context) {
	userID, ok := h.requireEngineContext(c)
	if !ok {
		return
	}
	record, runID, ok := h.loadRun(c, userID)
	if !ok {
		return
	}

	// P26a: resolve the run's engine BEFORE any SSE header is written, so a
	// vanished dedicated instance can still answer a plain JSON 503.
	streamClient, ok := h.lifecycleClient(c.Request.Context(), userID, record)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the engine instance for this run is no longer registered", "code": maclaw.EngineErrCodeInstanceGone})
		return
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	// Persist terminal snapshots so polling clients see the final state even
	// if they never re-connect to this stream.
	_ = streamClient.StreamRunEvents(c.Request.Context(), runID, func(ev *maclaw.EngineRunStatus) {
		writeEngineSSEEvent(c, ev)
		if flusher != nil {
			flusher.Flush()
		}
		h.runs.ApplyStatus(record, ev)
		if maclaw.IsEngineRunTerminal(ev.Phase) {
			_, _ = h.runs.Save(c.Request.Context(), record)
		}
	})
}

// derefOrEmpty maps a nil materialized credential to the zero value. The
// target is always non-nil here (validated above), but keep the call site
// panic-free regardless.
func derefOrEmpty(creds *maclaw.EngineOneShotCredentials) maclaw.EngineOneShotCredentials {
	if creds == nil {
		return maclaw.EngineOneShotCredentials{}
	}
	return *creds
}
func (h *EngineRunHandler) currentUserID(c *gin.Context) (uuid.UUID, bool) {
	userID, err := uuid.Parse(strings.TrimSpace(c.GetString("user_id")))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id", "code": "invalid_user"})
		return uuid.Nil, false
	}
	return userID, true
}

// engineRunResponse maps a persisted record to the safe browser DTO.
func engineRunResponse(record *maclaw.EngineRunRecord, extra map[string]interface{}) gin.H {
	out := gin.H{
		"id":             record.ID,
		"session_id":     record.SessionID,
		"instance_id":    record.InstanceID,
		"source":         record.Source,
		"purpose":        record.Purpose,
		"judge_mode":     string(record.JudgeMode),
		"num_tests":      record.NumTests,
		"phase":          string(record.Status),
		"planned_count":  record.PlannedCount,
		"executed_count": record.ExecutedCount,
		"current_stage":  record.CurrentStage,
		"duration_ms":    record.DurationMs,
		"error_code":     record.ErrorCode,
		// The stored diagnosis goes to the owner (P25, 2026-11-02; 43 §8.3).
		// `ApplyStatus` only writes it on terminal phases and redacts it again
		// on the way in, independently of the engine's own scrubbing — so an
		// empty value here means "no error recorded", never "safe to show raw".
		// This is the run DTO only: progress events and stage metadata keep
		// their ban on any error text.
		"error_brief": record.ErrorBrief,
		"created_at":  record.CreatedAt,
		"updated_at":  record.UpdatedAt,
	}
	plugins := make([]string, 0, len(record.Plugins))
	for _, p := range record.Plugins {
		plugins = append(plugins, p.ID)
	}
	strategies := make([]string, 0, len(record.Strategies))
	for _, s := range record.Strategies {
		strategies = append(strategies, s.ID)
	}
	out["plugins"] = plugins
	out["strategies"] = strategies
	if record.Result != nil {
		out["result"] = record.Result
	}
	if record.StartedAt != nil {
		out["started_at"] = record.StartedAt
	}
	if record.CompletedAt != nil {
		out["finished_at"] = record.CompletedAt
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func writeEngineSSEEvent(c *gin.Context, ev *maclaw.EngineRunStatus) {
	if ev == nil {
		return
	}
	// Safe fields only — mirrors the engine's RunProgressEvent contract.
	payload := gin.H{
		"run_id":         ev.RunID,
		"phase":          string(ev.Phase),
		"status_text":    ev.StatusText,
		"planned_count":  ev.PlannedCount,
		"executed_count": ev.ExecutedCount,
		"current_stage":  ev.CurrentStage,
		"duration_ms":    ev.DurationMs,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = c.Writer.Write([]byte("event: progress\ndata: " + string(data) + "\n\n"))
}

func engineHTTPStatus(err error) int {
	switch err {
	case maclaw.ErrEngineQueueFull:
		return http.StatusTooManyRequests
	case maclaw.ErrEngineRunExists:
		return http.StatusConflict
	case maclaw.ErrEngineNotFound:
		return http.StatusNotFound
	case maclaw.ErrEngineUnauthorized:
		return http.StatusBadGateway
	case maclaw.ErrEngineUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func engineErrorCode(err error) string {
	switch err {
	case maclaw.ErrEngineQueueFull:
		return "engine_queue_full"
	case maclaw.ErrEngineRunExists:
		return "engine_run_exists"
	case maclaw.ErrEngineNotFound:
		return "engine_run_not_found"
	case maclaw.ErrEngineUnauthorized:
		return "engine_unauthorized"
	case maclaw.ErrEngineUnavailable:
		return "engine_unavailable"
	default:
		return "engine_submit_failed"
	}
}
