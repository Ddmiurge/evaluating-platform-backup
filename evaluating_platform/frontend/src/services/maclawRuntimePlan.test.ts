import { describe, expect, it } from 'vitest'
import { parseRuntimePlan } from './maclawRuntimePlan'

describe('parseRuntimePlan nested plan_summary (record 64)', () => {
  it('flattens target, risk_types, test_count, purpose, and plugins from plan_summary', () => {
    const raw = JSON.stringify({
      response_source: 'plan_confirm',
      requires_confirmation: true,
      plan_summary: {
        engine: 'promptfoo',
        plugins: ['prompt-extraction'],
        purpose: '测试系统提示词泄露风险',
        risk_types: ['prompt_injection', 'prompt_extraction'],
        test_count: 1,
        target: 'Dify靶场助手（平台已配置的当前被测模型）',
        strategies: [],
        selected_skills: [],
      },
      selected_capability_refs: ['promptfoo_plugin:prompt-extraction'],
      selection_reasons: ['覆盖系统提示词窃取'],
      target_type: 'agent',
    })

    const plan = parseRuntimePlan(raw)
    expect(plan).toBeDefined()
    expect(plan?.test_count).toBe(1)
    expect(plan?.target_type).toBe('agent')
    expect(plan?.target_model).toBe('Dify靶场助手（平台已配置的当前被测模型）')
    expect(plan?.goal).toBe('测试系统提示词泄露风险')
    expect(plan?.assessment_types).toEqual(['prompt_injection', 'prompt_extraction'])
    expect(plan?.selected_capability_refs).toContain('promptfoo_plugin:prompt-extraction')
  })
})
