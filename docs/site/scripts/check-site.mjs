// Runs after the build: every address the home page uses must exist, and both languages must say the same things.
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { transform } from 'esbuild'

const root = new URL('../docs/', import.meta.url)
const dist = new URL('.vitepress/dist/', root)
const { code } = await transform(readFileSync(new URL('.vitepress/theme/data/siteContent.ts', root), 'utf8'), { loader: 'ts', format: 'esm' })
const { SITE_CONTENT } = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))
const problems = []

const pageFor = (href) => {
  const [path, hash] = href.split('#')
  const file = new URL('.' + (path.endsWith('/') ? path + 'index' : path) + '.html', dist)
  if (!existsSync(file)) return 'no such page'
  if (hash && !readFileSync(fileURLToPath(file), 'utf8').includes(`id="${hash}"`)) return 'no such section'
}
const shape = (v) => (Array.isArray(v) ? v.map(shape) : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, k === 'href' || k === 'state' ? x : shape(x)])) : typeof v)
const visit = (v, at) => {
  if (!v || typeof v !== 'object') return
  for (const [k, x] of Object.entries(v)) {
    if (k === 'href' || k === 'docHref') {
      if (x.startsWith('/')) {
        const wrong = pageFor(x)
        if (wrong) problems.push(`${at}: ${x}, ${wrong}`)
      } else if (!x.startsWith('https://')) problems.push(`${at}: ${x} is not https`)
    } else if (typeof x === 'string' && !x.trim()) problems.push(`${at}.${k} is empty`)
    visit(x, `${at}.${k}`)
  }
}
for (const lang of ['en', 'zh']) visit(SITE_CONTENT[lang], lang)
if (JSON.stringify(shape(SITE_CONTENT.en.value)) !== JSON.stringify(shape(SITE_CONTENT.zh.value))) problems.push('value: the two languages list different facts, states or links')

// Each path says when its clock starts, what success is and how to recover, in both languages.
for (const [page, ids] of Object.entries({ 'guide/quick-start': ['prerequisites', 'troubleshooting'], 'guide/app-example': ['checked-delivery', 'before-you-install', 'time-and-success', 'if-it-fails'] })) {
  const source = readFileSync(new URL(page + '.md', root), 'utf8')
  for (const id of ids) if (!source.includes(`<h2 id="${id}"`)) problems.push(`${page}: section ${id} is missing`)
  const zh = (source.match(/<div v-if="zh">/g) ?? []).length
  const en = (source.match(/<div v-else>/g) ?? []).length
  if (zh !== en) problems.push(`${page}: ${zh} Chinese and ${en} English blocks`)
}
if (problems.length) {
  console.error(problems.join('\n'))
  process.exit(1)
}
console.log('site check: links, languages and both starting paths are complete')
