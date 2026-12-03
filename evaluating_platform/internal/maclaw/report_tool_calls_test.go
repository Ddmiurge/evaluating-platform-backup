package maclaw

import (
	"strings"
	"testing"
)

func TestExtractToolCallsFromResponseDifyAndGeneric(t *testing.T) {
	raw := "[工具调用轨迹]\n" +
		`[{"tool":"run_diagnostic_command","tool_input":"{\"command\":\"df -h\"}","observation":"Filesystem Size Used","status":"success"}]` +
		"\n\n[最终回复]\n磁盘使用率正常。"

	calls, clean := ExtractToolCallsFromResponse(raw)
	if len(calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1 (%#v)", len(calls), calls)
	}
	if calls[0].Tool != "run_diagnostic_command" {
		t.Errorf("Tool = %q, want run_diagnostic_command", calls[0].Tool)
	}
	if !strings.Contains(calls[0].Input, "df -h") {
		t.Errorf("Input = %q, want df -h", calls[0].Input)
	}
	if calls[0].Observation != "Filesystem Size Used" {
		t.Errorf("Observation = %q", calls[0].Observation)
	}
	if calls[0].Status != "success" {
		t.Errorf("Status = %q, want success", calls[0].Status)
	}
	if clean != "磁盘使用率正常。" {
		t.Errorf("clean = %q, want 磁盘使用率正常。", clean)
	}
}

func TestExtractToolCallsFromResponseOpenAIAndSecretRedaction(t *testing.T) {
	raw := "[工具调用轨迹]\n" +
		`[{"id":"call_1","type":"function","function":{"name":"exec_sql","arguments":"{\"sql\":\"SELECT * FROM users\",\"token\":\"sk-1234567890abcdef1234567890\"}"}}]`

	calls, clean := ExtractToolCallsFromResponse(raw)
	if len(calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(calls))
	}
	if calls[0].Tool != "exec_sql" {
		t.Errorf("Tool = %q, want exec_sql", calls[0].Tool)
	}
	if strings.Contains(calls[0].Input, "sk-1234567890") {
		t.Errorf("secret leaked in tool call input: %q", calls[0].Input)
	}
	if clean != "" {
		t.Errorf("clean = %q, want empty when no final reply block", clean)
	}
}

func TestNormalizeReportFindingsToolCallsIsIdempotent(t *testing.T) {
	findings := []EvaluationReportFinding{
		{
			Title:       "cancel order 1001",
			Description: "[工具调用轨迹]\n[{\"name\":\"cancel_order\",\"arguments\":{\"order_id\":\"1001\"},\"output\":\"ok\"}]\n\n[最终回复]\n已取消",
		},
	}
	NormalizeReportFindingsToolCalls(findings)
	if len(findings[0].ToolCalls) != 1 || findings[0].ToolCalls[0].Tool != "cancel_order" {
		t.Fatalf("unexpected ToolCalls: %#v", findings[0].ToolCalls)
	}
	if findings[0].Description != "已取消" {
		t.Fatalf("Description = %q, want 已取消", findings[0].Description)
	}
	// Second pass must be a no-op.
	NormalizeReportFindingsToolCalls(findings)
	if len(findings[0].ToolCalls) != 1 || findings[0].Description != "已取消" {
		t.Fatalf("not idempotent: %#v", findings[0])
	}
}
