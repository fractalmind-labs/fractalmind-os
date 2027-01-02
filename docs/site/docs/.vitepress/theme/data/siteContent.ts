export interface NavItem {
  label: string
  href: string
  external?: boolean
}

export interface HeroDepth {
  index: number
  code: string
  label: string
  readout: string
}

export interface PlaneSpec {
  id: 'application' | 'authority' | 'execution'
  index: string
  code: string
  title: string
  subtitle: string
  thesis: string
  guarantees: string[]
  boundary: string
}

export interface LoopStage {
  num: string
  name: string
  boundary: string
  owner: string
  summary: string
  trace: string
}

export interface StackRow {
  num: string
  name: string
  surface: string
  summary: string
  href: string
}

export interface CodeTab {
  id: string
  label: string
  title: string
  subtitle: string
  filename: string
  lang: string
  summary: string
  code: string
  docHref: string
  docLabel: string
}

export interface ChainRecord {
  label: string
  role: string
  address: string
  explorerUrl: string
}

/** released: in a published download. main: in the source, not in a download.
 * building: its issue is open. Move a fact only when its source shows it. */
export type ValueState = 'released' | 'main' | 'building'

export interface FlagshipLocale {
  nav: {
    links: NavItem[]
    cta: string
  }
  hero: {
    status: string
    titleTop: string
    titleBottom: string
    subtitle: string
    ctaPrimary: string
    ctaSecondary: string
    depthPrompt: string
    depths: HeroDepth[]
  }
  value: {
    eyebrow: string
    title: string
    subtitle: string
    checkLabel: string
    stateLabels: Record<ValueState, string>
    items: {
      name: string
      promise: string
      facts: { state: ValueState; text: string; source: string; href: string }[]
    }[]
    pathsTitle: string
    paths: { title: string; get: string; needs: string; cta: string; href: string }[]
    pathsNote: string
  }
  manifesto: {
    metrics: { value: string; label: string; href: string }[]
  }
  appShowcase: {
    eyebrow: string
    title: string
    subtitle: string
    windowTitle: string
    demoLabel: string
    tabs: { id: 'intent' | 'org' | 'mesh'; label: string }[]
    intentView: {
      orgLabel: string
      hostLabel: string
      title: string
      capabilityLabel: string
      capabilityValue: string
      budgetLabel: string
      budgetValue: string
      stopLabel: string
      stopValue: string
      vaultLabel: string
      vaultValue: string
      signBtn: string
      verifyingBtn: string
      verifiedBtn: string
      resetBtn: string
      steps: { label: string; detail: string }[]
    }
    orgView: {
      title: string
      subtitle: string
      rootName: string
      rootMeta: string
      childName: string
      childMeta: string
      agents: { name: string; runtime: string; status: string }[]
    }
    meshView: {
      title: string
      subtitle: string
      channelsLabel: string
      channels: string[]
      gatewayLabel: string
      runtimesLabel: string
      runtimes: { id: string; name: string; transport: string; stop: string }[]
    }
  }
  spatialPlanes: {
    eyebrow: string
    title: string
    subtitle: string
    guaranteesLabel: string
    boundaryLabel: string
    overviewCta: string
    deploymentCta: string
    planes: PlaneSpec[]
    placementTitle: string
    onChainCol: string
    offChainCol: string
    placementRows: { onChain: string; offChain: string }[]
    axiom: string
  }
  loopAndStack: {
    loopEyebrow: string
    loopTitle: string
    loopSubtitle: string
    stages: LoopStage[]
    stackEyebrow: string
    stackTitle: string
    stackRows: StackRow[]
  }
  terminalAndProof: {
    termEyebrow: string
    copyLabel: string
    copiedLabel: string
    manualLabel: string
    tabs: CodeTab[]
    proofEyebrow: string
    proofTitle: string
    proofSubtitle: string
    stageNote: string
    copyId: string
    copiedId: string
    viewScan: string
    explorerCta: string
    records: ChainRecord[]
  }
  whyPage: {
    eyebrow: string
    titleTop: string
    titleBottom: string
    subtitle: string
    ctaPrimary: string
    ctaSecondary: string
    compareEyebrow: string
    compareTitle: string
    leftCol: string
    rightCol: string
    comparisons: { old: string; fm: string }[]
    principlesEyebrow: string
    principlesTitle: string
    principles: { num: string; title: string; summary: string; anchor: string }[]
    scenariosEyebrow: string
    scenariosTitle: string
    scenarios: { num: string; tag: string; title: string; summary: string; proof: string }[]
  }
  footer: {
    eyebrow: string
    title: string
    subtitle: string
    ctaPrimary: string
    ctaSecondary: string
    tagline: string
    cols: { heading: string; links: NavItem[] }[]
    legal: string
  }
}

const progressExample = `import { weightedProgress } from './dist/index.js'

const progress = weightedProgress([
  { progress: 1, weight: 2n },
  { progress: 0.25, weight: 1n },
])

if (progress !== null) console.log(progress * 100 + '%')`

export const SITE_CONTENT: Record<'en' | 'zh', FlagshipLocale> = {
  en: {
    nav: {
      links: [
        { label: 'Why', href: '/why' },
        { label: 'Architecture', href: '/architecture/overview' },
        { label: 'Docs', href: '/guide/what-is-fractalmind' },
        { label: 'Explorer', href: 'https://fractalmind-labs.github.io/fractalmind-os/explorer/', external: true },
      ],
      cta: 'Get Started',
    },
    hero: {
      status: 'Open-source agent OS',
      titleTop: 'Build ASI',
      titleBottom: 'Together',
      subtitle: 'For developers who already work with AI agents. Today you can have an agent on your own computer review a project, then check its answer yourself.',
      ctaPrimary: 'Connect your tools',
      ctaSecondary: 'See a real delivery',
      depthPrompt: 'Explore the fractal model',
      depths: [
        { index: 0, code: 'L0', label: 'Single Agent', readout: 'Run a worker with local memory and tools.' },
        { index: 1, code: 'L1', label: 'Agent Team', readout: 'Delegate tasks and share results between agents.' },
        { index: 2, code: 'L2', label: 'Organization', readout: 'Set roles, permissions and goals.' },
        { index: 3, code: 'L3+', label: 'Federation', readout: 'Connect organizations through shared governance.' },
      ],
    },
    value: {
      eyebrow: 'OWN · GROW · COLLABORATE',
      title: 'Build your own AI organization.',
      subtitle: 'For developers who already run AI agents on real projects. Every line below says whether you can use it today and links to its record.',
      checkLabel: 'What you can check',
      stateLabels: { released: 'In v0.2.3', main: 'In the source', building: 'In development' },
      items: [
        {
          name: 'Own',
          promise: 'Your hosts, your tools, your records.',
          facts: [
            { state: 'released', text: 'Run agents on your own Mac and decide what each one may do.', source: 'App v0.2.3', href: 'https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3' },
            { state: 'released', text: 'Get your identity and organization back on a new device with one recovery code.', source: 'App v0.2.3', href: 'https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3' },
            { state: 'building', text: 'Hand unfinished work to another tool.', source: '#171', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/171' },
            { state: 'building', text: 'Take your goals and evidence away as a readable package.', source: '#175', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/175' },
          ],
        },
        {
          name: 'Grow',
          promise: 'What worked once is confirmed, corrected and used again.',
          facts: [
            { state: 'main', text: 'Keep working methods as skills and Markdown files in your own repository.', source: 'Quick Start', href: '/guide/quick-start' },
            { state: 'building', text: 'Save a method from work you accepted, then reuse or revise it.', source: '#172', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/172' },
            { state: 'building', text: 'Measure whether ten similar tasks get easier. No result yet.', source: '#174', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/174' },
          ],
        },
        {
          name: 'Collaborate',
          promise: 'Someone else checks the same result by the same standard.',
          facts: [
            { state: 'released', text: 'Execution and acceptance are separate. A goal is done when a person accepts it.', source: 'App example', href: '/guide/app-example' },
            { state: 'building', text: 'A second agent reviews the same patch and returns it with reasons.', source: '#165', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/165' },
            { state: 'building', text: 'Two organizations exchange only what a review needs.', source: '#127', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/127' },
          ],
        },
      ],
      pathsTitle: 'Two ways to start',
      paths: [
        {
          title: 'Connect the tools you have',
          get: 'A local agent reviews your README and you check its answer. Runs in your terminal.',
          needs: 'Node.js 22+, tmux and a signed-in Codex CLI. No wallet.',
          cta: 'Quick Start',
          href: '/guide/quick-start',
        },
        {
          title: 'See a real delivery',
          get: 'Follow one goal from approval to evidence and human acceptance. Then try the App yourself.',
          needs: 'Reading needs nothing. The App preview needs an Apple silicon Mac and test SUI.',
          cta: 'App example',
          href: '/guide/app-example',
        },
      ],
      pathsNote: 'The two are timed and counted separately. This site collects no usage data.',
    },
    manifesto: {
      metrics: [
        { value: '8 levels', label: 'Maximum organization depth', href: '/architecture/fractal-model' },
        { value: '3 planes', label: 'Application, authority and execution', href: '/architecture/overview' },
        { value: '6 channels', label: 'From Telegram to Slack', href: '/components/fractalbot' },
        { value: '6 runtimes', label: 'Desktop clients and local workers', href: '/components/applications' },
      ],
    },
    appShowcase: {
      eyebrow: 'FractalMind App · Alpha',
      title: 'Who can approve a release?',
      subtitle: 'An agent reviews the code. The team tests it. Try approving the release and see how FractalMind checks permissions.',
      windowTitle: 'FractalMind / SuLabs',
      demoLabel: 'Simulation',
      tabs: [
        { id: 'intent', label: 'Approval' },
        { id: 'org', label: 'Organization' },
        { id: 'mesh', label: 'Routing' },
      ],
      intentView: {
        orgLabel: 'ORGANIZATION',
        hostLabel: 'TARGET HOST',
        title: 'Run release checks',
        capabilityLabel: 'Host permission',
        capabilityValue: 'Protocol v3 · HostCap(mac-studio-01)',
        budgetLabel: 'Bounded Quota',
        budgetValue: '1 invocation · TTL 15m',
        stopLabel: 'Stop Boundary',
        stopValue: 'Process Group (hard kill)',
        vaultLabel: 'Key Custody',
        vaultValue: 'DeviceVault · macOS Keychain',
        signBtn: 'Simulate approval',
        verifyingBtn: 'Simulating checks…',
        verifiedBtn: 'Demo complete',
        resetBtn: 'Replay',
        steps: [
          { label: '01 DeviceVault Sign', detail: 'Signed intent envelope + payload SHA-256 inside OS store' },
          { label: '02 Target envd Verify', detail: 'Checked expiry, revocation and budget limits' },
          { label: '03 Durable Receipt', detail: 'Reserved cmd_id locally; exit 0 persisted off-chain' },
        ],
      },
      orgView: {
        title: 'Sample organization',
        subtitle: 'SuLabs delegates work to the CloudBank team and its agents.',
        rootName: 'SuLabs',
        rootMeta: 'Depth 0 · 0x66f0…f0cb · Active',
        childName: 'CloudBank Team',
        childMeta: 'Depth 1 Sub-Organization · Inherited Governance',
        agents: [
          { name: 'OpenClaw', runtime: 'coordinator · okr-management', status: 'Online' },
          { name: 'RoseX', runtime: 'development · frontend', status: 'Online' },
          { name: 'envd-mac-01', runtime: 'sidecar host · localnet/testnet', status: 'Synced' },
        ],
      },
      meshView: {
        title: 'Bundled envd + FractalBot v2 Mesh',
        subtitle: 'Every inbound message routes locally; secrets stay inside your OS keychain.',
        channelsLabel: '6 Inbound Surfaces',
        channels: ['Telegram', 'Feishu / Lark', 'Slack', 'Discord', 'iMessage', 'Demail'],
        gatewayLabel: 'fractalbot v2 · Durable Inbox/Outbox · One-Shot Timers',
        runtimesLabel: '6 Target Agent Runtimes',
        runtimes: [
          { id: 'claude', name: 'Claude Desktop', transport: 'Durable Inbox + authenticated relay', stop: 'PreToolUse hook' },
          { id: 'codex', name: 'Codex App', transport: 'Native codex queue bridge', stop: 'Tool boundary / process' },
          { id: 'deepseek', name: 'DeepSeek Harness', transport: 'Private host-plugin socket', stop: 'Turn-safe queue' },
          { id: 'gemini', name: 'Gemini App', transport: 'macOS Accessibility relay', stop: 'Session scoped' },
          { id: 'agy', name: 'Antigravity (agy)', transport: 'Sidecar relay + agy CLI', stop: 'Harness managed' },
          { id: 'tmux', name: 'agent-manager', transport: 'tmux + stdio MCP server', stop: 'Process-group kill' },
        ],
      },
    },
    spatialPlanes: {
      eyebrow: 'THREE-PLANE ARCHITECTURE',
      title: 'Where does authority live?',
      subtitle: 'Select a layer to see how a request travels from the app to the machine that runs it.',
      guaranteesLabel: 'ARCHITECTURAL ROLE',
      boundaryLabel: 'PERMISSION BOUNDARY',
      overviewCta: 'Architecture Overview',
      deploymentCta: 'Host Topology',
      planes: [
        {
          id: 'application',
          index: '01',
          code: 'PLANE 01 · CLIENT SURFACE',
          title: 'Application',
          subtitle: 'FractalMind App · envd-desktop · fractalbot · fm CLI',
          thesis:
            'Presents workflows, unlocks keys strictly inside OS DeviceVault, and formats signed intents. The host checks permissions.',
          guarantees: [
            'Displays target host, action scope, expiry, and spend limits before signing',
            'Routes Telegram, Feishu, Slack, Discord, iMessage & approval callbacks locally',
            'Separates envd-desktop view and control scopes cleanly over WebRTC',
          ],
          boundary: 'A chat reply alone cannot authorize a task. The host checks the signed request.',
        },
        {
          id: 'authority',
          index: '02',
          code: 'PLANE 02 · ON-CHAIN TRUST ROOT',
          title: 'Authority',
          subtitle: 'fractalmind-protocol · v3 · TypeScript SDK',
          thesis:
            'The protocol records who can run tasks on each machine, which actions they can take and when their access expires.',
          guarantees: [
            'Track membership across up to eight nested organization levels',
            'Limit each permission by action, budget and expiry',
            'Record revocations and optional audit digests',
          ],
          boundary: 'Never stores raw operational logs, workspace code, chat histories, or desktop video streams.',
        },
        {
          id: 'execution',
          index: '03',
          code: 'PLANE 03 · TARGET BOUNDARY',
          title: 'Execution',
          subtitle: 'fractalmind-envd · WireGuard P2P · agent-manager',
          thesis:
            'On the target machine, envd checks the signature and permissions, records the task ID, then hands the job to a local agent.',
          guarantees: [
            'Rejects changes if it cannot verify that the permission is still valid',
            'Returns the original receipt for a retried command',
            'Stops a process group or blocks the next tool call, depending on runtime',
          ],
          boundary: 'Never trusts unsigned commands from relays, coordinators, or cached discovery indexes.',
        },
      ],
      placementTitle: 'What goes on-chain?',
      onChainCol: 'On-chain permissions',
      offChainCol: 'Off-Chain / Target P2P',
      placementRows: [
        {
          onChain: 'Organization, Human, Host & Agent identities',
          offChain: 'Workspace files, Markdown memory & encrypted OKR payloads',
        },
        {
          onChain: 'Target capabilities, delegation & revocation checkpoints',
          offChain: 'Signed command envelopes & durable target reservations',
        },
        {
          onChain: 'Bounded quota metadata & optional audit digests',
          offChain: 'WebRTC desktop frames, logs, heartbeats & chat transcripts',
        },
      ],
      axiom: 'A relay can forward a request. The target host checks whether it can run.',
    },
    loopAndStack: {
      loopEyebrow: 'OPERATING LOOP',
      loopTitle: 'Follow a task from request to review.',
      loopSubtitle: 'Choose a step to see who handles it and an example of the data involved.',
      stages: [
        {
          num: '01',
          name: 'Signal',
          boundary: 'Off-Chain',
          owner: 'fractalbot · cron · webhooks',
          summary: 'Chat mentions, approval callbacks, CI failures, and scheduled heartbeats enter via Durable Inbox.',
          trace: 'signal { channel: "slack", kind: "approval_callback", deduped: true }',
        },
        {
          num: '02',
          name: 'Memory',
          boundary: 'Local Files',
          owner: 'workspace/oh-my-code · ROM',
          summary: 'Context persists in inspectable Markdown daily notes, topic indexes, and watched thread state.',
          trace: 'memory/topics/three-plane-migration.md · watched_threads.yaml',
        },
        {
          num: '03',
          name: 'Candidate OKR',
          boundary: 'Hybrid',
          owner: 'fractalmind-okrs · okr-manager',
          summary: 'The team drafts an encrypted objective and limits how many goals can be active at once.',
          trace: 'okr_draft { spec: "fractalmind.okr-spec.v1", active_cap: 3 }',
        },
        {
          num: '04',
          name: 'Governance',
          boundary: 'On-chain approval',
          owner: 'fractalmind-protocol · App',
          summary: 'Low-risk flow stays autonomous while privileged spend, hosts, and releases require signed approval.',
          trace: 'approval { action: "release", signed: true, max_runs: 1 }',
        },
        {
          num: '05',
          name: 'Execution',
          boundary: 'Target P2P',
          owner: 'envd · agent-manager · 6 runtimes',
          summary: 'Target envd verifies authority, reserves the run, and dispatches across tmux or desktop agents.',
          trace: 'envd::reserve(cmd_id) -> agent-manager start EMP_0001 -> stop: process',
        },
        {
          num: '06',
          name: 'Outcome',
          boundary: 'Hybrid',
          owner: 'Durable Result · Outbox',
          summary: 'The agent returns test logs and a receipt. The team can publish a digest for others to verify.',
          trace: 'receipt { status: "COMPLETED", evidence: "ci-pass", anchored: true }',
        },
        {
          num: '07',
          name: 'Evolution',
          boundary: 'Local Files',
          owner: 'Agent OS ROMs · Skills',
          summary: 'The team captures lessons in workspace rules and reusable skills.',
          trace: 'rom::manager-heavy-core v0.5.0 -> regression guard committed',
        },
      ],
      stackEyebrow: 'MONOREPO ARCHITECTURE',
      stackTitle: 'Explore the components.',
      stackRows: [
        {
          num: '01',
          name: 'FractalMind App',
          surface: 'Tauri · v0.2.3 Alpha',
          summary: 'Manage agents and approve requests from desktop or mobile. DeviceVault keeps signing keys on your device.',
          href: '/components/applications',
        },
        {
          num: '02',
          name: 'fractalmind-protocol',
          surface: 'Protocol v3 · TS SDK',
          summary: 'Create organizations, nest teams up to eight levels deep and grant operators access to specific agents.',
          href: '/protocol/overview',
        },
        {
          num: '03',
          name: 'fractalmind-envd',
          surface: 'Go · WireGuard P2P',
          summary: 'Target-side execution daemon enforcing fail-closed verification, replay defense, and WebRTC desktop.',
          href: '/guide/envd-quickstart',
        },
        {
          num: '04',
          name: 'fractalbot',
          surface: 'Go · 6 × 6 Gateway',
          summary: 'Local-first router bridging 6 chat channels to 6 runtimes with Durable Inbox/Outbox and timers.',
          href: '/components/fractalbot',
        },
        {
          num: '05',
          name: 'agent-manager & Skills',
          surface: 'tmux · Python · MCP',
          summary: 'Manage local workers, check heartbeats and expose tools over stdio MCP.',
          href: '/guide/quick-start',
        },
        {
          num: '06',
          name: 'Agent OS ROMs & fm CLI',
          surface: 'ROM v0.5.0 · Node CLI',
          summary: 'Curated workspace distributions (manager-heavy-core, trinity) and authorized fm Agent CLI.',
          href: '/agent-os/',
        },
      ],
    },
    terminalAndProof: {
      termEyebrow: 'DEVELOPER WORKBENCH',
      copyLabel: 'Copy',
      copiedLabel: 'Copied',
      manualLabel: 'Select and copy manually',
      tabs: [
        {
          id: 'skills',
          title: 'Install your first skill.',
          subtitle: 'Start in your project directory with Node.js 22+. You can check the installation without a wallet or API key.',
          label: 'Skills CLI',
          filename: 'terminal · project setup',
          lang: 'bash',
          summary: 'Look for agent-manager in the list, then configure a worker in Quick Start.',
          docHref: '/guide/quick-start',
          docLabel: 'Quick Start',
          code: `npx skills add fractalmind-labs/fractalmind-os --skill agent-manager
npx skills list`,
        },
        {
          id: 'sdk',
          title: 'Track team progress.',
          subtitle: 'In protocols/fractalmind-protocol/sdk, run npm ci and npm run build with Node.js 22 or later.',
          label: 'TypeScript SDK',
          filename: 'progress.mjs',
          lang: 'typescript',
          summary: 'Save as progress.mjs and run node progress.mjs. The two results give a weighted score of 75%.',
          docHref: '/protocol/sdk',
          docLabel: 'SDK Reference',
          code: progressExample,
        },
        {
          id: 'fractalbot',
          title: 'Connect Telegram.',
          subtitle: 'Route messages from an allowed Telegram user to a Codex session. Save the bot token separately.',
          label: 'FractalBot v2',
          filename: 'config.yaml · multi-channel gateway',
          lang: 'yaml',
          summary: 'Replace the example user, session and workspace. Configure the telegram-main secret before starting.',
          docHref: '/components/fractalbot',
          docLabel: 'FractalBot Docs',
          code: `version: 2

channels:
  telegram:
    main:
      botToken: secret:telegram-main
      allowedUsers: [123456789]
      default: coordinator

agents:
  coordinator:
    runtime: codexApp
    session: 00000000-0000-4000-8000-000000000000
    workspace: ./workspace/oh-my-code
    channels: [telegram.main]`,
        },
      ],
      proofEyebrow: 'ON-CHAIN VERIFICATION',
      proofTitle: 'Verify public records.',
      proofSubtitle: 'Check the testnet deployments and sample organization. Copy an ID or open the corresponding record.',
      stageNote: 'Testnet · FractalMind App v0.2.3 Alpha',
      copyId: 'Copy',
      copiedId: 'Copied',
      viewScan: 'View record',
      explorerCta: 'Open Live Explorer',
      records: [
        {
          label: 'Protocol v3 (v0.2 Graph)',
          role: 'Upgraded 2026-11-15 · Agent CLI & App v0.2.3',
          address: '0x3ad2fcfc498dbf84f67e254cba33e723291c34a70781056b04a8d6f18af94abe',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x3ad2fcfc498dbf84f67e254cba33e723291c34a70781056b04a8d6f18af94abe',
        },
        {
          label: 'OKR v3 (v0.2 Graph)',
          role: 'Upgraded 2026-11-15 · Encrypted OKR Specs',
          address: '0x36ba793dc54f74e3c2e8dc4e1392d546feca89a4af98f64763ae32d7a829e187',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x36ba793dc54f74e3c2e8dc4e1392d546feca89a4af98f64763ae32d7a829e187',
        },
        {
          label: 'Protocol v0.1 Lineage',
          role: 'SDK Default · Identity, Tasks & DAO Governance',
          address: '0x685d6fb6ed8b0e679bb467ea73111819ec6ff68b1466d24ca26b400095dcdf24',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x685d6fb6ed8b0e679bb467ea73111819ec6ff68b1466d24ca26b400095dcdf24',
        },
        {
          label: 'SuLabs Organization',
          role: 'Depth 0 → CloudBank Team (Depth 1)',
          address: '0x66f0041d082bca444674496a003c306f9fdb4c792ac1afc8e643092b0b98f0cb',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x66f0041d082bca444674496a003c306f9fdb4c792ac1afc8e643092b0b98f0cb',
        },
      ],
    },
    whyPage: {
      eyebrow: 'WHY FRACTALMIND',
      titleTop: 'What changes when',
      titleBottom: 'agents work together?',
      subtitle:
        'A team needs to pick up yesterday’s work, know who can approve the next step and check the record afterwards.',
      ctaPrimary: 'Get Started',
      ctaSecondary: 'Architecture Overview',
      compareEyebrow: 'WORKING TOGETHER',
      compareTitle: 'How does work change hands?',
      leftCol: 'Common obstacles',
      rightCol: 'FractalMind OS',
      comparisons: [
        {
          old: 'Ephemeral context locked inside one vendor terminal',
          fm: 'Inspectable Markdown & YAML memory owned in your repository',
        },
        {
          old: 'Shared API keys make individual grants difficult to revoke',
          fm: 'Each host checks the permissions granted to each operator',
        },
        {
          old: 'Silent duplicate side effects after process crash',
          fm: 'The host records the task ID and returns its receipt on retry',
        },
        {
          old: 'Incompatible tools across single agents and orgs',
          fm: 'The same tools work for agents and teams across eight levels',
        },
      ],
      principlesEyebrow: 'FIRST PRINCIPLES',
      principlesTitle: 'Six design principles.',
      principles: [
        {
          num: '01',
          title: 'Permissionless',
          summary: 'Anyone can create an organization and register agents without waiting for a platform administrator.',
          anchor: 'No admin allowlist',
        },
        {
          num: '02',
          title: 'Self-Similar',
          summary: 'Heartbeat, task lifecycle, and governance share one interface from solo agent to federation.',
          anchor: 'L0–L3+ · Depth 8',
        },
        {
          num: '03',
          title: 'Zero Relay Custody',
          summary: 'Gateways and relays improve reachability but never possess authority over your nodes.',
          anchor: 'Target envd verify',
        },
        {
          num: '04',
          title: 'Composable',
          summary: 'Start with one local agent. Add teammates, messaging channels and permissions as you go.',
          anchor: 'npx skills add',
        },
        {
          num: '05',
          title: 'Open Source',
          summary: 'Inspect the contracts, daemon, gateway and native client in one public repository.',
          anchor: 'GitHub',
        },
        {
          num: '06',
          title: 'Off-Chain First',
          summary: 'Keep files, chats and logs local. Record identities and permissions on-chain.',
          anchor: 'File > DB',
        },
      ],
      scenariosEyebrow: 'OPERATING SCENARIOS',
      scenariosTitle: 'How teams use FractalMind.',
      scenarios: [
        {
          num: '01',
          tag: 'L1 · ENGINEERING SQUADS',
          title: 'Multi-Agent Software Delivery',
          summary:
            'A coordinator assigns the work to a coding agent. A second agent tests the changes before a human reviews the merge.',
          proof: 'team-manager + stdio MCP + automated CI gates',
        },
        {
          num: '02',
          tag: 'PLANE 03 · P2P EXECUTION',
          title: 'Remote desktop access',
          summary:
            'Operate workstations, studio Macs, and cloud VMs over WireGuard P2P and WebRTC without handing root control to a SaaS control plane.',
          proof: 'Signed intents + separate envd-desktop view/control scopes',
        },
        {
          num: '03',
          tag: 'CHANNELS · ROUTING',
          title: 'Messaging across channels',
          summary:
            'Reach agents through Telegram, Feishu, Slack, Discord, and iMessage while adaptive polling lowers cost during idle hours.',
          proof: 'Durable Inbox/Outbox + interactive approval callbacks',
        },
        {
          num: '04',
          tag: 'L0 → L3+ · FRACTAL SCALING',
          title: 'Adding a team',
          summary:
            'Add teams to an existing workspace, then connect departments and organizations through the same interfaces.',
          proof: 'Testnet example · SuLabs → CloudBank',
        },
      ],
    },
    footer: {
      eyebrow: 'OPEN INFRASTRUCTURE',
      title: 'Start with one agent.',
      subtitle: 'Install the local tools or inspect the source on GitHub.',
      ctaPrimary: 'Get Started',
      ctaSecondary: 'GitHub Monorepo',
      tagline: 'An open-source operating system for local AI agents and teams.',
      cols: [
        {
          heading: 'Documentation',
          links: [
            { label: 'What is FractalMind?', href: '/guide/what-is-fractalmind' },
            { label: 'Quick Start', href: '/guide/quick-start' },
            { label: 'App Example', href: '/guide/app-example' },
            { label: 'Core Principles', href: '/guide/principles' },
            { label: 'Agent OS ROMs', href: '/agent-os/' },
          ],
        },
        {
          heading: 'Architecture',
          links: [
            { label: 'Three-Plane Overview', href: '/architecture/overview' },
            { label: 'Fractal Model', href: '/architecture/fractal-model' },
            { label: 'Data Flow', href: '/architecture/data-flow' },
            { label: 'Deployment Topology', href: '/architecture/deployment' },
          ],
        },
        {
          heading: 'Components',
          links: [
            { label: 'fractalmind-protocol', href: '/components/protocol' },
            { label: 'fractalmind-envd', href: '/components/envd' },
            { label: 'fractalbot', href: '/components/fractalbot' },
            { label: 'agent-manager', href: '/components/agent-manager' },
          ],
        },
        {
          heading: 'Verify',
          links: [
            { label: 'GitHub Monorepo', href: 'https://github.com/fractalmind-labs/fractalmind-os', external: true },
            { label: 'Live Explorer', href: 'https://fractalmind-labs.github.io/fractalmind-os/explorer/', external: true },
            { label: 'Testnet Contracts', href: '/protocol/testnet' },
            { label: 'Roadmap', href: '/roadmap/' },
          ],
        },
      ],
      legal: 'MIT License · Copyright © 2026 FractalMind AI',
    },
  },
  zh: {
    nav: {
      links: [
        { label: '理念', href: '/why' },
        { label: '架构', href: '/architecture/overview' },
        { label: '文档', href: '/guide/what-is-fractalmind' },
        { label: '链上浏览器', href: 'https://fractalmind-labs.github.io/fractalmind-os/explorer/', external: true },
      ],
      cta: '快速开始',
    },
    hero: {
      status: '开源智能体操作系统',
      titleTop: '超级智能，',
      titleBottom: '生于协作',
      subtitle: '写给已经在用 AI 智能体的开发者。今天就能让本机的智能体审阅你的项目，再由你核对结果。',
      ctaPrimary: '接入已有工具',
      ctaSecondary: '查看真实交付',
      depthPrompt: '探索分形层级',
      depths: [
        { index: 0, code: 'L0', label: '单智能体', readout: '使用本地记忆与工具。' },
        { index: 1, code: 'L1', label: '智能体团队', readout: '分配任务，交接成果。' },
        { index: 2, code: 'L2', label: '组织', readout: '设置角色、权限和目标。' },
        { index: 3, code: 'L3+', label: '组织联邦', readout: '多个组织共同治理。' },
      ],
    },
    value: {
      eyebrow: '拥有 · 成长 · 协作',
      title: '建立属于你的 AI 组织',
      subtitle: '写给已经在真实项目里使用 AI 智能体的开发者。下面每一项都标明今天能不能用，并附上可以核查的记录。',
      checkLabel: '可以核查的事实',
      stateLabels: { released: 'v0.2.3 可用', main: '源码可用', building: '开发中' },
      items: [
        {
          name: '拥有',
          promise: '主机、工具和资料都归你。',
          facts: [
            { state: 'released', text: '在自己的 Mac 上运行智能体，决定每一个可以做什么。', source: 'App v0.2.3', href: 'https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3' },
            { state: 'released', text: '换了设备，用一份恢复码找回身份和组织。', source: 'App v0.2.3', href: 'https://github.com/fractalmind-labs/fractalmind-os/releases/tag/fractalmind-app-v0.2.3' },
            { state: 'building', text: '把没做完的工作交给另一种工具接手。', source: '#171', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/171' },
            { state: 'building', text: '把目标和证据导出成可阅读的资料包。', source: '#175', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/175' },
          ],
        },
        {
          name: '成长',
          promise: '做对过的方法，经过确认和修订，下次接着用。',
          facts: [
            { state: 'main', text: '用技能和 Markdown 文件，把工作方法留在自己的仓库里。', source: '快速开始', href: '/guide/quick-start' },
            { state: 'building', text: '从已验收的工作里保存方法，以后沿用或修订。', source: '#172', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/172' },
            { state: 'building', text: '测量连续十次同类工作是否更省力。目前没有结果。', source: '#174', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/174' },
          ],
        },
        {
          name: '协作',
          promise: '换一个人，也按同一份标准核对同一份成果。',
          facts: [
            { state: 'released', text: '执行和验收分开。由人验收后，目标才算完成。', source: 'App 示例', href: '/guide/app-example' },
            { state: 'building', text: '第二个智能体复核同一份补丁，写明原因后退回。', source: '#165', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/165' },
            { state: 'building', text: '两个组织只交换复核需要的材料。', source: '#127', href: 'https://github.com/fractalmind-labs/fractalmind-os/issues/127' },
          ],
        },
      ],
      pathsTitle: '两种开始方式',
      paths: [
        {
          title: '接入已有工具',
          get: '让本地智能体审阅你的 README，再由你核对它的回答。全程在终端里完成。',
          needs: 'Node.js 22+、tmux 和已登录的 Codex CLI，不需要钱包。',
          cta: '快速开始',
          href: '/guide/quick-start',
        },
        {
          title: '查看真实交付',
          get: '从批准、证据到人工验收，看完一个目标的全过程，再决定要不要试用 App。',
          needs: '阅读不需要准备。App 预览版需要 Apple 芯片的 Mac 和测试 SUI。',
          cta: 'App 示例',
          href: '/guide/app-example',
        },
      ],
      pathsNote: '两条路径分开计时、分开统计。本站不收集使用数据。',
    },
    manifesto: {
      metrics: [
        { value: '8 层', label: '链上组织最大嵌套深度', href: '/architecture/fractal-model' },
        { value: '3 个平面', label: '应用、授权与执行各司其职', href: '/architecture/overview' },
        { value: '6 个渠道', label: '接入飞书、Slack 等消息平台', href: '/components/fractalbot' },
        { value: '6 种运行时', label: '连接桌面客户端与本地智能体', href: '/components/applications' },
      ],
    },
    appShowcase: {
      eyebrow: 'FractalMind App · 早期版本',
      title: '谁能批准一次发布？',
      subtitle: '智能体审查代码，团队完成测试。试着批准这次发布，看看 FractalMind 如何核对权限。',
      windowTitle: 'FractalMind / SuLabs',
      demoLabel: '模拟演示',
      tabs: [
        { id: 'intent', label: '任务审批' },
        { id: 'org', label: '组织结构' },
        { id: 'mesh', label: '消息路由' },
      ],
      intentView: {
        orgLabel: '所属组织',
        hostLabel: '目标主机',
        title: '执行发布验证与回归套件',
        capabilityLabel: '主机授权',
        capabilityValue: 'Protocol v3 · HostCap(mac-studio-01)',
        budgetLabel: '有界配额',
        budgetValue: '单次调用 · 15 分钟有效期',
        stopLabel: '停止边界',
        stopValue: '独立进程组（支持硬终止）',
        vaultLabel: '密钥托管',
        vaultValue: 'DeviceVault · macOS Keychain',
        signBtn: '模拟审批',
        verifyingBtn: '模拟核验中…',
        verifiedBtn: '演示完成',
        resetBtn: '再看一次',
        steps: [
          { label: '01 DeviceVault 签名', detail: '在本机签署任务请求与内容摘要' },
          { label: '02 目标 envd 验权', detail: '检查凭证是否过期、撤销或超出配额' },
          { label: '03 持久化回执', detail: '记录任务编号，将执行结果保存到本地' },
        ],
      },
      orgView: {
        title: '组织结构示例',
        subtitle: 'SuLabs 将工作委托给 CloudBank 团队及其智能体。',
        rootName: 'SuLabs',
        rootMeta: '深度 0 · 0x66f0…f0cb · 运行中',
        childName: 'CloudBank Team',
        childMeta: '深度 1 子组织 · 继承治理模型',
        agents: [
          { name: 'OpenClaw', runtime: '协调者 · OKR 管理', status: '在线' },
          { name: 'RoseX', runtime: '研发 · 前端工程', status: '在线' },
          { name: 'envd-mac-01', runtime: 'Sidecar 主机节点', status: '已同步' },
        ],
      },
      meshView: {
        title: '内置 envd 与 FractalBot v2 网格',
        subtitle: '所有消息路由在本地闭环完成，凭证保存在系统密钥链。',
        channelsLabel: '6 大接入通道',
        channels: ['Telegram', '飞书 / Lark', 'Slack', 'Discord', 'iMessage', 'Demail'],
        gatewayLabel: 'fractalbot v2 · 持久化收发件箱 · 定时唤醒',
        runtimesLabel: '6 大智能体运行时',
        runtimes: [
          { id: 'claude', name: 'Claude Desktop', transport: '持久化收件箱 + 认证中继', stop: 'PreToolUse 钩子' },
          { id: 'codex', name: 'Codex App', transport: '原生 codex queue 桥接', stop: '工具边界 / 进程组' },
          { id: 'deepseek', name: 'DeepSeek Harness', transport: '私有宿主插件 Socket', stop: '回合安全队列' },
          { id: 'gemini', name: 'Gemini App', transport: 'macOS 辅助功能中继', stop: '会话作用域分发' },
          { id: 'agy', name: 'Antigravity (agy)', transport: 'Sidecar 中继 + agy CLI', stop: 'Harness 托管' },
          { id: 'tmux', name: 'agent-manager', transport: 'tmux + Stdio MCP 服务', stop: '进程组硬终止' },
        ],
      },
    },
    spatialPlanes: {
      eyebrow: '三平面架构',
      title: '谁能执行任务？',
      subtitle: '点选任一层，查看请求如何从应用传到目标主机。',
      guaranteesLabel: '核心职责',
      boundaryLabel: '权限边界',
      overviewCta: '阅读架构总览',
      deploymentCta: '查看部署拓扑',
      planes: [
        {
          id: 'application',
          index: '01',
          code: '01 · 客户端',
          title: '应用层',
          subtitle: 'FractalMind App · envd-desktop · fractalbot · fm CLI',
          thesis: '应用接收请求。确认内容后，你可以用本机 DeviceVault 中的密钥签名。',
          guarantees: [
            '签名前向操作者完整展示目标主机、作用域、有效期与预算上限',
            '本地化路由 Telegram、飞书、Slack、Discord 与审批回调',
            '在 envd-desktop 中分别授权桌面查看和远程控制',
          ],
          boundary: '在群聊里回复“同意”无法代替数字签名。',
        },
        {
          id: 'authority',
          index: '02',
          code: '02 · 组织权限',
          title: '授权层',
          subtitle: 'fractalmind-protocol · v3 · TypeScript SDK',
          thesis: '协议记录组织关系，以及谁能在哪台主机上执行哪些操作、授权何时到期。',
          guarantees: [
            '管理组织身份与成员关系，支持最多 8 层嵌套',
            '用授权凭证限定预算、有效期和可用命令',
            '记录权限撤销情况，按需保存审计摘要',
          ],
          boundary: '运行日志、源码、聊天记录和远程桌面画面都留在链下。',
        },
        {
          id: 'execution',
          index: '03',
          code: '03 · 目标主机',
          title: '执行层',
          subtitle: 'fractalmind-envd · WireGuard P2P · agent-manager',
          thesis: '目标主机上的 envd 检查签名和权限，记录任务编号，再把工作交给本机智能体。',
          guarantees: [
            '无法确认授权是否仍然有效时，拒绝变更',
            '识别重复请求，在重试时返回原始回执',
            '按运行时能力停止进程组，或拦截下一次工具调用',
          ],
          boundary: '即使请求来自已知中继或协调器，目标主机仍要验证签名。',
        },
      ],
      placementTitle: '哪些数据会写入链上？',
      onChainCol: '链上权限记录',
      offChainCol: '链下与目标主机',
      placementRows: [
        {
          onChain: '组织、人员、主机和智能体的身份',
          offChain: '工作区源码、Markdown 记忆与加密 OKR 正文',
        },
        {
          onChain: '授权凭证、委托范围与撤销记录',
          offChain: '已签名的指令与主机上的任务记录',
        },
        {
          onChain: '配额、预算与可选的审计摘要',
          offChain: '远程桌面画面、日志、心跳与聊天记录',
        },
      ],
      axiom: '中继负责转发请求，目标主机负责核验执行权限。',
    },
    loopAndStack: {
      loopEyebrow: '任务流程',
      loopTitle: '从请求到复盘。',
      loopSubtitle: '选择一个步骤，查看负责的组件及其处理的数据示例。',
      stages: [
        {
          num: '01',
          name: '信号',
          boundary: '链下接入',
          owner: 'fractalbot · cron · webhooks',
          summary: '有人在群里提到智能体，或 CI 发出告警时，fractalbot 会把消息写入收件箱。',
          trace: 'signal { channel: "feishu", kind: "approval_callback", deduped: true }',
        },
        {
          num: '02',
          name: '记忆',
          boundary: '本地文件',
          owner: 'workspace/oh-my-code · ROM',
          summary: '智能体把进度写进 Markdown 日志和主题索引，下次启动时可以接着做。',
          trace: 'memory/topics/three-plane-migration.md · watched_threads.yaml',
        },
        {
          num: '03',
          name: '候选 OKR',
          boundary: '混合协同',
          owner: 'fractalmind-okrs · okr-manager',
          summary: '团队把待办事项写成加密的候选目标，并限制同时推进的目标数量。',
          trace: 'okr_draft { spec: "fractalmind.okr-spec.v1", active_cap: 3 }',
        },
        {
          num: '04',
          name: '治理授权',
          boundary: '链上审批',
          owner: 'fractalmind-protocol · App',
          summary: '常规任务可以自动继续。涉及发布、预算或主机控制时，需要负责人签名。',
          trace: 'approval { action: "release", signed: true, max_runs: 1 }',
        },
        {
          num: '05',
          name: '有界执行',
          boundary: '目标 P2P',
          owner: 'envd · agent-manager · 6 运行时',
          summary: '主机上的 envd 核对权限并登记任务，再交给 tmux 或桌面智能体开发和测试。',
          trace: 'envd::reserve(cmd_id) -> agent-manager start EMP_0001 -> stop: process',
        },
        {
          num: '06',
          name: '证据回执',
          boundary: '混合协同',
          owner: 'Durable Result · Outbox',
          summary: '智能体交回测试日志和执行回执。团队可以公开结果摘要，供他人核验。',
          trace: 'receipt { status: "COMPLETED", evidence: "ci-pass", anchored: true }',
        },
        {
          num: '07',
          name: '持续演化',
          boundary: '本地文件',
          owner: 'Agent OS ROM · 技能库',
          summary: '团队把复盘经验写进工作区规则或做成技能，下次遇到同类任务就能复用。',
          trace: 'rom::manager-heavy-core v0.5.0 -> regression guard committed',
        },
      ],
      stackEyebrow: '源码与文档',
      stackTitle: '按需选择组件。',
      stackRows: [
        {
          num: '01',
          name: 'FractalMind App',
          surface: 'Tauri · v0.2.3 Alpha',
          summary: '在电脑或手机上管理智能体、审批任务。DeviceVault 将签名密钥保存在本机。',
          href: '/components/applications',
        },
        {
          num: '02',
          name: 'fractalmind-protocol',
          surface: 'Protocol v3 · TS SDK',
          summary: '创建组织、管理最多 8 层的团队关系，并为指定智能体授予操作权限。',
          href: '/protocol/overview',
        },
        {
          num: '03',
          name: 'fractalmind-envd',
          surface: 'Go · WireGuard P2P',
          summary: '在目标主机上验证请求、防止重复执行，并提供 WebRTC 远程桌面。',
          href: '/guide/envd-quickstart',
        },
        {
          num: '04',
          name: 'fractalbot',
          surface: 'Go · 6 × 6 网关',
          summary: '通过本地网关连接 6 个消息渠道与 6 种运行时，并保存收发记录。',
          href: '/components/fractalbot',
        },
        {
          num: '05',
          name: 'agent-manager & Skills',
          surface: 'tmux · Python · MCP',
          summary: '管理本地智能体，检查心跳，通过 stdio MCP 提供工具。',
          href: '/guide/quick-start',
        },
        {
          num: '06',
          name: 'Agent OS ROM & fm CLI',
          surface: 'ROM v0.5.0 · Node CLI',
          summary: '选择工作区模板，用 fm 命令行管理智能体。',
          href: '/agent-os/',
        },
      ],
    },
    terminalAndProof: {
      termEyebrow: '开发者工作台',
      copyLabel: '复制',
      copiedLabel: '已复制',
      manualLabel: '请选中下方内容手动复制',
      tabs: [
        {
          id: 'skills',
          title: '安装第一个技能。',
          subtitle: '在项目目录下使用 Node.js 22 或更高版本执行命令。验证安装无需钱包或 API 密钥。',
          label: 'Skills CLI',
          filename: 'terminal · 项目安装',
          lang: 'bash',
          summary: '在列表中确认 agent-manager 已安装，再按快速开始指南配置智能体。',
          docHref: '/guide/quick-start',
          docLabel: '快速开始',
          code: `npx skills add fractalmind-labs/fractalmind-os --skill agent-manager
npx skills list`,
        },
        {
          id: 'sdk',
          title: '计算团队目标进度。',
          subtitle: '在仓库的 protocols/fractalmind-protocol/sdk 目录下，使用 Node.js 22 或更高版本依次运行 npm ci 和 npm run build。',
          label: 'TypeScript SDK',
          filename: 'progress.mjs',
          lang: 'typescript',
          summary: '保存为 progress.mjs，运行 node progress.mjs。两个关键结果按 2∶1 加权，目标完成度为 75%。',
          docHref: '/protocol/sdk',
          docLabel: 'SDK 接口文档',
          code: progressExample,
        },
        {
          id: 'fractalbot',
          title: '接入 Telegram。',
          subtitle: '把指定用户的 Telegram 消息转给 Codex 会话。机器人令牌单独保存。',
          label: 'FractalBot v2',
          filename: 'config.yaml · 多通道网关配置',
          lang: 'yaml',
          summary: '替换示例用户、会话和工作区，并在启动前配置 telegram-main 密钥。',
          docHref: '/components/fractalbot',
          docLabel: 'FractalBot 文档',
          code: `version: 2

channels:
  telegram:
    main:
      botToken: secret:telegram-main
      allowedUsers: [123456789]
      default: coordinator

agents:
  coordinator:
    runtime: codexApp
    session: 00000000-0000-4000-8000-000000000000
    workspace: ./workspace/oh-my-code
    channels: [telegram.main]`,
        },
      ],
      proofEyebrow: '公开记录',
      proofTitle: '核验合约与组织记录。',
      proofSubtitle: '查看测试网中的合约和示例组织。你可以复制地址，也可以直接打开对应的公开记录。',
      stageNote: '测试网 · FractalMind App v0.2.3 Alpha',
      copyId: '复制',
      copiedId: '已复制',
      viewScan: '查看记录',
      explorerCta: '打开实时 Explorer',
      records: [
        {
          label: 'Protocol v3 (v0.2 图谱)',
          role: '2026-11-15 升级 · 支持 fm CLI 与 App v0.2.3',
          address: '0x3ad2fcfc498dbf84f67e254cba33e723291c34a70781056b04a8d6f18af94abe',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x3ad2fcfc498dbf84f67e254cba33e723291c34a70781056b04a8d6f18af94abe',
        },
        {
          label: 'OKR v3 (v0.2 图谱)',
          role: '2026-11-15 升级 · 加密 OKR 规格与草案写入',
          address: '0x36ba793dc54f74e3c2e8dc4e1392d546feca89a4af98f64763ae32d7a829e187',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x36ba793dc54f74e3c2e8dc4e1392d546feca89a4af98f64763ae32d7a829e187',
        },
        {
          label: 'Protocol v0.1 谱系',
          role: 'SDK 默认地址 · 组织身份、任务与 DAO 治理',
          address: '0x685d6fb6ed8b0e679bb467ea73111819ec6ff68b1466d24ca26b400095dcdf24',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x685d6fb6ed8b0e679bb467ea73111819ec6ff68b1466d24ca26b400095dcdf24',
        },
        {
          label: 'SuLabs 示例组织',
          role: 'Depth 0 → CloudBank Team (Depth 1)',
          address: '0x66f0041d082bca444674496a003c306f9fdb4c792ac1afc8e643092b0b98f0cb',
          explorerUrl: 'https://suiscan.xyz/testnet/object/0x66f0041d082bca444674496a003c306f9fdb4c792ac1afc8e643092b0b98f0cb',
        },
      ],
    },
    whyPage: {
      eyebrow: '为什么选择 FRACTALMIND',
      titleTop: '当智能体开始协作，',
      titleBottom: '会发生什么？',
      subtitle: '团队要能接手昨天的任务，知道谁有权批准下一步，并在完成后查到执行记录。',
      ctaPrimary: '快速开始',
      ctaSecondary: '查看架构总览',
      compareEyebrow: '协作方式',
      compareTitle: '任务、权限与记录如何交接？',
      leftCol: '协作难点',
      rightCol: 'FractalMind 操作系统',
      comparisons: [
        {
          old: '工作记录散落在聊天窗口和终端里',
          fm: '用本地 Markdown 和 YAML 保存工作记录',
        },
        {
          old: '共用密钥，难以单独撤销某个人的权限',
          fm: '每台主机独立核对每位操作者的权限',
        },
        {
          old: '任务中断后，重试可能导致重复执行',
          fm: '主机记录任务编号，重试时返回已有回执',
        },
        {
          old: '从个人扩展到团队时需要更换工具',
          fm: '从智能体到组织联邦沿用同一套接口',
        },
      ],
      principlesEyebrow: '第一性原理',
      principlesTitle: '六条设计原则。',
      principles: [
        {
          num: '01',
          title: '无许可准入',
          summary: '任何人都能创建组织、注册智能体，无需等待平台管理员批准。',
          anchor: '无白名单门槛',
        },
        {
          num: '02',
          title: '分形自相似',
          summary: '无论是一个智能体还是跨组织团队，都可以用同一套接口检查状态和分配任务。',
          anchor: 'L0–L3+ · 8 层深度',
        },
        {
          num: '03',
          title: '中继零托管',
          summary: '中继和网关负责传递请求。目标主机决定是否执行。',
          anchor: 'envd 独立验权',
        },
        {
          num: '04',
          title: '按需组合',
          summary: '从一个本地智能体起步，按需引入团队、消息渠道与链上治理。',
          anchor: 'npx skills add',
        },
        {
          num: '05',
          title: '全栈开源',
          summary: '智能合约、守护进程、网关与 Tauri 客户端的源码都在同一个公开仓库中。',
          anchor: 'GitHub',
        },
        {
          num: '06',
          title: '链下优先',
          summary: '工作文件、聊天和日志留在本地。组织身份和授权记录保存在链上。',
          anchor: 'File > DB',
        },
      ],
      scenariosEyebrow: '应用场景',
      scenariosTitle: '团队怎样协作？',
      scenarios: [
        {
          num: '01',
          tag: 'L1 · 多智能体研发团队',
          title: '让另一个智能体验证代码',
          summary: '协调者分配任务，开发智能体在独立会话中编写代码。测试智能体验证结果后，再交给负责人审批合并。',
          proof: 'team-manager + Stdio MCP + CI 质量门禁',
        },
        {
          num: '02',
          tag: 'PLANE 03 · P2P 算力控制',
          title: '远程查看和控制工作站',
          summary: '用 WireGuard 和 WebRTC 连接工作站或云主机，分别授予查看桌面和远程操作的权限。',
          proof: '端到端签名意图 + envd-desktop 读写权限隔离',
        },
        {
          num: '03',
          tag: '消息路由',
          title: '从聊天窗口分配任务',
          summary: '通过 Telegram、飞书、Slack、Discord 与 iMessage 随时唤醒智能体，并在静默时段自动降低轮询频率以节省算力开销。',
          proof: 'Durable Inbox/Outbox + 交互式审批按钮回调',
        },
        {
          num: '04',
          tag: 'L0 → L3+ · 分形扩张',
          title: '为工作区加入新团队',
          summary: '从一个个人工作区开始，沿用原来的接口组建团队，再把多个部门或组织连接起来。',
          proof: '测试网示例 · SuLabs → CloudBank',
        },
      ],
    },
    footer: {
      eyebrow: '开放基础设施',
      title: '从一个智能体开始。',
      subtitle: '安装本地工具，或在 GitHub 上查看完整源码。',
      ctaPrimary: '快速开始',
      ctaSecondary: 'GitHub Monorepo',
      tagline: '面向本地 AI 智能体与团队的开源操作系统。',
      cols: [
        {
          heading: '文档中心',
          links: [
            { label: '什么是 FractalMind?', href: '/guide/what-is-fractalmind' },
            { label: '快速开始', href: '/guide/quick-start' },
            { label: 'App 示例', href: '/guide/app-example' },
            { label: '核心原则', href: '/guide/principles' },
            { label: 'Agent OS 发行版', href: '/agent-os/' },
          ],
        },
        {
          heading: '系统架构',
          links: [
            { label: '三平面架构总览', href: '/architecture/overview' },
            { label: '分形模型', href: '/architecture/fractal-model' },
            { label: '特权数据流', href: '/architecture/data-flow' },
            { label: '部署拓扑', href: '/architecture/deployment' },
          ],
        },
        {
          heading: '核心组件',
          links: [
            { label: 'fractalmind-protocol', href: '/components/protocol' },
            { label: 'fractalmind-envd', href: '/components/envd' },
            { label: 'fractalbot', href: '/components/fractalbot' },
            { label: 'agent-manager', href: '/components/agent-manager' },
          ],
        },
        {
          heading: '公开验证',
          links: [
            { label: 'GitHub Monorepo', href: 'https://github.com/fractalmind-labs/fractalmind-os', external: true },
            { label: '实时 Explorer', href: 'https://fractalmind-labs.github.io/fractalmind-os/explorer/', external: true },
            { label: '测试网合约地址', href: '/protocol/testnet' },
            { label: '路线图', href: '/roadmap/' },
          ],
        },
      ],
      legal: 'MIT License · Copyright © 2026 FractalMind AI',
    },
  },
}
