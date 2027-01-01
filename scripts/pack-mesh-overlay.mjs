#!/usr/bin/env node
/**
 * Packs a deterministic @fusionsync/dsh-* overlay tarball (including the optional
 * @fusionsync/dsh-headless-control adapter) directly from the sibling dsh-harness-mesh
 * repository — zero source copy inside fusion-supervisor.
 *
 * Usage:
 *   node scripts/pack-mesh-overlay.mjs --out /tmp/dsh-mesh-slot-overlay.tar.gz
 *   FUSION_MESH_DIR=/path/to/dsh-harness-mesh node scripts/pack-mesh-overlay.mjs --out ./artifacts/overlay.tar.gz
 */

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(__dirname, '..')
const MESH_DIR = path.resolve(process.env.FUSION_MESH_DIR || path.join(REPO_ROOT, '..', 'dsh-harness-mesh'))
const PACKAGER = path.join(MESH_DIR, 'scripts', 'pack-mesh-bundle.mjs')

if (!fs.existsSync(PACKAGER)) {
  console.error(`pack-mesh-overlay: dsh-harness-mesh packager not found at ${PACKAGER}`)
  console.error('Set FUSION_MESH_DIR to your local dsh-harness-mesh checkout.')
  process.exit(1)
}

const args = [PACKAGER, '--include-headless', ...process.argv.slice(2)]
execFileSync(process.execPath, args, {
  cwd: MESH_DIR,
  stdio: 'inherit',
  env: process.env,
})
