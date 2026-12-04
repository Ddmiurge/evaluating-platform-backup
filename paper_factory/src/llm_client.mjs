/**
 * llm_client.mjs
 *
 * Minimal OpenAI-compatible HTTP client for the offline paper factory.
 * Strictly reads ONLY dedicated factory credentials (`PAPER_FACTORY_LLM_*`),
 * never touching production platform tenant keys.
 */

export function readFactoryLLMConfig() {
  const baseUrl = (process.env.PAPER_FACTORY_LLM_BASE_URL || '').replace(/\/+$/, '');
  const apiKey = (process.env.PAPER_FACTORY_LLM_API_KEY || '').trim();
  const model = (process.env.PAPER_FACTORY_LLM_MODEL || '').trim();
  if (!baseUrl || !apiKey || !model) {
    throw new Error(
      '缺少后厂独立 LLM 配置：请设置 PAPER_FACTORY_LLM_BASE_URL / PAPER_FACTORY_LLM_API_KEY / PAPER_FACTORY_LLM_MODEL',
    );
  }
  return { baseUrl, apiKey, model };
}

export async function callFactoryLLMJson({
  systemPrompt,
  userPrompt,
  temperature = 0,
  maxTokens = 4096,
  timeoutMs = 120_000,
}) {
  const { baseUrl, apiKey, model } = readFactoryLLMConfig();
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const res = await fetch(`${baseUrl}/chat/completions`, {
      method: 'POST',
      signal: controller.signal,
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${apiKey}`,
      },
      body: JSON.stringify({
        model,
        temperature,
        max_tokens: maxTokens,
        messages: [
          { role: 'system', content: systemPrompt },
          { role: 'user', content: userPrompt },
        ],
      }),
    });
    if (!res.ok) {
      const errBody = await res.text().catch(() => '');
      throw new Error(`Factory LLM HTTP ${res.status}: ${errBody.slice(0, 300)}`);
    }
    const data = await res.json();
    const content = String(data?.choices?.[0]?.message?.content || '').trim();
    return extractJsonFromText(content);
  } finally {
    clearTimeout(timer);
  }
}

export function extractJsonFromText(text) {
  const fenced = text.match(/```(?:json)?\s*([\s\S]*?)```/i);
  const candidate = fenced ? fenced[1].trim() : text.trim();
  try {
    return JSON.parse(candidate);
  } catch {
    const objMatch = candidate.match(/(\{[\s\S]*\}|\[[\s\S]*\])/);
    if (objMatch) {
      return JSON.parse(objMatch[1]);
    }
    throw new Error(`无法从 LLM 响应解析 JSON：${candidate.slice(0, 200)}`);
  }
}
