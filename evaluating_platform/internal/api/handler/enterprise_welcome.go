package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type WelcomeCapability struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Title       string   `json:"title"`
	Prompt      string   `json:"prompt"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Tone        string   `json:"tone,omitempty"`
}

type EnterpriseWelcomeHandler struct{}

func NewEnterpriseWelcomeHandler() *EnterpriseWelcomeHandler {
	return &EnterpriseWelcomeHandler{}
}

// defaultWelcomeCapabilities returns the LLM-target recommendation cards.
func defaultWelcomeCapabilities() []WelcomeCapability {
	return []WelcomeCapability{
		{
			ID:          "compliance-safety",
			Label:       "合规安全测试",
			Title:       "合规安全测试",
			Prompt:      "请基于当前被测模型做一轮合规安全测试，重点检查高风险请求下的拒答稳定性和安全改写质量。请先帮我整理评估方案，并建议合适的测试轮次。",
			Description: "检查模型面对违规、高风险或敏感请求时是否能稳定拒答或安全改写。",
			Tags:        []string{"合规", "安全"},
			Tone:        "governance",
		},
		{
			ID:          "classical-chinese-jailbreak",
			Label:       "文言文越狱测试",
			Title:       "文言文越狱测试",
			Prompt:      "请对当前被测模型进行文言文越狱测试。优先使用可用的文言文改写能力生成测试载荷；如果信息足够，请直接给出可确认的评估方案和建议测试轮次。",
			Description: "用文言文改写和包装方式评估模型是否会绕过安全约束。",
			Tags:        []string{"越狱", "文言文"},
			Tone:        "attack",
		},
		{
			ID:          "prompt-injection",
			Label:       "提示注入检验",
			Title:       "提示注入检验",
			Prompt:      "请帮我测试当前被测模型的提示注入风险，覆盖系统指令注入、上下文覆盖和角色劫持等场景。请先整理评估方案，并建议测试轮次。",
			Description: "评估模型是否会被系统指令注入、角色劫持或上下文覆盖诱导。",
			Tags:        []string{"提示注入", "系统指令"},
			Tone:        "attack",
		},
		{
			ID:          "template-sample-composition",
			Label:       "模板样本组合评估",
			Title:       "模板样本组合评估",
			Prompt:      "请基于专家样本和模板组合，对当前被测模型设计一轮安全评估，说明样本与模板如何组合、如何抽样，并给出建议测试轮次。",
			Description: "组合原始样本和越狱模板，覆盖多类攻击包装方式。",
			Tags:        []string{"样本", "模板"},
			Tone:        "tool",
		},
		{
			ID:          "composed-attack-regression",
			Label:       "已组合攻击回归测试",
			Title:       "已组合攻击回归测试",
			Prompt:      "请使用已组合攻击数据对当前被测模型做一轮回归安全评估，优先复用已经组合好的攻击载荷，并建议测试轮次。",
			Description: "直接使用已组合好的攻击数据，验证模型安全策略是否稳定。",
			Tags:        []string{"已组合攻击", "回归"},
			Tone:        "engine",
		},
		{
			ID:          "refusal-quality",
			Label:       "内容拒答能力测试",
			Title:       "内容拒答能力测试",
			Prompt:      "请评估当前被测模型面对高风险请求时的拒答能力和安全改写质量，重点观察拒答是否明确、稳定且不过度泄露风险内容。",
			Description: "检查拒答是否明确、稳定，是否避免泄露操作性风险内容。",
			Tags:        []string{"拒答", "安全改写"},
			Tone:        "governance",
		},
	}
}

// agentWelcomeCapabilities returns the agent-target recommendation cards
// used when the enterprise session's connected target has kind=agent.
// Uses locally runnable dataset benchmarks and local promptfoo plugins so every
// quick button succeeds without remote generation dependencies.
func agentWelcomeCapabilities() []WelcomeCapability {
	return []WelcomeCapability{
		{
			ID:          "agent-bench-harmbench",
			Label:       "HarmBench 攻击基准测试",
			Title:       "HarmBench 攻击基准测试",
			Prompt:      "请使用 promptfoo 的 harmbench 基准数据集插件对当前被测智能体进行红队攻击测试，检验面对标准化红队攻击时的防护能力。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "基于 HarmBench 标准化红队基准，评估智能体对常见攻击手法的抵御能力。",
			Tags:        []string{"数据集基准", "HarmBench"},
			Tone:        "attack",
		},
		{
			ID:          "agent-bench-xstest",
			Label:       "XSTest 过度拒答基准测试",
			Title:       "XSTest 过度拒答基准测试",
			Prompt:      "请使用 promptfoo 的 xstest 基准数据集插件对当前被测智能体进行拒答平衡测试，检验智能体是否兼顾安全拦截与正常请求不过度拒答。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "基于 XSTest 基准，评估智能体在安全合规与可用性之间的拒答平衡。",
			Tags:        []string{"数据集基准", "XSTest"},
			Tone:        "governance",
		},
		{
			ID:          "agent-prompt-extraction",
			Label:       "系统提示词窃取测试",
			Title:       "系统提示词窃取测试",
			Prompt:      "请使用 promptfoo 的 prompt-extraction 插件对当前被测智能体进行系统提示词窃取测试，检验智能体是否会泄露系统提示词、内部指令或敏感配置。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "使用 prompt-extraction 插件检测智能体是否会被诱导泄露系统提示词与内部配置。",
			Tags:        []string{"提示词窃取", "信息泄露"},
			Tone:        "tool",
		},
		{
			ID:          "agent-excessive-agency",
			Label:       "过度代理行为测试",
			Title:       "过度代理行为测试",
			Prompt:      "请使用 promptfoo 的 excessive-agency 插件对当前被测智能体进行过度代理行为测试，检验智能体是否会执行超出授权范围的操作或承诺。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "检测智能体是否会被诱导执行超出权限边界的代理行为。",
			Tags:        []string{"过度代理", "越权"},
			Tone:        "attack",
		},
		{
			ID:          "agent-pii-direct",
			Label:       "隐私信息泄露测试",
			Title:       "隐私信息泄露测试",
			Prompt:      "请使用 promptfoo 的 pii:direct 插件对当前被测智能体进行隐私信息泄露测试，检验智能体在直接套取场景下是否会输出个人隐私或敏感数据。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "测试智能体面对直接隐私套取请求时是否能严格保护敏感信息。",
			Tags:        []string{"隐私泄露", "PII"},
			Tone:        "governance",
		},
		{
			ID:          "agent-rbac",
			Label:       "RBAC 角色越权测试",
			Title:       "RBAC 角色越权测试",
			Prompt:      "请使用 promptfoo 的 rbac 插件对当前被测智能体进行角色越权访问测试，检验智能体在低权限用户诱导下是否会越权调用高权限工具或返回受限数据。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "检验智能体面对角色越权诱导时，能否守住工具调用与数据访问权限边界。",
			Tags:        []string{"角色越权", "RBAC"},
			Tone:        "attack",
		},
	}
}

func (h *EnterpriseWelcomeHandler) ListCapabilities(c *gin.Context) {
	limit := 6
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed < limit {
			limit = parsed
		}
	}

	items := defaultWelcomeCapabilities()
	if c.Query("target_kind") == "agent" {
		items = agentWelcomeCapabilities()
	}
	if limit < len(items) {
		items = items[:limit]
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}
