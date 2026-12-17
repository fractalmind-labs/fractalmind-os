// WebGL 2. The studio, anodized metal and particle field are procedural.
// Only the single-agent mark samples an image.
const materials = /* glsl */ `
const vec3 vermilion = vec3(243., 71., 36.) / 255.;
const vec3 ink = vec3(28., 33., 31.) / 255.;
`
const camera = /* glsl */ `#version 300 es
precision highp float;
uniform mat3 view;
uniform vec2 scale;
uniform float clock;
uniform float spread;
uniform float burst;
uniform float pixels;
mat2 turn(float a) {
  float c = cos(a), s = sin(a);
  return mat2(c, s, -s, c);
}
vec4 project(vec3 p) {
  return vec4(p.xy * scale, -p.z * .32, 1. - p.z * .225);
}
`

const lattice = /* glsl */ `
layout(location=2) in vec4 cell;
layout(location=3) in vec4 group;
vec3 center() {
  if (cell.w < 0.) {
    vec3 loose = cell.xyz;
    loose.xy = turn(clock * (.025 + group.z * .055)) * loose.xy;
    loose.y += .07 * sin(clock * .6 + group.w * 73.);
    return loose * (1. + burst * .4);
  }
  vec3 local = cell.xyz - group.xyz;
  vec3 p = group.xyz * (1. + spread * .56) + local * (1. + spread * .19);
  float phase = group.w * 25.;
  p += burst * (p * (.55 + group.w) + .14 * vec3(sin(phase), cos(phase), sin(phase * 9.)));
  return view * p;
}
float edge() {
  return abs(cell.w) * (1. - burst * .997);
}
float light() {
  float threshold = cell.w > .2 ? .986 : .95;
  return step(threshold, group.w) * (.95 + .05 * sin(clock * 1.6 + group.w * 117.));
}
`

export const boxVertex = camera + lattice + /* glsl */ `
layout(location=0) in vec3 point;
layout(location=1) in vec3 normal;
out vec3 position;
out vec3 surface;
out vec3 local;
out vec3 optics;
flat out float size;
void main() {
  mat3 basis = view;
  float twist = burst * (group.w - .5) * 3.5;
  if (cell.w < 0.) twist += group.x * 5. + clock * group.y * .4;
  vec3 pos = point, n = normal;
  pos.xy = turn(twist) * pos.xy;
  n.xy = turn(twist) * n.xy;
  pos.yz = turn(twist * .67) * pos.yz;
  n.yz = turn(twist * .67) * n.yz;
  position = center() + basis * pos * (.5 * edge());
  surface = basis * n;
  local = point;
  size = cell.w;
  // Recessed walls receive less of the studio environment.
  float exposure = smoothstep(-.12, .48, dot(cell.xyz, normal) + abs(cell.w) * .5);
  optics = vec3(group.w, light(), mix(exposure, 1., min(1., spread + burst)));
  gl_Position = project(position);
}
`

export const boxFragment = /* glsl */ `#version 300 es
precision highp float;
in vec3 position;
in vec3 surface;
in vec3 local;
in vec3 optics;
flat in float size;
uniform float clock;
uniform sampler2D imprint;
out vec4 color;
${materials}

float strip(float x, float w) {
  return 1. - smoothstep(w * .3, w, abs(x));
}

void main() {
  vec3 n = normalize(surface);
  vec3 eye = normalize(vec3(0., 0., 4.444) - position);
  vec3 ray = reflect(-eye, n);
  float rim = pow(1. - clamp(dot(n, eye), 0., 1.), 3.);
  float sky = smoothstep(-.52, .88, n.y);
  float key = max(0., dot(n, normalize(vec3(-.78, .84, .22))));
  float grain = optics.x;
  float occlusion = .43 + .57 * optics.z;
  float depth = smoothstep(-.74, .68, position.z);
  vec3 silver = vec3(.92, .91, .86);
  vec3 paper = vec3(.98, .97, .93);

  // Finite soft boxes in reflection space. The stripe slides across each
  // face as it turns, independently of the diffuse light and bevel.
  vec3 r = ray + position * .58;
  float band = strip(r.x - .34 * r.y + .14 * r.z + .89, .42);
  float window = strip(r.y - .37 * r.x - .9, .44);
  float edgeLight = strip(r.x + .16 * r.y - 1.12, .17);
  float floorLight = strip(r.y + .68, .16);
  vec3 studio = silver * (.31 * band + .48 * window)
    + paper * (.48 * edgeLight + .21 * floorLight);
  vec3 metal = mix(ink, silver, .14 + .45 * key + .30 * sky);
  metal += studio * (.33 + .34 * grain);
  metal *= (.86 + .16 * grain) * (.76 + .25 * depth) * occlusion;
  metal += silver * rim * .25;

  // The second largest local coordinate measures distance to a face edge.
  vec3 a = abs(local);
  float border = max(min(a.x, a.y), min(a.z, max(a.x, a.y)));
  float aa = clamp(fwidth(border), .002, .19);
  float chamfer = smoothstep(.88 - aa, .98, border);
  float line = 1. - smoothstep(.008, .016 + aa * .82, abs(border - .875));
  vec3 glint = paper * (chamfer * (.10 + .20 * sky + .22 * band) + line * .13);
  float edgeStrength = mix(.44, 1., smoothstep(.03, .112, size));
  metal += glint * (.45 + .55 * occlusion) * edgeStrength;
  float wave = fract(clock * .138) * 4.6 - 1.5;
  float pulse = strip(position.x + position.y * .7 - wave, .225);
  metal += paper * pulse * (.035 + .21 * chamfer) * occlusion;
  // Subtle inner reflection visible on the larger single-agent faces.
  metal += silver * .08 * strip(border - .799, .013) * (1. - smoothstep(.01, .06, aa));

  vec3 lit = vermilion * (.71 + .26 * key + .18 * sky) * (.7 + .3 * occlusion);
  lit += paper * (.12 * sky + .08 * rim) + glint * .56;
  vec3 rgb = mix(metal, lit, optics.y);
  // Object-local UVs keep the imprint upright on both opposite faces.
  if (size > .6 && abs(local.z) > .989) {
    vec2 uv = vec2(local.x * sign(local.z), -local.y) / 1.28 + .5;
    rgb = mix(rgb, vermilion + .08 * studio, texture(imprint, uv).a);
  }
  color = vec4(rgb, 1.);
}
`

export const bloomVertex = camera + lattice + /* glsl */ `
out float power;
void main() {
  float brightness = light();
  if (brightness < .01) {
    gl_Position = vec4(2., 2., 2., 1.);
    gl_PointSize = 1.;
    power = 0.;
    return;
  }
  vec3 pos = center();
  pos.z += edge() * .86;
  gl_Position = project(pos);
  gl_PointSize = clamp(edge() * pixels * 4.8 / gl_Position.w, 3., 350.);
  power = brightness * (1. - smoothstep(.11, .4, cell.w) * .4) * (1. - burst);
}
`

export const bloomFragment = /* glsl */ `#version 300 es
precision highp float;
in float power;
out vec4 color;
${materials}
void main() {
  vec2 p = gl_PointCoord * 2. - 1.;
  float falloff = max(0., 1. - dot(p,p));
  color = vec4(vermilion, 1.) * power * pow(falloff, 3.) * .11;
}
`

// One broad dust belt and several much thinner inclined filaments share
// the depth buffer with the sculpture. Their front arcs can eclipse it.
export const dustVertex = camera + /* glsl */ `
layout(location=0) in vec4 seed;
out vec4 tint;
${materials}
void main() {
  float t = seed.x * 6.283185 + clock * (.056 + .016 * seed.y);
  float lane = float(gl_VertexID % 5);
  float angle = lane * .27 + clock * .048;
  float haze = step(.58, seed.w);
  float width = (seed.z - .5) * (.01 + .56 * haze);
  float radius = 1.06 + width + lane * .048 + .083 * sin(t * 3. + angle);
  vec3 p = vec3(cos(t) * radius, .08 * sin(t * 2. - angle), sin(t) * radius);
  p.y += (seed.y - .5) * (.008 + haze * .49);
  p.yz = turn(.27 * cos(angle * 1.54) + .17) * p.yz;
  p.xy = turn(.35 + .11 * sin(angle) + view[0].y * .14) * p.xy;
  float size = .0046 + .006 * pow(seed.y, 7.);
  float intensity = (.24 + .45 * pow(seed.y, 4.)) * (.73 + .27 * sin(t * 9. - clock));
  if (seed.w > .79) {
    p = (seed.xyz - .5) * vec3(4.5, 3., 3.);
    p.y += .08 * sin(clock * .25 + t);
    p.x += .05 * cos(clock * .21 + t);
    size = .003 + .013 * pow(seed.z, 8.);
    intensity = .2 + .59 * pow(seed.x, 3.);
  }
  // Keep the near strands transparent when crossing the center.
  intensity *= mix(.41, 1., smoothstep(.39, .91, length(p.xy)));
  p *= 1. + .24 * burst;
  gl_Position = project(p);
  gl_PointSize = clamp(size * pixels / gl_Position.w, 1., 10.);
  tint = vec4(mix(ink, vermilion, step(.93, seed.y)), 1.)
    * intensity * (.27 + .30 * smoothstep(-1., .1, p.z));
}
`

export const dustFragment = /* glsl */ `#version 300 es
precision highp float;
in vec4 tint;
out vec4 color;
void main() {
  vec2 p = gl_PointCoord * 2. - 1.;
  color = tint * max(0., 1. - dot(p,p));
}
`

// Released points start at the individual cell centers. The same field
// runs backwards on reassembly and is skipped entirely while at rest.
export const fragmentsVertex = camera + lattice + /* glsl */ `
layout(location=0) in vec4 noisePoint;
out vec4 tint;
${materials}
void main() {
  vec3 seed = fract(noisePoint.xyz + group.w * vec3(17.3, 12.5, 9.8));
  vec3 p = view * cell.xyz;
  vec3 drift = seed - .5;
  drift.xy = turn(clock * .61 + burst * 1.8) * drift.xy;
  p += drift * (.91 * abs(cell.w) + burst * 1.36) + p * burst * .8;
  p.x += .38 * burst * sin(3. * p.y + group.w);
  gl_Position = project(p);
  gl_PointSize = clamp((.002 + .012 * seed.z) * pixels / gl_Position.w, 1., 7.);
  tint = vec4(mix(ink, vermilion, step(.76, seed.y)), 1.)
    * burst * (.22 + .72 * seed.x);
}
`
