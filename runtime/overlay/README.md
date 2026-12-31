# runtime/overlay — 无头叠加包标准开源扩展协议

任何第三方（包括企业私有叠加包）都可以按本协议把 host 插件、补丁与依赖闭包以**只读目录**挂载到 `/opt/harness/overlay`。底座只负责校验与按模式选取补丁，不理解任何业务含义。

## 目录形状

```text
/opt/harness/overlay/
├── overlay-manifest.json        # 必须通过 overlay-manifest.schema.json 校验
├── files.sha256                 # 逐文件 sha256（manifest.files.index）
├── cordis.overlay.yml           # manifest.patches[]
├── cordis.mode.<mode>.yml       # manifest.modes{}
├── node_modules/                # 仅插件及其 external 依赖闭包（排除上游 @deepseek-ai/*）
└── plugin-packs/*.dsh-plugin.zip
```

## 文件

| 文件 | 说明 |
|---|---|
| [`overlay-manifest.schema.json`](overlay-manifest.schema.json) | JSON Schema（draft 2020-12），**冻结契约** |
| [`examples/overlay-manifest.example.json`](examples/overlay-manifest.example.json) | 中立示例 |
| [`examples/cordis.overlay.example.yml`](examples/cordis.overlay.example.yml) | 补丁示例 |

## 校验规则（Supervisor 在启动时执行，失败即 `/readyz` 503）

1. Schema 校验通过；`format == "harness-overlay"`、`formatVersion == 1`。
2. `engines.dsh` / `engines.node` / `engines.harness` 满足当前底座版本。
3. `platform.os/arch/libc` 匹配。
4. `files.sha256` 中每个文件哈希一致；`plugins[].sha256`、`pluginPacks[].sha256` 一致。
5. `requires.sandboxRunner == "bwrap"` 时，探测结果必须允许 bwrap 档。
6. `secrets.fd3` 只能取 `gatekeeperToken | supervisorToken | internalToken`。

## 打包要求（由叠加包所在仓实现）

确定性构建：`SOURCE_DATE_EPOCH`、`tar --sort=name --mtime=@$SOURCE_DATE_EPOCH --owner=0 --group=0 --numeric-owner`、`gzip -n -9`；版本 `<semver>+<git short sha>`；只打 host 入口，丢弃 `lib/client.js` 与 `*.map`。同一输入两次构建 sha256 必须一致。
