import { defineConfig } from 'vitepress'

const hostname = 'https://fractalmind-labs.github.io/fractalmind-os/'

export default defineConfig({
  base: '/fractalmind-os/',
  appearance: true,
  title: 'FractalMind AI',
  description: 'Open-source tools to run AI agents locally, coordinate teams and control who can run tasks on each host.',
  sitemap: { hostname },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/fractalmind-os/favicon.svg' }],
    ['meta', { name: 'theme-color', content: '#faf7ed' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'FractalMind AI' }],
    ['meta', { property: 'og:image', content: hostname + 'open-branch.png?v=together' }],
    ['meta', { property: 'og:image:alt', content: 'FractalMind OS — Build ASI Together.' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ['meta', { name: 'twitter:image', content: hostname + 'open-branch.png?v=together' }],
  ],
  transformHead({ pageData, siteData }) {
    if (pageData.isNotFound) return [['meta', { name: 'robots', content: 'noindex' }]]
    const path = pageData.relativePath.replace(/(^|\/)index\.md$/, '$1').replace(/\.md$/, '.html')
    const canonical = new URL(path, hostname).href
    return [
      ['link', { rel: 'canonical', href: canonical }],
      ['meta', { property: 'og:url', content: canonical }],
      ['meta', { property: 'og:title', content: pageData.title || siteData.title }],
      ['meta', { property: 'og:description', content: pageData.description || siteData.description }],
    ]
  },

  themeConfig: {
    logo: { light: '/logo.svg', dark: '/mark-light.svg' },
    siteTitle: 'FractalMind AI',

    nav: [
      { text: 'Why FractalMind', link: '/why' },
      {
        text: 'Docs',
        items: [
          { text: 'What is FractalMind?', link: '/guide/what-is-fractalmind' },
          { text: 'Quick Start', link: '/guide/quick-start' },
          { text: 'App Example', link: '/guide/app-example' },
          { text: 'Core Principles', link: '/guide/principles' },
        ],
      },
      { text: 'Architecture', link: '/architecture/overview' },
      { text: 'Components', link: '/components/overview' },
      { text: 'Protocol', link: '/protocol/overview' },
      { text: 'Agent OS', link: '/agent-os/' },
      { text: 'Roadmap', link: '/roadmap/' },
      {
        text: 'Explorer',
        link: 'https://fractalmind-labs.github.io/fractalmind-os/explorer/',
        target: '_blank',
      },
    ],

    sidebar: {
      '/guide/': [
        {
          text: 'Introduction',
          items: [
            { text: 'What is FractalMind?', link: '/guide/what-is-fractalmind' },
            { text: 'Core Principles', link: '/guide/principles' },
            { text: 'Quick Start', link: '/guide/quick-start' },
            { text: 'App Example', link: '/guide/app-example' },
          ],
        },
        {
          text: 'Setup Guides',
          items: [
            { text: 'envd Quick Start', link: '/guide/envd-quickstart' },
          ],
        },
      ],
      '/architecture/': [
        {
          text: 'Architecture',
          items: [
            { text: 'Three-Plane Overview', link: '/architecture/overview' },
            { text: 'Fractal Model', link: '/architecture/fractal-model' },
            { text: 'Data Flow', link: '/architecture/data-flow' },
            { text: 'Deployment', link: '/architecture/deployment' },
            { text: 'Design Decisions', link: '/architecture/design-decisions' },
          ],
        },
      ],
      '/components/': [
        {
          text: 'Components',
          items: [
            { text: 'Plane Classification', link: '/components/overview' },
            { text: 'fractalmind-protocol', link: '/components/protocol' },
            { text: 'fractalmind-envd', link: '/components/envd' },
            { text: 'fractalbot', link: '/components/fractalbot' },
            { text: 'agent-manager', link: '/components/agent-manager' },
            { text: 'team-manager', link: '/components/team-manager' },
            { text: 'okr-manager', link: '/components/okr-manager' },
            { text: 'team-chat', link: '/components/team-chat' },
            { text: 'Tool Skills', link: '/components/tool-skills' },
            { text: 'Applications', link: '/components/applications' },
          ],
        },
      ],
      '/protocol/': [
        {
          text: 'Protocol',
          items: [
            { text: 'Overview', link: '/protocol/overview' },
            { text: 'TypeScript SDK', link: '/protocol/sdk' },
            { text: 'Testnet Deployment', link: '/protocol/testnet' },
          ],
        },
      ],
      '/agent-os/': [
        {
          text: 'Agent OS',
          items: [
            { text: 'ROM Catalog', link: '/agent-os/' },
            { text: 'Installation Guide', link: '/agent-os/install' },
          ],
        },
        {
          text: 'Available ROMs',
          items: [
            { text: 'manager-heavy-core', link: '/agent-os/roms/manager-heavy-core' },
            { text: 'trinity', link: '/agent-os/roms/trinity' },
            { text: 'mentor-coordinator-core', link: '/agent-os/roms/mentor-coordinator-core' },
          ],
        },
      ],
      '/roadmap/': [
        {
          text: 'Roadmap',
          items: [
            { text: 'Overview', link: '/roadmap/' },
          ],
        },
      ],
    },

    socialLinks: [
      { icon: 'github', link: 'https://github.com/fractalmind-labs/fractalmind-os' },
    ],

    footer: {
      message: 'Released under the MIT License.',
      copyright: 'Copyright 2026 FractalMind AI',
    },

    search: {
      provider: 'local',
    },

    editLink: {
      pattern: 'https://github.com/fractalmind-labs/fractalmind-os/edit/main/docs/site/docs/:path',
      text: 'Edit this page on GitHub',
    },
  },
})
