# runtime/serve — `bootstrap.mjs` 无头引导契约

> 状态：契约已冻结；`bootstrap.mjs` 实现由开发模型在 Stage 2A 产出（放在本目录）。

`bootstrap.mjs` 通过 `node --import /opt/harness/serve/bootstrap.mjs` 先于 DSH 加载，职责只有三件：

1. **fd3 密钥交付**：同步读取 fd 3 直到 EOF，解析 JSON：
   ```json
   {"v":1,"gatekeeperToken":"…","supervisorToken":"…","internalToken":"…","socket":"/run/harness/slot/gatekeeper.sock"}
   ```
   写入 `globalThis[Symbol.for('harness.secrets')]`（`Object.freeze`），随后关闭 fd 3。`v` 不为 1 或解析失败 → 立即 `process.exit(78)`。fd 3 不存在时（`standalone_pair` 本地开发）跳过。
2. **进程标识**：`process.title = 'harness-serve'`。
3. **异常上报**：注册 `uncaughtException` / `unhandledRejection`，只输出脱敏后的错误类型与栈，退出码非 0 交由 Supervisor 处理。

## 消费方

| 消费方 | 读取 |
|---|---|
| `harness-gatekeeper` | `gatekeeperToken`、`supervisorToken`、`socket` |
| `harness-headless-control` | `internalToken` |

消费方读取顺序：`config` > `globalThis[Symbol.for('harness.secrets')]` > 环境变量（仅本地开发兜底）。

## 红线

- 任何 token **不得**出现在环境变量、命令行参数、日志、磁盘文件中。
- 不得在全局对象上暴露可枚举属性（使用 Symbol.for 键）。

## 验收

- [ ] 槽内 `cat /proc/1/environ`、`cat /proc/self/environ` 均不含任何 token
- [ ] fd 3 读取后 `/proc/<pid>/fd/3` 不存在
