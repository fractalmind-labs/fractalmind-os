---
title: App Example
description: Follow one App goal from approval to evidence and human acceptance, then try the macOS preview. Lists the supported package, permissions, network fees and recovery.
---

<script setup>
import { onMounted, computed } from 'vue'
import { useSiteLang } from '../.vitepress/theme/composables/useSiteLang'

const { lang, initSiteLang, setLang } = useSiteLang()
const zh = computed(() => lang.value === 'zh')
onMounted(initSiteLang)
</script>

<div class="quick-guide" :lang="zh ? 'zh-CN' : 'en'">

<div class="guide-title">
  <h1 id="app-example" tabindex="-1"><span v-if="zh">App 示例</span> <span v-else>App Example</span> <a class="header-anchor" href="#app-example" :aria-label="zh ? '链接到 App 示例' : 'Link to App Example'"></a></h1>
  <button class="guide-language" type="button" @click="setLang(zh ? 'en' : 'zh')"><span v-if="zh">English</span> <span v-else>中文</span></button>
</div>

<div v-if="zh">

先看一个已经核对过的文件任务，不用安装。想自己试，再往下准备 App。只想在终端里用，请看[快速开始](/guide/quick-start)。

</div>
<div v-else>

Start with a file task that has been checked. You do not need to install anything to read it. To try the App yourself, continue below. To stay in the terminal, use the [Quick Start](/guide/quick-start).

</div>

<h2 id="checked-delivery" tabindex="-1"><span v-if="zh">一次核对过的交付</span> <span v-else>A checked delivery</span> <a class="header-anchor" href="#checked-delivery" :aria-label="zh ? '链接到一次核对过的交付' : 'Link to A checked delivery'"></a></h2>

<div v-if="zh">

一位管理员在安装版 macOS App 里给智能体定了一个目标：在 `docs` 目录写出一份指定内容的文件，最多调用三次工具，不准使用命令行和网络。2026 年 10 月 4 日完成。

| 步骤 | 记录 |
| --- | --- |
| 批准 | 管理员批准约定，写明目录、工具次数和禁止的动作 |
| 执行 | 一次运行，用了 3 次工具，只写了 `docs/DESKTOP-CORE.md` |
| 证据 | 文件 80 字节，摘要与批准的内容一致，另从主机单独核对 |
| 验收 | 管理员先核对证据，再单独确认结果，目标才标为完成 |

之前也有没通过的步骤：第一版约定写了主机不支持的禁止项，被拒绝后改写；导入智能体时有一次读取失败。两件都留在记录里。

[查看完整记录](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/v020-desktop-core-acceptance.md)和[公开证据](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/evidence/v020-desktop-core-installed.json)。

**范围：** 这是隔离的本地测试网络上的文件任务，测试由开发者完成，用的是开发版本 r15，不是下载版。还没有一个经过授权的真实 PR 走完“失败检查、提交、证据、退回或验收”，这一项[仍未验收](https://github.com/fractalmind-labs/fractalmind-os/issues/156)。

</div>
<div v-else>

An administrator gave an agent one goal in an installed macOS App: write a file with given content in `docs`, with at most three tool calls and no shell or network. It was completed on October 4, 2026.

| Step | Record |
| --- | --- |
| Approval | The administrator approved terms that name the directory, tool calls and forbidden actions |
| Execution | One run used 3 tool calls and wrote only `docs/DESKTOP-CORE.md` |
| Evidence | The file has 80 bytes. Its digest matches the approved content and was also checked on the host |
| Acceptance | The administrator checked the evidence, then confirmed the result separately. Only then was the goal complete |

Some steps failed first. The first terms used a ban the host does not support, so they were refused and rewritten. One read failed while importing the agent. Both are in the record.

Read the [full record](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/v020-desktop-core-acceptance.md) and the [public evidence](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/evidence/v020-desktop-core-installed.json).

**Scope:** this was a file task on an isolated local test network, run by the developers on development build r15, not the download. No authorized real PR has gone through a failed check, commit, evidence and a return or acceptance yet. That part is [not accepted](https://github.com/fractalmind-labs/fractalmind-os/issues/156).

</div>

<h2 id="before-you-install" tabindex="-1"><span v-if="zh">安装前先看</span> <span v-else>Before you install</span> <a class="header-anchor" href="#before-you-install" :aria-label="zh ? '链接到安装前先看' : 'Link to Before you install'"></a></h2>

<div v-if="zh">

| 项目 | 现在的情况 |
| --- | --- |
| 下载版 | [App v0.2.3](https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3)，预发布，只有 Apple 芯片的 Mac。没有经过 Apple 公证 |
| 其他平台 | Windows、Linux、iOS 和 Android 没有公开下载。Android 只在模拟器里测过 |
| 执行主机 | 智能体在你接入的电脑上运行，可以就是这台 Mac。电脑要保持开机 |
| 模型 | 使用你自己的智能体工具和账号，费用由它的提供商收取 |
| 设备身份 | 密钥存在这台 Mac 的系统钥匙串里。每台设备单独授权 |
| 找回 | 创建时会给你一份恢复码。设备全部丢失时只能靠它找回，请离线保存 |
| 网络费 | 身份、授权和结果记录在 Sui 上，每笔都要付费并由你确认。请只用测试网 |

源码主分支比下载版新。官网写“源码可用”的，要自己构建。写“开发中”的，还不能用。

</div>
<div v-else>

| Item | Today |
| --- | --- |
| Download | [App v0.2.3](https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3), a pre-release for Apple silicon Macs only. Not notarized by Apple |
| Other platforms | No public download for Windows, Linux, iOS or Android. Android was tested in an emulator only |
| Host | Agents run on a computer you connect, which can be this Mac. Keep it on |
| Model | Your own agent tool and account. Its provider charges for use |
| Device identity | Keys stay in this Mac’s Keychain. Each device is authorized separately |
| Recovery | You get one recovery code when you create the identity. If you lose every device, it is the only way back. Keep it offline |
| Network fees | Identity, permissions and results are recorded on Sui. You pay for and confirm each transaction. Use testnet only |

The main branch is newer than the download. “In the source” on the home page means you build it yourself. “In development” means you cannot use it yet.

</div>

<h2 id="try-the-app" tabindex="-1"><span v-if="zh">试用 App</span> <span v-else>Try the App</span> <a class="header-anchor" href="#try-the-app" :aria-label="zh ? '链接到试用 App' : 'Link to Try the App'"></a></h2>

<div v-if="zh">

1. 下载 v0.2.3，按发布页核对 SHA-256，解压后移到“应用程序”。首次打开时 macOS 会要求确认。
2. 选择创建身份。下载版没有内置网络，会要求填写连接资料。打开[测试网部署记录](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/evidence/v021-testnet-deployment.json)，复制其中 `deployment` 的整个对象，粘贴进去。
3. 在 [faucet.sui.io](https://faucet.sui.io) 给页面列出的两个地址各领至少 0.2 测试 SUI，再刷新余额。
4. 离线保存恢复码，逐笔确认费用，完成身份和个人组织。
5. 接入这台 Mac，导入或新建一个智能体，给它一个文件目标。批准约定后开始执行。
6. 核对证据，再决定验收或退回。

</div>
<div v-else>

1. Download v0.2.3, compare its SHA-256 with the release page, unzip it and move it to Applications. macOS asks you to confirm the first launch.
2. Choose to create an identity. The download has no network built in, so it asks for connection details. Open the [testnet deployment record](https://github.com/fractalmind-labs/fractalmind-os/blob/main/docs/product/evidence/v021-testnet-deployment.json), copy the whole `deployment` object and paste it.
3. At [faucet.sui.io](https://faucet.sui.io), request at least 0.2 test SUI for each of the two addresses shown, then refresh the balance.
4. Save the recovery code offline and confirm each fee to create your identity and personal organization.
5. Connect this Mac, import or create an agent and give it a file goal. Approve the terms to start.
6. Check the evidence, then accept the result or return it.

</div>

<h2 id="time-and-success" tabindex="-1"><span v-if="zh">怎么算时间，怎么算成功</span> <span v-else>Time and success</span> <a class="header-anchor" href="#time-and-success" :aria-label="zh ? '链接到怎么算时间，怎么算成功' : 'Link to Time and success'"></a></h2>

<div v-if="zh">

- **开始：** 第一次打开已安装的 App。下载和安装另计。
- **结束：** 你验收第一份真实成果。创建了身份、智能体显示在线或任务跑完，都不算。
- **成功：** 证据对得上你批准的版本，并由你确认。

目前没有真实用户的计时数据，所以这里不写“几分钟完成”。[两周试点](https://github.com/fractalmind-labs/fractalmind-os/issues/158)会分开统计终端试跑和 App 验收，只使用参与者同意提供的数据。

</div>
<div v-else>

- **Start:** you open the installed App for the first time. Download and installation are counted apart.
- **End:** you accept your first real result. A new identity, an agent shown online or a finished run does not count.
- **Success:** the evidence matches the version you approved, and you confirmed it.

There are no timings from real users yet, so this page does not promise minutes. The [two-week pilot](https://github.com/fractalmind-labs/fractalmind-os/issues/158) will count terminal trials and App acceptance separately, using only data that participants agree to share.

</div>

<h2 id="if-it-fails" tabindex="-1"><span v-if="zh">没成功时</span> <span v-else>If it fails</span> <a class="header-anchor" href="#if-it-fails" :aria-label="zh ? '链接到没成功时' : 'Link to If it fails'"></a></h2>

<div v-if="zh">

- **连接资料无效**。要粘贴 `deployment` 的整个对象，从 `{` 到 `}`，不要粘贴整个文件。
- **余额不足**。两个地址都要有测试 SUI。水龙头有次数限制，可以稍后再领或从自己的测试网地址转入。
- **交易显示结果未知**。先查询原交易，不要重新提交。App 会保留原请求。
- **钥匙串反复询问**。下载版升级后 macOS 会再问一次。确认是 FractalMind 后再允许。
- **设备丢失**。在新设备选择“使用恢复码找回”，需要新设备上有测试 SUI。旧设备的授权会失效。
- **任务没有结果**。检查主机是否开机并在线。没有回执时按未知处理，核对后再决定是否重跑。

</div>
<div v-else>

- **Invalid connection details**. Paste the whole `deployment` object from `{` to `}`, not the whole file.
- **Not enough balance**. Both addresses need test SUI. The faucet has limits, so try later or transfer from your own testnet address.
- **Transaction result unknown**. Look up the original transaction first. Do not submit again. The App keeps the original request.
- **Keychain keeps asking**. macOS asks again after an upgrade of this download. Allow it only if the request comes from FractalMind.
- **Lost device**. On a new device choose recovery with your code. That device needs test SUI. Access from old devices ends.
- **No result**. Check that the host is on and connected. Without a receipt the result is unknown. Check before you run it again.

</div>

</div>

<style scoped>
.guide-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
}
.guide-language {
  flex-shrink: 0;
  border: 1px solid var(--vp-c-divider);
  border-radius: 8px;
  color: var(--vp-c-brand-1);
  font-size: .9rem;
  line-height: 38px;
  padding-inline: 14px;
}
.guide-language:hover { background: var(--vp-c-brand-soft); }
@media (max-width: 640px) {
  .quick-guide :deep([class*="language-"] pre code) {
    width: 100%;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
}
</style>
