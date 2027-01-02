// Software projection for devices without WebGL or while a context restores.
import { randomSource, structure, type Point } from './scene/geometry'
import type { SceneFrame } from './scene/renderer'

export function drawStructure(ctx: CanvasRenderingContext2D, width: number, height: number, pose: SceneFrame, imprint?: HTMLCanvasElement) {
  const random = randomSource()
  const { yaw, pitch, roll, level, spread, burst } = pose
  const sin = Math.sin(yaw), cos = Math.cos(yaw)
  const up = Math.cos(pitch), tilt = Math.sin(pitch)
  const unit = Math.min(width * .49, height * .48) / (1 + spread * .37)
  ctx.save()
  ctx.translate(width / 2, height / 2)

  ctx.rotate(-roll)

  function project(x: number, y: number, z: number): Point {
    const front = sin * x + cos * z
    return [x * cos - z * sin, front * tilt - y * up, front * up + y * tilt]
  }
  function glow(x: number, y: number, radius: number) {
    const light = ctx.createRadialGradient(x, y, 0, x, y, radius)
    light.addColorStop(0, 'rgba(243,71,36,.11)')
    light.addColorStop(1, 'rgba(243,71,36,0)')
    ctx.fillStyle = light
    ctx.fillRect(x - radius, y - radius, 2 * radius, 2 * radius)
  }

  // A sparse extension of the three axes gives the model a sense of scale.
  const axes = [project(1, 0, 0), project(0, 1, 0), project(0, 0, 1)]
  for (const [u, v] of axes) {
    for (let i = -2; i <= 2; i++) {
      const offset = i * unit * .154
      ctx.beginPath()
      ctx.moveTo(-u * unit - v * offset, -v * unit + u * offset)
      ctx.lineTo(u * unit - v * offset, v * unit + u * offset)
      ctx.lineWidth = .65
      ctx.strokeStyle = i ? 'rgba(28,33,31,.07)' : 'rgba(28,33,31,.14)'
      ctx.stroke()
    }
  }
  for (let i = 0; i < 900; i++) {
    const angle = random() * Math.PI * 2
    const dist = (.18 + random() * .64) * unit
    const x = Math.cos(angle) * dist * 1.22
    const y = Math.sin(angle) * dist * .85
    const r = (.25 + random() ** 4 * 1.6) * Math.min(1, unit / 350)
    ctx.fillStyle = i % 12 ? '#1c211f38' : '#f3472461'
    ctx.fillRect(x, y, r, r)
  }

  const data = structure(level, false)
  const projected: { p: Point; light: number }[] = []
  const edge = data[3] * unit * (1 - burst * .83)
  for (let i = 0; i < data.length; i += 8) {
    const axis = (j: number) => unit * (data[i+j] * (1 + .19 * spread + burst)
      + data[i+j+4] * .37 * spread)
    projected.push({ p: project(axis(0), axis(1), axis(2)), light: data[i+7] })
  }
  const vectors = axes.map(([x, y, z]) => [x, y].map(v => v * edge * (z < 0 ? -1 : 1)))
  const halfX = vectors.reduce((sum, v) => sum + v[0], 0) / 2
  const halfY = vectors.reduce((sum, v) => sum + v[1], 0) / 2
  const palette = [
    ['#484d49', '#c8c8bb', '#7b7e75'],
    ['#292e2a', '#989b91', '#575c55'],
    ['#5b6059', '#e2e1d7', '#96998e'],
    ['#b83418', '#ff7956', '#f34724'],
  ]
  function block(x: number, y: number, size: number, color: number) {
    const px = x + halfX * size, py = y + halfY * size
    for (let i = 0; i < 3; i++) {
      const [ux, uy] = vectors[(i + 1) % 3]
      const [vx, vy] = vectors[(i + 2) % 3]
      ctx.beginPath()
      ctx.moveTo(px, py)
      ctx.lineTo(px - ux * size, py - uy * size)
      ctx.lineTo(px - (ux + vx) * size, py - (uy + vy) * size)
      ctx.lineTo(px - vx * size, py - vy * size)
      ctx.closePath()
      ctx.fillStyle = palette[color][i]
      ctx.fill()
      ctx.strokeStyle = color === 3 ? '#ffa382' : '#faf7ed99'
      ctx.lineWidth = Math.min(.85, edge * size * .029)
      ctx.stroke()
    }
  }
  projected.sort((a, b) => a.p[2] - b.p[2])
  for (const {p: [x,y,z], light} of projected) {
    const bright = light >= (level < 2 ? .986 : .95)
    block(x, y, 1, bright ? 3 : light > .66 ? 2 : z > 0 ? 0 : 1)
    if (bright && level < 3) glow(x, y, edge * 2.1)
    if (level === 0 && imprint && Math.abs(axes[2][2]) > .01) {
      // Project the stamp onto the visible Z face, mirroring its X axis
      // when the back of the cube turns toward the viewer.
      const sign = Math.sign(axes[2][2])
      const size = edge * .64
      ctx.save()
      ctx.transform(sign * axes[0][0], sign * axes[0][1], -axes[1][0], -axes[1][1],
        x + vectors[2][0] / 2, y + vectors[2][1] / 2)
      ctx.drawImage(imprint, -size / 2, -size / 2, size, size)
      ctx.restore()
    }
  }

  // Detached fragments make separate groups legible.
  for (let i = 0; i < 72; i++) {
    const a = random() * Math.PI * 2
    const d = unit * (.77 + random() * .55)
    const x = d * Math.cos(a), y = d * Math.sin(a) * .85
    const size = (1.5 + random() ** 3 * 10) / edge * unit / 480
    block(x, y, size, i % 17 === 0 ? 3 : i % 3)
  }
  ctx.restore()
}
