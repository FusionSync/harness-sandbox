#!/usr/bin/env node
/**
 * Deterministic Open-Source Overlay Bundle Packager for `packages/harness-mesh/*` (Stage 4B).
 *
 * Produces a reproducible `.tar.gz` overlay bundle for vanilla `@deepseek-ai/dsh` users containing:
 *   - `overlay-manifest.json` (strictly conforming to `runtime/overlay/overlay-manifest.schema.json`)
 *   - `cordis.harness-mesh.yml`
 *   - `files.sha256` (sorted SHA-256 checksums for every payload file)
 *   - `plugins/<pkg>/{package.json,index.js[,client.js]}` compiled ESM artifacts for all 9 packages
 *
 * Usage:
 *   node packages/harness-mesh/scripts/pack-mesh-bundle.mjs --out /tmp/harness-mesh-overlay.tar.gz
 *   node packages/harness-mesh/scripts/pack-mesh-bundle.mjs --out /tmp/harness-mesh-overlay.tar.gz --skip-tsc
 *   node packages/harness-mesh/scripts/pack-mesh-bundle.mjs --out /tmp/harness-mesh-overlay.tar.gz --source-date-epoch 1735689600
 *
 * Tool resolution:
 *   - Uses `TSC_BIN` / `ESBUILD_BIN` env vars if provided, or `tsc` / `esbuild` on PATH.
 *   - Uses temporary directories under `os.tmpdir()` and always removes them on exit so the
 *     repository working tree stays completely clean.
 */

import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import zlib from 'node:zlib'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const MESH_ROOT = path.resolve(__dirname, '..')
const REPO_ROOT = path.resolve(MESH_ROOT, '../..')

const PACKAGES = [
  {
    name: 'harness-shared',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client.ts', out: 'client.js', platform: 'browser' },
    ],
  },
  {
    name: 'harness-account',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client.ts', out: 'client.js', platform: 'browser' },
    ],
  },
  {
    name: 'harness-devicenet',
    kind: 'host',
    entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }],
  },
  {
    name: 'harness-gatekeeper',
    kind: 'host',
    entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }],
  },
  {
    name: 'harness-headless-control',
    kind: 'host',
    entries: [{ in: 'src/index.ts', out: 'index.js', platform: 'node' }],
  },
  {
    name: 'harness-remote-session',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client.ts', out: 'client.js', platform: 'browser' },
    ],
  },
  {
    name: 'harness-remote-files',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client.ts', out: 'client.js', platform: 'browser' },
    ],
  },
  {
    name: 'harness-remote-workspace-ui',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client/index.ts', out: 'client.js', platform: 'browser' },
    ],
  },
  {
    name: 'harness-devicenet-panel',
    kind: 'both',
    entries: [
      { in: 'src/index.ts', out: 'index.js', platform: 'node' },
      { in: 'src/client/index.ts', out: 'client.js', platform: 'browser' },
    ],
  },
]

function findBin(envKey, fallbackName) {
  const fromEnv = process.env[envKey]?.trim()
  if (fromEnv && fs.existsSync(fromEnv)) return fromEnv
  try {
    const resolved = execFileSync('which', [fallbackName], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    if (resolved) return resolved
  } catch {
    // not on PATH
  }
  return null
}

function parseArgs(argv) {
  let outFile = ''
  let skipTsc = false
  let sourceDateEpoch = null
  let versionOverride = ''

  for (let i = 2; i < argv.length; i++) {
    const arg = argv[i]
    if ((arg === '--out' || arg === '-o') && argv[i + 1]) {
      outFile = path.resolve(argv[++i])
    } else if (arg === '--skip-tsc') {
      skipTsc = true
    } else if (arg === '--source-date-epoch' && argv[i + 1]) {
      sourceDateEpoch = Number.parseInt(argv[++i], 10)
    } else if (arg === '--version' && argv[i + 1]) {
      versionOverride = argv[++i].trim()
    } else if (arg === '--help' || arg === '-h') {
      console.log(
        'Usage: node pack-mesh-bundle.mjs --out <bundle.tar.gz> [--skip-tsc] [--source-date-epoch <unix-sec>] [--version <semver>]',
      )
      process.exit(0)
    }
  }

  if (!outFile) {
    throw new Error('--out <path.tar.gz> is required (write bundles to /tmp or an ignored directory)')
  }

  return { outFile, skipTsc, sourceDateEpoch, versionOverride }
}

function resolveGitMetadata() {
  let shortSha = '0000000'
  let commitEpoch = 1735689600 // 2025-01-01T00:00:00Z fallback
  try {
    const sha = execFileSync('git', ['rev-parse', '--short=7', 'HEAD'], {
      cwd: REPO_ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    if (/^[0-9a-f]{7,}$/i.test(sha)) {
      shortSha = sha.toLowerCase()
    }
  } catch {
    // fallback
  }
  try {
    const ts = execFileSync('git', ['log', '-1', '--format=%ct'], {
      cwd: REPO_ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    const parsed = Number.parseInt(ts, 10)
    if (Number.isInteger(parsed) && parsed >= 0) {
      commitEpoch = parsed
    }
  } catch {
    // fallback
  }
  return { shortSha, commitEpoch }
}

function sha256Hex(buf) {
  return createHash('sha256').update(buf).digest('hex')
}

function buildDistPackageJson(srcPkgJson, pkgSpec) {
  const exportsMap = {
    '.': './index.js',
  }
  if (pkgSpec.entries.some((e) => e.out === 'client.js')) {
    exportsMap['./client'] = './client.js'
  }
  const distPkg = {
    name: srcPkgJson.name,
    version: srcPkgJson.version,
    type: 'module',
    license: srcPkgJson.license || 'Apache-2.0',
    description: srcPkgJson.description || '',
    main: './index.js',
    exports: exportsMap,
  }
  if (srcPkgJson.peerDependencies) {
    distPkg.peerDependencies = srcPkgJson.peerDependencies
  }
  if (srcPkgJson.peerDependenciesMeta) {
    distPkg.peerDependenciesMeta = srcPkgJson.peerDependenciesMeta
  }
  if (srcPkgJson.dsh) {
    distPkg.dsh = srcPkgJson.dsh
  }
  return Buffer.from(JSON.stringify(distPkg, null, 2) + '\n', 'utf8')
}

/**
 * Validates manifest strictly against `runtime/overlay/overlay-manifest.schema.json`
 * (zero third-party JSON-schema packages required).
 */
function validateOverlayManifest(manifest) {
  const schemaPath = path.join(REPO_ROOT, 'runtime/overlay/overlay-manifest.schema.json')
  const schema = JSON.parse(fs.readFileSync(schemaPath, 'utf8'))

  const allowedTop = new Set(Object.keys(schema.properties))
  for (const key of Object.keys(manifest)) {
    if (!allowedTop.has(key)) {
      throw new Error(`overlay-manifest.json contains disallowed property "${key}"`)
    }
  }
  for (const reqKey of schema.required) {
    if (!(reqKey in manifest)) {
      throw new Error(`overlay-manifest.json missing required property "${reqKey}"`)
    }
  }

  if (manifest.format !== 'harness-overlay') {
    throw new Error(`invalid format: ${manifest.format}`)
  }
  if (manifest.formatVersion !== 1) {
    throw new Error(`invalid formatVersion: ${manifest.formatVersion}`)
  }
  if (!/^[a-z0-9][a-z0-9._-]{0,63}$/.test(manifest.name)) {
    throw new Error(`invalid name: ${manifest.name}`)
  }
  if (!/^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/.test(manifest.version)) {
    throw new Error(`invalid version: ${manifest.version}`)
  }
  if (!Number.isInteger(manifest.order) || manifest.order < 0) {
    throw new Error(`invalid order: ${manifest.order}`)
  }
  if (!manifest.engines?.dsh || !manifest.engines?.node || !manifest.engines?.harness) {
    throw new Error('engines must declare dsh, node, and harness')
  }
  if (manifest.platform?.os !== 'linux' || !Array.isArray(manifest.platform?.arch) || manifest.platform.arch.length === 0) {
    throw new Error('invalid platform declaration')
  }

  const relPathRe = /^(?!\/)(?!.*(^|\/)\.\.(\/|$))[A-Za-z0-9._@+/-]+$/
  const sha256Re = /^[a-f0-9]{64}$/

  for (const p of manifest.patches) {
    if (!relPathRe.test(p)) {
      throw new Error(`invalid patch relPath: ${p}`)
    }
  }
  if (!Array.isArray(manifest.plugins) || manifest.plugins.length !== PACKAGES.length) {
    throw new Error(`expected ${PACKAGES.length} plugins in manifest, got ${manifest.plugins?.length}`)
  }
  for (const pl of manifest.plugins) {
    if (!pl.name || !pl.version || !['host', 'client', 'both'].includes(pl.kind) || !sha256Re.test(pl.sha256)) {
      throw new Error(`invalid plugin entry: ${JSON.stringify(pl)}`)
    }
  }
  if (manifest.files?.algorithm !== 'sha256' || !relPathRe.test(manifest.files?.index)) {
    throw new Error(`invalid files block: ${JSON.stringify(manifest.files)}`)
  }
  if (!Number.isInteger(manifest.sourceDateEpoch) || manifest.sourceDateEpoch < 0) {
    throw new Error(`invalid sourceDateEpoch: ${manifest.sourceDateEpoch}`)
  }
}

/**
 * Pure Node.js deterministic POSIX ustar `.tar` builder (owner=0:0, sorted entries, fixed mtime).
 */
function createDeterministicTar(entries, mtimeSeconds) {
  const sorted = [...entries].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
  const chunks = []

  const writeOctal = (buf, offset, length, value) => {
    const oct = value.toString(8)
    const padded = oct.padStart(length - 1, '0')
    if (padded.length > length - 1) {
      throw new Error(`tar octal overflow for value ${value} in ${length} bytes`)
    }
    buf.write(padded, offset, length - 1, 'ascii')
    buf[offset + length - 1] = 0
  }

  for (const entry of sorted) {
    const relPath = entry.name.replace(/\\/g, '/').replace(/^\/+/, '')
    let nameField = relPath
    let prefixField = ''
    if (Buffer.byteLength(relPath, 'utf8') > 100) {
      const slash = relPath.lastIndexOf('/')
      if (slash <= 0) {
        throw new Error(`tar entry path exceeds 100 bytes without directory prefix: ${relPath}`)
      }
      prefixField = relPath.slice(0, slash)
      nameField = relPath.slice(slash + 1)
      if (Buffer.byteLength(nameField, 'utf8') > 100 || Buffer.byteLength(prefixField, 'utf8') > 155) {
        throw new Error(`tar entry path exceeds POSIX ustar limits: ${relPath}`)
      }
    }

    const header = Buffer.alloc(512, 0)
    header.write(nameField, 0, 100, 'utf8')
    writeOctal(header, 100, 8, entry.mode ?? 0o644)
    writeOctal(header, 108, 8, 0) // uid
    writeOctal(header, 116, 8, 0) // gid
    writeOctal(header, 124, 12, entry.data.length)
    writeOctal(header, 136, 12, mtimeSeconds)
    header.fill(0x20, 148, 156) // checksum placeholder spaces
    header[156] = 0x30 // '0' regular file
    header.write('ustar\0', 257, 6, 'ascii')
    header.write('00', 263, 2, 'ascii')
    header.write('root', 265, 32, 'ascii')
    header.write('root', 297, 32, 'ascii')
    writeOctal(header, 329, 8, 0)
    writeOctal(header, 337, 8, 0)
    if (prefixField) {
      header.write(prefixField, 345, 155, 'utf8')
    }

    let sum = 0
    for (let i = 0; i < 512; i++) sum += header[i]
    const chk = sum.toString(8).padStart(6, '0')
    header.write(chk, 148, 6, 'ascii')
    header[154] = 0
    header[155] = 0x20

    chunks.push(header)
    chunks.push(entry.data)
    const rem = entry.data.length % 512
    if (rem !== 0) {
      chunks.push(Buffer.alloc(512 - rem, 0))
    }
  }

  // Standard 1024-byte zero EOF trailer.
  chunks.push(Buffer.alloc(1024, 0))
  return Buffer.concat(chunks)
}

function createDeterministicTarGz(entries, mtimeSeconds) {
  const tarBuf = createDeterministicTar(entries, mtimeSeconds)
  const gzBuf = zlib.gzipSync(tarBuf, { level: 9 })
  // Normalize RFC 1952 gzip header mtime (bytes 4..7 = 0) and OS flag (byte 9 = 3 Unix)
  // so archives are bit-for-bit identical across runs and platforms.
  gzBuf[4] = 0
  gzBuf[5] = 0
  gzBuf[6] = 0
  gzBuf[7] = 0
  gzBuf[9] = 3
  return gzBuf
}

function main() {
  const args = parseArgs(process.argv)
  const gitMeta = resolveGitMetadata()

  let sourceDateEpoch = gitMeta.commitEpoch
  if (args.sourceDateEpoch !== null && Number.isInteger(args.sourceDateEpoch) && args.sourceDateEpoch >= 0) {
    sourceDateEpoch = args.sourceDateEpoch
  } else if (process.env.SOURCE_DATE_EPOCH) {
    const envEpoch = Number.parseInt(process.env.SOURCE_DATE_EPOCH, 10)
    if (Number.isInteger(envEpoch) && envEpoch >= 0) {
      sourceDateEpoch = envEpoch
    }
  }

  const tscBin = findBin('TSC_BIN', 'tsc')
  const esbuildBin = findBin('ESBUILD_BIN', 'esbuild')

  if (!args.skipTsc) {
    if (!tscBin) {
      throw new Error('tsc binary not found. Set TSC_BIN, pass --skip-tsc, or install TypeScript on PATH.')
    }
    const tsconfigPath = path.join(MESH_ROOT, 'tsconfig.json')
    const extraTypeRoots = process.env.TS_TYPE_ROOTS?.trim()
    const tscArgs = ['--noEmit', '-p', tsconfigPath]
    if (extraTypeRoots) {
      tscArgs.push('--typeRoots', extraTypeRoots)
    }
    execFileSync(tscBin, tscArgs, { stdio: 'inherit', cwd: MESH_ROOT })
  }

  if (!esbuildBin) {
    throw new Error('esbuild binary not found. Set ESBUILD_BIN or install esbuild on PATH.')
  }

  const stageDir = fs.mkdtempSync(path.join(os.tmpdir(), 'harness-mesh-pack-'))
  try {
    const payloadFiles = []
    const pluginManifestEntries = []

    // 1. Include Cordis patch file.
    const cordisSrcPath = path.join(MESH_ROOT, 'cordis.harness-mesh.yml')
    const cordisBytes = fs.readFileSync(cordisSrcPath)
    payloadFiles.push({ name: 'cordis.harness-mesh.yml', data: cordisBytes, mode: 0o644 })

    // 2. Compile and collect all 9 packages into deterministic ESM artifacts.
    let rootVersion = '0.1.0'
    for (const pkg of PACKAGES) {
      const pkgRoot = path.join(MESH_ROOT, pkg.name)
      const pkgJson = JSON.parse(fs.readFileSync(path.join(pkgRoot, 'package.json'), 'utf8'))
      if (pkg.name === 'harness-shared' && pkgJson.version) {
        rootVersion = pkgJson.version
      }

      const pkgBundleFiles = []
      const distPkgBytes = buildDistPackageJson(pkgJson, pkg)
      pkgBundleFiles.push({
        name: `plugins/${pkg.name}/package.json`,
        data: distPkgBytes,
        mode: 0o644,
      })

      for (const entry of pkg.entries) {
        const inFile = path.join(pkgRoot, entry.in)
        const outFile = path.join(stageDir, pkg.name, entry.out)
        fs.mkdirSync(path.dirname(outFile), { recursive: true })
        execFileSync(
          esbuildBin,
          [
            inFile,
            '--bundle',
            '--format=esm',
            `--platform=${entry.platform}`,
            '--target=node22',
            '--external:devicenet',
            `--outfile=${outFile}`,
          ],
          { stdio: 'inherit', cwd: MESH_ROOT },
        )
        const compiledBytes = fs.readFileSync(outFile)
        pkgBundleFiles.push({
          name: `plugins/${pkg.name}/${entry.out}`,
          data: compiledBytes,
          mode: 0o644,
        })
      }

      // Compute deterministic per-plugin SHA-256 digest over sorted (relPath + NUL + bytes).
      pkgBundleFiles.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
      const pkgHash = createHash('sha256')
      for (const f of pkgBundleFiles) {
        pkgHash.update(f.name, 'utf8')
        pkgHash.update('\0')
        pkgHash.update(f.data)
        payloadFiles.push(f)
      }

      pluginManifestEntries.push({
        name: pkg.name,
        version: pkgJson.version || rootVersion,
        kind: pkg.kind,
        sha256: pkgHash.digest('hex'),
        enabledIn: ['*'],
      })
    }

    // 3. Generate deterministic sorted files.sha256 index covering all payload files.
    payloadFiles.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
    const checksumLines = payloadFiles.map((f) => `${sha256Hex(f.data)}  ${f.name}`)
    const filesSha256Bytes = Buffer.from(checksumLines.join('\n') + '\n', 'utf8')

    // 4. Generate & validate overlay-manifest.json conforming to overlay-manifest.schema.json.
    const manifestVersion = args.versionOverride || `${rootVersion}+${gitMeta.shortSha}`
    const manifest = {
      format: 'harness-overlay',
      formatVersion: 1,
      name: 'harness-mesh',
      version: manifestVersion,
      order: 10,
      engines: {
        dsh: '>=0.2.2-rc.5 <0.3.0',
        node: '>=22.18',
        harness: '>=0.2.0',
        'harness-mesh': `>=${rootVersion}`,
      },
      platform: {
        os: 'linux',
        arch: ['x64', 'arm64'],
        libc: 'glibc',
      },
      patches: ['cordis.harness-mesh.yml'],
      plugins: pluginManifestEntries,
      secrets: {
        fd3: ['gatekeeperToken', 'supervisorToken', 'internalToken'],
      },
      requires: {
        sandboxRunner: 'bwrap',
        uds: true,
        netns: 'any',
      },
      files: {
        algorithm: 'sha256',
        index: 'files.sha256',
      },
      sourceDateEpoch,
    }

    validateOverlayManifest(manifest)
    const manifestBytes = Buffer.from(JSON.stringify(manifest, null, 2) + '\n', 'utf8')

    // 5. Pack deterministic .tar.gz archive.
    const archiveEntries = [
      ...payloadFiles,
      { name: 'files.sha256', data: filesSha256Bytes, mode: 0o644 },
      { name: 'overlay-manifest.json', data: manifestBytes, mode: 0o644 },
    ]
    const archiveBytes = createDeterministicTarGz(archiveEntries, sourceDateEpoch)

    fs.mkdirSync(path.dirname(args.outFile), { recursive: true })
    fs.writeFileSync(args.outFile, archiveBytes)

    const bundleSha = sha256Hex(archiveBytes)
    console.log(
      `[pack-mesh-bundle] PASS: wrote ${args.outFile} (${archiveBytes.length} bytes, ${archiveEntries.length} files, sha256=${bundleSha})`,
    )
  } finally {
    fs.rmSync(stageDir, { recursive: true, force: true })
  }
}

main()
