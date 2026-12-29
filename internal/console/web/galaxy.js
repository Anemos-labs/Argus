// The sky pass receives centered, upward-positive screen coordinates. Time
// is in seconds. All layers are procedural and require no texture bindings.
export const skyShader = `#version 300 es
precision highp float;
precision highp int;

in vec2 uv;
uniform float uTime;
uniform vec2 uOrbit;
uniform float uAspect;
out vec4 fragColor;

const float PI = 3.14159265359;
const float TAU = 6.28318530718;
const mat3 turn = mat3(
    0.00,  0.80,  0.60,
   -0.80,  0.36, -0.48,
   -0.60, -0.48,  0.64
);

float bell(float x) {
    return exp2(-x*x);
}

// Hash four corners together. Integer lattice coordinates keep the dust
// stationary in world space when the viewer circles the graph.
vec4 random4(uvec4 n) {
    n ^= n >> 16u;
    n *= 0x7feb352du;
    n ^= n >> 15u;
    n *= 0x846ca68bu;
    n ^= n >> 16u;
    return vec4(n >> 8u) * (1.0 / 16777216.0);
}

float dust(vec3 p) {
    uvec3 cell = uvec3(ivec3(floor(p)));
    vec3 f = fract(p);
    f = f*f*(3.0-2.0*f);
    const uint dy = 0x9e3779b9u;
    const uint dz = 0x85ebca6bu;
    uint seed = cell.x + cell.y*dy + cell.z*dz;
    uvec4 face = seed + uvec4(0u, 1u, dy, dy+1u);
    vec4 v = mix(random4(face), random4(face+dz), f.z);
    return mix(mix(v.x, v.y, f.x), mix(v.z, v.w, f.x), f.y);
}

float billows(vec3 p) {
    float n = 0.53*dust(p);
    p = turn*p*2.07 + vec3(7.4, 16.2, 2.1);
    n += 0.27*dust(p);
    p = turn*p*2.13 + vec3(11.9, 4.2, 8.6);
    n += 0.13*dust(p);
    return n + 0.07*dust(turn*p*2.05);
}

// Intersect the view ray with a sphere centered on the graph. The ratio
// is camera radius / sphere radius, so nearby layers travel farther.
vec3 shell(vec3 eye, vec3 ray, float ratio) {
    float b = ratio * dot(eye, ray);
    return eye*ratio + ray*(sqrt(1.0-ratio*ratio+b*b)-b);
}

// Staggered latitude rings use an integral number of cells around each
// parallel. Longitude wraps without a seam. Estimate the footprint on the
// sphere before selecting a cell so the wrap never widens a star.
vec3 stars(vec3 dir, float rows, float cutoff, float intensity) {
    vec3 dx = dFdx(dir);
    vec3 dy = dFdy(dir);
    float pixel = clamp((rows/PI)*sqrt(max(dot(dx,dx), dot(dy,dy))), 0.006, 0.20);
    float y = min(rows-0.0001, rows*(0.5+asin(clamp(dir.y, -1.0, 1.0))/PI));
    float ring = floor(y);
    float columns = max(1.0, floor(2.0*rows*sin(PI*(ring+0.5)/rows)+0.5));
    float longitude = atan(dir.x+0.0000001, dir.z)/TAU;
    vec2 cell = vec2(fract(longitude+ring*0.618034)*columns, y);
    uvec2 id = uvec2(floor(cell));
    uint seed = id.x + 4099u*id.y + 1048583u*uint(rows);
    vec4 h = random4(seed + uvec4(0u, 0x517cc1b7u, 0x68bc21ebu, 0xa511e9b3u));
    if (h.z < cutoff) return vec3(0.0);

    vec2 q = fract(cell) - (0.18+0.64*h.xy);
    float distance2 = dot(q,q);
    float r2 = distance2 / (pixel*pixel);
    float power = (h.z-cutoff)/(1.0-cutoff);
    power *= power;
    power *= power;
    float core = exp2(-r2*mix(5.4, 1.9, power));
    float halo = 0.10*power*exp2(-0.32*r2);
    float fade = 1.0-smoothstep(0.0196, 0.0324, distance2);
    float glint = 0.95+0.05*sin(h.x*TAU + uTime*(0.37+0.4*h.y));
    vec3 tint = mix(vec3(0.43,0.74,1.0), vec3(0.91,0.97,1.0), h.w);
    tint = mix(tint, vec3(1.0,0.69,0.30), smoothstep(0.77,0.91,h.w));
    return tint * ((core+halo)*fade*glint*intensity*(0.15+0.85*power));
}

void main() {
    vec2 s = sin(uOrbit);
    vec2 c = cos(uOrbit);
    vec3 eye = vec3(s.x*c.y, s.y, c.x*c.y);
    vec3 right = vec3(c.x, 0.0, -s.x);
    vec3 up = cross(eye, right);
    vec2 screen = uv*vec2(uAspect, 1.0);
    vec3 ray = normalize(-eye*2.14 + right*screen.x + up*screen.y);

    // The broad sweep frames the graph in portrait and landscape. Fine
    // structure belongs to distinct, orbiting lines of sight through it.
    vec3 farDir = shell(eye, ray, 0.035);
    vec3 midDir = shell(eye, ray, 0.22);
    vec3 nearDir = shell(eye, ray, 0.48);
    vec3 drift = 0.16*sin(uTime*vec3(0.019,0.015,0.023)+vec3(2.4,1.3,4.9));
    vec3 deep = turn*farDir*3.7 + vec3(13.1,6.7,3.5) + drift;
    float swell = dust(deep);
    float fold = dust(turn*deep*1.93 + vec3(8.6,2.4,9.5));
    vec3 plume = midDir*7.8 + right*((swell-0.5)*1.45) + up*((fold-0.5)*1.81) - drift;
    float cloud = billows(plume);
    float veil = dust(turn*nearDir*12.3 + 2.3*drift + vec3(3.6,5.1,8.7));
    float lace = dust(turn*plume*13.7);

    float x = uv.x * clamp(uAspect, 1.1, 2.12);
    float arc = 0.075 + 0.285*x + 0.145*sin(1.67*x+0.44+0.34*s.x) + 0.09*s.y;
    float height = uv.y-arc + 0.45*(swell-0.5) + 0.25*(fold-0.5);
    float ridge = height + 0.44*(cloud-0.5) + 0.043*(lace-0.5);
    float density = smoothstep(0.22, 0.76, cloud + 0.31*(swell-0.5));
    float glow = bell(1.80*height);
    float filaments = bell(3.4*(ridge-0.095));
    float rim = bell(11.5*(ridge-0.11))*(0.35+0.65*lace);
    float front = ridge + 0.29*(veil-0.5);
    float extinction = bell(8.1*(front+0.04)) * (0.42+0.49*veil);
    float gold = bell(14.0*(front+0.145)) *
                 smoothstep(0.47, 0.73, 0.47*fold+0.36*cloud+0.17*lace);

    vec3 blue = vec3(0.020,0.073,0.165);
    vec3 teal = vec3(0.026,0.206,0.212);
    vec3 gas = mix(blue, teal, smoothstep(0.29,0.72, 0.66*swell+0.34*fold));
    vec3 haze = vec3(0.016,0.051,0.106)*glow*(0.16+0.84*fold);
    haze += gas*filaments*(0.13+1.14*density);
    haze += vec3(0.030,0.118,0.125)*rim*density;
    haze *= 1.0-extinction;
    haze += vec3(0.226,0.117,0.039)*gold;

    vec3 points = stars(turn*farDir, 213.0, 0.57, 0.30)*(1.0-0.78*extinction);
    points += stars(turn*turn*midDir, 109.0, 0.58, 0.46)*(1.0-0.43*extinction);
    points += stars(nearDir, 49.0, 0.73, 0.69);

    float radius = length(uv*vec2(0.93,1.10));
    float frame = smoothstep(0.10, 0.92, radius);
    float vignette = 1.0-0.42*smoothstep(0.83,1.47,radius);
    vec3 night = mix(vec3(0.008,0.017,0.040), vec3(0.018,0.041,0.077), swell);
    vec3 color = night + haze*(0.075+0.925*frame) + points*(0.38+0.62*frame);
    fragColor = vec4(color*vignette, 1.0);
}
`;
