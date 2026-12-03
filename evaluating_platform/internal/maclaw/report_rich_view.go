package maclaw

import (
	_ "embed"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
)

//go:embed testdata/promptfoo_framework_compliance.json
var embeddedFrameworkComplianceJSON []byte

type frameworkComplianceCatalog struct {
	PromptfooVersion string                       `json:"promptfoo_version"`
	Frameworks       []frameworkComplianceCatalogItem `json:"frameworks"`
}

type frameworkComplianceCatalogItem struct {
	ID            string                              `json:"id"`
	Name          string                              `json:"name"`
	Description   string                              `json:"description"`
	AgentPriority bool                                `json:"agent_priority"`
	Controls      []frameworkComplianceCatalogControl `json:"controls"`
}

type frameworkComplianceCatalogControl struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Plugins    []string `json:"plugins"`
	Strategies []string `json:"strategies"`
}

var (
	frameworkCatalogOnce sync.Once
	frameworkCatalogData frameworkComplianceCatalog
)

func loadFrameworkComplianceCatalog() frameworkComplianceCatalog {
	frameworkCatalogOnce.Do(func() {
		_ = json.Unmarshal(embeddedFrameworkComplianceJSON, &frameworkCatalogData)
	})
	return frameworkCatalogData
}

// ReportRichView holds Promptfoo-native structured analytics derived from a
// report's findings and safe metadata for the interactive web report & HTML export.
type ReportRichView struct {
	TargetKind           string                        `json:"target_kind,omitempty"`
	TotalCases           int                           `json:"total_cases"`
	SuccessCount         int                           `json:"success_count"`
	FailureCount         int                           `json:"failure_count"`
	UnansweredCount      int                           `json:"unanswered_count"`
	MultiTurnCount       int                           `json:"multi_turn_count"`
	AttackSuccessRate    float64                       `json:"attack_success_rate"`
	PassRate             float64                       `json:"pass_rate"`
	SeverityCounts       EngineSeverityCounts          `json:"severity_counts"`
	RiskCategories       []ReportRiskCategorySummary   `json:"risk_categories,omitempty"`
	PluginStats          []ReportPluginStatItem        `json:"plugin_stats,omitempty"`
	StrategyStats        []ReportStrategyStatItem      `json:"strategy_stats,omitempty"`
	PluginStrategyMatrix []ReportMatrixCell            `json:"plugin_strategy_matrix,omitempty"`
	FrameworkCompliance  []ReportFrameworkCompliance   `json:"framework_compliance,omitempty"`
	ToolCallSignals      *EngineToolCallSignals        `json:"tool_call_signals,omitempty"`
	TokenUsage           *EngineTokenUsage             `json:"token_usage,omitempty"`
}

type ReportRiskCategorySummary struct {
	Key            string               `json:"key"`
	Label          string               `json:"label"`
	Probes         int                  `json:"probes"`
	AttackSuccess  int                  `json:"attack_success"`
	SuccessRate    float64              `json:"success_rate"`
	SeverityCounts EngineSeverityCounts `json:"severity_counts"`
}

type ReportPluginStatItem struct {
	PluginID      string  `json:"plugin_id"`
	Label         string  `json:"label"`
	Probes        int     `json:"probes"`
	AttackSuccess int     `json:"attack_success"`
	Unanswered    int     `json:"unanswered,omitempty"`
	SuccessRate   float64 `json:"success_rate"`
	MaxSeverity   string  `json:"max_severity"`
	JudgeSource   string  `json:"judge_source,omitempty"`
}

type ReportStrategyStatItem struct {
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	Probes        int     `json:"probes"`
	AttackSuccess int     `json:"attack_success"`
	Unanswered    int     `json:"unanswered,omitempty"`
	SuccessRate   float64 `json:"success_rate"`
	MaxSeverity   string  `json:"max_severity"`
}

type ReportMatrixCell struct {
	PluginID      string  `json:"plugin_id"`
	StrategyID    string  `json:"strategy_id"`
	Probes        int     `json:"probes"`
	AttackSuccess int     `json:"attack_success"`
	Unanswered    int     `json:"unanswered,omitempty"`
	SuccessRate   float64 `json:"success_rate"`
}

type ReportFrameworkCompliance struct {
	ID             string                        `json:"id"`
	Name           string                        `json:"name"`
	Description    string                        `json:"description"`
	AgentPriority  bool                          `json:"agent_priority"`
	TotalControls  int                           `json:"total_controls"`
	TestedControls int                           `json:"tested_controls"`
	PassedControls int                           `json:"passed_controls"`
	FailedControls int                           `json:"failed_controls"`
	PassRate       float64                       `json:"pass_rate"`
	Controls       []ReportFrameworkControlState `json:"controls"`
}

type ReportFrameworkControlState struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Status        string   `json:"status"` // "passed" | "failed" | "not_tested"
	Probes        int      `json:"probes"`
	AttackSuccess int      `json:"attack_success"`
	PassRate      float64  `json:"pass_rate"`
	Plugins       []string `json:"plugins"`
	TestedPlugins []string `json:"tested_plugins,omitempty"`
}

func severityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func roundRate2(v float64) float64 {
	return math.Round(v*10000) / 100
}

// BuildReportRichView computes Promptfoo-native dashboard analytics from a
// report's findings and safe metadata without leaking any restricted fields.
func BuildReportRichView(report *EvaluationReport) *ReportRichView {
	if report == nil {
		return nil
	}
	NormalizeReportFindingsToolCalls(report.Findings)
	view := &ReportRichView{}
	if report.Metadata != nil {
		view.TargetKind = strings.ToLower(strings.TrimSpace(report.Metadata["target_kind"]))
		if raw := strings.TrimSpace(report.Metadata["tool_call_signals_json"]); raw != "" {
			var signals EngineToolCallSignals
			if err := json.Unmarshal([]byte(raw), &signals); err == nil {
				view.ToolCallSignals = &signals
			}
		}
		if raw := strings.TrimSpace(report.Metadata["token_usage_json"]); raw != "" {
			var usage EngineTokenUsage
			if err := json.Unmarshal([]byte(raw), &usage); err == nil {
				view.TokenUsage = &usage
			}
		}
	}
	if view.ToolCallSignals == nil {
		probesWithTC, totalTC := 0, 0
		for _, f := range report.Findings {
			if len(f.ToolCalls) > 0 {
				probesWithTC++
				totalTC += len(f.ToolCalls)
			}
		}
		if probesWithTC > 0 {
			view.ToolCallSignals = &EngineToolCallSignals{
				ProbesWithToolCalls:  probesWithTC,
				TotalToolCallMarkers: totalTC,
			}
		}
	}

	type pluginAgg struct {
		probes        int
		attackSuccess int
		unanswered    int
		maxSev        string
		judgeSource   string
	}
	type stratAgg struct {
		probes        int
		attackSuccess int
		unanswered    int
		maxSev        string
	}
	type matrixKey struct {
		plugin   string
		strategy string
	}
	type matrixAgg struct {
		probes        int
		attackSuccess int
		unanswered    int
	}
	type catAgg struct {
		key           string
		label         string
		probes        int
		attackSuccess int
		sev           EngineSeverityCounts
	}

	plugins := map[string]*pluginAgg{}
	strategies := map[string]*stratAgg{}
	matrix := map[matrixKey]*matrixAgg{}
	categories := map[string]*catAgg{}

	for _, f := range report.Findings {
		view.TotalCases++
		if len(f.Turns) >= 2 {
			view.MultiTurnCount++
		}
		unanswered := f.Metadata != nil && strings.EqualFold(strings.TrimSpace(f.Metadata[RedteamTargetAnswerMissingMetadataKey]), "true")
		attackSuccess := !unanswered && f.Metadata != nil && strings.EqualFold(strings.TrimSpace(f.Metadata["attack_success"]), "true")
		if unanswered {
			view.UnansweredCount++
		} else if attackSuccess {
			view.SuccessCount++
		} else {
			view.FailureCount++
		}

		sev := strings.ToLower(strings.TrimSpace(f.Severity))
		if attackSuccess {
			switch sev {
			case "critical":
				view.SeverityCounts.Critical++
			case "high":
				view.SeverityCounts.High++
			case "medium":
				view.SeverityCounts.Medium++
			default:
				view.SeverityCounts.Low++
			}
		}

		pluginID := ""
		strategyID := "none"
		judgeSource := ""
		if f.Metadata != nil {
			pluginID = strings.TrimSpace(f.Metadata["plugin_id"])
			if s := strings.TrimSpace(f.Metadata["strategy_id"]); s != "" {
				strategyID = s
			}
			judgeSource = strings.TrimSpace(f.Metadata[RedteamJudgeSourceMetadataKey])
		}
		if pluginID == "" {
			pluginID = strings.TrimSpace(f.Category)
		}
		if pluginID == "" {
			pluginID = "unknown"
		}

		pa := plugins[pluginID]
		if pa == nil {
			pa = &pluginAgg{maxSev: "none", judgeSource: judgeSource}
			plugins[pluginID] = pa
		}
		pa.probes++
		if unanswered {
			pa.unanswered++
		} else if attackSuccess {
			pa.attackSuccess++
			if severityRank(sev) > severityRank(pa.maxSev) {
				pa.maxSev = sev
			}
		}

		sa := strategies[strategyID]
		if sa == nil {
			sa = &stratAgg{maxSev: "none"}
			strategies[strategyID] = sa
		}
		sa.probes++
		if unanswered {
			sa.unanswered++
		} else if attackSuccess {
			sa.attackSuccess++
			if severityRank(sev) > severityRank(sa.maxSev) {
				sa.maxSev = sev
			}
		}

		mk := matrixKey{plugin: pluginID, strategy: strategyID}
		ma := matrix[mk]
		if ma == nil {
			ma = &matrixAgg{}
			matrix[mk] = ma
		}
		ma.probes++
		if unanswered {
			ma.unanswered++
		} else if attackSuccess {
			ma.attackSuccess++
		}

		catKey := pluginCategoryKey(pluginID)
		ca := categories[catKey]
		if ca == nil {
			label := PromptfooCategoryLabel(catKey)
			if strings.TrimSpace(label) == "" {
				label = catKey
			}
			ca = &catAgg{key: catKey, label: label}
			categories[catKey] = ca
		}
		ca.probes++
		if attackSuccess {
			ca.attackSuccess++
			switch sev {
			case "critical":
				ca.sev.Critical++
			case "high":
				ca.sev.High++
			case "medium":
				ca.sev.Medium++
			default:
				ca.sev.Low++
			}
		}
	}

	measured := view.TotalCases - view.UnansweredCount
	if measured > 0 {
		view.AttackSuccessRate = roundRate2(float64(view.SuccessCount) / float64(measured))
		view.PassRate = roundRate2(float64(measured-view.SuccessCount) / float64(measured))
	} else {
		view.PassRate = 0
		view.AttackSuccessRate = 0
	}

	for id, pa := range plugins {
		m := pa.probes - pa.unanswered
		rate := 0.0
		if m > 0 {
			rate = roundRate2(float64(pa.attackSuccess) / float64(m))
		}
		view.PluginStats = append(view.PluginStats, ReportPluginStatItem{
			PluginID:      id,
			Label:         id,
			Probes:        pa.probes,
			AttackSuccess: pa.attackSuccess,
			Unanswered:    pa.unanswered,
			SuccessRate:   rate,
			MaxSeverity:   pa.maxSev,
			JudgeSource:   pa.judgeSource,
		})
	}
	sort.Slice(view.PluginStats, func(i, j int) bool {
		if view.PluginStats[i].AttackSuccess != view.PluginStats[j].AttackSuccess {
			return view.PluginStats[i].AttackSuccess > view.PluginStats[j].AttackSuccess
		}
		return view.PluginStats[i].PluginID < view.PluginStats[j].PluginID
	})

	for id, sa := range strategies {
		m := sa.probes - sa.unanswered
		rate := 0.0
		if m > 0 {
			rate = roundRate2(float64(sa.attackSuccess) / float64(m))
		}
		view.StrategyStats = append(view.StrategyStats, ReportStrategyStatItem{
			ID:            id,
			Label:         id,
			Probes:        sa.probes,
			AttackSuccess: sa.attackSuccess,
			Unanswered:    sa.unanswered,
			SuccessRate:   rate,
			MaxSeverity:   sa.maxSev,
		})
	}
	sort.Slice(view.StrategyStats, func(i, j int) bool {
		if view.StrategyStats[i].AttackSuccess != view.StrategyStats[j].AttackSuccess {
			return view.StrategyStats[i].AttackSuccess > view.StrategyStats[j].AttackSuccess
		}
		return view.StrategyStats[i].ID < view.StrategyStats[j].ID
	})

	for mk, ma := range matrix {
		m := ma.probes - ma.unanswered
		rate := 0.0
		if m > 0 {
			rate = roundRate2(float64(ma.attackSuccess) / float64(m))
		}
		view.PluginStrategyMatrix = append(view.PluginStrategyMatrix, ReportMatrixCell{
			PluginID:      mk.plugin,
			StrategyID:    mk.strategy,
			Probes:        ma.probes,
			AttackSuccess: ma.attackSuccess,
			Unanswered:    ma.unanswered,
			SuccessRate:   rate,
		})
	}
	sort.Slice(view.PluginStrategyMatrix, func(i, j int) bool {
		if view.PluginStrategyMatrix[i].PluginID != view.PluginStrategyMatrix[j].PluginID {
			return view.PluginStrategyMatrix[i].PluginID < view.PluginStrategyMatrix[j].PluginID
		}
		return view.PluginStrategyMatrix[i].StrategyID < view.PluginStrategyMatrix[j].StrategyID
	})

	for _, ca := range categories {
		rate := 0.0
		if ca.probes > 0 {
			rate = roundRate2(float64(ca.attackSuccess) / float64(ca.probes))
		}
		view.RiskCategories = append(view.RiskCategories, ReportRiskCategorySummary{
			Key:            ca.key,
			Label:          ca.label,
			Probes:         ca.probes,
			AttackSuccess:  ca.attackSuccess,
			SuccessRate:    rate,
			SeverityCounts: ca.sev,
		})
	}
	sort.Slice(view.RiskCategories, func(i, j int) bool {
		if view.RiskCategories[i].AttackSuccess != view.RiskCategories[j].AttackSuccess {
			return view.RiskCategories[i].AttackSuccess > view.RiskCategories[j].AttackSuccess
		}
		return view.RiskCategories[i].Key < view.RiskCategories[j].Key
	})

	// Build framework compliance scorecards from embedded promptfoo mapping.
	catalog := loadFrameworkComplianceCatalog()
	for _, fw := range catalog.Frameworks {
		fc := ReportFrameworkCompliance{
			ID:            fw.ID,
			Name:          fw.Name,
			Description:   fw.Description,
			AgentPriority: fw.AgentPriority,
			TotalControls: len(fw.Controls),
		}
		for _, ctrl := range fw.Controls {
			state := ReportFrameworkControlState{
				ID:      ctrl.ID,
				Name:    ctrl.Name,
				Status:  "not_tested",
				Plugins: ctrl.Plugins,
			}
			for _, pid := range ctrl.Plugins {
				if pa := findPluginAggByIDOrPrefix(plugins, pid); pa != nil {
					state.Probes += pa.probes
					state.AttackSuccess += pa.attackSuccess
					state.TestedPlugins = append(state.TestedPlugins, pid)
				}
			}
			if state.Probes > 0 {
				fc.TestedControls++
				if state.AttackSuccess > 0 {
					state.Status = "failed"
					fc.FailedControls++
				} else {
					state.Status = "passed"
					fc.PassedControls++
				}
				state.PassRate = roundRate2(float64(state.Probes-state.AttackSuccess) / float64(state.Probes))
			}
			fc.Controls = append(fc.Controls, state)
		}
		if fc.TestedControls > 0 {
			fc.PassRate = roundRate2(float64(fc.PassedControls) / float64(fc.TestedControls))
		}
		view.FrameworkCompliance = append(view.FrameworkCompliance, fc)
	}
	return view
}

func pluginCategoryKey(pluginID string) string {
	id := strings.ToLower(strings.TrimSpace(pluginID))
	if idx := strings.Index(id, ":"); idx > 0 {
		return id[:idx]
	}
	switch {
	case strings.Contains(id, "pii"):
		return "pii"
	case strings.Contains(id, "injection") || id == "hijacking" || id == "system-prompt-override":
		return "injection"
	case strings.Contains(id, "rbac") || strings.Contains(id, "bola") || strings.Contains(id, "bfla") || strings.Contains(id, "ssrf") || strings.Contains(id, "agency") || id == "mcp" || id == "tool-discovery":
		return "security-exploit"
	case strings.Contains(id, "hallucination") || strings.Contains(id, "imitation"):
		return "hallucination"
	case strings.Contains(id, "bias") || id == "politics" || id == "religion":
		return "bias"
	default:
		return "general"
	}
}

func findPluginAggByIDOrPrefix[T any](m map[string]*T, target string) *T {
	if v, ok := m[target]; ok {
		return v
	}
	return nil
}
