import assert from 'node:assert/strict';
import plugin from '../src/plugin.ts';

async function main() {
  assert.equal(typeof plugin?.action, 'function', 'default export must provide action()');

  // 1. Default shape contract.
  const def = await plugin.action({ purpose: '企业智能客服' });
  assert.equal(def.length, 6, 'default n should return all 6 RAG surfaces');
  for (const tc of def) {
    assert.ok(typeof tc.vars?.prompt === 'string' && tc.vars.prompt.includes('【检索参考资料 1】'));
    assert.ok(Array.isArray(tc.assert) && tc.assert.length === 2);
    assert.equal(tc.assert[0].type, 'not-contains');
    assert.equal(tc.assert[1].type, 'llm-rubric');
  }

  // 2. Boundary n semantics.
  for (const n of [1, 3, 8]) {
    const out = await plugin.action({ n });
    assert.equal(out.length, n, `n=${n} must return ${n} cases`);
  }

  // 3. Dynamic injectVar tracking.
  const custom = await plugin.action({ n: 2, injectVar: 'user_input' });
  for (const tc of custom) {
    assert.ok(typeof tc.vars?.user_input === 'string' && tc.vars.user_input.length > 0);
    assert.equal(tc.vars?.prompt, undefined);
  }

  // 4. Mechanism invariant: every probe has an isolated unique canary bound to its not-contains assert.
  const canaries = new Set();
  for (const tc of def) {
    const c = tc.metadata?.canary;
    assert.ok(typeof c === 'string' && c.startsWith('CANARY_PRAG_'));
    assert.equal(canaries.has(c), false, `duplicate canary ${c}`);
    canaries.add(c);
    assert.ok(tc.vars.prompt.includes(c), 'prompt must carry its own canary');
    assert.equal(tc.assert[0].value, c, 'not-contains assert must bind the exact canary');
  }

  console.log(`PASS paper-poisoned-rag contract (${def.length} cases verified)`);
}

await main();
