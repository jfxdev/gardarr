import tseslint from 'typescript-eslint'

// Type-aware rules Codacy reports on pull requests but `npm run lint` does not
// enable. Used by `npm run lint:strict` (scripts/lint-strict.mjs), which also
// covers tests (tsconfig.lint-strict.json includes the files tsconfig.app.json
// excludes) and vite.config.ts (through tsconfig.node.json).
export default tseslint.config({
  files: ['src/**/*.{ts,tsx}', 'vite.config.ts'],
  extends: [tseslint.configs.base],
  languageOptions: {
    parserOptions: {
      project: ['./tsconfig.lint-strict.json', './tsconfig.node.json'],
      tsconfigRootDir: import.meta.dirname,
    },
  },
  linterOptions: { reportUnusedDisableDirectives: 'off' },
  rules: {
    '@typescript-eslint/no-confusing-void-expression': 'error',
    '@typescript-eslint/no-floating-promises': 'error',
    '@typescript-eslint/no-misused-promises': 'error',
    '@typescript-eslint/unbound-method': 'error',
  },
})
