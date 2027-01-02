---
title: Quick Start
description: Install agent-manager, configure a local Codex worker, verify its setup and review a first result. No wallet is required for local setup.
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
  <h1 id="quick-start" tabindex="-1"><span v-if="zh">快速开始</span> <span v-else>Quick Start</span> <a class="header-anchor" href="#quick-start" :aria-label="zh ? '链接到快速开始' : 'Link to Quick Start'"></a></h1>
  <button class="guide-language" type="button" @click="setLang(zh ? 'en' : 'zh')"><span v-if="zh">English</span> <span v-else>中文</span></button>
</div>

<span v-if="zh">安装技能，配置一个本地智能体，让它审阅项目的 README。完成这些步骤无需钱包。</span> <span v-else>Install a skill, configure a local worker and ask it to review your README. You can do all three without a wallet.</span>

<div v-if="zh">

- **从哪里开始计时：** 运行第一条安装命令。
- **到哪里算成功：** 你核对了智能体返回的引文，并决定它的建议能不能用。会话在运行不算成功。
- **想用 App：** 请看 [App 示例](/guide/app-example)，它的准备、费用和计时都不同。

</div>
<div v-else>

- **The clock starts** when you run the first install command.
- **You succeed** when you have checked the quote the agent returns and decided whether its fix is useful. A running session does not count.
- **For the App**, see the [App Example](/guide/app-example). Its setup, fees and timing are different.

</div>

<h2 id="prerequisites" tabindex="-1"><span v-if="zh">准备环境</span> <span v-else>Prerequisites</span> <a class="header-anchor" href="#prerequisites" :aria-label="zh ? '链接到准备环境' : 'Link to Prerequisites'"></a></h2>

<span v-if="zh">安装只需 Git 和 Node.js 22 或以上版本。在项目根目录中运行下面的命令。</span> <span v-else>For installation you need Git and Node.js 22 or later. Run the commands at the root of your project.</span>

```bash
node -v
git --version
```

<h2 id="step-1-install-agent-manager" tabindex="-1"><span v-if="zh">1. 安装并检查技能</span> <span v-else>1. Install Agent Manager</span> <a class="header-anchor" href="#step-1-install-agent-manager" :aria-label="zh ? '链接到1. 安装并检查技能' : 'Link to 1. Install Agent Manager'"></a></h2>

```bash
npx skills add fractalmind-labs/fractalmind-os --skill agent-manager
npx skills list
```

<div v-if="zh">

按提示选择项目级安装。列表中应出现 `agent-manager`，默认目录为 `.agents/skills/agent-manager`。安装后重启已有的助手会话，让助手发现新技能。**只想验证安装，到这里就可以了。**

</div>
<div v-else>

Choose project installation if prompted. Look for `agent-manager` in the list, normally under `.agents/skills/agent-manager`. Restart existing assistant sessions to discover the skill. **If you only want to install the skill, you’re done.**

</div>

<h2 id="step-2-start-your-first-agent" tabindex="-1"><span v-if="zh">2. 配置本地智能体</span> <span v-else>2. Configure a local worker</span> <a class="header-anchor" href="#step-2-start-your-first-agent" :aria-label="zh ? '链接到2. 配置本地智能体' : 'Link to 2. Configure a local worker'"></a></h2>

<span v-if="zh">以下示例使用 macOS 或 Linux、Python 3.9+、tmux 和已经登录的 Codex CLI。启动前先检查这三个工具。</span> <span v-else>This example uses macOS or Linux, Python 3.9+, tmux and an authenticated Codex CLI. Check the tools before starting.</span>

```bash
python3 --version
tmux -V
codex --version
mkdir -p agents
```

<div v-if="zh">

创建 `agents/EMP_0001.md`，填入下方内容。如果文件已经存在，请换用未占用的编号，并同步修改后续命令。工作说明属于提示词，真实权限取决于启动器与主机设置。

</div>
<div v-else>

Create `agents/EMP_0001.md` with the following contents. If that file exists, use a free ID here and in the commands below. The instructions guide the worker. Its launcher and host settings determine actual permissions.

</div>

```markdown
---
name: reviewer
description: Review local project documentation
working_directory: ${REPO_ROOT}
launcher: codex
---

Review files in this project. Ask before editing files or running commands.
```

```bash
python3 .agents/skills/agent-manager/scripts/main.py doctor --deep
python3 .agents/skills/agent-manager/scripts/main.py list
```

<div v-if="zh">

应看到 `Doctor checks passed` 和名为 `reviewer` 的条目。首次启动前显示 `Stopped` 属于正常情况。检查工作目录，确认它指向你的项目。

</div>
<div v-else>

Look for `Doctor checks passed` and a `reviewer` entry. A new worker should be `Stopped`. Check that the working directory points at your project.

</div>

<h2 id="start-worker" tabindex="-1"><span v-if="zh">3. 启动并检查状态</span> <span v-else>3. Start and check the worker</span> <a class="header-anchor" href="#start-worker" :aria-label="zh ? '链接到3. 启动并检查状态' : 'Link to 3. Start and check the worker'"></a></h2>

<span v-if="zh">以下操作会启动真实的 Codex 会话，可能消耗模型额度。确认项目可信、启动器权限合适后再运行。</span> <span v-else>These commands start a real Codex session and may use model credits. Review the workspace and launcher permissions before proceeding.</span>

```bash
python3 .agents/skills/agent-manager/scripts/main.py start EMP_0001
python3 .agents/skills/agent-manager/scripts/main.py status EMP_0001
```

<h2 id="step-5-check-results" tabindex="-1"><span v-if="zh">4. 分配任务并核对结果</span> <span v-else>4. Assign a task and check the result</span> <a class="header-anchor" href="#step-5-check-results" :aria-label="zh ? '链接到4. 分配任务并核对结果' : 'Link to 4. Assign a task and check the result'"></a></h2>

<span v-if="zh">等待会话就绪后再分配任务。如果项目没有 README.md，请替换成存在的文档。</span> <span v-else>Wait for the session to be ready. If your project has no README.md, substitute an existing document.</span>

```bash
python3 .agents/skills/agent-manager/scripts/main.py assign EMP_0001 <<'TASK'
Read README.md. Quote one setup instruction, identify a missing prerequisite
and propose a one-sentence fix. Do not edit files.
TASK
python3 .agents/skills/agent-manager/scripts/main.py monitor EMP_0001 --follow
```

<div v-if="zh">

将返回的引文与原文件对照，确认修订建议可用。看到会话运行中只能说明进程已启动。按 `Ctrl+C` 退出监控，确认工作已保存后再停止智能体。

</div>
<div v-else>

Check the quote against the file and decide whether the proposed fix is useful. A running session alone does not confirm delivery. Press `Ctrl+C` to leave the monitor. After saving any work, stop the worker.

</div>

```bash
python3 .agents/skills/agent-manager/scripts/main.py stop EMP_0001
```

<h2 id="optional-add-more-skills" tabindex="-1"><span v-if="zh">可选步骤</span> <span v-else>Optional extensions</span> <a class="header-anchor" href="#optional-add-more-skills" :aria-label="zh ? '链接到可选步骤' : 'Link to Optional extensions'"></a></h2>

<span id="step-3-install-team-manager"></span>
<span id="step-4-create-a-team"></span>
<span id="optional-on-chain-protocol"></span>
<span id="next-steps"></span>

- [<span v-if="zh">安装团队管理技能并配置第二位成员</span> <span v-else>Install Team Manager and add a second worker</span>](/components/team-manager#usage)
- [<span v-if="zh">通过本地文件传递消息</span> <span v-else>Exchange messages through local files</span>](/components/team-chat)
- [<span v-if="zh">接入聊天渠道</span> <span v-else>Connect chat channels</span>](/components/fractalbot)
- [<span v-if="zh">管理团队目标</span> <span v-else>Track objectives</span>](/components/okr-manager)
- [<span v-if="zh">使用 envd 管理远程主机</span> <span v-else>Set up a remote host with envd</span>](/guide/envd-quickstart)
- [<span v-if="zh">使用 TypeScript SDK 查询测试网上的组织信息</span> <span v-else>Look up an organization on the testnet with the TypeScript SDK</span>](/protocol/sdk)

<h2 id="troubleshooting" tabindex="-1"><span v-if="zh">常见问题</span> <span v-else>Troubleshooting</span> <a class="header-anchor" href="#troubleshooting" :aria-label="zh ? '链接到常见问题' : 'Link to Troubleshooting'"></a></h2>

<div v-if="zh">

- **找不到技能**。确认在同一个项目目录执行了两条安装命令。用 `npx skills list` 查看实际安装路径。如果选择了其他安装目录，请调整示例路径。
- **缺少 tmux**。在 macOS 上执行 `brew install tmux`，在 Ubuntu 或 Debian 上执行 `sudo apt install tmux`。
- **检查未通过**。核对 `agents/` 和 `.agents/skills/`。前者保存智能体配置，后者保存技能。只用 Codex 时无需创建 `.claude/` 目录。
- **会话没有响应**。用 `tmux list-sessions` 查看真实会话名，检查启动器的登录状态、确认提示和项目路径。默认会话名为 `agent-emp-0001`，配置命名空间后会带前缀。

</div>
<div v-else>

- **Skill missing**. Run both installation commands in the same project. Check `npx skills list` and adjust paths if you selected a different installation directory.
- **tmux missing**. Use `brew install tmux` on macOS or `sudo apt install tmux` on Ubuntu or Debian.
- **Doctor fails**. Worker definitions live in `agents/` and installed skills in `.agents/skills/`. A Codex-only setup can ignore a missing `.claude/` warning.
- **No response**. Check `tmux list-sessions` for the actual session name. Inspect the launcher for sign-in or approval prompts and check the working directory. The default session is `agent-emp-0001`, with a prefix if you configured a namespace.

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
