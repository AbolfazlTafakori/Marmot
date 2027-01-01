// @vitest-environment node
// The console is JavaScript, outside the type check. These are the mistakes the
// linter has to catch there before they reach a browser.
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

const eslint = new ESLint();
async function rules(code, file = 'src/console/Probe.jsx') {
  const [result] = await eslint.lintText(code, { filePath: file });
  return result.messages.map((m) => m.ruleId);
}

describe('lint of the JavaScript sources', { timeout: 60_000 }, () => {
  it.each([
    ['an undefined component', 'export const A = () => <Nope />;\n', 'local/jsx-no-undef'],
    ['an undefined member component', 'export const A = () => <Nope.Item />;\n', 'local/jsx-no-undef'],
    ['an undefined name', 'export const a = () => nope();\n', 'no-undef'],
    [
      'a hook called in a condition',
      "import { useState } from 'react';\nexport function A({ x }) {\n  if (x) useState(0);\n  return null;\n}\n",
      'react-hooks/rules-of-hooks',
    ],
    [
      'a missing effect dependency',
      "import { useEffect } from 'react';\nexport function A({ x }) {\n  useEffect(() => x(), []);\n  return null;\n}\n",
      'react-hooks/exhaustive-deps',
    ],
  ])('reports %s', async (_, code, rule) => {
    expect(await rules(code)).toEqual([rule]);
  });

  it('accepts components that are imported, declared or passed in', async () => {
    const code =
      "import * as L from './icons';\nconst Box = () => <div />;\nexport const A = ({ icon: I }) => (\n  <>\n    <Box />\n    <I />\n    <L.Server />\n    <svg:path />\n  </>\n);\n";
    expect(await rules(code)).toEqual([]);
  });

  it('covers plain .js files too', async () => {
    expect(await rules('export const a = () => nope();\n', 'src/console/probe.js')).toEqual(['no-undef']);
  });
});
