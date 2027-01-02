# 单独授权的隔离修复（#164）

接受诊断不包含修复。用户另外确认一次后，envd 从指定提交生成一份补丁，写在新建的副本里。原仓库、分支和未提交的改动都不动，也没有推送、发布或合并的功能。

## 先支持哪一种

只支持 `go-format`：把 Go 文件改成 gofmt 的格式。它由 envd 自己完成和核对，不运行命令，也不用模型，所以能强制约束范围。

其他修复返回 `advice_only`，不读不写任何文件。以后按试点（#158）结果增加类型。

## 用户确认什么

App 在已接受的诊断下显示“请求一次修复…”。需要确认：

- 仓库和完整的基准提交
- 允许改动的文件或目录
- 写在新副本，不动原仓库
- 核对格式和能否套用，不运行测试
- 没有模型费用和链上费用，最多 2 分钟、100 步，只用一次

点“生成补丁”时，App 重新读取目标和 GitHub。目标暂停、约定过期、PR 有新提交、检查重跑、读不到 GitHub，都会停下。

## 执行端怎么约束

- **独立边界：** 签名任务用 `repair.patch`，写成 `github.com/<仓库>@<提交>/<路径>`。诊断权限、文件写入权限、别的提交和更大的路径都不匹配。SDK 和 envd 使用同一组测试向量，不改合约。
- **只读来源：** 从提交中直接读取文件内容，不看工作区。不执行仓库配置里的钩子、过滤器或外部程序，不联网补取对象。
- **逐步检查：** 每一步之前重新核对授权、停止状态和额度，交付前再查一次。停止、超额或出错时不给补丁。
- **不重复：** 同一次运行只做一次。重启后读取原报告；没做完的副本标为未完成，不重做，也不自动删除。

Host 配置：

```yaml
runtime:
  adapter_kind: native-file-agent
  repair:
    repositories:
      owner/repo: /absolute/path/to/clone
    copies: /absolute/path/outside/the/clone
```

本机命令：

```bash
envd repair make -repo owner/repo -clone /path/clone -copies /path/copies -base <提交> -paths dir,file.go
envd repair show -copies /path/copies -copy <名称> -patch
envd repair clean -copies /path/copies -copy <名称> -patch-hash <补丁的 SHA-256>
```

`clean` 只删除这次生成的文件。副本里有别的文件，或有文件被改过，就全部保留。

## 报告

`fractalmind.repair.v1` 写明仓库、基准、补丁及其 SHA-256、每个文件前后的摘要、核对结果和未覆盖项。结果分为通过、失败和未运行。测试总是“未运行”。

## 证据

[一次真实修复和两次拒绝](evidence/v030-isolated-repair.json)：

- 本仓库 [PR 115 的失败检查](https://github.com/fractalmind-labs/fractalmind-os/actions/runs/40964864839/attempts/1)指出 `internal/configv2/types.go` 格式不对。envd 从当次提交 `19b23a51db4e` 生成补丁，只改这一个文件。另用 gofmt 核对，改前列出这个文件，改后没有。
- 要求修测试时只返回建议。要求写到仓库外的路径时直接拒绝。

## 尚未完成

- App 现在通过本机的 envd 生成补丁，不经过链上授权。envd 已能执行签名任务，但 App 还不能创建这种任务，也没有在真实链上跑过。
- 没有在安装后的桌面 App 里走过一遍。
- 试点还没有数据，`go-format` 是按能否强制约束选的，不是按用户需求选的。
