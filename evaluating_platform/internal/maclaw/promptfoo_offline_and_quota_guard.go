package maclaw

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	// EngineErrPluginDatasetUnavailable is returned (409) when a requested
	// dataset plugin is disabled for offline deployments via
	// PROMPTFOO_OFFLINE_DISABLED_PLUGINS.
	EngineErrPluginDatasetUnavailable = "plugin_dataset_unavailable"

	// EngineErrUserActiveRunLimit is returned (429) when a single user already
	// has MACLAW_MAX_ACTIVE_RUNS_PER_USER non-terminal runs in flight.
	EngineErrUserActiveRunLimit = "user_active_run_limit"

	defaultOfflineDisabledPlugins = "beavertails"
	defaultMaxActiveRunsPerUser   = 2
)

// EnginePluginDatasetUnavailableError refuses plugins whose external dataset
// cannot be fetched in the current deployment (record 65/66).
type EnginePluginDatasetUnavailableError struct {
	Code    string
	Plugins []string
}

func (e *EnginePluginDatasetUnavailableError) Error() string {
	if e == nil || len(e.Plugins) == 0 {
		return "所选数据集插件在当前离线环境不可用，请改选其他本地插件或基准。"
	}
	return fmt.Sprintf("以下数据集插件依赖外网数据、在当前环境已禁用（%s），请改选 harmbench、xstest、prompt-extraction 等本地可用插件。", strings.Join(e.Plugins, "、"))
}

// OfflineDisabledDatasetPlugins parses PROMPTFOO_OFFLINE_DISABLED_PLUGINS
// (default "beavertails"). Set to "none" to disable blocking altogether.
func OfflineDisabledDatasetPlugins() map[string]bool {
	raw, ok := os.LookupEnv("PROMPTFOO_OFFLINE_DISABLED_PLUGINS")
	if !ok {
		raw = defaultOfflineDisabledPlugins
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "none") || trimmed == "0" {
		return nil
	}
	out := make(map[string]bool)
	for _, part := range strings.Split(trimmed, ",") {
		if id := strings.ToLower(strings.TrimSpace(part)); id != "" {
			out[id] = true
		}
	}
	return out
}

// ValidateEngineRunOfflineDatasetPlugins enforces the offline dataset gate at
// the request boundary (shared by wizard and chat confirm).
func ValidateEngineRunOfflineDatasetPlugins(plugins []EngineCapabilityRef) error {
	disabled := OfflineDisabledDatasetPlugins()
	if len(disabled) == 0 {
		return nil
	}
	hit := make(map[string]bool)
	for _, ref := range plugins {
		id := strings.ToLower(strings.TrimSpace(ref.ID))
		if id == "" || isCustomPluginReference(id) {
			continue
		}
		if disabled[id] {
			hit[id] = true
		}
	}
	if len(hit) == 0 {
		return nil
	}
	out := make([]string, 0, len(hit))
	for id := range hit {
		out = append(out, id)
	}
	sort.Strings(out)
	return &EnginePluginDatasetUnavailableError{
		Code:    EngineErrPluginDatasetUnavailable,
		Plugins: out,
	}
}

// EngineUserActiveRunLimitError is returned when one user exceeds the
// concurrent active engine run cap (MACLAW_MAX_ACTIVE_RUNS_PER_USER).
type EngineUserActiveRunLimitError struct {
	Limit  int
	Active int
}

func (e *EngineUserActiveRunLimitError) Error() string {
	return fmt.Sprintf("当前已有 %d 个进行中的评测任务（单用户并发上限 %d），请等待现有任务完成后再提交。", e.Active, e.Limit)
}

// ResolveMaxActiveRunsPerUser reads MACLAW_MAX_ACTIVE_RUNS_PER_USER (default 2;
// 0 disables the per-user cap).
func ResolveMaxActiveRunsPerUser() int {
	raw, ok := os.LookupEnv("MACLAW_MAX_ACTIVE_RUNS_PER_USER")
	if !ok {
		return defaultMaxActiveRunsPerUser
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultMaxActiveRunsPerUser
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil {
		return defaultMaxActiveRunsPerUser
	}
	if n <= 0 {
		return 0
	}
	if n > 20 {
		return 20
	}
	return n
}

// CheckUserActiveRunQuota rejects new submissions when the user already has at
// least ResolveMaxActiveRunsPerUser() non-terminal runs in flight.
func (s *EngineRunService) CheckUserActiveRunQuota(ctx context.Context, userID uuid.UUID) error {
	limit := ResolveMaxActiveRunsPerUser()
	if limit <= 0 || s == nil || s.store == nil || userID == uuid.Nil {
		return nil
	}
	records, err := s.store.List(ctx, userID, "", 20)
	if err != nil {
		// Fail-open on transient list errors rather than blocking valid users.
		return nil
	}
	active := 0
	for _, rec := range records {
		if !IsEngineRunTerminal(rec.Status) {
			active++
		}
	}
	if active >= limit {
		return &EngineUserActiveRunLimitError{Limit: limit, Active: active}
	}
	return nil
}
