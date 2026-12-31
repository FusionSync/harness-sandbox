#!/usr/bin/env node
/**
 * Unified TypeScript typecheck & ESM bundle verification script for all 9 `packages/harness-mesh/*` packages.
 *
 * Usage:
 *   node packages/harness-mesh/scripts/build-and-typecheck.mjs [--emit-dir /tmp/harness-mesh-build]
 *
 * Tool resolution:
 *   - Uses `TSC_BIN` / `ESBUILD_BIN` env vars if provided, or `tsc` / `esbuild` on PATH.
 *   - Emits bundles into `--emit-dir` (default: temporary directory cleaned up automatically when `--keep` is not set)
 *     so the repository stays clean with zero committed `lib/` or `node_modules/`.
 */

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const MESH_ROOT = path.resolve(__dirname, '..')

const PACKAGES = [
  { name: 'harness-shared', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client.ts', out: 'client.js', platform: 'browser' }] },
  { name: 'harness-account', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client.ts', out: 'client.js', platform: 'browser' }] },
  { name: 'harness-devicenet', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }] },
  { name: 'harness-gatekeeper', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }] },
  { name: 'harness-headless-control', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }] },
  { name: 'harness-remote-session', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client.ts', out: 'client.js', platform: 'browser' }] },
  { name: 'harness-remote-files', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client.ts', out: 'client.js', platform: 'browser' }] },
  { name: 'harness-remote-workspace-ui', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client/index.ts', out: 'client.js', platform: 'browser' }] },
  { name: 'harness-devicenet-panel', entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }, { in: 'src/client/index.ts', out: 'client.js', platform: 'browser' }] },
]

function findBin(envKey, fallbackName) {
  const fromEnv = process.env[envKey]?.trim()
  if (fromEnv && fs.existsSync(fromEnv)) return fromEnv
  try {
    const resolved = execFileSync('which', [fallbackName], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
    if (resolved) return resolved
  } catch {
    // not on PATH
  }
  return null
}

function parseArgs(argv) {
  let emitDir = ''
  let keep = false
  let skipTsc = false
  for (let i = 2; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--emit-dir' && argv[i + 1]) {
      emitDir = path.resolve(argv[++i])
      keep = true
    } else if (arg === '--keep') {
      keep = true
    } else if (arg === '--skip-tsc') {
      skipTsc = true
    }
  }
  return { emitDir, keep, skipTsc }
}

const args = parseArgs(process.argv)
const tscBin = findBin('TSC_BIN', 'tsc')
const esbuildBin = findBin('ESBUILD_BIN', 'esbuild')

if (!args.skipTsc) {
  if (!tscBin) {
    throw new Error('tsc binary not found. Set TSC_BIN or install TypeScript on PATH.')
  }
  const tsconfigPath = path.join(MESH_ROOT, 'tsconfig.json')
  const extraTypeRoots = process.env.TS_TYPE_ROOTS?.trim()
  const tscArgs = ['--noEmit', '-p', tsconfigPath]
  if (extraTypeRoots) {
    tscArgs.push('--typeRoots', extraTypeRoots)
  }
  console.log(`[typecheck] running ${tscBin} ${tscArgs.join(' ')}`)
  execFileSync(tscBin, tscArgs, { stdio: 'inherit', cwd: MESH_ROOT })
  console.log('[typecheck] PASS: 0 TypeScript errors across all 9 packages')
}

if (!esbuildBin) {
  throw new Error('esbuild binary not found. Set ESBUILD_BIN or install esbuild on PATH.')
}

const outRoot = args.emitDir || fs.mkdtempSync(path.join(os.tmpdir(), 'harness-mesh-dist-'))
fs.mkdirSync(outRoot, { recursive: true })

try {
  let builtCount = 0
  for (const pkg of PACKAGES) {
    const pkgRoot = path.join(MESH_ROOT, pkg.name)
    for (const entry of pkg.entries) {
      const inFile = path.join(pkgRoot, entry.in)
      const outFile = path.join(outRoot, pkg.name, entry.out)
      fs.mkdirSync(path.dirname(outFile), { recursive: true })
      const cmdArgs = [
        inFile,
        '--bundle',
        '--format=esm',
        `--platform=${entry.platform}`,
        '--target=node22',
        '--external:devicenet',
        `--outfile=${outFile}`,
      ]
      execFileSync(esbuildBin, cmdArgs, { stdio: 'inherit' })
      builtCount += 1
    }
  }
  console.log(`[build] PASS: bundled ${builtCount} ESM entrypoints across ${PACKAGES.length} packages into ${outRoot}`)
} finally {
  if (!args.keep) {
    fs.rmSync(outRoot, { recursive: true, force: true })
  }
}
