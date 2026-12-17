import { randomSource } from './geometry'

// The branch map uses a 1000-unit proof of canopy.svg. Inherit the distance
// travelled at each junction, so one pulse divides without skipping a beat.
type Point = [number, number]
type Junction = { x: number; y: number; distance: number }
type Branch = { path: Path2D; start: number; width: number }

export const artWidth = 1920
export const artHeight = artWidth * 1024 / 1140

function traceBranches() {
  const unit = artWidth / 1000
  const branches: Branch[] = []
  const ends: Point[] = []
  function trace(from: Junction, width: number, ...points: Point[]) {
    let { x, y, distance } = from
    const path = new Path2D()
    path.moveTo(x * unit, y * unit)
    for (const [u, v] of points) {
      path.lineTo(u * unit, v * unit)
      distance += Math.hypot(x - u, y - v) * unit
      x = u
      y = v
    }
    branches.push({ path, start: from.distance, width })
    return { x, y, distance }
  }
  function tips(from: Junction, ...points: Point[]) {
    for (const point of points) {
      trace(from, 2.5, point)
      ends.push([point[0] * unit, point[1] * unit])
    }
  }

  const trunk = trace({ x: 639, y: 904, distance: 0 }, 10, [639, 620])
  const joint = trace(trunk, 8, [537, 516])
  const left = trace(joint, 8, [467, 450])
  const right = trace(trunk, 8, [780, 479])

  const elbow = trace(left, 5, [366, 450], [299, 378])
  const west = trace(elbow, 4, [205, 378], [160, 418])
  const outer = trace(west, 3, [120, 378])
  tips(trace(outer, 3, [88, 378], [63, 401]), [28, 401], [37, 428])
  tips(trace(outer, 3, [120, 321]), [78, 280], [165, 279])
  const turn = trace(west, 3, [121, 453])
  tips(trace(turn, 3, [89, 453]), [57, 420], [62, 478])
  tips(trace(turn, 3, [121, 497]), [90, 529], [150, 525])
  const upperLeft = trace(elbow, 4, [298, 320])
  tips(trace(upperLeft, 3, [270, 281], [240, 249], [240, 193]), [201, 159], [279, 159])
  tips(trace(upperLeft, 3, [341, 284]), [317, 260], [365, 260])
  const lowerLeft = trace(left, 4, [368, 455], [291, 526])
  tips(trace(lowerLeft, 3, [240, 502], [240, 474]), [214, 457], [257, 452])
  tips(trace(lowerLeft, 3, [285, 572], [254, 587], [254, 616]), [227, 638], [276, 640])
  const side = trace(joint, 5, [460, 611])
  tips(trace(side, 3, [436, 614], [430, 635], [407, 659]), [371, 659], [396, 691])
  tips(trace(side, 3, [400, 580]), [403, 553], [375, 587])

  const north = trace(left, 6, [466, 400], [466, 311])
  const top = trace(north, 4, [504, 271], [541, 235], [541, 178])
  tips(trace(top, 3, [469, 98], [469, 79]), [438, 48], [493, 50])
  tips(trace(top, 3, [627, 100], [627, 78]), [583, 38], [667, 34])
  const upper = trace(north, 5, [385, 240], [385, 202])
  tips(trace(upper, 3, [343, 162], [343, 135]), [310, 108], [368, 103])
  tips(trace(upper, 3, [425, 150]), [403, 120], [452, 122])
  tips(trace(north, 3, [506, 269], [471, 235]), [447, 206], [494, 211])

  const east = trace(right, 6, [846, 424], [846, 330])
  const inner = trace(east, 5, [750, 244])
  tips(trace(inner, 3, [689, 244], [663, 211]), [640, 179], [628, 211])
  const high = trace(inner, 3, [750, 162])
  tips(trace(high, 3, [702, 120]), [675, 96], [733, 95])
  tips(trace(high, 3, [787, 126], [787, 88]), [755, 56], [824, 55])
  const highEast = trace(east, 5, [937, 242], [937, 160])
  tips(trace(highEast, 3, [981, 119], [981, 101]), [961, 81], [999, 84])
  tips(trace(highEast, 3, [890, 116]), [861, 95], [915, 97])
  tips(trace(right, 5, [846, 465], [928, 466], [976, 407], [971, 371]), [944, 333], [990, 334])
  const inside = trace(right, 5, [748, 481], [675, 403])
  tips(trace(inside, 3, [633, 366], [633, 329]), [608, 312], [660, 306])
  tips(trace(inside, 3, [722, 368]), [707, 335], [746, 368])
  const low = trace({ x: 1005, y: 664, distance: 1600 }, 4, [955, 710], [909, 749])
  tips(trace(low, 3, [868, 793], [862, 819]), [834, 848], [893, 848])
  tips(trace(low, 3, [858, 714], [858, 658]), [828, 626], [897, 633])
  return { branches, ends }
}

export function createFlow() {
  const { branches, ends } = traceBranches()
  const random = randomSource()
  const seeds = Array.from({ length: 120 }, (_, i) => ({
    origin: ends[i % ends.length],
    angle: random() * Math.PI * 2,
    start: random(), speed: .11 + random() * .15, size: 2 + random() ** 3 * 6,
  }))

  return (ctx: CanvasRenderingContext2D, t: number, x: number, y: number, focus: number) => {
    // Draw inside the opaque branches. The paper and the type remain untouched.
    ctx.globalCompositeOperation = 'source-atop'
    // Keep the start and end of the wave outside the artwork for a seamless loop.
    const front = (t * 375 + 540) % 2900
    const light = ctx.createRadialGradient(1228, 2510, front, 1228, 2510, front + 770)
    light.addColorStop(0, '#ff983300')
    light.addColorStop(.62, '#ffae4360')
    light.addColorStop(1, '#ff983300')
    ctx.fillStyle = light
    ctx.fillRect(0, 0, artWidth, artHeight)
    ctx.lineJoin = ctx.lineCap = 'round'
    const travel = t * 350 + 615
    for (const { path, start, width } of branches) {
      ctx.lineDashOffset = start - travel
      ctx.setLineDash([122, 852])
      ctx.strokeStyle = '#ffbc5c70'
      ctx.lineWidth = width * 2.2
      ctx.stroke(path)
      ctx.lineDashOffset -= 59
      ctx.setLineDash([64, 910])
      ctx.strokeStyle = '#ffe1a8a6'
      ctx.lineWidth = width
      ctx.stroke(path)
      ctx.lineDashOffset -= 64
      ctx.setLineDash([.1, 973.9])
      ctx.strokeStyle = '#fff6d8'
      ctx.lineWidth = width * 2
      ctx.stroke(path)
    }
    if (focus > .01) {
      ctx.globalAlpha = focus
      const glow = ctx.createRadialGradient(x, y, 0, x, y, 350)
      glow.addColorStop(0, '#ffde82d1')
      glow.addColorStop(.35, '#ffad4b88')
      glow.addColorStop(1, '#ffad4b00')
      ctx.fillStyle = glow
      ctx.fillRect(x - 350, y - 350, 700, 700)
    }
    ctx.globalCompositeOperation = 'destination-over'
    ctx.fillStyle = '#f34724'
    for (const { origin, angle, start, speed, size } of seeds) {
      const age = (t * speed + start) % 1
      const radius = age * 228
      const a = angle + age * .75 + .35 * Math.sin(t * .68 + angle)
      const u = origin[0] + Math.cos(a) * radius
      const v = origin[1] + Math.sin(a) * radius - age * 94
      const pull = focus * .45 * Math.max(0, 1 - Math.hypot(u - x, v - y) / 410)
      ctx.globalAlpha = (.5 + pull) * Math.sin(age * Math.PI)
      ctx.fillRect(u + (x - u) * pull, v + (y - v) * pull, size, size)
    }
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }
}
