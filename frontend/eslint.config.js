import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import globals from 'globals';
import tseslint from 'typescript-eslint';

// ESLint's own no-undef does not look at JSX names, so <Nope /> would only fail
// in the browser. Marking the used names also keeps no-unused-vars truthful.
const jsxNoUndef = {
  meta: { type: 'problem', schema: [], messages: { undef: "'{{name}}' is not defined." } },
  create: (context) => ({
    JSXOpeningElement(node) {
      let id = node.name;
      if (id.type === 'JSXNamespacedName') return;
      const member = id.type === 'JSXMemberExpression';
      while (id.type === 'JSXMemberExpression') id = id.object;
      // A plain lower-case name is an HTML or SVG element.
      if (id.name === 'this' || (!member && /^[a-z]/.test(id.name))) return;
      let scope = context.sourceCode.getScope(node);
      while (scope && scope.type !== 'global' && !scope.set.has(id.name)) scope = scope.upper;
      if (!scope || scope.type === 'global')
        context.report({ node: id, messageId: 'undef', data: { name: id.name } });
      else context.sourceCode.markVariableAsUsed(id.name, node);
    },
  }),
};

export default tseslint.config(
  { ignores: ['dist', 'src/shared/api/schema.d.ts'] },
  {
    extends: [js.configs.recommended, ...tseslint.configs.strictTypeChecked],
    files: ['**/*.{ts,tsx}'],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
      parserOptions: { projectService: true, tsconfigRootDir: import.meta.dirname },
    },
    plugins: { 'react-hooks': reactHooks, 'react-refresh': reactRefresh },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'react-refresh/only-export-components': ['warn', { allowConstantExport: true }],
      '@typescript-eslint/restrict-template-expressions': ['error', { allowNumber: true }],
    },
  },
  {
    files: ['src/**/*.{js,jsx}'],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
      parserOptions: { ecmaFeatures: { jsx: true } },
    },
    plugins: { 'react-hooks': reactHooks, local: { rules: { 'jsx-no-undef': jsxNoUndef } } },
    rules: {
      'no-undef': 'error',
      'local/jsx-no-undef': 'error',
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': 'error',
    },
  },
  // The console's test harness uses the runner's global mocks.
  { files: ['src/console/harness.jsx'], languageOptions: { globals: globals.vitest } },
  { files: ['*.js', 'scripts/**'], languageOptions: { globals: globals.node } },
);
