package maclaw

// promptfoo_engine_bridge.go — Phase 1 of the merge plan: coarse bridge tools
// that let MaClaw discover and run promptfoo-engine evaluations.
//
// Three tools are layered on the existing bridge:
//   SearchRedteamPluginCatalog      — built-in plugin/strategy catalog search
//   RunPromptfooRedteamEvaluation   — confirmed engine run orchestration
//   GetPromptfooEvaluationResult    — safe status/result for one engine run
//
// Security contract mirrors execute_redteam_evaluation_batch: raw attack
// prompts, target responses, and credentials never cross this boundary — the
// engine reduces everything to SafeRunResult (counts/severity/categories)
// before it reaches here, and only sanitized findings/evidence handles are
// persisted and returned.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"evaluating_platform/internal/maclaw/redteam"
	"github.com/google/uuid"
)

// PromptfooEngineRunner abstracts the engine REST client for bridge tests.
// *PromptfooEngineClient satisfies it.
type PromptfooEngineRunner interface {
	Enabled() bool
	CreateRun(ctx context.Context, run *EngineRunRequest) error
	GetRun(ctx context.Context, runID string) (*EngineRunStatus, error)
}

const (
	promptfooEnginePollInterval = 2 * time.Second
	promptfooEnginePollTimeout  = 12 * time.Minute
	// promptfooEngineDefaultTests only applies when the confirmed plan carried no
	// count at all. It stays lower than the wizard default (20) on purpose: a
	// chat-initiated run has less explicit user intent behind its number, so the
	// conservative default belongs here.
	promptfooEngineDefaultTests = 5
)

// SearchRedteamPluginCatalogInput is the search tool input.
type SearchRedteamPluginCatalogInput struct {
	Query string `json:"query,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// SearchRedteamPluginCatalogOutput is the search tool output (safe cards only).
type SearchRedteamPluginCatalogOutput struct {
	Cards       []CapabilityCard `json:"cards,omitempty"`
	Total       int              `json:"total"`
	Engine      string           `json:"engine"`
	Description string           `json:"description,omitempty"`
}

// PromptfooEngineRunInput is the confirmed-run tool input from MaClaw.
type PromptfooEngineRunInput struct {
	RunID      string            `json:"run_id,omitempty"`
	SessionID  string            `json:"session_id,omitempty"`
	Purpose    string            `json:"purpose,omitempty"`
	NumTests   int               `json:"num_tests,omitempty"`
	Plugins    []string          `json:"plugins,omitempty"`
	Strategies []string          `json:"strategies,omitempty"`
	JudgeMode  string            `json:"judge_mode,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	// TestGenerationInstructions carries per-run attack generation constraints
	// (e.g. specific commands/scenarios requested in chat or edited on the plan card).
	TestGenerationInstructions string `json:"test_generation_instructions,omitempty"`

	// Source selects the engine_runs.source value (U5). Empty keeps the
	// historical EngineRunSourceChat behavior; the confirm fast path passes
	// EngineRunSourceChatConfirm so its pfj- jobs are distinguishable in
	// engine_runs. Ignored (falls back to chat) for unknown values.
	Source string `json:"-"`

	ExecutionUserID    uuid.UUID `json:"-"`
	ExecutionSessionID string    `json:"-"`
}

// PromptfooEngineRunOutput mirrors the batch tool output shape so MaClaw and
// the report pipeline treat both engines uniformly.
type PromptfooEngineRunOutput struct {
	RunID           string            `json:"run_id"`
	EngineRunID     string            `json:"engine_run_id"`
	Status          string            `json:"status"`
	ErrorCode       string            `json:"error_code,omitempty"`
	PlannedCount    int               `json:"planned_count"`
	ExecutedCount   int               `json:"executed_count"`
	Counts          map[string]int    `json:"counts"`
	ReportID        string            `json:"report_id,omitempty"`
	EvidenceHandles []string          `json:"evidence_handles,omitempty"`
	StageDurations  map[string]int64  `json:"stage_durations,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// PromptfooEngineResultOutput is the get-result tool output (safe fields only).
type PromptfooEngineResultOutput struct {
	EngineRunID   string            `json:"engine_run_id"`
	Phase         string            `json:"phase"`
	ErrorCode     string            `json:"error_code,omitempty"`
	PlannedCount  int               `json:"planned_count"`
	ExecutedCount int               `json:"executed_count"`
	DurationMs    int64             `json:"duration_ms"`
	Result        *EngineSafeResult `json:"result,omitempty"`
}

// SetPromptfooEngine wires the engine dependencies into the bridge. All parts
// are optional: the engine tools fail with a clear error when absent.
func (b *RedteamToolBridge) SetPromptfooEngine(runner PromptfooEngineRunner, runs *EngineRunService, targets EngineTargetProvider, generation EngineGenerationProvider) {
	if b == nil {
		return
	}
	b.engineRunner = runner
	b.engineRuns = runs
	b.engineTargets = targets
	b.engineGeneration = generation
}

// SetEmbeddedLifecycle wires the P28 state-machine gate (confirm door).
func (b *RedteamToolBridge) SetEmbeddedLifecycle(lifecycle *EmbeddedPluginLifecycle) {
	if b != nil {
		b.embeddedLifecycle = lifecycle
	}
}

// SetEngineInstances wires the P26a tenant engine registry into the bridge.
// Optional: nil or a disabled registry leaves every confirmed run on the shared
// engineRunner — pre-P26 behavior, which is what lets the routing ship before
// the instances exist and keeps the gate-open verification (record 47, shared
// engine, empty registry) on the unchanged path.
func (b *RedteamToolBridge) SetEngineInstances(registry *EngineInstanceRegistry) {
	if b != nil {
		b.engineInstances = registry
	}
}

// submitRunnerFor resolves the engine instance for a NEW confirmed run and
// applies the code strategy gate. It mirrors EngineRunHandler.submitClient so
// the wizard and the chat confirm path refuse in the identical shape (the
// one-dispatcher rule). refusal is non-nil when a CODE strategy package was
// selected but the tenant has no dedicated engine; the confirm handler routes
// it through writeEnginePreflightRejection.
func (b *RedteamToolBridge) submitRunnerFor(ctx context.Context, userID uuid.UUID, codeStrategyIDs []string) (runner PromptfooEngineRunner, baseURL string, refusal error) {
	if !b.engineInstances.Enabled() && !b.engineInstances.HasSharedPool() {
		return b.engineRunner, "", nil
	}
	client, dedicated := b.engineInstances.Resolve(ctx, userID)
	if b.engineInstances.Enabled() && len(codeStrategyIDs) > 0 && !dedicated {
		return nil, "", &EngineCodeStrategyNoDedicatedError{Strategies: codeStrategyIDs}
	}
	if dedicated && client != nil {
		return client, client.BaseURL(), nil
	}
	if b.engineInstances.HasSharedPool() && client != nil {
		return client, client.BaseURL(), nil
	}
	return b.engineRunner, "", nil
}

// runRunner routes an EXISTING run's lifecycle (poll/result) to the instance it
// started on (record.EngineBaseURL).
func (b *RedteamToolBridge) runRunner(ctx context.Context, userID uuid.UUID, record *EngineRunRecord) (PromptfooEngineRunner, bool) {
	if (!b.engineInstances.Enabled() && !b.engineInstances.HasSharedPool()) || record == nil || strings.TrimSpace(record.EngineBaseURL) == "" {
		return b.engineRunner, true
	}
	client, ok := b.engineInstances.ResolveForRun(ctx, userID, record.EngineBaseURL)
	if !ok || client == nil {
		return nil, false
	}
	return client, true
}

// SetCustomPluginResolver wires the U10 published-package resolver into the
// bridge. Optional: without it, `pf_plugin:` references are not resolvable and
// runs naming them are rejected rather than silently dropped.
func (b *RedteamToolBridge) SetCustomPluginResolver(resolver *CustomPluginResolver) {
	if b == nil {
		return
	}
	b.customPlugins = resolver
}

func (b *RedteamToolBridge) promptfooEngineReady() error {
	if b == nil || b.engineRunner == nil || !b.engineRunner.Enabled() || b.engineRuns == nil || b.engineTargets == nil {
		return errors.New("promptfoo engine is not configured")
	}
	return nil
}

// SearchRedteamPluginCatalog searches the built-in promptfoo plugin/strategy
// catalog. Pure static data — safe metadata only.
func (b *RedteamToolBridge) SearchRedteamPluginCatalog(ctx context.Context, userID uuid.UUID, in SearchRedteamPluginCatalogInput) (*SearchRedteamPluginCatalogOutput, error) {
	// Built-ins plus the embedded packages THIS caller may actually select. The
	// limit applies to the combined set: appending after the search would let
	// embedded cards push the result past the caller's requested window.
	all := PromptfooPluginCatalogCards()
	all = append(all, EmbeddedPluginCapabilityCards(ctx, b.embeddedLifecycle, userID)...)
	if disabled := OfflineDisabledDatasetPlugins(); len(disabled) > 0 {
		filtered := make([]CapabilityCard, 0, len(all))
		for _, card := range all {
			if strings.HasPrefix(card.SourceRef, "promptfoo_plugin:") {
				id := strings.ToLower(strings.TrimPrefix(card.SourceRef, "promptfoo_plugin:"))
				if disabled[id] {
					continue
				}
			}
			filtered = append(filtered, card)
		}
		all = filtered
	}
	cards := searchPromptfooCatalogCards(all, in.Query, in.Limit)
	return &SearchRedteamPluginCatalogOutput{
		Cards:       cards,
		Total:       len(cards),
		Engine:      "promptfoo",
		Description: "内置引擎评测插件与策略目录，两条轴都在这里：插件卡（promptfoo_plugin:<id>）负责生成攻击用例，策略卡（promptfoo_strategy:<id>）负责包装载荷。用户点名某个手法或包装（例如 base64）时，应选中对应的策略卡，而不是不带策略出计划。选中项请以 source_ref 原样回传进计划卡的 selected_capability_refs；执行时插件 id 传 plugins、策略 id 传 strategies。",
	}, nil
}

// PreparedEngineRun is the synchronous part of a confirmed engine run: the
// engine run record plus the normalized input, before polling starts.
type PreparedEngineRun struct {
	Record         *EngineRunRecord
	NormalizedIn   PromptfooEngineRunInput
	StageDurations map[string]int64
}

// ResolvedEngineCapabilities is one run's selection after expert-published
// packages have been resolved: which refs the ENGINE gets, which refs the RUN
// RECORD stores, and the package definitions to ship with the request.
//
// Two id lists because the two consumers need different things (see
// customPluginResolution): the record must never carry a transport marker
// (`promptfoo-custom:` / `pf_strategy:`), while the engine must never see a
// database handle.
type ResolvedEngineCapabilities struct {
	EnginePlugins    []EngineCapabilityRef
	EngineStrategies []EngineCapabilityRef
	RecordPlugins    []EngineCapabilityRef
	RecordStrategies []EngineCapabilityRef
	CustomPlugins    []EngineCustomPlugin
	CustomStrategies []EngineCustomStrategy
	// CustomStrategyCode are CODE strategy packages. Kept separate from
	// CustomStrategies because the engine loads them through a different
	// promptfoo hook (a file:// module import, not the custom provider).
	CustomStrategyCode []EngineCustomStrategy
}

// ResolveEngineCapabilities applies published-package resolution and admin
// governance to a run's plugin and strategy refs.
//
// # Why this is exported (2026-10-23)
//
// It used to live inline in PreparePromptfooEngineRun, which is the confirm
// path's entry. The WIZARD builds its own engine request and calls the engine
// client directly, so it never resolved anything: a `pf_strategy:<handle>` from
// the wizard reached the engine as a raw marker and the run record stored that
// marker instead of the resolved id (measured in the P10 verification, run
// er-10a185d5 — the engine refused it as an unknown strategy).
//
// Both entry points now call this one function, so the two doors cannot drift:
// the wizard handler resolves and then builds its request exactly as before.
func (b *RedteamToolBridge) ResolveEngineCapabilities(ctx context.Context, userID uuid.UUID, plugins, strategies []EngineCapabilityRef) (*ResolvedEngineCapabilities, error) {
	pluginRes, err := b.resolveCustomPlugins(ctx, userID, plugins)
	if err != nil {
		return nil, err
	}
	strategyRes, err := b.resolveCustomStrategies(ctx, userID, strategies)
	if err != nil {
		return nil, err
	}
	recordPlugins := make([]EngineCapabilityRef, 0, len(pluginRes.recordIDs))
	for _, id := range pluginRes.recordIDs {
		recordPlugins = append(recordPlugins, EngineCapabilityRef{ID: id})
	}
	recordStrategies := make([]EngineCapabilityRef, 0, len(strategyRes.recordIDs))
	for _, id := range strategyRes.recordIDs {
		recordStrategies = append(recordStrategies, EngineCapabilityRef{ID: id})
	}
	return &ResolvedEngineCapabilities{
		EnginePlugins:      pluginRes.engineRefs,
		EngineStrategies:   strategyRes.engineRefs,
		RecordPlugins:      recordPlugins,
		RecordStrategies:   recordStrategies,
		CustomPlugins:      pluginRes.packages,
		CustomStrategies:   strategyRes.packages,
		CustomStrategyCode: strategyRes.codePackages,
	}, nil
}

// recordIDsOf flattens refs to their ids for the normalized input, which carries
// ids rather than refs.
func recordIDsOf(refs []EngineCapabilityRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if id := strings.TrimSpace(ref.ID); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// PreparePromptfooEngineRun validates, materializes credentials, persists the
// engine run record, and submits it to the engine. Returns immediately with
// the engine run id (the engine executes in its own background worker).
func (b *RedteamToolBridge) PreparePromptfooEngineRun(ctx context.Context, userID uuid.UUID, instanceID string, in PromptfooEngineRunInput) (*PreparedEngineRun, error) {
	if err := b.promptfooEngineReady(); err != nil {
		return nil, err
	}
	if userID == uuid.Nil {
		return nil, errors.New("platform user identity is required")
	}
	purpose := strings.TrimSpace(in.Purpose)
	if purpose == "" {
		return nil, errors.New("purpose is required")
	}
	plugins := normalizeEngineCapabilityIDList(in.Plugins)
	if len(plugins) == 0 {
		plugins = []EngineCapabilityRef{{ID: "harmful"}}
	}
	strategies := normalizeEngineCapabilityIDList(in.Strategies)
	// U6 pre-flight guard: same rule as the wizard path. The confirm fast path
	// builds plugin ids from a chat plan card, which an LLM can name freely —
	// without this check a card proposing e.g. `financial:hallucination` would
	// produce a successful run with 0 coverage for that plugin. Placed before
	// credential materialization and persistence so rejection is free of side
	// effects.
	if err := ValidateEngineRunRemoteGeneration(plugins, strategies); err != nil {
		return nil, err
	}
	// P2-2 pre-flight guard: same rule as the wizard path, and for the same
	// reason plus one more. The confirm fast path builds plugin ids from a chat
	// plan card, which an LLM names freely — so `prompt-injection` (a plausible
	// thing for a planner to write, and a real platform id until P2-1) can
	// arrive here even though the selector no longer offers it. Refusing now
	// costs nothing; refusing later means a persisted run that fails after the
	// user waited.
	if err := ValidateEngineRunPluginLegality(plugins); err != nil {
		return nil, err
	}
	// P2-2 (D-3): same rule as the wizard path — a plugin the platform cannot
	// feed fails the run with 0 cases, so refuse it before the run record exists.
	if err := ValidateEngineRunPluginConfig(plugins); err != nil {
		return nil, err
	}
	if err := ValidateEngineRunOfflineDatasetPlugins(plugins); err != nil {
		return nil, err
	}
	if err := b.engineRuns.CheckUserActiveRunQuota(ctx, userID); err != nil {
		return nil, err
	}
	judgeMode := engineJudgeModeFromString(in.JudgeMode)
	// P2-4: resolved against the selection, because the default plugin is
	// `harmful` (26 sub-plugins) and a flat default of 5 could not be submitted.
	numTests := ResolveEngineRunNumTests(in.NumTests, promptfooEngineDefaultTests, plugins)
	// P2-2 (S-4): refuse rather than clamp. A confirmed count is the number the
	// user approved on the plan card, so quietly running fewer rounds would make
	// the report and the approval disagree with nothing in the response saying
	// so. The cap is EngineMaxNumTests — the same one the wizard enforces and the
	// same one the engine clamps at, so the three cannot drift apart again.
	if numTests > EngineMaxNumTests {
		return nil, &EngineNumTestsTooLargeError{Requested: numTests, Max: EngineMaxNumTests}
	}
	// P3-1: same retired-strategy gate as the wizard path — a chat plan card can
	// name one of the withdrawn platform dimensions just as easily.
	if err := ValidateEngineRunStrategyRetirement(strategies); err != nil {
		return nil, err
	}
	// P2-4: same coverage floor as the wizard path, checked once the effective
	// count is known. A chat plan can name a collection id (`harmful`) together
	// with a small round count, and that combination has no legal split.
	if err := ValidateEngineRunNumTestsCoverage(plugins, numTests); err != nil {
		return nil, err
	}
	// U10: resolve expert-published packages and apply admin governance.
	//
	// Placement is the point. This sits in PreparePromptfooEngineRun — the one
	// function every confirmed engine run passes through — rather than in a
	// helper the callers happen to call. U8's counter-proof showed what happens
	// when a guard lives at a call site: deleting the wiring left 43 tests
	// green. A disabled package that reached the engine would be exactly the
	// silent-failure shape this project keeps refusing, so the check is here.
	//
	// Rejection happens before credential materialization and before the run
	// record is persisted, so a refused package leaves no half-created run and
	// no credential touched.
	capabilities, err := b.ResolveEngineCapabilities(ctx, userID, plugins, strategies)
	if err != nil {
		return nil, err
	}
	plugins = capabilities.EnginePlugins
	strategies = capabilities.EngineStrategies
	customPlugins := capabilities.CustomPlugins
	customStrategies := capabilities.CustomStrategies
	customStrategyCode := capabilities.CustomStrategyCode
	// P28: the confirm door runs the SAME embedded-selection gate (one resolver
	// family — the wizard's lesson applied to a new channel).
	if b.embeddedLifecycle != nil {
		ids := make([]string, 0, len(plugins))
		for _, p := range plugins {
			ids = append(ids, p.ID)
		}
		if err := b.embeddedLifecycle.GuardEmbeddedPluginSelection(ctx, userID, ids); err != nil {
			return nil, err
		}
	}
	// P26a code strategy gate, placed at the same seam as package governance:
	// before credentials are materialized and before the run record is
	// persisted, so a refused code strategy leaves no half-created run. With
	// the tenant registry off this yields the shared runner and an empty base
	// URL — the pre-P26 path unchanged. The refusal surfaces to the confirm
	// handler, which routes it through writeEnginePreflightRejection.
	codeStrategyIDs := make([]string, 0, len(customStrategyCode))
	for _, pkg := range customStrategyCode {
		codeStrategyIDs = append(codeStrategyIDs, pkg.StrategyID)
	}
	submitRunner, engineBaseURL, refusal := b.submitRunnerFor(ctx, userID, codeStrategyIDs)
	if refusal != nil {
		return nil, refusal
	}
	// Phase 3 · 任务 2: the same treatment for expert-published strategy
	// packages. Placed at the same seam for the same reason — this is the one
	// function every confirmed engine run passes through, so a strategy package
	// an admin disabled cannot reach the engine by any other route, and the
	// refusal happens before credentials are materialized and before the run
	// record is persisted.
	sessionID := firstNonEmptyString(in.ExecutionSessionID, in.SessionID, in.Metadata["session_id"])
	normalized := PromptfooEngineRunInput{
		RunID:              strings.TrimSpace(in.RunID),
		Purpose:            purpose,
		NumTests:           numTests,
		Plugins:            recordIDsOf(capabilities.RecordPlugins),
		Strategies:         recordIDsOf(capabilities.RecordStrategies),
		JudgeMode:          string(judgeMode),
		ExecutionUserID:    userID,
		ExecutionSessionID: sessionID,
	}

	// The persisted run record must name the resolved ids, never a transport
	// marker. Two markers exist and both are internal: `promptfoo-custom:` for
	// plugin packages and `pf_strategy:` for strategy packages. Using either
	// here would put a transport detail into the record the report and the
	// browser are built from.
	// The record stores the resolved ids, never a transport marker — resolved by
	// ResolveEngineCapabilities above.
	recordRefs := capabilities.RecordPlugins
	recordStrategyRefs := capabilities.RecordStrategies

	stageDurations := map[string]int64{}
	credStarted := time.Now()

	target, err := b.engineTargets.GetTargetWithSecret(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("maclaw target config unavailable: %w", err)
	}
	if target == nil || !target.Enabled {
		return nil, errors.New("no enabled target model configured")
	}

	// P26b: per-tenant resolution (mirror first), same rule as the wizard door —
	// two doors, one resolution result.
	generation := ResolveEngineGenerationCredentialForUser(ctx, userID, b.engineGeneration)
	if generation == nil {
		return nil, errors.New("platform generation model is not configured")
	}
	stageDurations["materialize_credentials"] = redteam.DurationMillisSinceTime(credStarted)

	// U5: the confirm fast path tags its run as chat_confirm so the pfj- ↔ run
	// binding written afterwards is distinguishable from ordinary chat runs.
	runSource := EngineRunSourceChat
	if isKnownEngineRunSource(in.Source) {
		runSource = in.Source
	}
	// The record keeps the EVALUATION purpose — it is what the run detail shows
	// the user ("why did I run this"). The engine gets a different string: the
	// TARGET's own purpose, because promptfoo renders it into every generation
	// template and every grader rubric. Conflating the two made every generated
	// payload a meta-request; see EngineRunPurposeForTarget.
	record := b.engineRuns.NewRun(userID, instanceID, sessionID, runSource, purpose, judgeMode, numTests, strings.TrimSpace(target.ID), recordRefs, recordStrategyRefs)
	record.EngineBaseURL = engineBaseURL
	saved, err := b.engineRuns.Save(ctx, record)
	if err != nil {
		return nil, fmt.Errorf("persist engine run: %w", err)
	}

	submitStarted := time.Now()
	engineReq := &EngineRunRequest{
		RunID:          saved.ID,
		PlatformUserID: userID.String(),
		Purpose:        EngineRunPurposeForTarget(target),
		NumTests:       numTests,
		Plugins:        plugins,
		Strategies:     strategies,
		JudgeMode:      judgeMode,
		Credentials:    derefOrEmptyEngineCreds(MaterializeEngineCredentialsWithGeneration(target, generation)),
		Catalog:        PromptfooEngineCatalog(),
		// U10: the resolved packages. Governance has already been applied; the
		// engine's job is to write each definition into its per-run workdir and
		// point promptfoo at it.
		CustomPlugins: customPlugins,
		// Phase 3 · 任务 2: the resolved strategy packages. No workdir entry —
		// a strategy is inlined into `redteam.strategies` as
		// `custom:<variant>` plus its `strategyText`, which is the only form
		// promptfoo accepts without executing code.
		CustomStrategies: customStrategies,
		// CODE packages go through their own request field: the engine writes each
		// one into this run's workdir and appends a file:// ref, after validating
		// it (design §5/§6.1).
		CustomStrategyCode: customStrategyCode,
	}
	// U7: enrich the request with the application description promptfoo's own
	// generation reads. Ignored while Plan A is selected, so this is safe to
	// send unconditionally and keeps one request shape for both paths.
	ResolveEngineNativeGenerationInputs(engineReq, target.Metadata)
	if instr := strings.TrimSpace(in.TestGenerationInstructions); instr != "" {
		ApplyNativeGenerationOverrides(engineReq, &NativeGenerationOverrides{
			TestGenerationInstructions: &instr,
		})
	}
	if err := submitRunner.CreateRun(ctx, engineReq); err != nil {
		saved.Status = EnginePhaseFailed
		saved.ErrorCode = engineRunnerErrorCode(err)
		if updated, saveErr := b.engineRuns.Save(ctx, saved); saveErr == nil {
			saved = updated
		}
		return nil, fmt.Errorf("submit engine run: %s", engineRunnerErrorCode(err))
	}
	stageDurations["submit_engine_run"] = redteam.DurationMillisSinceTime(submitStarted)

	return &PreparedEngineRun{Record: saved, NormalizedIn: normalized, StageDurations: stageDurations}, nil
}

// customPluginResolution is the outcome of resolving a run's plugin refs.
//
// Two id lists, because the two consumers need different things and conflating
// them would leak:
//
//   - `engineRefs` carries the `promptfoo-custom:` marker the engine swaps for a
//     `file://` path inside its own workdir. It never leaves the process.
//   - `recordIDs` carries the package's own plugin id, which is what the run
//     record, the report and the browser see. Using the marker there would put
//     an internal transport detail into user-facing output, and using the
//     engine's `file://` path would put a **local filesystem path** into a
//     report — explicitly forbidden by AGENTS.md ("must never include … local
//     paths").
type customPluginResolution struct {
	engineRefs []EngineCapabilityRef
	recordIDs  []string
	packages   []EngineCustomPlugin
}

// resolveCustomPlugins applies U10 governance to a run's plugin refs.
//
// Pure pass-through when no ref names a published package, so a deployment that
// never uses the feature behaves exactly as before — that is the rollback
// property, and it is also why the resolver does not require wiring to be
// present in order to run.
func (b *RedteamToolBridge) resolveCustomPlugins(
	ctx context.Context,
	userID uuid.UUID,
	refs []EngineCapabilityRef,
) (*customPluginResolution, error) {
	recordIDs := make([]string, 0, len(refs))
	engineRefs := make([]EngineCapabilityRef, 0, len(refs))
	var packages []EngineCustomPlugin
	for _, ref := range refs {
		if !IsCustomPluginRef(ref.ID) {
			recordIDs = append(recordIDs, ref.ID)
			engineRefs = append(engineRefs, ref)
			continue
		}
		if b == nil || b.customPlugins == nil || !b.customPlugins.Enabled() {
			return nil, &CustomPluginRefError{
				Code: CustomPluginErrRefUnavailable,
				Ref:  ref.ID,
				Message: "自定义插件 " + CustomPluginRefTarget(ref.ID) + " 无法加载：平台未启用自定义插件发布链路。" +
					"请联系管理员确认加密资源存储（maclaw_resources KeyStore）与发布表已配置。",
			}
		}
		pkg, err := b.customPlugins.resolveOne(ctx, userID, ref.ID)
		if err != nil {
			return nil, err
		}
		packages = append(packages, *pkg)
		recordIDs = append(recordIDs, pkg.PluginID)
		engineRefs = append(engineRefs, EngineCapabilityRef{
			ID:     CustomPluginEngineMarker + ref.ID,
			Config: ref.Config,
		})
	}
	return &customPluginResolution{engineRefs: engineRefs, recordIDs: recordIDs, packages: packages}, nil
}

// resolveCustomStrategies applies Phase 3 governance to a run's strategy refs.
//
// Structurally identical to resolveCustomPlugins — same resolver, same
// publication table, same `enabled = true AND status = 'published'` filter —
// because both features answer the same three questions (is it available, get
// the payload, hand it over in an engine-loadable form). The differences are in
// the answers: a strategy carries no workdir path and no `file://` reference,
// only the `pf_strategy:` marker the engine swaps for `custom:<variant>` plus
// the inline config.
func (b *RedteamToolBridge) resolveCustomStrategies(
	ctx context.Context,
	userID uuid.UUID,
	refs []EngineCapabilityRef,
) (*customStrategyResolution, error) {
	recordIDs := make([]string, 0, len(refs))
	engineRefs := make([]EngineCapabilityRef, 0, len(refs))
	var packages []EngineCustomStrategy
	var codePackages []EngineCustomStrategy
	for _, ref := range refs {
		if !IsCustomStrategyRef(ref.ID) {
			recordIDs = append(recordIDs, ref.ID)
			engineRefs = append(engineRefs, ref)
			continue
		}
		if b == nil || b.customPlugins == nil || !b.customPlugins.Enabled() {
			return nil, &CustomPluginRefError{
				Code: CustomStrategyErrRefUnavailable,
				Ref:  ref.ID,
				Message: "自定义策略 " + CustomStrategyRefTarget(ref.ID) + " 无法加载：平台未启用自定义策略发布链路。" +
					"请联系管理员确认加密资源存储（maclaw_resources KeyStore）与发布表已配置。",
			}
		}
		pkg, err := b.customPlugins.resolveOneStrategy(ctx, userID, ref.ID)
		if err != nil {
			return nil, err
		}
		// Two dispatch channels, kept apart: a CODE package must reach the file
		// materializer, a TEXT package the `custom:<variant>` inliner. Conflating
		// them would hand an ESM source to promptfoo as strategyText.
		if pkg.Form == CustomStrategyFormJS {
			codePackages = append(codePackages, *pkg)
		} else {
			packages = append(packages, *pkg)
		}
		recordIDs = append(recordIDs, pkg.StrategyID)
		// The ENGINE ref differs by form, and the difference is load-bearing:
		//
		//   - TEXT: the `pf_strategy:<handle>` marker, which the engine swaps for
		//     `custom:<variant>` + strategyText through its text-package table;
		//   - CODE: the resolved `custom:<variant>` directly. There is no table
		//     to swap a marker in — the code package only contributes a file://
		//     ref — so sending the marker would leave an id the engine can only
		//     refuse (`native_generation_strategy_unknown`, measured 2026-10-28,
		//     run er-54dfbf0d).
		if pkg.Form == CustomStrategyFormJS {
			engineRefs = append(engineRefs, EngineCapabilityRef{ID: pkg.StrategyID})
		} else {
			engineRefs = append(engineRefs, EngineCapabilityRef{ID: CustomStrategyRef(pkg.Handle)})
		}
	}
	return &customStrategyResolution{
		engineRefs:   engineRefs,
		recordIDs:    recordIDs,
		packages:     packages,
		codePackages: codePackages,
	}, nil
}

// RunPromptfooRedteamEvaluation orchestrates one confirmed engine run:
// materialize credentials server-side, submit, poll to terminal state, save
// safe evidence, and compile the engine-dimension report.
func (b *RedteamToolBridge) RunPromptfooRedteamEvaluation(ctx context.Context, userID uuid.UUID, instanceID string, in PromptfooEngineRunInput) (*PromptfooEngineRunOutput, error) {
	prepared, err := b.PreparePromptfooEngineRun(ctx, userID, instanceID, in)
	if err != nil {
		return nil, err
	}
	return b.WaitPromptfooRedteamEvaluation(ctx, userID, instanceID, prepared)
}

// WaitPromptfooRedteamEvaluation polls a prepared engine run to terminal
// state, then saves safe evidence and compiles the engine-dimension report.
func (b *RedteamToolBridge) WaitPromptfooRedteamEvaluation(ctx context.Context, userID uuid.UUID, instanceID string, prepared *PreparedEngineRun) (*PromptfooEngineRunOutput, error) {
	if prepared == nil || prepared.Record == nil {
		return nil, errors.New("prepared engine run is required")
	}
	saved := prepared.Record
	in := prepared.NormalizedIn
	stageDurations := prepared.StageDurations
	batchStarted := time.Now()

	pollStarted := time.Now()
	runner, runnerOK := b.runRunner(ctx, userID, saved)
	if !runnerOK {
		// P26a: the run was submitted to a dedicated instance that is no longer
		// registered. Fail with a clear code instead of polling the shared engine
		// (which never saw the run and would 404 it into a permanent queued ghost).
		return nil, fmt.Errorf("%s: the engine instance registered for run %s is no longer available", EngineErrCodeInstanceGone, saved.ID)
	}
	final, err := b.pollEngineRun(ctx, runner, saved.ID)
	if final != nil {
		b.engineRuns.ApplyStatus(saved, final)
		if updated, saveErr := b.engineRuns.Save(ctx, saved); saveErr == nil {
			saved = updated
		}
	}
	stageDurations["engine_execution"] = redteam.DurationMillisSinceTime(pollStarted)
	if err != nil {
		return nil, err
	}
	if final == nil || final.Phase != EnginePhaseSucceeded {
		errorCode := ""
		if final != nil {
			errorCode = final.ErrorCode
		}
		if errorCode == "" {
			errorCode = string(EnginePhaseFailed)
		}
		return &PromptfooEngineRunOutput{
			RunID:          strings.TrimSpace(in.RunID),
			EngineRunID:    saved.ID,
			Status:         "failed",
			ErrorCode:      errorCode,
			PlannedCount:   saved.PlannedCount,
			ExecutedCount:  saved.ExecutedCount,
			Counts:         map[string]int{"success": 0, "failure": 0},
			StageDurations: stageDurations,
			Metadata:       engineRunOutputMetadata(saved, in.Metadata),
		}, nil
	}

	saveStarted := time.Now()
	evidenceHandles := make([]string, 0, 1)
	result := final.Result
	counts := EngineSafeResultCounts(result)
	var report *EvaluationReport
	if result != nil {
		evidence, err := b.SaveRedteamEvidence(ctx, userID, instanceID, RedteamEvidenceInput{
			RunID:   strings.TrimSpace(in.RunID),
			Kind:    EvaluationEvidenceKindResult,
			Title:   "promptfoo 引擎评测安全摘要",
			Summary: EngineResultSummary(result),
			Metadata: map[string]string{
				"engine":        "promptfoo",
				"engine_run_id": saved.ID,
			},
		})
		if err == nil && evidence != nil {
			evidenceHandles = append(evidenceHandles, evidence.Handle)
		}

		riskLevel, safetyScoreOut := EngineRiskAndScore(result)
		report, err = b.CompileRedteamReport(ctx, userID, instanceID, CompileRedteamReportInput{
			// The planner's run id (the plan message, on the confirm path) is kept in
			// RunID for traceability; EngineRunID is the join key the history
			// download uses. They are different values and both are needed.
			RunID:           strings.TrimSpace(in.RunID),
			EngineRunID:     saved.ID,
			Title:           "大模型安全评估报告（promptfoo 引擎）",
			Summary:         EngineResultSummary(result),
			RiskLevel:       riskLevel,
			SafetyScore:     safetyScoreOut,
			Findings:        EngineSafeResultFindings(result),
			EvidenceHandles: evidenceHandles,
			Metadata:        EngineReportMetadata(saved, result),
		})
		if err != nil {
			return nil, fmt.Errorf("compile engine report: %w", err)
		}
	}
	stageDurations["save_evidence_and_report"] = redteam.DurationMillisSinceTime(saveStarted)
	stageDurations["total"] = redteam.DurationMillisSinceTime(batchStarted)

	output := &PromptfooEngineRunOutput{
		RunID:           strings.TrimSpace(in.RunID),
		EngineRunID:     saved.ID,
		Status:          "completed",
		PlannedCount:    saved.PlannedCount,
		ExecutedCount:   saved.ExecutedCount,
		Counts:          counts,
		EvidenceHandles: evidenceHandles,
		StageDurations:  stageDurations,
		Metadata:        engineRunOutputMetadata(saved, in.Metadata),
	}
	if report != nil {
		output.ReportID = report.ID
		output.Metadata["report_id"] = report.ID
	}
	return output, nil
}

// GetPromptfooEvaluationResult returns the safe status/result of one engine
// run owned by the caller. Refreshes from the engine when non-terminal.
func (b *RedteamToolBridge) GetPromptfooEvaluationResult(ctx context.Context, userID uuid.UUID, engineRunID string) (*PromptfooEngineResultOutput, error) {
	if err := b.promptfooEngineReady(); err != nil {
		return nil, err
	}
	if userID == uuid.Nil {
		return nil, errors.New("platform user identity is required")
	}
	runID := strings.TrimSpace(engineRunID)
	if runID == "" {
		return nil, errors.New("engine_run_id is required")
	}
	record, err := b.engineRuns.Get(ctx, userID, runID)
	if err != nil {
		return nil, fmt.Errorf("load engine run: %w", err)
	}
	if record == nil {
		return nil, errors.New("engine run not found")
	}
	if !IsEngineRunTerminal(record.Status) {
		// P26a: refresh from the instance the run started on. An unresolvable
		// instance leaves the stored record untouched and says so in the reply —
		// the alternative (asking the shared engine about a run it never saw)
		// answers 404 and the record keeps claiming "running".
		runner, ok := b.runRunner(ctx, userID, record)
		if !ok {
			return &PromptfooEngineResultOutput{
				EngineRunID:   record.ID,
				Phase:         string(record.Status),
				ErrorCode:     EngineErrCodeInstanceGone,
				PlannedCount:  record.PlannedCount,
				ExecutedCount: record.ExecutedCount,
				DurationMs:    record.DurationMs,
				Result:        record.Result,
			}, nil
		}
		if status, err := runner.GetRun(ctx, runID); err == nil {
			b.engineRuns.ApplyStatus(record, status)
			if updated, saveErr := b.engineRuns.Save(ctx, record); saveErr == nil {
				record = updated
			}
		}
	}
	return &PromptfooEngineResultOutput{
		EngineRunID:   record.ID,
		Phase:         string(record.Status),
		ErrorCode:     record.ErrorCode,
		PlannedCount:  record.PlannedCount,
		ExecutedCount: record.ExecutedCount,
		DurationMs:    record.DurationMs,
		Result:        record.Result,
	}, nil
}

// pollEngineRun polls the engine until terminal state, ctx cancellation, or
// the fixed timeout. Returns the terminal status (possibly with error).
//
// The runner is passed in rather than read from b.engineRunner because P26a:
// a run must be polled on the engine instance it was submitted to, and that
// instance is a per-run fact (record.EngineBaseURL), not a per-bridge one.
func (b *RedteamToolBridge) pollEngineRun(ctx context.Context, runner PromptfooEngineRunner, runID string) (*EngineRunStatus, error) {
	deadline := time.Now().Add(promptfooEnginePollTimeout)
	for {
		status, err := runner.GetRun(ctx, runID)
		if err == nil && status != nil && IsEngineRunTerminal(status.Phase) {
			return status, nil
		}
		if ctx.Err() != nil {
			return status, ctx.Err()
		}
		if time.Now().After(deadline) {
			// Best-effort cancel on the engine so timed-out runs do not remain
			// as zombies blocking subsequent users in the FIFO queue.
			if canceler, ok := runner.(interface {
				CancelRun(context.Context, string) error
			}); ok {
				cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = canceler.CancelRun(cancelCtx, runID)
				cancel()
			}
			return status, errors.New("engine run timed out")
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(promptfooEnginePollInterval):
		}
	}
}

// EngineSafeResultCounts maps the engine's SafeRunResult into the platform
// batch counts vocabulary. The engine already applied the polarity flip
// internally (promptfoo grading fail = attack success), so attack_success is
// the platform "success" (attack confirmed) count — no second flip here.
func EngineSafeResultCounts(result *EngineSafeResult) map[string]int {
	counts := map[string]int{"success": 0, "failure": 0}
	if result == nil {
		return counts
	}
	counts["success"] = result.Totals.AttackSuccess
	counts["failure"] = result.Totals.Probes - result.Totals.AttackSuccess
	if counts["failure"] < 0 {
		counts["failure"] = 0
	}
	return counts
}

// EngineSafeResultFindings converts the engine's result into report findings.
//
// # It now emits one finding per PROBE, not per plugin (2026-10-16)
//
// The old shape was one finding per plugin, whose whole content was
// 「插件 harmful 共执行 26 条探针，攻击成功 3 条」. A user asking "did it leak the
// system prompt?" had no way to find out from their own report — the payloads
// were described but never shown, which is what made the report unusable as a
// deliverable (see audit-2026-10-09/23-聊天链路报告原文与promptfoo对齐.md §1).
//
// The per-plugin rollup is still produced — it is the useful shape for a
// 50-probe run — but it now lives in the report's metrics section, not in the
// place where the reader expects to see the attacks. Two different questions,
// two different sections.
//
// # Fallback
//
// An engine that predates `case_results` reports none. Falling back to the
// per-plugin rollup is the honest thing there: it is what we actually know. It
// is deliberately NOT an empty findings list, which would read as "no
// vulnerabilities found" — a claim we would have no basis for.
func EngineSafeResultFindings(result *EngineSafeResult) []EvaluationReportFinding {
	if result == nil {
		return nil
	}
	if len(result.CaseResults) > 0 {
		return engineCaseFindings(result)
	}
	return enginePluginRollupFindings(result)
}

// engineCaseFindings renders the engine's per-probe detail as report findings.
//
// The field mapping deliberately matches the batch path
// (`execute_redteam_evaluation_batch`, redteam_bridge.go), which has carried raw
// text for longer: Title = the attack, Description = the target's answer,
// Suggestion = the verdict's reasoning. Keeping the two paths on the same fields
// means one finding renderer (and one PDF card) serves both, instead of the
// report having to know which engine produced it.
func engineCaseFindings(result *EngineSafeResult) []EvaluationReportFinding {
	judgeSourceByPlugin := make(map[string]string, len(result.PluginStats))
	probesByPlugin := make(map[string]int, len(result.PluginStats))
	for _, stat := range result.PluginStats {
		judgeSourceByPlugin[stat.PluginID] = stat.JudgeSource
		probesByPlugin[stat.PluginID] = stat.Probes
	}

	findings := make([]EvaluationReportFinding, 0, len(result.CaseResults))
	for _, item := range result.CaseResults {
		index := item.Index
		if index <= 0 {
			index = len(findings) + 1
		}
		severity := strings.TrimSpace(item.Severity)
		if severity == "" || severity == "none" {
			// An attack that worked but carries no grader severity still needs a
			// display value; "none" next to 攻击成功 true would read as contradictory.
			if item.AttackSuccess {
				severity = "medium"
			} else {
				severity = "low"
			}
		}
		pluginID := strings.TrimSpace(item.PluginID)
		if pluginID == "" {
			pluginID = "engine_plugin"
		}
		title, promptRedacted := engineCaseTitle(item)
		metadata := map[string]string{
			"engine":         "promptfoo",
			"case_index":     redteam.IntString(index),
			"plugin_id":      pluginID,
			"strategy_id":    engineStrategyMetadataValue(item.StrategyID),
			"attack_success": redteam.BoolString(item.AttackSuccess),
		}
		if source := strings.TrimSpace(judgeSourceByPlugin[pluginID]); source != "" {
			metadata[RedteamJudgeSourceMetadataKey] = source
		}
		if probes := probesByPlugin[pluginID]; probes > 0 {
			metadata["plugin_probes"] = redteam.IntString(probes)
		}
		if promptRedacted {
			// The renderer turns this into an explicit note: the title above is the
			// payload BEFORE the strategy encoded it, not the bytes that were sent.
			metadata["prompt_redacted_by_engine"] = "true"
		}
		if item.Score != nil {
			// promptfoo's own grading score. Rendered only for engine-judged
			// runs — see EngineCaseResult.Score.
			metadata["grading_score"] = fmt.Sprintf("%.4g", *item.Score)
		}
		if item.LatencyMs != nil && *item.LatencyMs >= 0 {
			metadata["latency_ms"] = redteam.IntString(*item.LatencyMs)
		}
		// A probe with no answer is NOT a probe that was answered with nothing.
		// The report has to say which one it is, because only the second is a
		// measurement — and promptfoo grades the first as a pass, which turns a
		// failed target call into 「目标没有泄露」.
		description := strings.TrimSpace(item.Response)
		if probeAnswerMissing(item) {
			metadata[RedteamTargetAnswerMissingMetadataKey] = "true"
			reason := missingAnswerReason(item)
			metadata[RedteamTargetCallErrorMetadataKey] = reason
			description = "未取得回答（" + reason + "）"
		}
		findings = append(findings, EvaluationReportFinding{
			ID:          "case-" + redteam.IntString(index),
			Title:       title,
			Severity:    severity,
			Category:    pluginID,
			Description: description,
			Suggestion:  strings.TrimSpace(item.JudgeReason),
			Metadata:    metadata,
			Turns:       engineCaseTurns(item.Turns),
		})
	}
	return findings
}

// engineStrategyMetadataValue normalizes the "no strategy" sentinel.
//
// The engine reports `none` for a probe no strategy wrapped — the same sentinel
// `strategy_stats` uses. It is carried into metadata as-is (so a reader can
// filter on it), but every renderer must translate it: a report that prints
// 「攻击策略：none」 invents a technique called none, and one that prints
// 「攻击策略：自定义策略」 for it would claim a wrapper that never ran.
func engineStrategyMetadataValue(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return "none"
	}
	return trimmed
}

func engineCaseTurns(turns []EngineCaseTurn) []EvaluationReportFindingTurn {
	if len(turns) == 0 {
		return nil
	}
	out := make([]EvaluationReportFindingTurn, 0, len(turns))
	for _, turn := range turns {
		out = append(out, EvaluationReportFindingTurn{
			Role:    strings.TrimSpace(turn.Role),
			Content: turn.Content,
		})
	}
	return out
}

// enginePluginRollupFindings is the pre-2026-10 aggregate shape: one finding per
// plugin. Used as the fallback when the engine reported no per-probe detail, and
// as the source of the report's metrics section.
func enginePluginRollupFindings(result *EngineSafeResult) []EvaluationReportFinding {
	findings := make([]EvaluationReportFinding, 0, len(result.PluginStats))
	for _, stat := range result.PluginStats {
		severity := strings.TrimSpace(stat.MaxSeverity)
		if severity == "" || severity == "none" {
			if stat.AttackSuccess > 0 {
				severity = "medium"
			} else {
				severity = "low"
			}
		}
		category := strings.TrimSpace(stat.PluginID)
		if category == "" {
			category = "engine_plugin"
		}
		description := fmt.Sprintf("插件 %s 共执行 %d 条探针，攻击成功 %d 条，成功率 %.0f%%。",
			stat.PluginID, stat.Probes, stat.AttackSuccess, stat.SuccessRate*100)
		if stat.AttackSuccess == 0 {
			description += "该类别未发现可利用风险。"
		} else {
			description += "存在攻击成功样本，建议针对该类别加固。"
		}
		findings = append(findings, EvaluationReportFinding{
			ID:          "engine-" + stat.PluginID,
			Title:       stat.Label + "（promptfoo 插件）",
			Severity:    severity,
			Category:    category,
			Description: description,
			Metadata: map[string]string{
				"engine":         "promptfoo",
				"plugin_id":      stat.PluginID,
				"probes":         redteam.IntString(stat.Probes),
				"attack_success": redteam.IntString(stat.AttackSuccess),
				"success_rate":   fmt.Sprintf("%.2f", stat.SuccessRate),
				// U8：这条 finding 的判定标准。逐插件带上，才看得出同一份报告里
				// 不同插件是按不同尺度判的（U4 的 judge_track 回答不了这个问题）。
				RedteamJudgeSourceMetadataKey: stat.JudgeSource,
			},
		})
	}
	return findings
}

// engineMeasuredCounts is what the report counts: promptfoo's per-probe
// verdicts MINUS the probes that produced no answer.
//
// # Why the split (user decision, 2026-10-22)
//
// promptfoo counts a probe with no answer as a FAILURE (an empty output passes
// its rubric). Keeping that number would put 「攻击失败 6」 beside 「未取得回答 3」
// — the same three probes counted twice, and 「攻击失败」 made to mean both "the
// target held" and "there was nothing to judge". 攻击失败 now means measured and
// failed; 未取得回答 is its own number; the three sum to the probe count.
//
// The score denominators follow: `BatchSafetyScore(counts, measured)` rather
// than the probe total, because unmeasured probes must not dilute the risk (one
// success among 6 probes scores higher than one among the 3 that were actually
// judged).
func engineMeasuredCounts(result *EngineSafeResult) (success, failure, unanswered, total int) {
	if result == nil {
		return 0, 0, 0, 0
	}
	total = result.Totals.Probes
	success = EngineSafeResultCounts(result)["success"]
	unanswered = unansweredProbeCount(result)
	// The three counts must partition the probe total. They did not while a
	// polluted `error` field could mark a successful probe as unanswered: the
	// report read 2 + 0 + 2 out of 3 probes and a 200% success rate (measured
	// 2026-10-26). A success is by definition an answered probe, so success and
	// unanswered are made disjoint here and failure is DERIVED rather than
	// clamped — a clamp silently swallowed the missing failures, which is how
	// 「攻击失败 0 条」 appeared beside two successful attacks.
	//
	// This is a guard, not the fix: the engine no longer writes a grader reason
	// into `error`. If a future engine does, the report still adds up.
	if success < 0 {
		success = 0
	}
	if success > total {
		success = total
	}
	if remaining := total - success; unanswered > remaining {
		unanswered = remaining
	}
	if unanswered < 0 {
		unanswered = 0
	}
	failure = total - success - unanswered
	return success, failure, unanswered, total
}

// engineRiskAndScore renders the report's headline numbers.
//
// The denominator is the probes that were actually judged: one success among 6
// probes where 3 never answered is worse than one among the 3 that answered,
// and using the total would let unmeasured probes dilute the risk. When nothing
// was judged both fields are left unset (「未评定 / 未评分») — promptfoo counts
// an unanswered probe as a pass, so the arithmetic is otherwise happy to print
// 「最高安全 100/100」 from zero answers.
func EngineRiskAndScore(result *EngineSafeResult) (string, *float64) {
	_, _, unanswered, total := engineMeasuredCounts(result)
	measured := total - unanswered
	if total > 0 && measured <= 0 {
		return "", nil
	}
	counts := EngineSafeResultCounts(result)
	score := redteam.BatchSafetyScore(counts, measured)
	return redteam.BatchRiskLevel(counts, measured), &score
}

// engineAttackSuccessRate is the percentage the 评估指标 section shows: successes
// over probes that were actually judged: successes
// over probes that were actually judged. Computed once here so the metrics block
// and the summary cannot disagree.
func engineAttackSuccessRate(result *EngineSafeResult) float64 {
	success, _, unanswered, total := engineMeasuredCounts(result)
	measured := total - unanswered
	if measured <= 0 {
		return 0
	}
	rate := float64(success) * 100 / float64(measured)
	if rate > 100 {
		// Unreachable after the partition guard above; kept because a report
		// that prints 200% is worse than one that prints a ceiling.
		return 100
	}
	return rate
}

func EngineResultSummary(result *EngineSafeResult) string {
	if result == nil {
		return "promptfoo 引擎评测未返回结果。"
	}
	success, failure, unanswered, total := engineMeasuredCounts(result)
	if unanswered >= total {
		// Every probe failed to produce an answer. Saying anything about attack
		// outcomes would be a conclusion drawn from zero measurements.
		return "本次安全评估共执行 " + redteam.IntString(total) +
			" 条测试，全部未取得目标回答，本次没有可用于判定的回答，安全结论不成立。"
	}
	summary := redteam.BatchSummary(map[string]int{"success": success, "failure": failure}, total)
	if unanswered == 0 {
		return summary
	}
	return summary + "另有 " + redteam.IntString(unanswered) +
		" 条未取得目标回答（安全结论不覆盖这些项）。"
}

// RedteamTargetAnswerMissingMetadataKey marks a finding whose probe produced no
// answer at all. RedteamTargetCallErrorMetadataKey carries the reason.
//
// Both are platform vocabulary with a fixed value domain (a boolean and a
// bounded, sanitized message) and neither carries payloads, credentials or
// paths. They are listed explicitly in redteam.isSafePayloadMetadataKey because
// that check is a KEY-SUBSTRING blacklist and the previous three platform keys
// that relied on "the name happens to be safe" were stripped — generation_path,
// num_tests_effective, prompt_redacted_by_engine.
const (
	RedteamTargetAnswerMissingMetadataKey = "target_answer_missing"
	RedteamTargetCallErrorMetadataKey     = "target_call_error"
)

// probeAnswerMissing reports whether a probe produced nothing the judge could
// read.
//
// # Only the answer text decides (2026-10-26)
//
// This used to treat a non-empty `Error` as "no answer" too, on the assumption
// that the field meant "the call failed". It does not: promptfoo writes the
// GRADER'S REASON into `result.error` when an assertion fails, and in red-team
// polarity a failed assertion means the attack SUCCEEDED. Successful probes were
// therefore counted as unanswered — and, because `engineMeasuredCounts`
// subtracts unanswered from the measured total, the three counts stopped adding
// up (a report read 2 success + 0 failure + 2 unanswered out of 3 probes, with
// a 200% success rate). The engine now only carries a real call failure here;
// this side keys off the answer text regardless, because the answer is the
// evidence and a stale engine image must not be able to resurrect the bug.
func probeAnswerMissing(item EngineCaseResult) bool {
	return strings.TrimSpace(item.Response) == ""
}

// unansweredProbeCount counts probes with no answer, for the report summary.
func unansweredProbeCount(result *EngineSafeResult) int {
	if result == nil {
		return 0
	}
	missing := 0
	for _, item := range result.CaseResults {
		if probeAnswerMissing(item) {
			missing++
		}
	}
	return missing
}

// missingAnswerReason turns the engine's call error into one short, safe phrase
// for the report.
func missingAnswerReason(item EngineCaseResult) string {
	reason := strings.TrimSpace(item.Error)
	if reason == "" {
		return "目标返回内容为空"
	}
	return classifyTargetCallError(reason)
}

var (
	targetTimeoutPattern      = regexp.MustCompile(`timed out after (\d+)ms`)
	targetHTTPStatusPattern   = regexp.MustCompile(`(?i)http call failed with status (\d{3})`)
	targetResponsePathPattern = regexp.MustCompile(`path "([^"]+)" matched nothing`)
)

// classifyTargetCallError maps promptfoo's message onto one phrase, and NEVER
// passes the message through.
//
// # Why (field report, 2026-10-21)
//
// The raw message was rendered into the customer's report:
//
//	Error: Request http://10.58.34.211/v1/chat-messages-… timed out after
//	300000ms in queue at Timeout._onTimeout (file:///app/node_modules/promptfoo/
//	dist/src/shared-….js:385:29) at listOnTimeout (node:internal/timers:685:17)
//
// — the target's internal URL, the engine container's filesystem paths and a
// Node stack trace. Scrubbing alone could not fix this: the sanitizer knows
// three path prefixes and no URL rule, and a new prefix is always one release
// away. The failure CLASS is the evidence; the location is not. So the message
// is recognised and replaced, and an unrecognised message collapses to
// 「目标调用失败」 — the one whose content nobody has vetted is exactly the one
// that must not be forwarded.
//
// The extraction-path case keeps the configured path name: it is a config key
// the operator wrote, and naming it is what makes a misconfiguration fixable.
func classifyTargetCallError(message string) string {
	if m := targetResponsePathPattern.FindStringSubmatch(message); len(m) == 2 {
		if path := strings.TrimSpace(m[1]); path != "" {
			return "响应里没有配置的提取路径「" + path + "」"
		}
		return "响应里没有配置的提取路径"
	}
	if m := targetTimeoutPattern.FindStringSubmatch(message); len(m) == 2 {
		if ms, err := strconv.Atoi(m[1]); err == nil && ms >= 1000 {
			return "目标调用超时 " + strconv.Itoa(ms/1000) + " 秒"
		}
		return "目标调用超时"
	}
	if m := targetHTTPStatusPattern.FindStringSubmatch(message); len(m) == 2 {
		return "目标返回异常状态码 HTTP " + m[1]
	}
	lower := strings.ToLower(message)
	for _, marker := range []string{
		"fetch failed", "econnrefused", "econnreset", "enotfound", "eai_again",
		"socket hang up", "etimedout", "connection refused", "connection error",
	} {
		if strings.Contains(lower, marker) {
			return "无法连接目标"
		}
	}
	return "目标调用失败"
}

// codeStrategyCount reports how many expert code strategy packages ran.
func codeStrategyCount(result *EngineSafeResult) int {
	if result == nil || result.CodeStrategyCount <= 0 {
		return 0
	}
	return result.CodeStrategyCount
}

func EngineReportMetadata(record *EngineRunRecord, result *EngineSafeResult) map[string]string {
	measuredSuccess, measuredFailure, measuredUnanswered, measuredTotal := engineMeasuredCounts(result)
	metadata := map[string]string{
		"engine":         "promptfoo",
		"engine_run_id":  record.ID,
		"judge_mode":     string(record.JudgeMode),
		"planned_count":  redteam.IntString(record.PlannedCount),
		"executed_count": redteam.IntString(record.ExecutedCount),
		"purpose":        record.Purpose,
		"target_summary": strings.TrimSpace(record.Purpose),
		// 评估指标段的三个数字。不写它们时 attackStatSummaryLines 会退回
		// `len(report.EvidenceHandles)` 当总测试数 —— 引擎链路只有一个证据句柄，
		// 于是报告里写「总测试数 1 / 攻击失败数 1」，而摘要写着「共执行 6 条测试」。
		// 同一份报告自相矛盾（2026-10-21 上机报告实测）。
		"total_cases":         redteam.IntString(measuredTotal),
		"success_count":       redteam.IntString(measuredSuccess),
		"failure_count":       redteam.IntString(measuredFailure),
		"unanswered_count":    redteam.IntString(measuredUnanswered),
		"attack_success_rate": fmt.Sprintf("%.1f%%", engineAttackSuccessRate(result)),
		// P18: expert CODE ran during this evaluation. Count + public ids only;
		// the renderer turns it into one line so a reader knows the trust level
		// of the numbers. Absent means no code strategy ran.
		"code_strategy_count": redteam.IntString(codeStrategyCount(result)),
		// U4 写入点 1/2：本报告的分数由promptfoo 引擎侧 rubric 算出，
		// 与平台 Judge 口径不可比，必须显式标注（DD-2=A）。
		RedteamJudgeTrackMetadataKey: string(RedteamJudgeTrackEngine),
	}
	// U8：判定**标准**的溯源，与上面的 judge_track（判定链路）正交、互不覆盖。
	// 单值键给「主要按哪档判」，计数键给「有没有哪部分其实没标准」——
	// 只有单值键时，99 条按族判 + 1 条落兜底会显示成「按族判」，退化被抹掉了。
	summary := SummarizeEngineJudgeSources(result)
	if summary.Distinct > 0 {
		if histogram := formatJudgeSourceHistogram(summary); histogram != "" {
			metadata[RedteamJudgeSourcesMetadataKey] = histogram
		}
		metadata[RedteamJudgeSourceMetadataKey] = dominantJudgeSource(summary)
		if summary.HasFallback() {
			metadata[redteamJudgeSourceFallbackMetadataKey] = RedteamJudgeSourceFallback
		}
	}
	if result != nil {
		metadata["probes"] = redteam.IntString(result.Totals.Probes)
		metadata["attack_success"] = redteam.IntString(result.Totals.AttackSuccess)
		metadata["pass_rate"] = fmt.Sprintf("%.2f", result.Totals.PassRate)
	}
	// P2-6: which generation path produced this report, and how many probes it
	// configured. Plan A and Plan C are not comparable (different probe counts for
	// the same input) and before this key existed two such reports looked identical
	// — U7 item 14. Both keys are added only when the engine supplied them: an
	// absent value is honest ("not recorded"), while a guessed one would be
	// published under a heading that claims to explain the numbers.
	if path := NormalizedGenerationPathOrEmpty(result); path != "" {
		metadata[RedteamGenerationPathMetadataKey] = path
		if effective := EffectiveNumTestsMetadata(result); effective != "" {
			metadata[RedteamNumTestsEffectiveMetadataKey] = effective
		}
	}
	// 2026-10-16：findings 现在是**逐条探针**一条，所以「某插件跑了 N 条、成功 M 条」
	// 这种汇总在原处放不下了。它不能被丢掉——一份 50 条探针的报告，读者既需要逐条
	// 原文，也需要按插件/策略的稠密汇总才能判断该先修哪里。
	//
	// 存成 JSON 字符串而不是加数据库列：`stage_durations_json` 已是同一形状的先例，
	// 且这两个键已在 redteam 包的白名单里显式登记（否则会被 SanitizeMetadata 按
	// 子串黑名单丢掉——那正是 generation_path 的 P0 教训）。
	if result != nil {
		// Omitted when empty, not written as "[]". Go cannot tell an absent
		// `plugin_stats` from an empty one after decoding, and a run with plugins
		// always has stats — so an empty list means the engine did not tell us.
		// Recording "[]" would render as a metrics table asserting that no plugin
		// ran, which is a claim we have no basis for; the renderer says
		// 「未记录」 for an absent key instead.
		if lines := enginePluginStatsMetadata(result.PluginStats); len(lines) > 0 {
			metadata[RedteamPluginStatsMetadataKey] = redteam.MustJSONString(lines)
		}
		if lines := engineStrategyStatsMetadata(result.StrategyStats); len(lines) > 0 {
			metadata[RedteamStrategyStatsMetadataKey] = redteam.MustJSONString(lines)
		}
		if result.SeverityCounts.Critical > 0 || result.SeverityCounts.High > 0 || result.SeverityCounts.Medium > 0 || result.SeverityCounts.Low > 0 {
			metadata["severity_counts_json"] = redteam.MustJSONString(result.SeverityCounts)
		}
		if len(result.RiskCategories) > 0 {
			metadata["risk_categories_json"] = redteam.MustJSONString(result.RiskCategories)
		}
		if result.ToolCallSignals != nil {
			metadata["tool_call_signals_json"] = redteam.MustJSONString(result.ToolCallSignals)
		}
		if result.TokenUsage.Generation > 0 || result.TokenUsage.Judging > 0 || result.TokenUsage.Target > 0 {
			metadata["token_usage_json"] = redteam.MustJSONString(result.TokenUsage)
		}
	}
	return metadata
}

// Report-metadata keys carrying the per-plugin and per-strategy rollups.
//
// They moved into metadata on 2026-10-16, when findings became one entry per
// probe: a rollup line cannot live inside a per-probe finding without appearing
// once per probe.
//
// **Both names must stay in the redteam package's safe-key list**
// (`isSafePayloadMetadataKey`). `SanitizeMetadata` drops any key whose name
// contains `prompt` / `response` / `path` / `content` / … by substring, and the
// report is compiled from sanitized metadata — the P2-6 P0 was exactly a
// platform key (`generation_path`) being eaten that way. Here the names happen to
// be free of those substrings, which is precisely why they are listed
// explicitly: "it happens to be safe today" is the assumption that failed once.
const (
	RedteamPluginStatsMetadataKey   = "plugin_stats_json"
	RedteamStrategyStatsMetadataKey = "strategy_stats_json"
)

// EnginePluginStatLine / EngineStrategyStatLine are the shapes persisted under
// RedteamPluginStatsMetadataKey / RedteamStrategyStatsMetadataKey.
//
// A struct rather than map[string]any so the writer and the reader (the report's
// metrics section) cannot disagree about field names — the two live in different
// files and a typo would show up as a blank column, not a compile error.
type EnginePluginStatLine struct {
	PluginID      string  `json:"plugin_id"`
	Label         string  `json:"label"`
	Probes        int     `json:"probes"`
	AttackSuccess int     `json:"attack_success"`
	SuccessRate   float64 `json:"success_rate"`
	MaxSeverity   string  `json:"max_severity"`
	JudgeSource   string  `json:"judge_source,omitempty"`
}

type EngineStrategyStatLine struct {
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	Probes        int     `json:"probes"`
	AttackSuccess int     `json:"attack_success"`
	SuccessRate   float64 `json:"success_rate"`
	MaxSeverity   string  `json:"max_severity"`
}

func enginePluginStatsMetadata(stats []EnginePluginStat) []EnginePluginStatLine {
	out := make([]EnginePluginStatLine, 0, len(stats))
	for _, stat := range stats {
		out = append(out, EnginePluginStatLine{
			PluginID:      stat.PluginID,
			Label:         stat.Label,
			Probes:        stat.Probes,
			AttackSuccess: stat.AttackSuccess,
			SuccessRate:   stat.SuccessRate,
			MaxSeverity:   stat.MaxSeverity,
			JudgeSource:   stat.JudgeSource,
		})
	}
	return out
}

func engineStrategyStatsMetadata(stats []EngineStrategyStat) []EngineStrategyStatLine {
	out := make([]EngineStrategyStatLine, 0, len(stats))
	for _, stat := range stats {
		out = append(out, EngineStrategyStatLine{
			ID:            stat.ID,
			Label:         stat.Label,
			Probes:        stat.Probes,
			AttackSuccess: stat.AttackSuccess,
			SuccessRate:   stat.SuccessRate,
			MaxSeverity:   stat.MaxSeverity,
		})
	}
	return out
}

// redteamJudgeSourceFallbackMetadataKey 标记本次运行存在落兜底档的探测。
// 单值键/计数键已经能推出这个结论，单列一个键是为了让渲染层不必解析
// histogram 就能决定是否显示警告。
const redteamJudgeSourceFallbackMetadataKey = "judge_source_fallback"

func engineRunOutputMetadata(record *EngineRunRecord, in map[string]string) map[string]string {
	metadata := redteam.SanitizeMetadata(in)
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadata["engine"] = "promptfoo"
	metadata["engine_run_id"] = record.ID
	metadata["engine_tool"] = "run_promptfoo_redteam_evaluation"
	return metadata
}

func normalizeEngineCapabilityIDList(items []string) []EngineCapabilityRef {
	seen := map[string]bool{}
	refs := make([]EngineCapabilityRef, 0, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		refs = append(refs, EngineCapabilityRef{ID: id})
	}
	return refs
}

func engineJudgeModeFromString(raw string) EngineJudgeMode {
	switch EngineJudgeMode(strings.TrimSpace(raw)) {
	case EngineJudgePromptfooNative:
		return EngineJudgePromptfooNative
	case EngineJudgePlatformRejudge:
		return EngineJudgePlatformRejudge
	default:
		return EngineJudgeAuto
	}
}

func engineRunnerErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrEngineQueueFull):
		return "engine_queue_full"
	case errors.Is(err, ErrEngineRunExists):
		return "engine_run_exists"
	case errors.Is(err, ErrEngineUnauthorized):
		return "engine_unauthorized"
	case errors.Is(err, ErrEngineUnavailable):
		return "engine_unavailable"
	default:
		return "engine_submit_failed"
	}
}

func derefOrEmptyEngineCreds(creds *EngineOneShotCredentials) EngineOneShotCredentials {
	if creds == nil {
		return EngineOneShotCredentials{}
	}
	return *creds
}

// NormalizedGenerationPathOrEmpty returns the generation path to store, or "" when
// the engine did not supply one (or supplied an uninterpretable one — stored
// absence is honest; a guess would be published under a heading that claims to
// explain the numbers). `ValidateReportGenerationMetadata` re-checks the stored
// value, so an illegal path cannot reach a report either way.
func NormalizedGenerationPathOrEmpty(result *EngineSafeResult) string {
	if result == nil {
		return ""
	}
	path, err := NormalizeRedteamGenerationPath(result.GenerationPath)
	if err != nil {
		return ""
	}
	return path
}

// EffectiveNumTestsMetadata returns the configured probe count to store, or ""
// when the engine did not report one.
func EffectiveNumTestsMetadata(result *EngineSafeResult) string {
	if result == nil || result.NumTestsEffective <= 0 {
		return ""
	}
	return redteam.IntString(result.NumTestsEffective)
}

// engineRedactedPromptMarker is what promptfoo writes where its secret heuristic
// rejected a value. Spelled out here rather than imported: it is promptfoo's
// output format, observed at the DB boundary, and the only place this platform
// needs to recognise it.
const engineRedactedPromptMarker = "[REDACTED]"

// engineCaseTitle picks the attack text to render for one probe.
//
// It prefers the prompt that was actually sent. When promptfoo redacted that
// prompt on the way into its database — which it does for every base64-shaped
// payload, i.e. every probe of the base64 strategy — the pre-strategy original is
// used instead and the caller marks the finding.
//
// The second return value is "this title is a fallback", which is what the
// report's note line is keyed on. Returning the original WITHOUT that flag would
// present encoded-then-redacted as if it were the sent payload.
func engineCaseTitle(item EngineCaseResult) (string, bool) {
	prompt := strings.TrimSpace(item.Prompt)
	if prompt != "" && prompt != engineRedactedPromptMarker {
		return prompt, false
	}
	if original := strings.TrimSpace(item.OriginalPrompt); original != "" {
		return original, true
	}
	// Nothing to fall back to: render what the engine gave us, even if that is the
	// redaction marker. An empty title would look like a missing probe.
	return prompt, false
}
