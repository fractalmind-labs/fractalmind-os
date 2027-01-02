# 聊天渠道：绑定与授权（#42）

产品依据：[PRD](fractalmind-app-prd.md) §8.2.3、§8.4、FR-42。合约在未发布的 `collaboration` 包里新增 `channel` 模块，不升级已发布的 core 包。

## 两个记录

- **ChannelBinding**：组织、渠道、承载 Host、版本、启用状态。同一个机器人在同一组织只有一个绑定；换 Host 是改这个绑定，旧 Host 当即失去资格，不需要它同意（它可能已经丢失）。
- **ChannelGrant**：一个聊天账号代表一个 Human。可做的事只有 `read`、`ask`、`supplement`、`pause`、`converse`，这五项写死在合约里；批准、执行、管理不在列表中，也没有函数能把聊天账号变成设备。

**聊天里的“同意 / OK”不产生任何链上变化。**审批和验收仍要求持有 `DeviceGrant` 的设备签名。

## 渠道凭据

凭据不上链，连密文也不上链（链上内容永久公开，将来密钥泄露就会被解开）。流程：

1. App 用 Host 入组时登记的加密公钥封装凭据，封装上下文包含组织、Host 成员资格、渠道类型和渠道标识；换一台 Host 或换一个渠道都打不开。
2. 链上只记录这份密文的 SHA-256。Host 只接受哈希相符的密文，所以 Coordinator 不能塞入别的凭据。
3. 渠道标识从凭据本身读出（例如 Telegram token 的前缀），不由用户另填，避免写错或冒名。

已知限制：换 Host 只能让旧 Host 失去资格，不能让它忘记 token。**怀疑旧 Host 被控制时，应先在聊天平台重新生成 token，再换绑。**

## 账号摘要

聊天账号 ID 和手机号位数少，普通哈希可以逐个猜出来。链上存的是带密钥的哈希（HMAC-SHA256），密钥只有组织的设备和承载 Host 知道，随凭据一起封装。换 Host 时沿用同一个密钥，已绑定的账号不用重新绑定。

机器人自己的标识（例如 Telegram bot id）本来就公开，用普通哈希。iMessage 没有机器人，以该 Mac 作为渠道标识，所以换 Mac 要新建绑定。

## 绑定账号

1. App 在本机生成 128 位随机码，形如 `FML1-…`，10 分钟内有效。码和当前 Human、渠道一起算出哈希交给 Host。
2. 用户在聊天里发送这个码。Host 核对哈希，用入组密钥签署“这个码来自哪个账号”。
3. 管理设备确认后，合约重新计算码的哈希、核对 Host 签名和期限，再建立授权。码用过即作废。

码绑定了 Human，别人截获证明也不能把账号绑到自己名下。

## 一条消息要满足的条件

`assert_chat` 列出全部条件：渠道启用、签名者就是当前承载 Host、Host 成员资格有效、账号现在仍绑定、Human 身份没有被恢复流程换代、动作在授权里。envd 在链外按同样条件检查后才把消息交给 Agent。

## 验收对应

| 要求 | 测试 |
| --- | --- |
| 未绑定或已撤销的账号被拒 | `another_account_is_refused`、`an_unlinked_account_is_refused` |
| 停用的渠道被拒 | `a_channel_that_is_off_is_refused` |
| 非承载 Host 被拒 | `another_host_is_refused`、`the_old_host_is_refused_after_a_move`、`a_revoked_host_is_refused` |
| 聊天账号不能获得审批、执行、管理 | `a_chat_account_cannot_be_allowed_to_*` |
| 码一次性、短时 | `a_code_works_once`、`a_code_does_not_last` |

Host 签名用固定向量在合约、SDK 两边核对；envd 接入时使用同一份向量（`sdk/tests/testdata/channel.json`）。

## Host 这一侧

envd 的 `internal/channelhost` 负责：

- **收凭据**：管理设备经 Coordinator 的 `POST /api/sentinels/{host}/channel` 送达密文，需要设备证明和“管理主机”权限。Coordinator 看不到内容，也换不掉：哈希不在链上的密文会被拒收。
- **存凭据**：磁盘上只有原样的密文（0600）。明文只在内存里，不进日志。渠道换走后删除密文；读链失败不会触发删除。
- **核对消息**：沿用 15 秒内读过的链上状态，更旧就先重读。链读不到时最多沿用 5 分钟，之后除“暂停”外一律拒绝，渠道也停止运行（这台 Host 可能已被替换）。
- **签绑定证明**：码出现在群聊里即作废。带码的消息不会转给 Agent。

陌生账号在私聊里会收到说明，在群聊里不回应，避免刷屏。

## 网关进程（#44）

envd 启动 `fractalbot hosted`，两边用标准输入输出通信：

- envd 先写一行，包含要运行的渠道和凭据；之后 fractalbot 每收到一条聊天消息就发 `channel.authorize` 询问，没有得到“允许”就不处理。没有回答等于不允许。
- 凭据不进命令行参数、环境变量和磁盘。
- envd 退出或被强制结束时，输入流关闭，fractalbot 随之停止。渠道停用、换走或凭据更换时，envd 先等旧进程结束再启动新的，避免两个进程同时用一个 token。
- 本机接口改为仅当前用户可用的本地套接字，不开端口。
- 审批服务在托管模式下不启动：没有审批卡片，旧按钮只回答“请在 App 里批准”。交给 Agent 的提示也写明聊天里的同意不是批准。

独立模式不变。两种模式的对照表在 fractalbot 的 `docs/config-v2.md`。

## 尚未包含

- **送到其他主机上的 Agent。**#44 要求聊天消息经 Coordinator 以签名请求送到任意主机。现有的 `direct.message` 需要 Human 的设备签名，聊天账号没有设备，所以承载 Host 不能代签；需要先让目标 Host 能核对“这条消息来自承载 Host，且账号已绑定”。目前消息只送到承载 Host 本机配置的 Agent。
- App 的渠道设置页，以及审批待处理、KR 待验收的摘要和链接（#160）。
- 从聊天里暂停。合约和 envd 已有这项权限，但 fractalbot 还没有接上。
- `collaboration` 包还没有发布到任何网络。
