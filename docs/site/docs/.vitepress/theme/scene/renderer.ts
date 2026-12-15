import { bevelledBox, randomSource, structure } from './geometry'
import { boxVertex, boxFragment, dustVertex, dustFragment, bloomVertex, bloomFragment, fragmentsVertex } from './shaders'

export interface SceneFrame {
  level: number
  time: number
  yaw: number
  pitch: number
  roll: number
  spread: number
  burst: number
}

function orientation({ yaw, pitch, roll }: SceneFrame) {
  const u = Math.cos(yaw), v = Math.sin(yaw)
  const c = Math.cos(pitch), s = Math.sin(pitch)
  const a = Math.cos(roll), b = Math.sin(roll)
  return new Float32Array([
    a*u + b*s*v, b*u - a*s*v, c*v,
    -b*c, a*c, s,
    b*s*u - a*v, -b*v - a*s*u, c*u,
  ])
}

export function createRenderer(gl: WebGL2RenderingContext) {
  const resources: (() => void)[] = []
  function dispose() {
    for (const release of resources.splice(0)) release()
  }

  function program(vertex: string, fragment: string) {
    const shader = gl.createProgram()
    if (!shader) throw new Error('WebGL program unavailable')
    resources.push(() => gl.deleteProgram(shader))
    for (const [source, type] of [[vertex, gl.VERTEX_SHADER], [fragment, gl.FRAGMENT_SHADER]] as const) {
      const stage = gl.createShader(type)
      if (!stage) throw new Error('WebGL shader unavailable')
      gl.shaderSource(stage, source)
      gl.compileShader(stage)
      gl.attachShader(shader, stage)
      gl.deleteShader(stage)
    }
    gl.linkProgram(shader)
    if (!gl.getProgramParameter(shader, gl.LINK_STATUS)) {
      const stages = gl.getAttachedShaders(shader) ?? []
      throw new Error([gl.getProgramInfoLog(shader), ...stages.map(s => gl.getShaderInfoLog(s))].join(' '))
    }
    const location = (name: string) => gl.getUniformLocation(shader, name)
    const view = location('view'), scale = location('scale'), pixels = location('pixels')
    const clock = location('clock'), spread = location('spread'), burst = location('burst')
    return (pose: SceneFrame, rotation: Float32Array, unit: number) => {
      gl.useProgram(shader)
      gl.uniformMatrix3fv(view, false, rotation)
      gl.uniform2f(scale, unit * 2 / gl.drawingBufferWidth, unit * 2 / gl.drawingBufferHeight)
      gl.uniform1f(pixels, unit)
      gl.uniform1f(clock, pose.time)
      gl.uniform1f(spread, pose.spread)
      gl.uniform1f(burst, pose.burst)
    }
  }

  function buffer(data: Float32Array | Uint16Array) {
    const target = data instanceof Uint16Array ? gl.ELEMENT_ARRAY_BUFFER : gl.ARRAY_BUFFER
    const value = gl.createBuffer()
    if (!value) throw new Error('WebGL buffer unavailable')
    resources.push(() => gl.deleteBuffer(value))
    gl.bindBuffer(target, value)
    gl.bufferData(target, data, gl.STATIC_DRAW)
    return value
  }

  function attribute(index: number, length: number, stride: number, start: number, divisor = 0) {
    gl.enableVertexAttribArray(index)
    gl.vertexAttribPointer(index, length, gl.FLOAT, false, stride * 4, start * 4)
    gl.vertexAttribDivisor(index, divisor)
  }

  function array() {
    const vao = gl.createVertexArray()
    if (!vao) throw new Error('WebGL vertex array unavailable')
    resources.push(() => gl.deleteVertexArray(vao))
    gl.bindVertexArray(vao)
    return vao
  }

  try {
    const boxes = program(boxVertex, boxFragment)
    const bloom = program(bloomVertex, bloomFragment)
    const dust = program(dustVertex, dustFragment)
    const fragments = program(fragmentsVertex, dustFragment)
    // The single-agent face samples the alpha channel on texture unit 0.
    // A complete, transparent texel keeps the model usable without the SVG.
    const stamp = gl.createTexture()
    if (!stamp) throw new Error('WebGL texture unavailable')
    resources.push(() => gl.deleteTexture(stamp))
    gl.bindTexture(gl.TEXTURE_2D, stamp)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, null)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
    let stamped = false
    const { vertices, indices } = bevelledBox()
    const solid = array()
    buffer(vertices)
    attribute(0, 3, 6, 0)
    attribute(1, 3, 6, 3)
    buffer(indices)

    const field = array()
    const count = 19500
    const seeds = buffer(Float32Array.from({ length: count * 4 }, randomSource()))
    attribute(0, 4, 4, 0)

    // Allocate the expensive federation only if requested. The instance
    // buffer is shared by the solid and transparent passes.
    const levels = new Map<number, { buffer: WebGLBuffer; count: number }>()
    const particles = array()
    gl.bindBuffer(gl.ARRAY_BUFFER, seeds)
    attribute(0, 4, 4, 0)
    const lights = array()
    let current = -1
    function instances(level: number) {
      let batch = levels.get(level)
      if (!batch) {
        const cells = structure(level)
        batch = { buffer: buffer(cells), count: cells.length / 8 }
        levels.set(level, batch)
      }
      if (current !== level) {
        current = level
        gl.bindBuffer(gl.ARRAY_BUFFER, batch.buffer)
        for (const vao of [solid, particles, lights]) {
          gl.bindVertexArray(vao)
          attribute(2, 4, 8, 0, vao === lights ? 0 : 1)
          attribute(3, 4, 8, 4, vao === lights ? 0 : 1)
        }
      }
      return batch.count
    }

    gl.enable(gl.DEPTH_TEST)
    gl.enable(gl.CULL_FACE)
    // Premultiplied ink particles must also read against a light page.
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    function draw(pose: SceneFrame, imprint?: HTMLCanvasElement) {
      if (imprint && !stamped) {
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, imprint)
        gl.generateMipmap(gl.TEXTURE_2D)
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR)
        stamped = true
      }
      const width = gl.drawingBufferWidth, height = gl.drawingBufferHeight
      const unit = Math.min(height * .493, width * .463) / (1 + pose.spread * .37)
      const rotation = orientation(pose)
      const n = instances(pose.level)
      gl.viewport(0, 0, width, height)
      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
      gl.bindVertexArray(solid)
      boxes(pose, rotation, unit)
      gl.drawElementsInstanced(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0, n)

      gl.enable(gl.BLEND)
      gl.depthMask(false)
      gl.bindVertexArray(lights)
      bloom(pose, rotation, unit)
      gl.drawArrays(gl.POINTS, 0, n)
      if (pose.burst > .01) {
        gl.bindVertexArray(particles)
        fragments(pose, rotation, unit)
        gl.drawArraysInstanced(gl.POINTS, 0, Math.ceil(8500 / n), n)
      }
      gl.bindVertexArray(field)
      dust(pose, rotation, unit)
      gl.drawArrays(gl.POINTS, 0, unit < 220 ? 11000 : count)
      gl.depthMask(true)
      gl.disable(gl.BLEND)
    }
    return { draw, dispose }
  } catch (error) {
    dispose()
    throw error
  }
}
