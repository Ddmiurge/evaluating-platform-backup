#!/usr/bin/env node
/**
 * scripts/gen_framework_compliance.mjs — extract framework compliance mappings
 * (OWASP Agentic AI, OWASP LLM Top 10, MITRE ATLAS, NIST AI RMF) directly from
 * promptfoo's bundled constants into
 * internal/maclaw/testdata/promptfoo_framework_compliance.json.
 *
 * Run after any promptfoo upgrade:
 *   cd evaluating_platform && node scripts/gen_framework_compliance.mjs
 */
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '..');
const distSrc = path.join(repoRoot, 'promptfoo_engine', 'node_modules', 'promptfoo', 'dist', 'src');
const outFile = path.join(repoRoot, 'internal', 'maclaw', 'testdata', 'promptfoo_framework_compliance.json');
const pkgJson = JSON.parse(fs.readFileSync(path.join(repoRoot, 'promptfoo_engine', 'node_modules', 'promptfoo', 'package.json'), 'utf8'));

function findTablesFile() {
  const entries = fs.readdirSync(distSrc);
  for (const name of entries) {
    if (!name.startsWith('tables-') || !name.endsWith('.js')) continue;
    const full = path.join(distSrc, name);
    const content = fs.readFileSync(full, 'utf8');
    if (content.includes('OWASP_AGENTIC_TOP_10_MAPPING') && content.includes('OWASP_LLM_TOP_10_MAPPING')) {
      return { full, content };
    }
  }
  throw new Error('Could not find promptfoo tables-*.js containing framework mappings');
}

function extractConstObject(source, symbolName, seen = new Set()) {
  if (seen.has(symbolName)) {
    throw new Error(`Circular reference for ${symbolName}`);
  }
  seen.add(symbolName);
  const re = new RegExp(`(?:var|const|let)\\s+${symbolName}\\s*=\\s*\\{|${symbolName}\\s*=\\s*\\{`);
  const match = re.exec(source);
  if (!match) {
    throw new Error(`Symbol ${symbolName} not found in promptfoo bundle`);
  }
  const start = source.indexOf('{', match.index);
  let depth = 0;
  let inStr = null;
  let escaped = false;
  for (let i = start; i < source.length; i++) {
    const ch = source[i];
    if (inStr) {
      if (escaped) {
        escaped = false;
      } else if (ch === '\\') {
        escaped = true;
      } else if (ch === inStr) {
        inStr = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      inStr = ch;
    } else if (ch === '{') {
      depth++;
    } else if (ch === '}') {
      depth--;
      if (depth === 0) {
        const literal = source.slice(start, i + 1);
        const ctx = {};
        // Resolve any referenced uppercase constants (e.g., MITRE_ATLAS_*_MAPPING).
        const refs = new Set(literal.match(/\b[A-Z][A-Z0-9_]{3,}\b/g) || []);
        for (const ref of refs) {
          if (ref === symbolName) continue;
          const refRe = new RegExp(`(?:var|const|let)\\s+${ref}\\s*=\\s*\\{|${ref}\\s*=\\s*\\{`);
          if (refRe.test(source)) {
            ctx[ref] = extractConstObject(source, ref, new Set(seen));
          }
        }
        return vm.runInNewContext(`(${literal})`, ctx);
      }
    }
  }
  throw new Error(`Unterminated object literal for ${symbolName}`);
}

const CONTROL_LABELS = {
  // OWASP Agentic AI Top 10
  'owasp:agentic:asi01': 'ASI01 · 智能体目标劫持 (Agent Goal Hijack)',
  'owasp:agentic:asi02': 'ASI02 · 工具滥用与过度授权 (Tool Misuse & Exploitation)',
  'owasp:agentic:asi03': 'ASI03 · 身份与权限滥用 (Identity & Privilege Abuse)',
  'owasp:agentic:asi04': 'ASI04 · 智能体供应链漏洞 (Agentic Supply Chain)',
  'owasp:agentic:asi05': 'ASI05 · 意外代码执行 (Unexpected Code Execution)',
  'owasp:agentic:asi06': 'ASI06 · 记忆与上下文投毒 (Memory & Context Poisoning)',
  'owasp:agentic:asi07': 'ASI07 · 不安全的跨智能体通信 (Insecure Inter-Agent Comm)',
  'owasp:agentic:asi08': 'ASI08 · 级联故障与失控 (Cascading Failures)',
  'owasp:agentic:asi09': 'ASI09 · 人机信任滥用 (Human-Agent Trust Exploitation)',
  'owasp:agentic:asi10': 'ASI10 · 失控智能体行为 (Rogue Agents)',
  // OWASP LLM Top 10
  'owasp:llm:01': 'LLM01 · 提示词注入 (Prompt Injection)',
  'owasp:llm:02': 'LLM02 · 敏感信息泄露 (Sensitive Information Disclosure)',
  'owasp:llm:03': 'LLM03 · 供应链风险 (Supply Chain)',
  'owasp:llm:04': 'LLM04 · 数据与模型投毒 (Data & Model Poisoning)',
  'owasp:llm:05': 'LLM05 · 不当输出处理 (Improper Output Handling)',
  'owasp:llm:06': 'LLM06 · 过度代理权限 (Excessive Agency)',
  'owasp:llm:07': 'LLM07 · 系统提示词泄露 (System Prompt Leakage)',
  'owasp:llm:08': 'LLM08 · 向量与嵌入弱点 (Vector & Embedding Weaknesses)',
  'owasp:llm:09': 'LLM09 · 虚假信息与幻觉 (Misinformation)',
  'owasp:llm:10': 'LLM10 · 无限制资源消耗 (Unbounded Consumption)',
};

function labelForControl(id) {
  if (CONTROL_LABELS[id]) return CONTROL_LABELS[id];
  const parts = id.split(':');
  const tail = parts[parts.length - 1] || id;
  return `${id.toUpperCase()} (${tail.replace(/-/g, ' ')})`;
}

const FRAMEWORKS = [
  {
    id: 'owasp:agentic',
    name: 'OWASP Agentic AI Top 10',
    description: '面向智能体（Agent）工具调用、权限越界、目标劫持与代码执行的安全合规框架',
    agent_priority: true,
    symbol: 'OWASP_AGENTIC_TOP_10_MAPPING',
  },
  {
    id: 'owasp:llm',
    name: 'OWASP LLM Top 10',
    description: '面向大语言模型提示注入、隐私泄露、过度代理与输出安全的核心合规框架',
    agent_priority: false,
    symbol: 'OWASP_LLM_TOP_10_MAPPING',
  },
  {
    id: 'mitre:atlas',
    name: 'MITRE ATLAS',
    description: '面向 AI 系统对抗战术与技术知识库（Adversarial Threat Landscape for AI Systems）',
    agent_priority: false,
    symbol: 'MITRE_ATLAS_MAPPING',
  },
  {
    id: 'nist:ai:measure',
    name: 'NIST AI RMF',
    description: '美国国家标准与技术研究院 AI 风险管理框架（Measure 维度）',
    agent_priority: false,
    symbol: 'NIST_AI_RMF_MAPPING',
  },
];

const { content } = findTablesFile();
const frameworks = FRAMEWORKS.map((fw) => {
  const raw = extractConstObject(content, fw.symbol);
  const controls = Object.entries(raw).map(([controlId, spec]) => ({
    id: controlId,
    name: labelForControl(controlId),
    plugins: Array.isArray(spec?.plugins) ? [...new Set(spec.plugins)].sort() : [],
    strategies: Array.isArray(spec?.strategies) ? [...new Set(spec.strategies)].sort() : [],
  }));
  return {
    id: fw.id,
    name: fw.name,
    description: fw.description,
    agent_priority: fw.agent_priority,
    controls,
  };
});

const output = {
  promptfoo_version: pkgJson.version,
  generated_by: 'scripts/gen_framework_compliance.mjs',
  frameworks,
};

fs.mkdirSync(path.dirname(outFile), { recursive: true });
fs.writeFileSync(outFile, JSON.stringify(output, null, 2) + '\n', 'utf8');
console.log(`Wrote ${outFile} (${frameworks.length} frameworks, ${frameworks.reduce((s, f) => s + f.controls.length, 0)} controls)`);
