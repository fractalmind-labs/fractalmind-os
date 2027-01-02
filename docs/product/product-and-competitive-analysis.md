# FractalMind OS 深度產品分析與全景競品報告

> **基準日期**：2027 年 1 月 1 日  
> **分析對象**：`fractalmind-labs/fractalmind-os`（`main` 分支，PRD v0.12、ADR v0.20、VitePress 文件與 monorepo 架構）  
> **分析範疇**：內部產品與架構深度診斷、三大象限 21 個競品與標準對標（本地多代理 OS / Web3 去中心化代理 / Agentic IAM）、Sui 鏈上與 Walrus 儲存經濟學試算、分階段演進建議。

---

## 1. 執行摘要與核心結論

FractalMind OS 佔據了 2027 年 AI Agent 基礎設施中一個極具辨識度的空白生態位：**「零業務後端、鏈上密碼學治理、本地優先（Local-First）執行」的分形多代理組織作業系統**。其核心設計——將 Sui 作為唯一權威狀態平面、嚴格隔離非特權渠道閘道（`fractalbot`）與 fail-closed 本地執行平面（`fractalmind-envd`）、並在 v0.20 階段明確拒絕發幣與雲端算力託管——在 2026 年至 2027 年初的市場演進中獲得了強烈的實證背書：

1. **Web2 競品的安全與擴展危機驗證了 FractalMind 的架構主張**：2026 年爆紅的本地代理閘道 **OpenClaw**（~355K Stars）遭遇 ClawHavoc（340+ 惡意技能）與 `CVE-2026-25253` 等嚴重信任邊界崩壞；與 FractalMind 定位最接近的 **Paperclip**（~126K Stars）亦爆發 `CVE-2026-41679`（YAML 匯入 RCE）以及單機 Postgres `heartbeat_runs` 在 15,000 筆執行後觸發 409 次全表掃描導致 OOM 崩潰。
2. **多代理組織經濟學缺口獲得實證**：Anthropic 2026 年 12 月針對 Claude Agent Teams 的實證研究顯示，缺乏預算與治理約束的共享任務板會在中位數 38 分鐘內耗盡 GitHub API 配額、產生規則膨脹並導致超過 75% 代理陷入群體錨定錯誤——這直接支持 FractalMind 的「`signal -> memory -> candidate OKR -> governance -> execution -> outcome -> evolution`」閉環與預算預留機制。
3. **Web3 競品的代幣退潮驗證了「零發幣」克制策略**：幾乎所有以代幣激勵驅動的 Web3 AI 代理平台在 2026 年均遭遇劇烈收縮（`ELIZAOS` 市值跌至 $1.46M / -99.5%、`OLAS` 減產後活躍代理腰斬至 321 個、`Virtuals` 30 天協議營收僅 $15.9K、Sui 生態同業 `Talus` 上線一年僅 18 個註冊代理與 `0 $US` 手續費）。

**核心挑戰與反轉觸發條件**：FractalMind OS 目前最大的威脅並非 Web3 專案，而是**零區塊鏈門檻的開源競品 Paperclip** 與**快速成為企業標準的 MCP OAuth 2.1 / Entra Agent ID / Auth0**。同時，FractalMind 自身仍面臨五項必須優先解決的架構與體驗瓶頸：**（1）>4 KiB 不可變鏈上 `EncryptedRecord` 的永久儲存成本**（65 KB 單筆約 0.50–0.97 SUI）、**（2）單一恢復碼 `FM1` 的永久鎖死與劫持競態風險**、**（3）Sui 公鏈中繼資料外洩與 90 天 GraphQL 索引視窗限制**、**（4）行動端背景休眠導致的審批與撤銷延遲**、以及**（5）極低開發者能見度**（目前 4 Stars、未設 GitHub Topics、跨 5 種語言的 monorepo 門檻）。

> **策略反轉觸發條件（Revisit Triggers）**：
> - 若 **Paperclip** 在 2027 年 Q2–Q3 完成分散式狀態後端重構與零信任加密審批，FractalMind 的「防 RCE + 無單機 DB 瓶頸」差異化視窗將大幅收窄，必須加速建立跨組織聯邦（Federation）與硬體級密碼學審計優勢。
> - 若單一組織月均產生超過 1,000 筆 32–65 KB 的執行日誌／成果證據，純 Sui 不可變物件儲存成本將快速突破單組織數百美元，屆時必須切換至 **Walrus Quilt 分層儲存**。
> - 若目標客群擴展至非加密原生的中小開發團隊，未導入 **Gas Sponsorship（代付）+ Passkey 輔助登入**將導致首日轉換率嚴重流失。

---

## 2. FractalMind OS 深度產品與架構剖析

### 2.1 產品定位與三平面架構檢視

`fractalmind-labs/fractalmind-os` 是由 `fractalmind-ai` 遷移整合的 Apache-2.0 公開 monorepo（Go 39.7%、TypeScript 34.2%、Python 13.7%、Move 6.1%、Rust 2.2%），以 `Build ASI Together.` 為願景，透過自相似的分形組織模型（個人組織 → 人與 Agent 團隊 → 子組織 → 組織聯邦）串聯三個獨立平面：

| 架構平面 | 核心模組 | 職責與邊界 |
| :--- | :--- | :--- |
| **Control / Authority Plane（控制與權威平面）** | `protocols/fractalmind-protocol`（Sui Move 合約，現於 Testnet） | 唯一持久權威來源，保存 `Organization`、`HumanIdentity`、`DeviceGrant`、`OKR`、`Approval`、`StandingPolicy`、`EncryptedRecord` 與撤銷紀錄。**不建置中心化業務後端或業務資料庫。** |
| **P2P Data / Execution Plane（執行與資料平面）** | `runtime/fractalmind-envd`、可選 Coordinator、本地轉接器（`tmux` / Claude Desktop / Codex App / Ollama） | 本機安全持有裝置私鑰，透過 `0600` Unix Socket / Windows Named Pipe 提供 JSON-RPC 2.0。嚴格區分 `Messages`、`Intents`、`Control Signals` 三類流量並產出執行回執。 |
| **Application Plane（應用與渠道平面）** | 統一 App（規劃採 React + Tauri + Capacitor）、`runtime/fractalbot`、`apps/openclaw-gateway-app`、`skills/` | 面向使用者的操作介面與多渠道訊息閘道。`fractalbot` 嚴格限定為非特權元件，**絕不授權或執行特權命令，也不把聊天室「同意」當作正式審批**。 |

### 2.2 核心競爭優勢（Genuine Moats）

1. **治理與執行邊界的密碼學硬隔離**：相較於主流代理框架把工具權限與對話上下文混在同一個進程內，FractalMind 將 `fractalbot` 降級為純訊息轉發層，並要求 `envd` 在執行 `Intent`（Agent 任務與特權命令）前對鏈上權威執行 **fail-closed 檢查 + 預算預留 + 寫入回執**；而 `Control Signals`（暫停）採「只收緊、不放寬」原則，離線時可依快取立即止血，恢復則須重新走完整 `Intent` 驗證。這在架構層面直接堵死了 Prompt Injection 透過聊天室誘騙授權的經典漏洞。
2. **跨層級一致的分形組織模型**：個人使用亦直接建立鏈上 `Organization`（不另設 `Space` 概念），讓單人工作區、團隊、子組織與外部組織聯邦共用同一套 OKR、權限、證據與記憶抽象，避免產品從個人版升級團隊版時出現資料結構斷層。
3. **Host 內發現與跨 Host 尋址的嚴格解耦**：PRD §8.4.1 明確區分「本機掃描納管」與「鏈上目錄授權協作」，配合 `FME2`（由組織金鑰經 HKDF-SHA256 派生並以 Host X25519 公鑰封裝的命令結果專用金鑰），確保單一執行主機無法反向推導組織根金鑰。
4. **Skills 生態先發與異質執行時期相容**：已有多項技能（`fractalmind-cli`、`okr-manager-skill`、`use-fractalbot-skill`、`agent-browser-skill` 等）在 [Skills Directory](https://www.skillsdirectory.com/skills/fractalmind-labs-fractalmind-cli) 獲得 **Grade A** 安全評級，且能直接納管 Claude Code、Codex App、Ollama 與 OpenClaw，具備「既有代理之上的治理控制層」潛力。

### 2.3 深層架構與產品風險診斷

| 風險維度 | 現況與具體瓶頸 | 潛在衝擊 |
| :--- | :--- | :--- |
| **1. 不可變鏈上儲存成本過高** | ADR v0.20 將 `FME1` 密文（上限 65,504 B）切分為 ≤16 KB 片段直接寫入 Sui 不可變 `EncryptedRecord`。因不可變物件無法觸發 Sui 99.99% 儲存退款，65 KB 單筆純位元組成本約 `0.498 SUI`（本地網實測達 `0.971 SUI`，約 $0.26–$0.51）。 | 高頻 OKR 更新、長記憶或執行證據將使鏈上成本迅速失控，阻礙團隊日常高頻使用。 |
| **2. 單一恢復碼 `FM1` 的極端風險** | 恢復碼 `FM1:<network>:<256-bit>:<checksum>` 採單一秘密設計，且恢復交易會原子遞增 `generation` 讓所有舊裝置即時失效；此外撤銷裝置時僅對新金鑰重包（`O(N)`），舊裝置仍可解密撤銷前歷史內容（無 Forward Secrecy）。 | 遺失 `FM1` 且遺失最後裝置即**永久鎖死組織**；`FM1` 外洩則會引發**惡意劫持與反鎖競態**。大型組織裝置數增加時，撤銷重包開銷呈線性成長。 |
| **3. 零後端與 Sui 索引/爭用現實的衝突** | Sui 已於 2026 年下半年停止公網 JSON-RPC 轉向 gRPC/GraphQL；但全節點 gRPC 僅保留 **14 epochs**，GraphQL 僅保留 **90 天**事件／交易視窗（自建通用 Indexer 需 8C/32GB RAM + **~8.2 TB** Postgres）。同時 `HumanIdentity` 作為 Shared Object，在多裝置／多代理並發寫入時會觸發 Mysticeti 物件版本爭用。 | 「零後端」在超過 90 天歷史審計查詢時將面臨斷層，被迫依賴第三方歸檔節點或昂貴的本機全量同步。 |
| **4. 公鏈中繼資料外洩與行動端休眠** | `FME1/FME2` 保護正文但不隱藏鏈上信封：組織成員數、裝置增刪頻率、密文位元組大小、`Intent` 與暫停指令的發送時間全數公開。行動端方面，iOS 背景重新整理僅 ~30 秒且易被系統節流，Android `WorkManager` 最短間隔 15 分鐘。 | 競爭對手可透過鏈上流量分析推估團隊作息與專案活躍度；無輕量 Push Wakeup 機制時，手機端審批通知與緊急撤銷將嚴重延遲。 |
| **5. 開發者推廣漏斗與生態隔離風險** | GitHub 僅 4 Stars、未設 Topics；monorepo 同時橫跨 Go、TS、Python、Move、Rust 五種語言，貢獻門檻極高。且儲存庫包含 `apps/openclaw-gateway-app`，若未嚴格沙盒隔離，OpenClaw 生態的供應鏈漏洞可能波及 FractalMind。 | 難以自然吸引開源社群採用，容易在與 Paperclip 的心智爭奪戰中失去先機。 |

---

## 3. 全景競品對標分析（2027 年 1 月基準）

FractalMind OS 橫跨三個競爭象限。以下針對各象限代表競品進行同維度對標。

### 3.1 第一象限：本地優先與多代理作業系統 / 編排框架

| 維度 | OpenClaw | Claude Code / Desktop / MCP | OpenAI Codex App / SDK | LangGraph | CrewAI | MS Agent Framework 1.0 | **Paperclip（頭號直接競品）** | Devin (Cognition) | Linear Agents |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **核心定位** | 自託管個人 AI 代理閘道（50+ 訊息渠道） | 專有編碼代理 CLI/桌面端 + 開放 MCP/Skills | 整合至 ChatGPT 桌面的多代理指揮中心 + CLI | 開源有狀態圖編排框架 | 角色分工型多代理快速原型框架 | 整合 AutoGen 與 Semantic Kernel 的企業 LTS SDK | **開源 AI 原生公司編排器**（組織圖、預算、心跳） | 託管雲端軟體工程代理 | 產品規劃與議題追蹤內建代理平台 |
| **目標客群** | 個人極客、Mac Mini / VPS 自託管者 | 個人開發者至大型企業工程團隊 | 個人開發者、企業（Cisco 等） | 生產級代理工程團隊 | 獨立開發者、快速原型團隊 | 採用 Azure / Entra ID 的 .NET/Python/Go 企業 | **創辦人、獨立營運者、多代理團隊** | 工程團隊與企業 | 現代軟體產品與研發團隊 |
| **控制 / 執行 / 狀態架構** | 單一 Node.js Gateway (`127.0.0.1:18789`) + SQLite + 明文 `MEMORY.md` | 雲端模型 + 本地 CLI/Agent Teams (tmux) + Skills over MCP | 桌面 App + Git worktree 平行隔離 + 雲端 30 分鐘背景任務 | Python/TS 狀態機圖 + 可插拔 Checkpointer (Redis/DB) | 順序/階層角色 Crew（每次呼叫注入人設） | 事件驅動圖 + YAML 宣告式代理 + A2A/MCP/Ollama | Node.js + React + **Postgres** (`heartbeat_runs` 23 FK) + 異質轉接器 | 託管雲端 Linux 沙盒 + 多人協作會話 | 雲端 SaaS 資料庫 + MCP / Webhook |
| **組織 / OKR 與預算治理** | 無原生組織圖、OKR 或預算控制 | 團隊/企業支出上限，無原生 OKR 階層 | 企業操作邊界，無原生 OKR/組織圖 | 顯式圖邊緣人工審批，無組織/OKR 模型 | Manager/Worker 角色，無企業 OKR 帳本 | 五種多代理模式 + HITL，無原生 OKR | **高度重疊**：組織圖、Goal Ancestry、審批回滾、預算追蹤 | 3 級額度與集中計費，無組織圖/OKR | Initiatives/Cycles/子團隊，無代理心跳預算 |
| **安全、身份與權限模型** | 單一信任邊界、以啟動者 OS 權限執行、明文憑證、技能無沙盒 | OS/容器沙盒 + MCP OAuth + 人工確認 + 企業 SSO | 沙盒權限 + Git worktree 隔離 + 企業 SSO | 安全與密鑰由營運者自管 | 安全由營運者自管；雲端版供企業控制 | Azure Key Vault + Entra ID + 審計日誌 | 自託管 RBAC/規則審批，但 `local_trusted` 曾有隱式信任漏洞 | 託管 VM + SAML/OIDC SSO | SSO/SCIM/IP 限制/審計日誌 |
| **生態、聲量與商業模式** | **MIT**；~355K Stars、3.2M 活躍用戶；託管 $19/月起 | 專有（MCP 開源）；~$1B ARR；Pro $20 至 Ultra $200/月 | 專有；1M+ 開發者；Go $8 至 Pro $200/月（Token 計費） | **MIT**；46K+ Stars；LangSmith $39/席/月起 | **MIT**；61K+ Stars；雲端 $25–$99/月、企業約 $60K/年 | **MIT**；承接 AutoGen (50.4K) + SK (26K)；帶動 Azure | **MIT**；**126K Stars**、20.9K Forks；`clipmart` 市集 | 專有；Pro $20、Teams $80/月（最多 100 人）+ 額度 | 專有；Basic $10、Business $16/人/月 + 代理按量計費 |
| **2026–2027 實戰痛點與失靈模式** | **嚴重安全危機**：ClawHavoc（340+ 惡意技能竊密）、`CVE-2026-25253` (ClawBleed)、明文記憶外洩 | 帳單失控（重度用戶 $500–$2K/月）；2026/12 研究證實多代理共享板 38 分鐘耗盡 API 且 >75% 群體錯錨 | Token 計費不可預測；模型與 API 頻繁淘汰（2026/10 退役多代模型） | 樣板程式碼多、學習曲線陡；Redis 持久化需手動加固 | 人設提示詞多耗 18% Token；階層模式易在邊緣案例跳過合規關卡 | AutoGen 封存導致生態遷移陣痛；YAML 仍缺密鑰託管 | **重大 RCE 與 DB 崩潰**：`CVE-2026-41679` (YAML 匯入 RCE)、`GHSA-xfqj-r5qw-8g4j`；15K 筆心跳觸發 409 次全表掃描 OOM | 專有黑盒雲端，無本地資料主權 | 免費版 250 議題硬上限，AI 代理額外按量收費 |

**關鍵洞見**：
- **Paperclip**（[github.com/paperclipai/paperclip](https://github.com/paperclipai/paperclip)）是 FractalMind OS 最必須正面回應的對手。它以 MIT 授權和零區塊鏈門檻拿到 126K Stars，證明「心跳 + 組織圖 + 目標血緣 + 預算控制 + 異質代理轉接」已是真實剛需。FractalMind 的突破口在於主打**「Paperclip 的零信任、無單點資料庫升級版」**——直接用 Sui 密碼學授權與 `envd` 隔離解決 Paperclip 的隱式信任 RCE（[Oasis Security](https://www.oasis.security/blog/paperclip-agent-vulnerabilities)）與單機 Postgres 心跳表崩潰（[Paperclip Issue #958](https://github.com/paperclipai/paperclip/issues/958)）。
- **OpenClaw**（[SentinelOne](https://www.sentinelone.com/cybersecurity-101/data-and-ai/openclaw-security-risks/)、[Aviatrix](https://aviatrix.ai/threat-research-center/openclaw-2026-clawhub-malicious-skills/)）應被定位為**「受控納管的底層渠道/執行元件」**而非平等對手：FractalMind 可透過 `openclaw-gateway-app` 承接其龐大個人用戶群，但必須在文件與程式碼中明示其處於非特權邊界之外，以防安全信任污染。

### 3.2 第二象限：Web3 去中心化代理網路與 Sui 生態同業

| 維度 | ElizaOS (原 ai16z) | Olas (Autonolas) | ASI Alliance (Fetch.ai / SNET) | Virtuals Protocol | Talus Network (Sui) | Atoma Network (Sui) | Walrus + Seal (Sui 基建) |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **核心定位** | 轉向 `OWNER+AGENT` 的開源代理執行時期 | 共同擁有的自治代理服務協議與市集（Pearl） | `uAgents` / Agentverse 代理發現與商業網路 | AI 代理代幣發射台與代理商務協議（ACP） | Sui Move 鏈上 DAG 工作流與預測遊戲代理 | Sui 隱私保護 TEE 去中心化推論層 | Sui 原生去中心化 Blob 儲存（`Quilt`）+ Move 門檻加密 |
| **架構與底層鏈** | 跨鏈（Solana/EVM/BSC）；本地/Eliza Cloud + `@elizaos/vault` | 多鏈（**Gnosis 佔 94.9% 交易**）；NFT 註冊 + 本地 Pearl 節點 | Fetch.ai / Cosmos + BSC；Python `uAgents` + 託管 Agentverse | Base 為主 + Solana；BondingV5 + `G.A.M.E.` 引擎 | **Sui** Move DAG (**Nexus**) + 4 白名單 Leader + Walrus 日誌 | **Sui** 結算 + 鏈下硬體 TEE GPU 節點 | **Sui** 物件控制 + 糾刪碼儲存節點 + Seal 門檻金鑰伺服器 |
| **組織 / OKR 治理** | `OWNER+AGENT` 角色分離；無企業 OKR 階層 | `veOLAS` 鏈上 DAO 治理（門檻提至 250K veOLAS）；無企業 OKR | 無原生組織/OKR；聯盟治理已於 2025/10 破裂 | `Virtual DAO` 獎勵治理；無企業 OKR | 鏈上 DAG 狀態 + 質押驗證；無人類 OKR 審批面 | 無組織/OKR 治理（專注推論結算） | 可組合基元：Seal 透過 Move `seal_approve*` 執行自訂策略 |
| **2026–2027 聲量與經濟現況** | `ELIZAOS` 市值 **$1.46M**（-99.5%）；路線圖分歧、子專案關閉 | `OLAS` 市值 **$9.64M**（-99.6%）；19.99M 累計交易但季手續費僅 **$820+**；**321 個日活代理** | `FET` 市值 $165M–$209M；`uAgents` ~1.6K Stars；Ocean 退出引發集體訴訟威脅 | `VIRTUAL` 市值 $199.9M；30 天交易量由 $1.18B 累計跌至 **$167K**、營收 **$15.9K**、持幣者分潤 **$0** | 募資 >$10M（含 Sui/Walrus）；`US` 市值 $6.3–$7.8M（-88.5%）；僅 **18 個註冊代理**、**`0 $US`** 優先費 | 2024/12 上線主網 Alpha，2026 公開營收與用量數據缺乏透明度 | `WAL` 市值 ~$50M；已承載 >1,400 萬 Blobs；$0.023/GB/月美元計價 |
| **對 FractalMind 的啟示** | 本地硬體最佳化與 SLSA/SBOM 供應鏈安全值得借鏡 | **補貼懸崖警示**：排放 APR 由 100%+ 降至 ~5% 後日活代理腰斬，證實純工具價值才永續 | 託管中繼可降公網 IP 門檻，但中心化 API Key 削弱去中心化 | 證明投機型代理代幣週期極短，不適合企業/開發者長期工作流 | `Talus Vision` 審計瀏覽器值得參考；其未銷毀 `UpgradeCap` 與閉源組件引發信任危機 | 可作為 FractalMind 未來可選的隱私雲端推論後端（互補非競爭） | **高度互補**：`Walrus Quilt` 可解決 >4 KB 鏈上儲存成本；`Seal` 須留意官方不建議存高敏密鑰之警語 |

### 3.3 第三象限：Agentic IAM 與人機協同治理標準

| 標準 / 平台 | 2027 年 1 月狀態 | 身份與委派模型 | 人類審批（HITL）機制 | 相對 FractalMind OS 的關鍵缺口 |
| :--- | :--- | :--- | :--- | :--- |
| **MCP Authorization** ([Spec](https://modelcontextprotocol.io/specification/draft/basic/authorization)) | 2026-07-28 無狀態草案；OAuth 2.1 + CIMD（取代僅 4% 支援的 DCR） | 傳輸層 OAuth 2.1 + PKCE + RFC 9207 `iss` 驗證 | `WWW-Authenticate` 動態升權與 URL-mode elicitation | **僅限傳輸層**：無法防範 Tool Poisoning / Confused Deputy，亦無離線可驗證的人類意圖密碼學回執。 |
| **Auth0 for AI Agents / Okta XAA** ([Auth0](https://auth0.com/docs/ai-agents-mcp), [Okta](https://www.okta.com/blog/product-innovation/secure-ai-agents-okta-xaa/)) | 生產就緒；2026/12 新增第三方 IdP `ID-JAG` 支援 | Agent as Principal + Auth0 FGA + 跨應用 `ID-JAG` | **CIBA** 非同步推播至獨立受信任手機審批（脫離對話框） | **完全中心化 SaaS 信任邊界**，無法零後端／本地優先運作，且 IdP 持有所有策略與審計權。 |
| **Microsoft Entra Agent ID** ([Microsoft Learn](https://learn.microsoft.com/en-us/entra/agent-id/whats-new-agent-id)) | **GA**（2026 年 11–12 月） | Agent Identity Blueprint + 強制綁定人類 Sponsor 與技術 Owner | 條件式存取 + 高風險自動阻斷 + 過度授權偵測 | 高度綁定 **M365 E7 / Agent 365** 企業授權，無對租戶管理員透明的 E2EE 內容隱私。 |
| **Arcade.dev / Permit.io** ([Arcade](https://www.arcade.dev/blog/ai-agent-authentication-authorization/), [Permit](https://www.permit.io/blog/human-in-the-loop-for-ai-agents-best-practices-frameworks-use-cases-and-demo)) | 生產就緒 | 每次工具呼叫綁定已驗證使用者的 OAuth / ReBAC 策略 | 框架暫停（如 LangGraph `interrupt()`）+ 閘道角色審批 | 若執行時期繞過閘道即失效；缺乏去中心化防竄改帳本與加密載荷封裝。 |
| **ERC-8004 (Trustless Agents)** ([EIP-8004](https://eips.ethereum.org/EIPS/eip-8004), [Concordium Study](https://www.concordium.com/article/erc-8004-explained-what-it-solves-and-the-gap-it-leaves)) | Draft EIP，已部署於 Ethereum/Base/BSC 主網 | Identity (ERC-721) + Reputation + Validation 三單例註冊表 | **不在範疇內**（僅處理公開發現與信譽） | 2026/08 實證研究顯示 **Base 上 90.6%、Ethereum 上 73.5%** 評論者涉協同 Sybil 攻擊，僅 **3–15%** 代理提供存活端點，缺乏可問責的人類綁定。 |

**關鍵洞見**：Auth0 的 **CIBA**（將審批脫離代理對話框、送至獨立裝置）在安全哲學上與 FractalMind（`fractalbot` 聊天同意無效、必須由持 `DeviceGrant` 的裝置簽署）不謀而合；但市場上的外部 SaaS 工具串接正快速向 **MCP OAuth 2.1 + CIMD** 收斂。FractalMind 若能讓 `envd` 成為「**先驗鏈上 `Intent`，再代管並放行 MCP OAuth Token**」的本地策略閘道，就能同時保有去中心化治理護城河與整個 MCP 工具生態。

---

## 4. Sui 基礎設施經濟學與技術基元評估

以 2027 年 1 月 1 日現貨價格基準：**`SUI ≈ $0.530 USD`**（[CoinGecko](https://www.coingecko.com/en/coins/sui)）、**`WAL ≈ $0.0174 USD`**（[CoinGecko WAL](https://www.coingecko.com/en/coins/walrus-2)），對比 FractalMind ADR v0.20 的鏈上儲存成本與 Walrus 方案：

### 4.1 儲存成本單位經濟學比較表

| 載荷大小 | Sui 主網純位元組公式（76 MIST/unit，一次性不可退） | FractalMind 本地網實測（一次性不可退） | Walrus Standalone Blob（含 64 MB 固定中繼資料，按年計） | **Walrus `Quilt`（600 Patches 批次攤提，按年計）** | 結論與建議門檻 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **256 B** | `0.001946 SUI` ($0.0010) | `0.011325 SUI` ($0.0060) | ~$0.0177 / 年（浪費 64 MB 空間） | ~$0.00011 / 年 | **保留 Sui 鏈上**：便宜、零外部節點依賴、無須續期。 |
| **4 KiB** | `0.031130 SUI` ($0.0165) | `0.037974 SUI` ($0.0201) | ~$0.0177 / 年 | ~$0.00011 / 年 | **保留 Sui 鏈上（臨界點）**：適合關鍵 OKR 摘要與審批憑證。 |
| **32 KiB** | `0.249037 SUI` ($0.1320) | `0.342274 SUI` ($0.1814) | ~$0.0177 / 年 | ~$0.00011 / 年 | **轉移至 Walrus `Quilt`**：鏈上僅存 32 B 雜湊與 Patch ID。 |
| **65,504 B** | `0.497830 SUI` ($0.2639) | `0.971452 SUI` ($0.5149) | ~$0.0177 / 年（約 15–29 年回本） | **`$0.000111 / 年`**（降低 2,000× 以上） | **強烈建議轉移至 Walrus `Quilt`**：且突破 65 KB 單筆上限（最大 13 GB）。 |

> **Walrus 實作注意事項**：
> 1. **切勿直接逐筆上傳小檔案至 Walrus Standalone**，否則每筆均需負擔 64 MB 編碼中繼資料（[Walrus Storage Costs](https://docs.wal.app/docs/system-overview/storage-costs)）；必須使用 **Walrus `Quilt`**（單一 Quilt 最多打包 666 個獨立定址 Patch，將 10–100 KiB 成本降低 104×–409×，[Walrus Quilt Docs](https://docs.wal.app/docs/system-overview/quilt)）。
> 2. **2 年續期上限與共享生命週期**：Walrus 最長單次購買 53 epochs（~2 年），且同一 Quilt 內的 Patch 共用生命週期，需由 `envd` / Coordinator 定期觸發續期檢查。

### 4.2 其他 Sui 原生基元採用建議

| Sui 基元 | 建議採用程度 | 具體用法與權衡取捨 |
| :--- | :--- | :--- |
| **Sui Passkeys (SIP-9)** ([Docs](https://docs.sui.io/develop/cryptography/passkeys)) | **強烈建議採用（P0）** | 以 WebAuthn (`secp256r1`) 作為原生 `DeviceGrant` 簽章裝置或 **M-of-N 恢復因子**（搭配 `FM1`），**完全不破壞零後端原則**（無須 Salt/Proving 伺服器）。須遵照官方警示：不可僅靠單一硬體 Passkey 作為唯一恢復手段。 |
| **Sponsored Transactions（Enoki / 自託管 Sponsor）** ([Docs](https://docs.sui.io/develop/transaction-payment/sponsor-txn)) | **建議可選整合（P0/P1）** | 消除非加密用戶首次建立 `HumanIdentity` 與日常 `Intent` 的買幣門檻（Sui 平均 Gas 僅 ≤0.003 SUI/tx）。為守住去中心化底線，應設計為**可插拔 Sponsor 端點**，並保留用戶自付 SUI 的完整退路；同時需防範 Gas 耗盡 DoS。 |
| **Sui Seal** ([Docs](https://docs.sui.io/sui-stack/seal/)) | **謹慎評估（P2 可選）** | 可用 Move `seal_approve*` 取代手動 `O(N)` 裝置 X25519 重包。但會將信任模型從純端對端加密轉為 `t-of-n` 金鑰伺服器／MPC 誠實假設，增加離線可用性風險；且官方明示 **不可用於錢包私鑰、PHI 或高敏感機密**。若採用，Move 套件必須不可升級或設時間鎖。 |
| **Sui zkLogin** ([Docs](https://docs.sui.io/sui-stack/zklogin-integration/zklogin)) | **暫不建議作為核心（低優先）** | 強依賴 Salt 服務與 Proving 服務，直接打破零後端純度，且 Sui 官方指出因依賴外部 OAuth 簽章，未來後量子升級難度高於原生金鑰。 |

---

## 5. 分階段產品與 GTM 策略建議（Actionable Roadmap）

### P0（0–30 天）：敘事破局、體驗止血與安全邊界加固

1. **重塑 GitHub 門面與差異化定位**：
   - 立即補齊儲存庫 Topics（如 `ai-agents`、`multi-agent`、`agent-os`、`sui`、`local-first`、`mcp`、`okr`、`zero-trust`），並在 `README.md` 與 `docs/site/docs/why.md` 頂部增加與 **Paperclip / OpenClaw / MCP** 的直白對比表——將敘事從偏抽象的 `Build ASI Together.` 補強為開發者一眼能懂的痛點解方：**「Zero-Trust, Zero-Backend Multi-Agent OS：解決多代理失控、RCE 權限越界與單機資料庫崩潰」**。
2. **升級 `FM1` 單一恢復碼為「Passkey + FM1 雙軌／門檻恢復」**：
   - 引入 **Sui Passkeys (SIP-9)** 作為額外裝置簽章與 M-of-N 恢復因子，並針對 `generation` 遞增的緊急恢復加入可配置的冷卻／告警機制，消除單點遺失永久鎖死與外洩反鎖競態。
3. **提供「零買幣」開發者首體驗**：
   - 在 `fm` CLI 與統一 App 中內建可插拔的 **Sponsored Transaction（Testnet 免費代付 + 可自架 Sponsor）** 選項，讓開發者在 3 分鐘內完成 `Organization` 建立與第一個 OKR 跑通，而不必先研究錢包與水龍頭。
4. **明文化 `openclaw-gateway-app` 安全隔離契約**：
   - 鑒於 OpenClaw 2026 年的供應鏈與 WebSocket 漏洞紀錄，明確將 `openclaw-gateway-app` 歸類於與 `fractalbot` 同級的非特權應用層，強制其所有高權限操作必須經 `envd` 的鏈上 `Intent` 驗簽與預算檢查。

### P1（30–90 天）：分層儲存、MCP 橋接與系統擴展性

1. **落地「Sui 索引 + Walrus Quilt 密文」分層儲存架構**：
   - 維持 `≤ 4 KiB` 的治理狀態、OKR 指標與審批決定在 Sui 鏈上；將 `> 4 KiB` 的長記憶、執行日誌與成果證據改以 AES-256-GCM 加密後批次寫入 **Walrus `Quilt`**，鏈上僅記錄內容雜湊與 Patch ID，將單筆 65 KB 成本降低三個數量級並解除 65 KB 上限。
2. **在 `envd` 內建 MCP OAuth 2.1 Policy Bridge**：
   - 順應 2026–2027 年外部工具全面轉向 **MCP OAuth 2.1 + CIMD** 的趨勢，讓 `envd` 擔任本地 MCP 授權閘道：外部代理（Claude Code / Codex App / OpenClaw）呼叫高風險 MCP 工具時，須由 `envd` 先核驗鏈上 `StandingPolicy` 或等待人類透過 `DeviceGrant` 簽署 `Intent`，核准後再以受限 Token 放行。
3. **解決 Shared Object 爭用與 90 天歷史索引缺口**：
   - 審查 `HumanIdentity` 與 `Organization` 的 Move 物件結構，將高頻寫入的 `Run` / `Evidence` / `Receipt` 拆分為獨立 Owned Object 或動態分片，避免 Mysticeti 共識爭用。
   - 針對 Sui GraphQL 90 天滾動視窗限制，在 `envd` / App 內建加密本機 SQLite 快取與匯出／點對點同步機制，確保無需中心化後端也能保留跨年審計紀錄。
4. **行動端無明文 Push Wakeup 中繼**：
   - 針對 iOS 30 秒背景視窗與 Android 15 分鐘 WorkManager 限制，提供極簡、無狀態的 Push Wakeup Relay（僅推送「有新鏈上事件待拉取」的加密喚醒訊號，不接觸任何組織資料），確保手機端能即時收到 `Approval` 請求與 `Control Signal` 撤銷通知。

### P2（3–6 個月）：企業級擴展與生態護城河

1. **推出開箱即用的「組織藍圖（Org Blueprints）」與遷移工具**：
   - 參考 Paperclip `clipmart` 與 `companies` 的成功增長飛輪，提供針對研發團隊、內容團隊、量化／自動化團隊的標準 OKR + `StandingPolicy` + Skills 組合模板，以及從 GitHub Projects / Paperclip 匯入設定的 `fm migrate` 工具。
2. **演進大型組織金鑰輪換協定**：
   - 當單一組織的活躍裝置與主機數超過數十台時，評估導入 **MLS（Messaging Layer Security，RFC 9420）** 樹狀金鑰協定取代現有 `O(N)` 逐裝置重包，並為敏感工作區提供可選的 Forward Secrecy 與鏈上密文填充（Padding）以緩解中繼資料分析。
3. **強化公開安全背書**：
   - 針對 `fractalmind-protocol`（Move 合約，包含確認 `UpgradeCap` 治理策略）與 `envd` 權限檢查路徑進行公開安全審計，並在官網發布獨立的《FractalMind Zero-Trust Threat Model》白皮書，將「安全與可驗證治理」固化為相較所有 Web2/Web3 競品的第一心智標籤。
