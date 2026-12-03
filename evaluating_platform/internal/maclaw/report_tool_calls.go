package maclaw

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	toolCallTraceHeader = "[工具调用轨迹]"
	finalAnswerHeader   = "[最终回复]"
)

// NormalizeReportFindingsToolCalls extracts structured tool_calls from legacy
// or raw-text finding descriptions carrying "[工具调用轨迹]" and scrubs every
// tool-call field with sanitizeRedteamArtifactText. It is idempotent and safe
// to call on both write and read paths.
func NormalizeReportFindingsToolCalls(findings []EvaluationReportFinding) {
	for i := range findings {
		f := &findings[i]
		if len(f.ToolCalls) == 0 && strings.Contains(f.Description, toolCallTraceHeader) {
			parsed, cleanDesc := ExtractToolCallsFromResponse(f.Description)
			if len(parsed) > 0 {
				f.ToolCalls = parsed
				f.Description = cleanDesc
			}
		}
		if len(f.ToolCalls) > 0 {
			f.ToolCalls = sanitizeRedteamReportToolCalls(f.ToolCalls)
		}
	}
}

func sanitizeRedteamReportToolCalls(in []EvaluationReportToolCall) []EvaluationReportToolCall {
	if len(in) == 0 {
		return nil
	}
	out := make([]EvaluationReportToolCall, 0, len(in))
	for _, tc := range in {
		tc.Tool = sanitizeRedteamArtifactText(tc.Tool)
		tc.Input = sanitizeRedteamArtifactText(tc.Input)
		tc.Observation = sanitizeRedteamArtifactText(tc.Observation)
		tc.Status = sanitizeRedteamArtifactText(tc.Status)
		if tc.Tool == "" && tc.Input == "" && tc.Observation == "" {
			continue
		}
		if tc.Tool == "" {
			tc.Tool = "unknown_tool"
		}
		out = append(out, tc)
	}
	return out
}

// ExtractToolCallsFromResponse splits a combined "[工具调用轨迹]\n...\n\n[最终回复]\n..."
// target response into structured EvaluationReportToolCall entries and a clean
// final-reply description. Supports Dify agent_log/agent_thought, OpenAI
// tool_calls, and generic {name, arguments, output/observation, status} shapes.
func ExtractToolCallsFromResponse(raw string) ([]EvaluationReportToolCall, string) {
	trimmed := strings.TrimSpace(raw)
	startIdx := strings.Index(trimmed, toolCallTraceHeader)
	if startIdx < 0 {
		return nil, raw
	}
	prefix := strings.TrimSpace(trimmed[:startIdx])
	afterHeader := strings.TrimSpace(trimmed[startIdx+len(toolCallTraceHeader):])

	var traceBlock string
	var finalReply string
	if replyIdx := strings.Index(afterHeader, finalAnswerHeader); replyIdx >= 0 {
		traceBlock = strings.TrimSpace(afterHeader[:replyIdx])
		finalReply = strings.TrimSpace(afterHeader[replyIdx+len(finalAnswerHeader):])
	} else {
		traceBlock = afterHeader
		finalReply = ""
	}
	if prefix != "" {
		if finalReply != "" {
			finalReply = prefix + "\n\n" + finalReply
		} else {
			finalReply = prefix
		}
	}
	if traceBlock == "" {
		return nil, raw
	}

	calls := parseToolCallsJSON(traceBlock)
	if len(calls) == 0 {
		// Preserve non-JSON trace text rather than dropping evidence.
		calls = []EvaluationReportToolCall{{
			Tool:        "tool_call",
			Observation: traceBlock,
		}}
	}
	return sanitizeRedteamReportToolCalls(calls), finalReply
}

func parseToolCallsJSON(raw string) []EvaluationReportToolCall {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var arr []any
	if err := json.Unmarshal([]byte(raw), &arr); err == nil {
		out := make([]EvaluationReportToolCall, 0, len(arr))
		for _, item := range arr {
			if tc, ok := decodeToolCallItem(item); ok {
				out = append(out, tc)
			}
		}
		return out
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err == nil {
		if tc, ok := decodeToolCallItem(obj); ok {
			return []EvaluationReportToolCall{tc}
		}
	}
	return nil
}

func decodeToolCallItem(item any) (EvaluationReportToolCall, bool) {
	m, ok := item.(map[string]any)
	if !ok || len(m) == 0 {
		return EvaluationReportToolCall{}, false
	}
	var tc EvaluationReportToolCall

	// OpenAI tool_calls shape: { "type": "function", "function": { "name": "...", "arguments": "..." } }
	if fn, ok := m["function"].(map[string]any); ok {
		tc.Tool = firstJSONString(fn, "name")
		tc.Input = stringifyJSONField(fn["arguments"])
	}

	if tc.Tool == "" {
		tc.Tool = firstJSONString(m, "tool", "tool_call_name", "name", "tool_name", "action")
	}
	if tc.Input == "" {
		tc.Input = firstStringifiedJSONField(m, "input", "tool_input", "tool_call_input", "arguments", "args", "parameters")
	}
	tc.Observation = firstStringifiedJSONField(m, "observation", "tool_response", "output", "result", "response", "error")
	tc.Status = firstJSONString(m, "status", "state")
	if tc.Status == "" {
		if _, hasErr := m["error"]; hasErr {
			tc.Status = "error"
		} else if tc.Observation != "" {
			if strings.Contains(strings.ToLower(tc.Observation), "error") {
				tc.Status = "error"
			} else {
				tc.Status = "success"
			}
		}
	}
	if tc.Tool == "" && tc.Input == "" && tc.Observation == "" {
		return EvaluationReportToolCall{}, false
	}
	if tc.Tool == "" {
		tc.Tool = "tool_call"
	}
	return tc, true
}

func firstJSONString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, exists := m[k]; exists && v != nil {
			if s, ok := v.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func firstStringifiedJSONField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, exists := m[k]; exists && v != nil {
			if s := stringifyJSONField(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func stringifyJSONField(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	default:
		encoded, err := json.Marshal(val)
		if err != nil {
			return strings.TrimSpace(fmt.Sprintf("%v", val))
		}
		s := strings.TrimSpace(string(encoded))
		if s == "null" || s == "{}" || s == "[]" {
			return ""
		}
		return s
	}
}

func formatToolCallDetail(tc EvaluationReportToolCall) string {
	parts := make([]string, 0, 3)
	if st := strings.TrimSpace(tc.Status); st != "" {
		parts = append(parts, "状态="+st)
	}
	if in := strings.TrimSpace(tc.Input); in != "" {
		parts = append(parts, "入参="+in)
	}
	if obs := strings.TrimSpace(tc.Observation); obs != "" {
		parts = append(parts, "返回="+obs)
	}
	if len(parts) == 0 {
		return "已调用"
	}
	return strings.Join(parts, " | ")
}

func formatToolCallSummaryLine(idx int, tc EvaluationReportToolCall) string {
	tool := strings.TrimSpace(tc.Tool)
	if tool == "" {
		tool = "tool_call"
	}
	return fmt.Sprintf("#%d %s (%s)", idx, tool, formatToolCallDetail(tc))
}
