#!/usr/bin/env node
/**
 * Packs a deterministic @harness-mesh/* overlay tarball (including the optional
 * @harness-mesh/headless-control adapter) directly from the sibling harness-mesh
 * repository — zero source copy inside harness-sandbox.
 *
 * Usage:
 *   node scripts/pack-mesh-overlay.mjs --out /tmp/harness-mesh-slot-overlay.tar.gz
 *   HARNESS_MESH_DIR=/path/to/harness-mesh node scripts/pack-mesh-overlay.mjs --out ./artifacts/overlay.tar.gz
 */

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(__dirname, '..')
const MESH_DIR = path.resolve(process.env.HARNESS_MESH_DIR || path.join(REPO_ROOT, '..', 'harness-mesh'))
const PACKAGER = path.join(MESH_DIR, 'scripts', 'pack-mesh-bundle.mjs')

if (!fs.existsSync(PACKAGER)) {
  console.error(`pack-mesh-overlay: harness-mesh packager not found at ${PACKAGER}`)
  console.error('Set HARNESS_MESH_DIR to your local harness-mesh checkout.')
  process.exit(1)
}

const args = [PACKAGER, '--include-headless', ...process.argv.slice(2)]
execFileSync(process.execPath, args, {
  cwd: MESH_DIR,
  stdio: 'inherit',
  env: process.env,
})
