# runtime/base — 开源底座镜像规范

> 状态：规范已冻结；`Dockerfile` 由开发模型在 Stage 2A 产出（放在本目录）。

## 镜像分层

| 层 | 内容 | 说明 |
|---|---|---|
| OS | Debian bookworm-slim | `ca-certificates`、`git`、`bubblewrap ≥ 0.9`（**非 setuid**）、`passt`（可选，提供 pasta） |
| Node | `/opt/harness/node`（Node 22.x 固定版本） | |
| DSH | `/opt/harness/dsh`（官方 `@deepseek-ai/dsh` web composition，`>=0.2.2-rc.5 <0.3.0`） | 含原生件 node-pty、sharp、@napi-rs/canvas、koffi、node-addon-system |
| Harness | `/opt/harness/bin/{harness-supervisor,harness-inner-bwrap}`、`/opt/harness/serve/bootstrap.mjs`、`/opt/harness/empty`、`/opt/harness/base/cordis.base.yml` | Go 静态编译（`CGO_ENABLED=0`） |
| L1 插件 | `/opt/harness/mesh/`（`harness-mesh` 插件包） | Stage 4 起预装 |
| 可选工具层 | libreoffice / tesseract / pandoc 等 | 独立镜像变体，不进最小底座 |

## 硬性要求

- `USER 1000:1000`；构建末尾执行 `find / -xdev -perm -4000 -exec chmod u-s {} +`（剥离全部 setuid）。
- 兼容 `readOnlyRootFilesystem: true`：可写路径只有 `/tmp`、`/run`、存储挂载。
- 不需要 tini：`harness-supervisor` 即 PID 1（`PR_SET_CHILD_SUBREAPER`）。
- 剔除 `sherpa-onnx`、`pnpm` 等无依赖方 / 开发工具。

## `cordis.base.yml` 规范（中立默认补丁）

```yaml
- id: web-runtime
  config: { printUrl: false, surfaceContext: false, openBrowser: false }
- id: harness-dev-context
  disabled: true
- id: permission
  config: { defaultPreset: workspace-write }
- id: sandbox
  config: { runnerCommand: ['/opt/harness/bin/harness-inner-bwrap'], runnerFailureSignatures: ['bwrap: '] }
- id: client-hmr
  disabled: true
- id: directory-picker-native
  disabled: true
- id: session-query-sqlite
  config: { path: ':memory:' }
# + 由构建脚本按上游 dsh-web-app 补丁自动生成的全部 ui-* 行：disabled: true
```

## 验收

- [ ] 镜像内 `find / -perm -4000` 为空
- [ ] `bwrap --version` ≥ 0.9 且无 setuid 位
- [ ] 以 L1 安全配置启动容器，Supervisor 能力探测得到 `isolationLevel=L1`
