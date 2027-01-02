// All dimensions are relative to the width of the assembled sculpture.
export type Point = [number, number, number]

export function randomSource() {
  let seed = 9321
  return () => (seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 4294967296
}

const offsets: Point[] = []
for (let x = -1; x <= 1; x++) {
  for (let y = -1; y <= 1; y++) {
    for (let z = -1; z <= 1; z++) {
      if (Math.abs(x) + Math.abs(y) + Math.abs(z) >= 2) offsets.push([x, y, z])
    }
  }
}

function offset([x, y, z]: Point, [u, v, w]: Point, d: number): Point {
  return [x + u * d, y + v * d, z + w * d]
}

// Each instance stores its center, edge length, parent center and a stable
// optical variation. Children travel with their parent on disassembly.
export function structure(level: number, satellites = true) {
  const data: number[] = []
  const random = randomSource()
  const origin: Point = [0, 0, 0]

  function sponge(center: Point, size: number, depth: number, parent?: Point) {
    if (!depth) {
      data.push(...center, size * .94, ...(parent ?? center), random())
      return
    }
    for (const dir of offsets) {
      const child = offset(center, dir, size * .343)
      sponge(child, size * .312, depth - 1, parent ?? child)
    }
  }
  if (level === 3) {
    for (const dir of offsets) {
      if (dir.includes(0)) continue
      const cluster = offset(origin, dir, .303)
      sponge(cluster, .411, 2, cluster)
    }
  } else {
    sponge(origin, level === 0 ? .72 : 1, level)
  }

  if (satellites) {
    // Loose fragments orbit outside the larger structure. A negative size
    // identifies them without requiring a separate draw call.
    for (let i = 0; i < 70; i++) {
      const a = random() * Math.PI * 2
      const r = .84 + random() * .61
      data.push(r * Math.cos(a), r * Math.sin(a) * .8, (random() - .5) * 1.8,
        -(.005 + .035 * random() ** 4), random(), random(), random(), random())
    }
  }
  return new Float32Array(data)
}

// Project the corners and edges of each gridded cube face onto a rounded
// box. Only the bevel needs subdivisions. Winding is outward on all faces.
export function bevelledBox() {
  const vertices: number[] = []
  const indices: number[] = []
  const inner = .89
  const ticks = [-1, -inner, inner, 1]
  for (let axis = 0; axis < 3; axis++) {
    for (const sign of [-1, 1]) {
      const base = vertices.length / 6
      for (const y of ticks) for (const x of ticks) {
        const p = [sign, x * sign, y]
        const core = p.map(q => Math.max(-inner, Math.min(inner, q)))
        const normal = p.map((q, i) => q - core[i])
        const length = Math.hypot(...normal)
        const order = [axis, (axis + 1) % 3, (axis + 2) % 3]
        for (const i of order) vertices.push(core[i] + normal[i] / length * (1 - inner))
        for (const i of order) vertices.push(normal[i] / length)
      }
      for (let v = 0; v < 3; v++) for (let u = 0; u < 3; u++) {
        const i = base + 4 * v + u
        indices.push(i, i + 1, i + 4, i + 1, i + 5, i + 4)
      }
    }
  }
  return { vertices: new Float32Array(vertices), indices: new Uint16Array(indices) }
}
