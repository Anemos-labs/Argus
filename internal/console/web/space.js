import {skyShader} from './galaxy.js';
import {irisShader} from './iris.js';

// World positions are rotated into camera coordinates once per frame. Use
// the same pinhole projection for the picking and annotation layer as GL.
function unit(key) {
  let h=2166136261;
  for(let i=0;i<key.length;i++) h=Math.imul(h^key.charCodeAt(i),16777619);
  h=Math.imul(h^(h>>>16),0x45d9f3b);
  return ((h^(h>>>16))>>>0)/4294967296;
}
const ease=x=>x<=0?0:x>=1?1:x*x*(3-2*x);
const quad = `#version 300 es
precision highp float;
out vec2 uv;
uniform vec4 box;
void main(){
  uv=vec2(gl_VertexID==1?3.:-1.,gl_VertexID==2?3.:-1.);
  gl_Position=vec4(box.xy+uv*box.zw,0.,1.);
}`;
const projection = `
uniform vec2 screen;
uniform float focal;
uniform vec2 origin;
vec4 project(vec3 p){
  float w=max(.1,2.35-p.z);
  return vec4((origin+focal*p.xy/w)*2./screen, -p.z*.49,1.);
}`;
const spheres = `#version 300 es
precision highp float;
layout(location=0) in vec3 pos;
layout(location=1) in vec3 tint;
layout(location=2) in vec2 radius;
out vec3 color;
out float style;
${projection}
void main(){
  gl_Position=project(pos);
  gl_PointSize=radius.x;
  color=tint; style=radius.y;
}`;
const material = `#version 300 es
precision highp float;
in vec3 color;
in float style;
out vec4 fragColor;
void main(){
  vec2 p=gl_PointCoord*2.-1.;
  float r=length(p);
  if(r>=1.)discard;
  float body=1.-smoothstep(.226,.26,r);
  vec2 xy=p*4.;
  vec3 n=vec3(xy,sqrt(max(.0,1.-dot(xy,xy))));
  float spec=pow(max(0.,dot(n,vec3(-.35,-.45,.82))),12.);
  float fres=pow(1.-n.z,2.);
  float shine=.22+.68*max(0.,dot(n,vec3(-.5,-.7,.5)))+fres;
  float corona=exp(-5.4*r)*(1.-smoothstep(.8,1.,r));
  float ring=style*exp(-abs(r-.41)*75.);
  vec3 rgb=color*(shine*body+2.4*corona+ring)+vec3(spec*1.65+.45*fres)*body;
  fragColor=vec4(rgb,max(body,clamp(corona*2.5+ring,0.,1.)));
}`;
// Each instanced strip follows a curved path in world space. Screen-space
// normals keep the edges legible all the way through a camera orbit.
const strands = `#version 300 es
precision highp float;
layout(location=0) in vec3 a;
layout(location=1) in vec3 control;
layout(location=2) in vec3 b;
layout(location=3) in vec3 tint;
layout(location=4) in vec2 params;
out vec3 color;
out vec2 st;
out vec2 signalData;
${projection}
vec4 curve(float u) {
  return project(mix(mix(a,control,u),mix(control,b,u),u));
}
void main(){
  float u=float(gl_VertexID/2)/32.;
  float side=float(gl_VertexID%2)*2.-1.;
  vec4 p=curve(u);
  vec2 d=(curve(u+.005).xy-p.xy)*screen;
  vec2 offset=vec2(-d.y,d.x)/max(length(d),.001);
  gl_Position=p;
  gl_Position.xy+=offset*side*9./screen;
  st=vec2(u,side);color=tint;signalData=params;
}`;
const plasma = `#version 300 es
precision highp float;
in vec3 color;
in vec2 st;
in vec2 signalData;
uniform float uTime;
out vec4 fragColor;
void main(){
  float d=abs(st.y);
  float v=fract(uTime*.235+signalData.x)-st.x;
  float beam=signalData.x<0.?0.:.55*exp(-abs(v)*69.);
  float intensity=(.58*exp(-d*12.)+.08*exp(-d*3.)+beam*exp(-d*d*13.)*2.);
  fragColor=vec4((color+vec3(.44*beam))*intensity*signalData.y,0.);
}`;
function program(gl,vs,fs) {
  const p=gl.createProgram();
  for(const [type,src] of [[gl.VERTEX_SHADER,vs],[gl.FRAGMENT_SHADER,fs]]) {
    const shader=gl.createShader(type);
    gl.shaderSource(shader,src); gl.compileShader(shader);
    if(!gl.getShaderParameter(shader,gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(shader));
    gl.attachShader(p,shader);gl.deleteShader(shader);
  }
  gl.linkProgram(p);
  if(!gl.getProgramParameter(p,gl.LINK_STATUS)) throw Error(gl.getProgramInfoLog(p));
  const uniforms={};
  for(let i=0;i<gl.getProgramParameter(p,gl.ACTIVE_UNIFORMS);i++){
    const {name}=gl.getActiveUniform(p,i);
    uniforms[name]=gl.getUniformLocation(p,name);
  }
  return {p,uniforms};
}
function batch(gl,widths,instances) {
  const vao=gl.createVertexArray(),buffer=gl.createBuffer();
  gl.bindVertexArray(vao);gl.bindBuffer(gl.ARRAY_BUFFER,buffer);
  let offset=0;
  const stride=widths.reduce((a,b)=>a+b)*4;
  widths.forEach((width,i)=>{
    gl.enableVertexAttribArray(i);
    gl.vertexAttribPointer(i,width,gl.FLOAT,false,stride,offset);
    gl.vertexAttribDivisor(i,instances?1:0);
    offset+=width*4;
  });
  gl.bindVertexArray(null);
  return values=>{
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER,buffer);
    gl.bufferData(gl.ARRAY_BUFFER,new Float32Array(values),gl.STREAM_DRAW);
    const n=values.length*4/stride;
    if(instances) gl.drawArraysInstanced(gl.TRIANGLE_STRIP,0,66,n);
    else gl.drawArrays(gl.POINTS,0,n);
    gl.bindVertexArray(null);
  };
}

const skyCopy=`#version 300 es
precision highp float;
uniform sampler2D background;
in vec2 uv;
out vec4 fragColor;
void main(){fragColor=vec4(texture(background,uv*.5+.5).rgb*.36+vec3(.012,.026,.041),1.);}`;

export function spaceRenderer(canvas) {
  const gl=canvas.getContext('webgl2',{alpha:false,antialias:false,powerPreference:'low-power'});
  if (!gl) return null;
  const sky=program(gl,quad,skyShader),copy=program(gl,quad,skyCopy);
  const eye=program(gl,quad,irisShader),files=program(gl,spheres,material),lines=program(gl,strands,plasma);
  const drawPoints=batch(gl,[3,3,2],false),drawLines=batch(gl,[3,3,3,3,2],true);
  const texture=gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D,texture);
  gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MIN_FILTER,gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_WRAP_S,gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_WRAP_T,gl.CLAMP_TO_EDGE);
  const backdrop=gl.createFramebuffer();

  let positions,world=new Map(),moving=[],movedAt=0;
  function positionFiles(s,paused) {
    const next=s.coordinates;
    if (next!==positions) {
      const previous=world;
      positions=next;
      world=new Map(next);
      moving=[];
      movedAt=s.time;
      // Interpolate around the eye instead of cutting through it. When a
      // fresh snapshot interrupts a move, start at its visible position.
      if (!paused) for (const [path,b] of next) {
        const a=previous.get(path);
        if (!a || (a[0]===b[0] && a[1]===b[1] && a[2]===b[2])) continue;
        const output=[...a];
        world.set(path,output);
        const turn=Math.atan2(a[0]*b[2]-a[2]*b[0],a[0]*b[0]+a[2]*b[2]);
        moving.push({output,angle:Math.atan2(a[2],a[0]),turn,start:Math.hypot(a[0],a[2]),
          end:Math.hypot(b[0],b[2]),y:a[1],dy:b[1]-a[1]});
      }
    }
    if (!moving.length) return;
    const f=paused?1:ease((s.time-movedAt)*1.15);
    if (f>=1) {
      moving=[];
      world=positions;
      return;
    }
    for (const move of moving) {
      const angle=move.angle+f*move.turn;
      const radius=move.start+(move.end-move.start)*f;
      move.output[0]=radius*Math.cos(angle);
      move.output[1]=move.y+move.dy*f;
      move.output[2]=radius*Math.sin(angle);
    }
  }
  let pixels=1850000,slowFrames=0;
  let sw=0,sh=0;
  const dispose=()=>gl.getExtension('WEBGL_lose_context')?.loseContext();
  function draw(s,paused) {
    const {w,h,time,rotation:yaw,pitch,zoom}=s;
    const {nodes,links}=s.view;
    const focus=s.selected, highlighted=s.hover||focus;
    // Bound fill rate on large panels and step down on software renderers.
    if (s.frameMs>76 && s.frameMs<600 && !paused) {
      if (++slowFrames>=5) {pixels=Math.max(210000,pixels*.5);slowFrames=0;}
    } else if (s.frameMs<55) slowFrames=0;
    const ratio=Math.min(1.5,window.devicePixelRatio||1,Math.sqrt(pixels/(w*h)));
    const W=Math.round(w*ratio),H=Math.round(h*ratio);
    if (canvas.width!==W || canvas.height!==H) {canvas.width=W;canvas.height=H;}
    const sin=Math.sin(yaw),cos=Math.cos(yaw),sp=Math.sin(pitch),cp=Math.cos(pitch);
    positionFiles(s,paused);
    // Filtering, group changes and freshly completed workers must never
    // alter the projection. Only explicit camera controls can move it.
    const focal=Math.min(w*.96,h*1.74)*zoom;
    const origin=[0,w<=700?-6:0];
    function transform(x,y,z){
      const depth=x*sin+z*cos;
      return [x*cos-z*sin,y*cp-depth*sp,depth*cp+y*sp];
    }
    function screen(p) {
      const scale=focal/Math.max(.1,2.35-p[2]);
      return [w/2+origin[0]+p[0]*scale,h/2-origin[1]-p[1]*scale,scale];
    }
    function use({p,uniforms:u}) {
      gl.useProgram(p);
      if(u.uTime) gl.uniform1f(u.uTime,time);
      if(u.uOrbit) gl.uniform2f(u.uOrbit,yaw,pitch);
      if(u.screen) gl.uniform2f(u.screen,w,h);
      if(u.focal) gl.uniform1f(u.focal,focal);
      if(u.origin) gl.uniform2f(u.origin,...origin);
      if(u.box) gl.uniform4f(u.box,0,0,1,1);
      return u;
    }
    gl.disable(gl.BLEND); gl.disable(gl.DEPTH_TEST);
    // Render the same camera pose as the foreground every frame. Reuse
    // a low-resolution GPU target instead of copying the drawing buffer or
    // skipping poses. Stars and nebulae move continuously during a drag.
    gl.bindFramebuffer(gl.FRAMEBUFFER,backdrop);
    const width=Math.max(1,Math.ceil(W*.52)),height=Math.max(1,Math.ceil(H*.52));
    if (width!==sw || height!==sh) {
      sw=width;sh=height;
      gl.texImage2D(gl.TEXTURE_2D,0,gl.RGBA,sw,sh,0,gl.RGBA,gl.UNSIGNED_BYTE,null);
      gl.framebufferTexture2D(gl.FRAMEBUFFER,gl.COLOR_ATTACHMENT0,gl.TEXTURE_2D,texture,0);
    }
    gl.viewport(0,0,sw,sh);
    const background=use(sky);
    gl.uniform1f(background.uAspect,w/h);
    gl.drawArrays(gl.TRIANGLES,0,3);
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
    gl.viewport(0,0,W,H);
    use(copy);gl.drawArrays(gl.TRIANGLES,0,3);
    gl.enable(gl.BLEND);
    const core=transform(0,0,0);
    const [cx,cy,scale]=screen(core);
    const r=focus || s.cluster ? 0 : Math.min(h*.14,w*.11,scale*.155);
    s.eye={x:cx,y:cy,r};
    const points=[[],[]],edges=[];
    for(const n of nodes) {
      const age=Math.max(0,time-(n.born ?? -1));
      const f=paused?1:1-Math.max(0,1-age*1.05)**3;
      n.world=world.get(n.path);
      const p=transform(...n.world);
      n.pos=p;
      const [x,y,size]=screen(p);
      n.x=x;n.y=y;
      const hot=n.path===highlighted || n.path===focus;
      n.rank=hot?10000:n.target?1000:n.degree*3+p[2]*4;
      n.color=n.target?'#78ffcf':n.changed?'#ffcb75':'#9aeaff';
      n.rgb=n.target?[.18,1,.68]:n.changed?[1,.58,.11]:[.18,.73,1];
      const bright=hot || n.target;
      const detail=hot||s.cluster||focus;
      const base=hot?41:bright?32:22+Math.min(11,n.degree*1.8);
      const density=detail?1:Math.min(1,Math.sqrt(134/nodes.length)*Math.sqrt(zoom));
      n.size=base*density*Math.max(.6,Math.min(1.43,size*2.35/focal));
      const clearance=Math.hypot(x-cx,y-cy)-r*.91-n.size*.14;
      const visibility=n.path===focus || !r ? 1 : ease(clearance/10);
      n.occluded=visibility<.1;
      n.size*=visibility*f;
      if (!n.occluded) points[Number(p[2]>=core[2])].push(n);
    }
    const density=Math.min(1,Math.sqrt(155/Math.max(1,links.length)));
    for (let i=0;i<links.length;i++) {
      const e=links[i];
      const {a,b}=e;
      const hot=highlighted && (a.path===highlighted || b.path===highlighted);
      if (hot) {a.rank+=150;b.rank+=150;}
      const [x,y,z]=a.world,[X,Y,Z]=b.world;
      const phase=e.phase??=unit(e.from+"\n"+e.to);
      const length=Math.hypot(x-X,y-Y,z-Z);
      const lift=(phase-.5)*Math.min(.55,.024+length*.49);
      const mid=transform((x+X)*.54,(y+Y)*.5+lift,(z+Z)*.54);
      const local=s.membership.get(e.from)===s.membership.get(e.to);
      const detail=s.cluster || focus || hot;
      const intensity=hot?1.55:density*(highlighted?.24:detail?1.2:local?.91:.24);
      const moving=detail && links.length<=60 || links.length<=18;
      edges.push(...a.pos,...mid,...b.pos,...a.rgb,moving?phase:-1,intensity);
    }
    function layer(list) {
      gl.blendFunc(gl.ONE,gl.ONE_MINUS_SRC_ALPHA);
      use(files);
      drawPoints(list.sort((a,b)=>a.pos[2]-b.pos[2]).flatMap(n=>[...n.pos,...n.rgb,n.size*ratio,n.target || n.path===highlighted?1:0]));
    }
    gl.blendFunc(gl.ONE,gl.ONE);
    use(lines);drawLines(edges);
    layer(points[0]);
    if (r>0) {
      gl.blendFunc(gl.SRC_ALPHA,gl.ONE_MINUS_SRC_ALPHA);
      const u=use(eye);
      gl.uniform4f(u.box,2*cx/w-1,1-2*cy/h,2*r/w,2*r/h);
      if(u.uPulse)gl.uniform1f(u.uPulse,0);
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(Math.floor((cx-r)*ratio),Math.floor((h-cy-r)*ratio),Math.ceil(2*r*ratio),Math.ceil(2*r*ratio));
      gl.drawArrays(gl.TRIANGLES,0,3);
      gl.disable(gl.SCISSOR_TEST);
    }
    layer(points[1]);
  }
  return {draw,dispose};
}
