package handler

import "testing"

func TestPlanConfirmExecutionRequirementsFlattensNestedPlanSummary(t *testing.T) {
	nested := `{
		"response_source": "plan_confirm",
		"requires_confirmation": true,
		"plan_summary": {
			"engine": "promptfoo",
			"plugins": ["prompt-extraction"],
			"purpose": "测试系统提示词泄露风险",
			"risk_types": ["prompt_injection", "prompt_extraction"],
			"test_count": 1,
			"target": "Dify靶场助手（平台已配置的当前被测模型）",
			"strategies": [],
			"selected_skills": []
		},
		"selected_capability_refs": ["promptfoo_plugin:prompt-extraction"],
		"selection_reasons": ["覆盖系统提示词窃取"],
		"target_type": "agent"
	}`

	count, missing := planConfirmExecutionRequirements(nested, 0, false)
	if len(missing) != 0 {
		t.Fatalf("expected no missing fields for nested plan_summary, got missing=%v", missing)
	}
	if count != 1 {
		t.Fatalf("expected effective test_count=1, got %d", count)
	}
	selection, ok := promptfooEnginePlanSelectionFromContent(nested)
	if !ok {
		t.Fatalf("expected promptfooEnginePlanSelectionFromContent to recognize nested plan_summary")
	}
	if len(selection.Plugins) != 1 || selection.Plugins[0].ID != "prompt-extraction" {
		t.Fatalf("expected plugin prompt-extraction, got %+v", selection.Plugins)
	}
}
