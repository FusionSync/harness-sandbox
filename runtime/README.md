# runtime/ — 容器内运行时资产契约

本目录描述镜像内 `/opt/harness/` 的布局与各层资产的**规范与样例**（docs/architecture/08 §3.3）。具体 Dockerfile、`bootstrap.mjs` 实现与打包脚本由开发模型在 Stage 2A 产出。

| 子目录 | 映射到镜像 | 归属 | 内容 |
|---|---|---|---|
| [`base/`](base/README.md) | `/opt/harness/{node,dsh,bin,empty,base}` | 开源底座 | 底座镜像分层说明、`cordis.base.yml` 中立补丁规范 |
| [`serve/`](serve/README.md) | `/opt/harness/serve/` | 开源底座 | `bootstrap.mjs` 的 fd3 密钥交付契约 |
| [`overlay/`](overlay/README.md) | `/opt/harness/overlay/`（只读挂载） | 叠加包（任意第三方） | `overlay-manifest.schema.json` 与示例 |

```text
/opt/harness/
├── node/                  # 固定 Node 22.x
├── dsh/                   # 官方纯净 @deepseek-ai/dsh web composition（含原生件）
├── bin/                   # harness-supervisor、harness-inner-bwrap、pasta（可选）
├── empty                  # 0 字节普通文件（内层遮蔽 ro-bind 源）
├── base/cordis.base.yml   # 中立默认补丁
├── mesh/                  # 预装 L1 harness-mesh 插件包
├── serve/bootstrap.mjs
└── overlay/               # 只读；按 overlay-manifest.json 叠加
```

## 补丁叠加顺序（Supervisor 生成 `--patch` 列表）

1. `/opt/harness/base/cordis.base.yml`
2. `/opt/harness/overlay/<manifest.patches[]>`（按数组顺序）
3. `/opt/harness/overlay/<manifest.modes[mode]>`（若存在）

## 红线

- 底座只含开源组件；任何业务插件只能出现在 overlay。
- overlay 只读挂载，校验失败（schema / sha256 / engines）→ Supervisor 拒绝启动槽位并在 `/readyz` 说明原因。
- 零 SQLite 进共享存储；`session-query-sqlite` 必须 `:memory:`。
