// Keep the website and Explorer independently buildable.
import { copyFileSync, existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const explorer = 'apps/explorer/public'
const site = 'docs/site/docs/public'
const assets = {
  'lockup.svg': [`${site}/lockup.svg`],
  'mark.svg': [`${site}/logo.svg`, `${explorer}/mark.svg`],
  'mark-light.svg': [`${site}/mark-light.svg`, `${explorer}/mark-light.svg`],
  'favicon.svg': [`${site}/favicon.svg`, `${explorer}/favicon.svg`],
  'canopy.svg': [`${site}/canopy.svg`],
  'cover-en.png': [`${site}/open-branch.png`],
}

for (const [name, targets] of Object.entries(assets)) {
  const source = new URL(`open-branch/${name}`, import.meta.url)
  for (const path of targets) {
    const target = new URL(`../../${path}`, import.meta.url)
    if (existsSync(target) && readFileSync(source).equals(readFileSync(target))) continue
    if (process.argv.includes('--check')) {
      console.error(`Out of sync: ${path}`)
      process.exitCode = 1
    } else {
      copyFileSync(source, target)
      console.log(`Updated ${fileURLToPath(target)}`)
    }
  }
}
