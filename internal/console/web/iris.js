export const irisShader = `#version 300 es
precision highp float;
in vec2 uv;
out vec4 fragColor;
uniform float uTime;
uniform float uPulse;
uniform vec2 uOrbit;

const float TAU = 6.28318530718;
const float RADIUS = 0.55;
const vec3 VIEW = vec3(0.,0.,1.);
const vec3 AMBER = vec3(1.,.305,.032);
const vec3 GOLD = vec3(1.,.558,.158);
const vec3 WHITE = vec3(1.,.845,.547);
const vec3 BLUE = vec3(.398,.638,1.);

float sat(float x) { return clamp(x,0.,1.); }
float bell(float x) { return exp2(-x*x); }
float stroke(float x,float w,float aa) {
  return smoothstep(-w-aa,-w+aa,x) - smoothstep(w-aa,w+aa,x);
}
float arc(float angle,float count,float radius) {
  return (fract(angle*(count/TAU)+.5)-.5)*(TAU/count)*radius;
}
float grain(vec2 q) {
  vec3 p = fract(q.xyx*vec3(.1031,.103,.0973));
  p += dot(p,p.yzx+33.33);
  return fract((p.x+p.y)*p.z);
}

// A studio of broad softboxes and narrow strip lights, sampled in the
// reflection direction. Brass absorbs blue light, graphite picks up the sky.
vec3 metal(vec3 n,float brass,float t) {
  vec3 r = reflect(-VIEW,n);
  vec3 tint = mix(vec3(.103,.132,.185),vec3(.94,.449,.093),brass);
  float edge = pow(1.-sat(n.z),3.);
  float sweep = .12*sin(.31*t);
  float bar = r.x+.365*r.y-sweep;
  float skylight = bell((bar+.47)*3.4)*smoothstep(-.26,.64,r.y);
  float strip = bell((bar+.55)*22.)*smoothstep(-.12,.55,r.y);
  float bounce = bell((r.y+.61-.22*r.x)*9.)*smoothstep(-.75,.3,r.x);
  float cool = bell((bar-.81)*11.)*smoothstep(-.38,.44,r.y);
  float hard = pow(sat(dot(r,normalize(vec3(-.55+sweep,.59,.6)))),105.);
  vec3 env = vec3(.067,.073,.098) + .09*max(r.y,0.)*BLUE;
  env += (1.2*skylight+2.8*strip+6.*hard)*vec3(1.,.91,.78);
  env += 1.47*bounce*GOLD + 2.1*cool*BLUE;
  return tint*env + edge*(tint*.58+BLUE*.061) + hard*WHITE*.55;
}

// The shell is a unit hemisphere. In eye space the layers are machined
// from the same blank, so the pupil tracks the viewer with subtle parallax.
vec3 eye(vec3 n,float aa,float t,float pulse) {
  float yaw = .168*sin(uOrbit.x)+.053*sin(t*.237);
  float pitch = .132*sin(uOrbit.y)+.041*sin(t*.171+.4);
  vec3 axis = normalize(vec3(yaw,pitch,1.));
  vec3 ex = normalize(vec3(1.,0.,-yaw));
  vec3 ey = cross(axis,ex);
  vec2 p = vec2(dot(n,ex),dot(n,ey));
  float r = length(p);
  vec2 q = p/max(r,.00001);
  vec3 radial = ex*q.x+ey*q.y;
  vec3 tangent = ey*q.x-ex*q.y;
  float a = atan(p.y,p.x+.000001);
  float turn = .091*sin(t*.31)+.067*sin(uOrbit.x);
  float lip = .323+.009*sin(t*.56)-.024*pulse;
  float glint = sat(.39-.41*q.x+.55*q.y);
  vec3 rgb;

  if (r > .706) {
    // Outer armour, alternating recessed facets and a knurled retaining ring.
    float rot = a-.18*turn;
    float seam = arc(rot,12.,r);
    float panel = smoothstep(.87,.90,r);
    float bevel = -.35*bell((r-.783)/.024)+.34*bell((r-.852)/.018)
                  -.42*bell((r-.914)/.017);
    vec3 shellN = normalize(n+radial*bevel+tangent*(.15*seam*panel));
    float grooves = .97+.03*cos(r*397.)*(1.-smoothstep(.005,.012,aa));
    rgb = metal(shellN,.033,t)*grooves;
    rgb *= 1.-panel*.88*stroke(seam,.008,aa);
    rgb += panel*BLUE*.081*stroke(seam-.012,.003,aa)*glint;
    float knurl = stroke(r-.854,.025,aa);
    rgb *= 1.-knurl*.78;
    rgb += knurl*GOLD*(.044+.235*glint)*stroke(arc(rot-.045,80.,r),.011,aa);
    rgb *= 1.-.93*stroke(r-.768,.042,aa);
    rgb += GOLD*(.065+.76*glint)*stroke(r-.797,.006,aa);
    rgb += AMBER*(.21+.38*pulse)*stroke(r-.904,.004,aa);
    float flange = stroke(r-.739,.018,aa);
    rgb = mix(rgb,metal(normalize(n+radial*(r-.74)*28.),1.,t)+GOLD*.064,flange);
    rgb += (.45+glint)*GOLD*stroke(r-.722,.005,aa);
    // Shallow circular screw seats on the black outer plates.
    float screw = length(vec2(arc(rot+TAU/24.,12.,r),r-.944));
    rgb *= 1.-.91*stroke(screw,.016,aa);
    rgb += BLUE*(.18+.31*glint)*stroke(screw-.017,.0035,aa);
    rgb += (.06+.63*glint)*GOLD*bell(n.z/.118);
  } else {
    // A swept mechanical diaphragm. Large overlapping vanes cast shadows
    // onto the short, finer gold ridges leading into the optical opening.
    float s = a+turn+.53*(r-.48);
    float blade = fract(s*(16./TAU));
    float seam = arc(s,16.,r);
    float ribs = stroke(arc(s,96.,r),.0045,aa);
    vec3 vaneN = normalize(axis+.26*radial+(.58*blade-.29)*tangent);
    float flare = pow(sat(dot(q,vec2(-.6,.8))),6.);
    float fill = .55+.38*blade+.43*flare;
    rgb = fill*(metal(vaneN,.94,t)*.61 + GOLD*(.047+.13*glint));
    rgb *= 1.-.87*stroke(seam,.010,aa);
    rgb += GOLD*(.11+.26*glint)*stroke(seam-.014,.0038,aa);
    rgb += ribs*(.069+.135*blade)*GOLD*stroke(r-.492,.116,aa);
    rgb *= .52+.48*bell((r-.431)/.15);
    rgb += AMBER*(.46+.52*pulse)*bell((r-lip-.022)/.064);
    rgb += GOLD*(.68+.66*flare)*stroke(arc(a+turn,48.,r),.006,aa)*stroke(r-lip-.057,.038,aa);
    rgb *= 1.-.78*stroke(r-.658,.038,aa);
    rgb += GOLD*(.25+.48*glint)*stroke(r-.621,.004,aa);
    rgb += GOLD*(.29+.91*glint)*stroke(arc(a-.47*turn,60.,r),.007,aa)*stroke(r-.661,.021,aa);
    rgb += AMBER*(.82+.3*pulse)*stroke(r-.694,.004,aa);

    // Black enamel inset with a faceted gold Argus diamond.
    vec3 pupil = vec3(.001,.0014,.0033)+AMBER*.051*bell((r-lip)/.025);
    float gem = abs(p.x)*1.22+abs(p.y);
    float facet = sat(.49+.32*sign(p.y)-.25*sign(p.x));
    float edge = stroke(gem-.15,.022,aa*1.47);
    pupil += edge*mix(AMBER*.64,WHITE*2.1,facet)*(1.+pulse);
    pupil += GOLD*(1.55+pulse)*stroke(gem-.174,.006,aa*1.47);
    pupil += GOLD*(1.15+facet+pulse)*stroke(gem,.049,aa*1.47);
    pupil += AMBER*(.05+.17*pulse)*bell((gem-.143)/.043);
    rgb = mix(pupil,rgb,smoothstep(lip-aa,lip+aa,r));
    rgb += AMBER*(.33+.34*pulse)*bell((r-lip)/.021);
    rgb += (GOLD*1.8+WHITE*flare)*stroke(r-lip,.007,aa);
    // Curved glass, with a pale key-light reflection and lower amber bounce.
    vec3 glass = normalize(axis+radial*(r*.87));
    vec3 reflected = reflect(-VIEW,glass);
    float window = bell((reflected.x+.50+.39*reflected.y+.08*sin(.37*t))/.13);
    float fade = smoothstep(.15,.49,r)*smoothstep(.01,.52,reflected.y);
    rgb += vec3(.53,.71,1.)*(.15*window+.19*bell((r-.568)/.027))*fade;
    rgb += WHITE*.27*pow(sat(dot(q,vec2(.8,-.6))),8.)*bell((r-.595)/.035);
  }
  rgb *= 1.-.81*stroke(r-.706,.011,aa);
  return rgb;
}

vec3 spark(vec2 d,float intensity) {
  float f = bell(d.x/.168)*bell((d.y+.041*d.x)/.0027);
  f += .58*bell(d.x/.003)*bell(d.y/.046);
  f += .69*exp2(-dot(d,d)*712.)+2.5*exp2(-dot(d,d)*13000.);
  return intensity*f*mix(AMBER,WHITE,exp2(-dot(d,d)*3300.));
}

// Project a circular rail to an ellipse. Correct the signed distance by
// the projected gradient, then shade the cylindrical section in screen space.
// Its centreline z decides which portions pass behind the lens and other rails.
void rail(vec2 p,float aa,float radius,float width,float angle,float tilt,
          float spin,float brass,float strength,float t,
          inout float depth,inout float alpha,inout vec3 rgb) {
  vec2 major = vec2(cos(angle),sin(angle));
  vec2 minor = vec2(-major.y,major.x);
  vec2 plane = vec2(dot(p,major),dot(p,minor)/tilt);
  float len = length(plane);
  vec2 q = plane/max(.00001,len);
  vec2 grad = vec2(q.x,q.y/tilt);
  float inv = inversesqrt(max(.001,dot(grad,grad)));
  float d = (len-radius)*inv;
  if (abs(d) > width+.096) return;
  float z = q.y*radius*sqrt(1.-tilt*tilt);
  float side = clamp(d/width,-1.,1.);
  float cap = sqrt(max(0.,1.-side*side));
  z += cap*width*inv/tilt;
  float visible = smoothstep(-aa,aa,z-depth);
  if (visible <= 0.) return;
  float mask = stroke(d,width,aa)*visible;
  if (mask > 0.) {
    vec2 outward = (major*grad.x+minor*grad.y)*inv;
    vec3 normal = vec3(outward*side,cap);
    float phase = atan(q.y,q.x)+spin;
    float cut = arc(phase,12.,radius);
    float etched = stroke(arc(phase,108.,radius),width*.15,aa);
    float key = sat(.48+.53*dot(outward,vec2(-.707,.707)));
    vec3 body = metal(normal,brass,t)+GOLD*(.042+.047*key);
    body *= 1.-.89*stroke(cut,.007,aa);
    body *= 1.-.51*stroke(d+width*.22,width*.21,aa);
    body += GOLD*etched*(.13+.17*key)*stroke(d,width*.56,aa);
    body += AMBER*strength*(.19+.75*key)*stroke(d-width*.65,width*.15,aa);
    body += WHITE*strength*stroke(cut-.013,.004,aa);
    rgb = mix(rgb,body,mask);
    alpha += (1.-alpha)*mask;
    if (mask > .5) depth = z;
  }
  rgb += visible*strength*AMBER*.049*bell(d/(width+.021));
}

void main() {
  vec2 p = uv;
  float r = length(p);
  float aa = max(.00015,.63*max(fwidth(p.x),fwidth(p.y)));
  if (r >= 1.) { fragColor = vec4(0.); return; }
  float t = uTime;
  float pulse = sat(uPulse);
  float spin = sin(uOrbit.x);
  float lift = sin(uOrbit.y);
  float inner = -.54+.24*sin(.175*t)+.31*spin;
  float outer = .72+.29*cos(.14*t+.68)+.32*spin;
  float tiltA = .73+.092*sin(t*.18+.8+lift);
  float tiltB = .634-.112*cos(t*.132+.5-lift);
  float depth = -2.;
  float alpha = 1.-smoothstep(RADIUS-aa,RADIUS+aa,r);
  vec3 rgb = vec3(0.);
  if (alpha > 0.) {
    vec2 xy = p/RADIUS;
    vec3 n = normalize(vec3(xy,sqrt(max(0.,1.-dot(xy,xy)))));
    rgb = eye(n,aa/RADIUS,t,pulse)*alpha;
    if (alpha > .5) depth = n.z*RADIUS;
  }
  float halo = max(0.,r-RADIUS);
  rgb += (1.-alpha)*AMBER*(.062+.069*pulse)*exp2(-halo*13.);
  rail(p,aa,.888,.0075,-.21+.19*cos(.13*t)-.17*spin,.885+.053*sin(.16*t+lift),
       .052*t,.32,.52,t,depth,alpha,rgb);
  rail(p,aa,.783,.015,outer,tiltB,-.103*t,.34,.79,t,depth,alpha,rgb);
  rail(p,aa,.675,.025,inner,tiltA,.12*t,.97,1.+.45*pulse,t,depth,alpha,rgb);

  // Polished pivot pins fitted to the ends of the innermost gimbal.
  vec2 mount = vec2(cos(inner),sin(inner))*.675;
  vec2 pin = p-(dot(p,mount)<0.?-mount:mount);
  float pinR = length(pin);
  if (pinR < .048+aa && depth < .051) {
    float mask = 1.-smoothstep(.042-aa,.042+aa,pinR);
    vec2 xy = pin/.042;
    vec3 normal = normalize(vec3(xy,sqrt(max(0.,1.-dot(xy,xy)))));
    vec3 cap = metal(normal,.86,t)+GOLD*.087;
    cap *= 1.-.88*stroke(pinR-.026,.005,aa);
    cap += GOLD*.87*stroke(pinR-.019,.0027,aa);
    rgb = mix(rgb,cap,mask);
    alpha += (1.-alpha)*mask;
  }
  rgb += spark(p+mount+vec2(.013,-.016),.41+.28*sin(t*.57)+pulse*.35);
  rgb += .43*spark(p-mount,.35+.22*cos(t*.41)+.33*pulse);
  rgb += BLUE*.011*bell((r-.866)/.092);

  // Map linear light to display colour, then factor out coverage for a
  // straight-alpha blend over the surrounding constellation.
  vec3 c = max(rgb,vec3(0.));
  c = (c*(2.51*c+.03))/(c*(2.43*c+.59)+.14);
  c = pow(clamp(c,0.,1.),vec3(.45455));
  alpha = max(alpha,max(c.r,max(c.g,c.b)));
  vec3 color = c/max(alpha,.00001);
  color += (grain(gl_FragCoord.xy)-.5)/255.;
  fragColor = vec4(clamp(color,0.,1.),alpha*(1.-smoothstep(.922,.998,r)));
}
`;
