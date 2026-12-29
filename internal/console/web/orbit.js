import {clusterPriorities} from './topology.js';
// Perspective projection around the Argus iris. Lines are sampled dependency
// edges only. Moving glints indicate direction, never file-read telemetry.
const tau = 2*Math.PI;
const ice='#80ddff', gold='#ffbe61', mint='#68ffc2';
const mono=' "JetBrains Mono",monospace';
function seed(s) {
  let n = 17;
  for (let i=0;i<s.length;i++) n = Math.imul(n^s.charCodeAt(i),16777619);
  return (n>>>0)/4294967296;
}
function circle(c,x,y,r,color,stroke=false) {
  c.beginPath();c.arc(x,y,r,0,tau);
  if (stroke) {c.strokeStyle=color;c.stroke();}
  else {c.fillStyle=color;c.fill();}
}
function glow(c,x,y,r,color) {
  const gradient=c.createRadialGradient(x,y,0,x,y,r);
  gradient.addColorStop(0,color+'aa');
  gradient.addColorStop(.26,color+'45');
  gradient.addColorStop(1,color+'00');
  c.fillStyle=gradient;
  c.fillRect(x-r,y-r,r*2,r*2);
}
function line(c,a,b,color) {
  c.strokeStyle=color;c.beginPath();c.moveTo(a.x,a.y);c.lineTo(b.x,b.y);c.stroke();
}
function iris(c,x,y,t,r) {
  c.save();c.translate(x,y);c.scale(r/40,r/40);
  glow(c,0,0,86,'#b86518');
  c.lineWidth=.8;
  for (let i=0;i<4;i++) {
    c.save(); c.rotate(t*(i%2?-.11:.18));
    c.setLineDash([[1,4],[9,15],[50,23],[2,1]][i]);
    circle(c,0,0,34+i*3,[gold,'#ad8348','#ffb54d88','#fcb04b45'][i],true);
    c.restore();
  }
  circle(c,0,0,31,'#130e0c');
  c.rotate(t*.08);
  for (let i=0;i<140;i++) {
    const a=i*2.4, l=23+6*Math.sin(37*i+t*.74);
    line(c,{x:13*Math.cos(a),y:13*Math.sin(a)},
      {x:l*Math.cos(a+.16),y:l*Math.sin(a+.16)},i%3?'#ffa12796':'#ffffb8');
  }
  circle(c,0,0,14,'#ffdb87',true);
  c.rotate(-t*.08);
  c.fillStyle='#fff2bf';c.beginPath();c.moveTo(0,-8);c.lineTo(5,0);c.lineTo(0,8);c.lineTo(-5,0);c.fill();
  c.restore();
}
function position(n,s,x,y,rx,ry) {
  const [dx,height,dz]=s.coordinates.get(n.path);
  const a=Math.atan2(dz,dx)+s.rotation;
  const radius=Math.hypot(dx,dz)*.94;
  const b=height*2;
  const depth=Math.sin(a)*.65+b*.35;
  n.x = x+rx*radius*Math.cos(a);
  n.y = y+ry*(Math.sin(a)*.74*radius+b*.35);
  n.size = 1.65+depth*.78+Math.min(n.degree*.19,1.9)+(n.target?1.5:0);
  n.color = n.target?mint:n.changed?gold:ice;
}
export function labels(c,s,x,y,focus,left) {
  const hits=s.labelHits=[];
  c.font='500 11px'+mono;
  const overview=!s.cluster && !s.selected && s.zoom<=1.4;
  const aggregate=overview && s.clusters.size && s.view.nodes.length>12;
  const limit=s.w<550?3:s.expanded?10:6;
  const priority=aggregate && clusterPriorities(s);
  const rank=n=>n.path===focus?1000000:
    aggregate?priority.get(n.path):n.rank;
  const candidates=s.view.nodes.filter(n=>!aggregate || s.clusters.has(n.path) || n.path===focus);
  const panel=s.panel;
  for (const n of candidates.sort((a,b)=>rank(b)-rank(a))) {
    if (hits.length===limit) break;
    if (n.occluded || n.x<left || n.x>s.w-6 || n.y<24 || n.y>s.h-28) continue;
    const cluster=!!aggregate && s.clusters.has(n.path);
    const group=cluster && s.clusters.get(n.path);
    const label=cluster?group.name:n.path.split('/').slice(-2).join('/');
    const text=cluster?'⬡ '+label+' · '+group.files.length:
      label.length>23?'…'+label.slice(-22):label;
    const width=c.measureText(text).width+16;
    const right=s.eye && Math.abs(n.y-s.h/2)<112 ? 69 : 9;
    const pick=n.x>x?14:-width-14;
    if (width+left+right>s.w) continue;
    const px=Math.max(left,Math.min(s.w-width-right,n.x+pick));
    const top=s.w<=700?118:91, bottom=s.h-(s.w<=700?107:76);
    const below=n.y>y;
    let py=n.y+(below?9:-31);
    if (py<top || py>bottom) py=n.y+(below?-31:9);
    if (py<top || py>bottom ||
      (panel && px<panel.x+panel.w+6 && px+width+6>panel.x && py<panel.y+panel.h+6 && py+30>panel.y) ||
      (!s.cluster && !s.selected && Math.abs(py+11-y)<(s.eye?.r*.83||40) && px<x+(s.eye?.r*.86||40) && px+width>x-(s.eye?.r*.86||40)) ||
      hits.some(box=>box.x<px+width+7 && box.x+box.w+7>px && Math.abs(box.y-py)<27)) continue;
    hits.push({x:px,w:width,y:py,path:n.path,cluster});
    const color=cluster?'#b4ddff':n.path===focus?'#ffffff':n.color;
    line(c,n,{x:px+(n.x>x?0:width),y:py+11},color+'80');
    c.fillStyle=cluster?'#11283df5':'#07111fe6';
    c.beginPath(); c.roundRect(px,py,width,23,cluster?11:4); c.fill();
    if (cluster) { c.strokeStyle='#49728c'; c.stroke(); }
    c.fillStyle=color; c.fillText(text,px+8,py+15);
  }
}
// Dust is a fixed background texture, rendered once per resize. The foreground
// carries the only selectable nodes and the only lines that connect files.
function background(c,s,x,y,rx,ry) {
  if (s.dust?.width!==s.w || s.dust.height!==s.h || s.center!==x) {
    const dust=document.createElement('canvas');
    dust.width=s.w; dust.height=s.h;
    const d=dust.getContext('2d');
    d.translate(x,y);
    d.scale(1,ry/rx);
    d.rotate(-.29);
    for (let i=0;i<430;i++) {
      const angle=seed('v'+i)*tau;
      const r=rx*seed('d'+i)*1.36;
      const px=r*Math.cos(angle),py=r*Math.sin(angle)*.42;
      const warm=Math.abs(py)<33 && Math.abs(px)<rx*.38;
      d.fillStyle=warm?'#ffc35a':'#86cbff';
      d.globalAlpha=.07+seed(String(i))**4*.45;
      const size=i%17?1:2;
      d.fillRect(px,py,size,size*rx/ry);
    }
    s.dust=dust; s.center=x;
  }
  c.drawImage(s.dust,0,0);
}
export function drawOrbit(c,s) {
  const {w,h,time:t}=s;
  const {nodes,links}=s.view;
  const left=0;
  const x=(w+left)/2, y=h/2-(w<=700?8:0);
  const rx=(w-left)*.49, ry=(h-(w<=700?135:88))*.5;
  const focus=s.hover||s.selected;
  c.clearRect(0,0,w,h);
  c.lineWidth=1;
  background(c,s,x,y,rx,ry);
  // A fixed instrument grid beneath the rotating data.
  for (let i=1;i<=4;i++) {
    c.beginPath();c.ellipse(x,y,rx*i/4,ry*i/4,0,0,tau);
    c.strokeStyle='#65caff18';c.stroke();
  }
  for (let i=0;i<96;i++) {
    const a=tau*i/96;
    const p=m=>({x:x+rx*m*Math.cos(a),y:y+ry*m*Math.sin(a)});
    line(c,p(.998),p(i%8?.982:.94),i%8?'#629aba4a':'#73ccf585');
  }
  line(c,{x:left,y},{x:w,y},'#80ddff26');
  line(c,{x,y:45},{x,y:h-45},'#80ddff26');
  for (const n of nodes) {
    position(n,s,x,y,rx,ry);
    n.rank = n.path===focus?10000:n.target?1000:n.degree*3+n.size;
  }
  for (const e of links) {
    const {a,b}=e;
    const hot=focus && (a.path===focus || b.path===focus);
    const color=hot?'#ffffff':a.color;
    if (hot) {a.rank+=100;b.rank+=100;}
    const midX=(a.x+b.x)*.5+(b.y-a.y)*.16;
    const midY=(a.y+b.y)*.5-(b.x-a.x)*.16;
    c.strokeStyle=color+(hot?'eb':focus?'12':a.target?'85':links.length>120?'22':'55');
    c.beginPath();c.moveTo(a.x,a.y);c.quadraticCurveTo(midX,midY,b.x,b.y);c.stroke();
    if (hot || !focus && links.length<=18) {
      const u=(t*.24+seed(e.from+e.to))%1, v=1-u;
      const px=v*v*a.x+2*u*v*midX+u*u*b.x,py=v*v*a.y+2*u*v*midY+u*u*b.y;
      if (hot || a.target || links.length<30) {
        glow(c,px,py,7,color);
        for (let j=1;j<7;j++) {
          const f=Math.max(0,u-j*.005), d=1-f;
          circle(c,d*d*a.x+2*f*d*midX+f*f*b.x,d*d*a.y+2*f*d*midY+f*f*b.y,1.45-j*.16,color+'aa');
        }
      }
      circle(c,px,py,hot?2:1.25,color+'ed');
    }
  }
  if (!s.cluster && !s.selected) iris(c,x,y,t,Math.min(s.expanded?41:29,rx*.13));
  for (const n of nodes) {
    const {color,size:r}=n;
    glow(c,n.x,n.y,r*4,color);
    circle(c,n.x,n.y,r,color);
    circle(c,n.x,n.y,r*.48,'#f5ffff');
    if (n.target || n.path===focus) circle(c,n.x,n.y,r+4,color,true);
  }
  labels(c,s,x,y,focus,left+6);

}
