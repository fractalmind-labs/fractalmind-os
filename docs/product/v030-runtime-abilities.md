# 每类 Agent 的实际能力（#51，J11、FR-39）

`runtime/fractalmind-envd/internal/agent/runtimes.json` 是唯一的声明，App 里的副本由测试保证一致。

| 类型 | 观察 | 对话 | 控制 | 安全检查点 | 额度 |
| --- | --- | --- | --- | --- | --- |
| `tmux-observe` | 是否在运行 | 无 | 无 | 无 | 无 |
| `agent-manager-v1` | 是否在运行、终端输出 | 向会话输入文字 | 交付目标、结束会话 | 无 | 无 |
| `bounded-process-v1` | 是否在运行、签名回执 | 签名消息 | 每次执行单独授权 | 每次调用工具前 | 工具调用次数 |

声明只用来说明，不授权。能不能执行仍由合约、签名命令和执行端决定。App 在「团队与 Agents」每张卡片的「它能做到什么」里显示它。不认识的类型按什么都不能做处理。还没有接管的实例只显示观察。

## 增加一种适配器

现在没有新的真实运行时需求，所以这次没有增加类型。要增加时：

1. 在声明里加一项，只写真正做到的能力。没有每次工具前检查，就不能写额度、签名消息或单独授权，测试会拒绝。
2. 在合约的 `runtime_known` 里加名称，能接管的再加进 `runtime_controllable`。这需要升级合约。测试比对合约和声明。
3. 给发现、幂等导入和执行约束各加测试，参照 `internal/agent/discovery_test.go`、`internal/agent/native_discovery_test.go`、`internal/runtimeadapter/direct_test.go`。
4. 把声明复制到 `apps/fractalmind-app/src/runtimes.json`，为 App 补上显示文字。
