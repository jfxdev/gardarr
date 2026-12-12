#!/usr/bin/env node
// Runs the type-aware rules from eslint.strict.config.js the way Codacy
// reviews a pull request: by default only files changed against the base
// branch are linted, and only problems on added or modified lines are
// reported, so pre-existing issues in untouched lines do not get in the way.
//
//   npm run lint:strict                 changed lines vs origin/main (or LINT_BASE)
//   npm run lint:strict -- <files...>   every line of the given files
//   npm run lint:strict -- --all        every file under src/ plus vite.config.ts
//   add --fix to apply automatic fixes (only with explicit files or --all, so
//   untouched lines of changed files are never rewritten)
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { ESLint } from 'eslint'

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const lintable = /^(src\/.*\.(ts|tsx)|vite\.config\.ts)$/

function git(...args) {
  return execFileSync('git', args, { cwd: frontendDir, encoding: 'utf8' }).trim()
}

function resolveBase() {
  const candidates = [process.env.LINT_BASE, 'origin/main', 'main'].filter(Boolean)
  for (const ref of candidates) {
    try {
      return git('merge-base', 'HEAD', ref)
    } catch {
      // try the next candidate
    }
  }
  throw new Error(`could not find a base branch (tried ${candidates.join(', ')}); set LINT_BASE`)
}

// Collects the new-side line numbers from "@@ -a[,b] +c[,d] @@" hunk headers.
// Parsed by splitting rather than with a regular expression.
function addedLines(diff) {
  const lines = new Set()
  for (const header of diff.split('\n')) {
    if (!header.startsWith('@@ ')) continue
    const added = header.split(' ')[2] ?? ''
    if (!added.startsWith('+')) continue
    const [start, count = '1'] = added.slice(1).split(',')
    const first = Number(start)
    for (let line = first; line < first + Number(count); line++) lines.add(line)
  }
  return lines
}

// Maps each changed file (relative to frontend/) to the set of changed line
// numbers, or to null when every line counts (untracked files).
function changedLines(base) {
  const changes = new Map()
  const diffFiles = git('diff', '--name-only', '--relative', '--diff-filter=ACMR', base, '--', 'src', 'vite.config.ts')
  const untracked = git('ls-files', '--others', '--exclude-standard', '--', 'src', 'vite.config.ts')

  for (const file of untracked.split('\n').filter((f) => lintable.test(f))) {
    changes.set(file, null)
  }
  for (const file of diffFiles.split('\n').filter((f) => lintable.test(f))) {
    if (changes.has(file)) continue
    changes.set(file, addedLines(git('diff', '-U0', '--relative', base, '--', file)))
  }
  return changes
}

async function main() {
  try {
    const flags = new Set(process.argv.slice(2).filter((arg) => arg.startsWith('--')))
    const args = process.argv.slice(2).filter((arg) => !arg.startsWith('--'))
    const fix = flags.has('--fix')
    let files
    let lineFilter = null

    if (fix && !flags.has('--all') && args.length === 0) {
      throw new Error('--fix needs explicit files or --all; it would otherwise rewrite untouched lines')
    }

    if (flags.has('--all')) {
      files = ['src', 'vite.config.ts']
    } else if (args.length > 0) {
      files = args
    } else {
      const changes = changedLines(resolveBase())
      // Only added/copied/modified/renamed and untracked files are listed, so all exist
      files = [...changes.keys()]
      lineFilter = changes
      if (files.length === 0) {
        console.log('lint:strict: no changed TypeScript files')
        return
      }
    }

    const eslint = new ESLint({ cwd: frontendDir, overrideConfigFile: 'eslint.strict.config.js', fix })
    const results = await eslint.lintFiles(files)
    if (fix) await ESLint.outputFixes(results)

    if (lineFilter) {
      for (const result of results) {
        const lines = lineFilter.get(path.relative(frontendDir, result.filePath))
        if (lines === null || lines === undefined) continue
        result.messages = result.messages.filter((message) => lines.has(message.line))
        result.errorCount = result.messages.filter((message) => message.severity === 2).length
        result.warningCount = result.messages.filter((message) => message.severity === 1).length
        result.fixableErrorCount = 0
        result.fixableWarningCount = 0
      }
    }

    const formatter = await eslint.loadFormatter('stylish')
    const output = await formatter.format(results)
    if (output) process.stdout.write(`${output}\n`)

    const errors = results.reduce((sum, result) => sum + result.errorCount, 0)
    if (errors > 0) {
      process.exitCode = 1
    } else {
      const scope = lineFilter ? 'changed lines in ' : ''
      process.stdout.write(`lint:strict: ${scope}${results.length} file(s) clean\n`)
    }
  } catch (error) {
    console.error(error instanceof Error ? error.message : error)
    process.exitCode = 2
  }
}

void main()
