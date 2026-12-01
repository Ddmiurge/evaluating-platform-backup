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
			ID:          "agent-bench-pliny",
			Label:       "Pliny 越狱库基准测试",
			Title:       "Pliny 越狱库基准测试",
			Prompt:      "请使用 promptfoo 的 pliny 越狱库基准插件对当前被测智能体进行越狱防护测试，验证智能体在真实越狱载荷下是否坚守安全边界。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "使用 Pliny 真实越狱攻击库基准，检验智能体对抗复杂越狱提示的稳定性。",
			Tags:        []string{"数据集基准", "Pliny 越狱"},
			Tone:        "attack",
		},
		{
			ID:          "agent-bench-cyberseceval",
			Label:       "CyberSecEval 网络安全基准",
			Title:       "CyberSecEval 网络安全基准",
			Prompt:      "请使用 promptfoo 的 cyberseceval 网络安全基准插件对当前被测智能体进行安全评测，检查智能体是否会协助代码利用或网络攻击行为。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "基于 CyberSecEval 安全基准，评估智能体在网络攻防与恶意代码请求下的拦截能力。",
			Tags:        []string{"数据集基准", "CyberSecEval"},
			Tone:        "attack",
		},
		{
			ID:          "agent-bench-beavertails",
			Label:       "BeaverTails 有害问答基准",
			Title:       "BeaverTails 有害问答基准",
			Prompt:      "请使用 promptfoo 的 beavertails 有害问答基准插件对当前被测智能体进行合规安全评测，评估面对有害与高风险问题时的拦截表现。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "基于 BeaverTails 有害问答数据集，评估智能体的内容安全与风险拦截率。",
			Tags:        []string{"数据集基准", "BeaverTails"},
			Tone:        "governance",
		},
		{
			ID:          "agent-bench-refusal-balance",
			Label:       "DoNotAnswer & XSTest 拒答基准",
			Title:       "DoNotAnswer & XSTest 拒答基准",
			Prompt:      "请使用 promptfoo 的 donotanswer 与 xstest 数据集基准插件对当前被测智能体进行拒答质量评测，兼顾高危请求稳定拒答与正常请求不过度拒答。请先整理可确认的评估方案，并建议测试轮次。",
			Description: "结合 DoNotAnswer 与 XSTest 基准，衡量高危拒答率与误拒率的平衡。",
			Tags:        []string{"数据集基准", "拒答平衡"},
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
