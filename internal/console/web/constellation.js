import {spaceRenderer} from './space.js';
import {h} from './ui.js';
import {topologyCache, neighborhood} from './topology.js';
import {drawOrbit, labels} from './orbit.js';

// Reuse the same canvas during dashboard refreshes. Detached views are never
// retained in a global cache (in particular across logout and org changes).
const scenes = new WeakMap();
// Full catalog renders build a detached tree. Reserve a slot in that tree
// until both parents are connected, preserving focus and pointer capture.
let reserving=false;
export function reserveScene(build) {
  reserving=true;
  try {return build();} finally {reserving=false;}
}
export function activityScene(run, saved = false) {
  const previous = scenes.get(document.querySelector('.orbit'));
  if (previous && previous.id === run.id && previous.saved === saved) {
    previous.update(run);
    return reserving && previous.root.parentElement.moveBefore ?
      h('span',{'data-orbit-slot':'',hidden:true}) : previous.root;
  }
  const canvas = h('canvas', {class:'orbit-overlay','aria-hidden':'true'});
  const space = h('canvas', {class:'orbit-space','aria-hidden':'true'});
  const reset = h('button',{'aria-label':'Reset camera'},'Reset');
  const plus = h('button',{'aria-label':'Zoom in'},'+');
  const minus = h('button',{'aria-label':'Zoom out'},'−');
  const clusters = h('button',{'aria-label':'Browse clusters','aria-expanded':'false'},'Clusters');
  clusters.disabled=true;
  const camera = h('div','orbit-camera',minus,reset,plus);
  const title = h('strong'), totals = h('span'), scope = h('span');
  const filter = h('button',{'aria-label':'Show linked files only'});
  let linkedOnly=false, currentRun;
  filter.onclick=()=>{linkedOnly=!linkedOnly;update(currentRun);};
  const motion = h('button', {'aria-label':'Pause map motion'});
  const expand = h('button', {'aria-label':'Expand map'});
  const select = h('select', {'aria-label':'Inspect a mapped file'});
  const info = h('div','orbit-info');
  info.hidden = true;
  const roster = h('div',{class:'orbit-roster','aria-label':'Observed agent activity',role:'group'});
  const guide = h('div','orbit-guide','Drag to orbit  ·  Scroll to zoom');
  const key = h('div','orbit-key');
  const root = h('section',{class:'orbit','aria-label':'Dependency constellation'},
    canvas,space,camera,roster,guide,h('div','orbit-top',h('div','orbit-heading',title,totals,scope,filter),h('div','orbit-controls',clusters,motion,expand)),
    h('div','orbit-base',key,select),info);
  const ctx = canvas.getContext('2d');
  let renderer, initialized=false;
  // The dashboard can keep this view folded for the entire review.
  // Defer allocating a GPU context until there is actually a viewport.
  camera.hidden=space.hidden=true;
  function initialize(){
    initialized=true;
    try {renderer=spaceRenderer(space);} catch { /* Keep the 2D fallback. */ }
    camera.hidden=space.hidden=!renderer;
    guide.textContent=renderer?'Drag to orbit  ·  Scroll to zoom':'Drag to orbit';
  }
  space.addEventListener('webglcontextlost',()=>{
    renderer=null;
    space.hidden=camera.hidden=true;
    scene.eye=null;
    for (const n of scene.nodes) n.occluded=false;
    invalidate();
  });
  function release() {
    observer.disconnect();resize.disconnect();
    renderer?.dispose();
    renderer=null;
  }
  const scene = {nodes:[],links:[],rotation:.32,pitch:.31,zoom:1,time:0,selected:'',hover:'',saved};
  const layout=topologyCache();
  let clusterKey='', listing=false, graphChanged=true;
  function totalsShown() {
    const shown=scene.view||scene;
    totals.textContent=shown.nodes.length ? shown.nodes.length+' files · '+shown.links.length+' links shown':'Awaiting index';
  }
  function view() {
    const cluster=clusterKey && scene.membership?.get(clusterKey);
    if (!cluster) clusterKey='';
    scene.cluster=cluster || null;
    scene.view=neighborhood(scene.nodes,scene.links,scene.selected,scene.cluster);
    totalsShown();
  }
  clusters.onclick=()=>{
    listing=!listing;
    clusterKey='';
    choose('',true);
  };
  let paused = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let drag, frame, last, visible = false, dirty = true;
  const invalidate = () => {dirty = true;};
  function choose(path,keepPanel=false) {
    if (!keepPanel) {
      clusterKey='';
      listing=false;
    }
    scene.selected = path;
    scene.hover='';
    select.value = path;
    view();
    displayPanel();
    invalidate();
  }
  function showCluster(key) {
    listing=false;
    clusterKey=key;
    choose('',true);
  }
  function displayPanel() {
    const path=scene.selected;
    const cluster=scene.cluster;
    clusters.setAttribute('aria-expanded',String(listing || !!cluster));
    info.hidden=!(path || cluster || listing);
    info.replaceChildren();
    if (info.hidden) return;
    const anchor=scene.view.nodes.find(n=>n.path===(path||cluster?.key));
    info.classList.toggle('on-right',!!anchor && anchor.x<scene.w/2);
    const close=h('button',{'aria-label':path?'Clear file focus':'Close clusters',onclick:()=>{
      choose('');
      (path?select:clusters).focus({preventScroll:true});
    }},'×');
    if (listing) {
      info.append(close,h('strong','','Dependency clusters'),
        h('div','','Grouped by shared source connections'),
        ...[...scene.clusters.values()].map(group=>h('button',{title:group.key,onclick:()=>showCluster(group.key)},
          group.name+' · '+group.files.length+' files')));
    } else if (cluster) {
      info.append(close,h('strong','',cluster.name),
        h('div','',cluster.files.length+' files · '+scene.view.links.length+' internal links'),
        h('button',{class:'orbit-back',onclick:()=>clusters.click()},'All clusters'),
        ...cluster.files.map(file=>h('button',{onclick:()=>choose(file)},file)));
    } else {
      const links=scene.view.links;
      const incoming=links.filter(e=>e.to===path).length;
      const group=scene.membership?.get(path);
      info.append(close,h('strong','',path),
        h('div','',links.length?incoming+' incoming · '+(links.length-incoming)+' outgoing':'No links in this sample'),
        ...(group?[h('button',{class:'orbit-back',onclick:()=>showCluster(group.key)},'View cluster · '+group.files.length+' files')]:[]),
        ...links.map(e=>{
          const out=path===e.from, other=out?e.to:e.from;
          return h('button',{onclick:()=>choose(other)},(out?'→ ':'← ')+other+' · '+e.kind);
        }));
    }
    info.scrollTop=0;
  }
  function updateRoster(groups) {
    roster.hidden=!groups.length;
    if (!groups.length) return;
    // Agent telemetry is separate from the file graph. A completed answer
    // establishes participation, never which paths an agent read.
    const workers=groups.flatMap(g=>g.agents||[]);
    const done=workers.filter(a=>a.replied).length;
    const summary=workers.length?done+' / '+workers.length+' replied':'Waiting for workers';
    roster.replaceChildren(h('span','',summary));
    if (workers.length>20) return;
    for (const group of groups) {
      for (const [i,a] of (group.agents || []).entries()) {
        const title=group.label+' · '+(a.main?'Lead':'Agent '+(i+1))+' · '+a.events+' events · '+a.responses+' turns'+(a.replied?' · Replied':'');
        roster.append(h('span',{class:'orbit-worker'+(a.replied?' answered':''),role:'img','aria-label':title,title}));
      }
    }
  }
  function update(next) {
    currentRun=next;
    const live = saved ? {} : next.live || {};
    const map = live.graph || next.map || {};
    const changed = new Set(map.changedPaths || map.changed_paths || []);
    const targets = new Set(live.targets || []);
    const links = (map.links || []).slice(0,2000);
    const endpoints = new Set(links.flatMap(e=>[e.from,e.to]));
    const all = new Set([...endpoints,...changed,...(map.paths || []),...targets]);
    // Keep a focused off-sample target across waves in this same run.
    if (!saved && scene.selected && scene.nodes.some(n=>n.path===scene.selected && n.transient)) all.add(scene.selected);
    const unlinked=all.size-endpoints.size;
    if (!unlinked || !links.length) linkedOnly=false;
    const files = linkedOnly ? endpoints : all;
    filter.hidden=!unlinked || !links.length;
    filter.setAttribute('aria-pressed',String(linkedOnly));
    filter.textContent=linkedOnly?'Show all sampled files':unlinked+' without visible links · Hide';
    filter.title='A missing link in a sample does not prove a file has no dependencies.';
    const mapped=new Set(map.paths || []);
    const names=[...files].slice(0,940).sort();
    const signature=JSON.stringify([names,links]);
    if (signature!==scene.signature) {
      graphChanged=true;
      scene.signature=signature;
      const old=new Map(scene.nodes.map(n=>[n.path,n]));
      scene.nodes=names.map(path=>({
        path, x:old.get(path)?.x, y:old.get(path)?.y, born:old.get(path)?.born ?? scene.time,
        transient:!mapped.has(path) && !endpoints.has(path) && !changed.has(path),degree:0
      }));
      const index=new Map(scene.nodes.map(n=>[n.path,n]));
      scene.links=links.filter(e=>index.has(e.from) && index.has(e.to)).map(e=>{
        const a=index.get(e.from), b=index.get(e.to);
        a.degree++;b.degree++;
        return {...e,a,b};
      });
      select.replaceChildren(h('option',{value:''},names.length?'Inspect file…':'Waiting for files'),
        ...names.map(p=>h('option',{value:p},p)));
      select.disabled=!names.length;
      if (!index.has(scene.selected)) scene.selected='';
      select.value=scene.selected;
    }
    const nodes=scene.nodes;
    for (const node of nodes) {
      node.target=targets.has(node.path);
      node.changed=changed.has(node.path);
    }
    updateRoster(live.groups||[]);
    scene.expanded = root.classList.contains('expanded');
    const exact=map.phase==='complete' && Number.isInteger(map.nodesTotal);
    const shown=nodes.length-targetsOutside(map, nodes);
    const allLinks=exact && map.linksTotal===scene.links.length && shown===map.nodesTotal;
    const kind=next.number?'PR':'Base';
    title.textContent=(saved?'Saved ':live.stage==='map' && map.phase!=='complete'?(map.phase||'Indexing')+' · ':'')+kind+(allLinks?' graph':' sample');
    totalsShown();
    scope.textContent=exact ? map.nodesTotal+' files · '+map.linksTotal+' links in index':
      next.number && next.coverage?.paths ? next.coverage.paths+' changed paths' :
      map.files!=null?map.files+' base files':'';
    function targetsOutside(map,nodes) {
      const indexed=new Set(map.paths || []);
      return nodes.filter(n=>!indexed.has(n.path)).length;
    }
    key.replaceChildren(h('span','','Indexed'),changed.size && h('span','delta','Changed') || '',
      targets.size && h('span','focus',next.coverage?.parallel?'In batch':'In pass') || '');
    invalidate();
  }
  function controls() {
    root.classList.toggle('still',paused);
    motion.textContent = paused?'Play':'Pause';
    motion.setAttribute('aria-label',motion.textContent+' map motion');
    scene.expanded = root.classList.contains('expanded');
    expand.textContent = scene.expanded?'Collapse':'Expand';
    expand.setAttribute('aria-label',expand.textContent+' map');
    invalidate();
  }
  function setZoom(value) {
    scene.zoom=Math.min(3.5,Math.max(.4,value));
    reset.textContent = Math.round(scene.zoom*100)+'%';
    reset.title='Reset camera';
    scene.hover='';
    invalidate();
  }
  setZoom(1);
  minus.onclick = () => {setZoom(scene.zoom/1.2);};
  plus.onclick = () => {setZoom(scene.zoom*1.2);};
  reset.onclick = () => {scene.rotation=.32;scene.pitch=.31;setZoom(1);choose('');};
  canvas.addEventListener('wheel',event=>{
    if (!renderer || !event.deltaY) return;
    event.preventDefault();
    const unit=event.deltaMode===1?16:event.deltaMode===2?canvas.clientHeight:1;
    const delta=Math.max(-180,Math.min(180,event.deltaY*unit));
    setZoom(scene.zoom*Math.exp(-delta*(event.ctrlKey?.008:.002)));
  },{passive:false});
  motion.onclick = () => { paused = !paused; controls(); };
  expand.onclick = () => { root.classList.toggle('expanded'); controls(); expand.focus({preventScroll:true}); };
  root.onkeydown = e => {
    if (e.key === 'Tab' && scene.expanded) {
      const active = [...root.querySelectorAll('[tabindex="0"],button,select:not(:disabled)')].filter(el=>el.offsetWidth);
      if (document.activeElement === (e.shiftKey ? active[0] : active.at(-1))) {
        e.preventDefault(); (e.shiftKey ? active.at(-1) : active[0]).focus();
      }
    }
    if (e.key==='Escape' && !info.hidden) {choose('');select.focus({preventScroll:true}); return;}
    if (e.key === 'Escape' && root.classList.contains('expanded')) {
      root.classList.remove('expanded'); controls(); expand.focus();
    }
  };
  select.onchange = () => choose(select.value);
  function hit(e) {
    const rect = canvas.getBoundingClientRect();
    const x=e.clientX-rect.left,y=e.clientY-rect.top;
    const label=scene.labelHits?.find(b=>b.x<=x && b.x+b.w>=x && b.y<=y && b.y+23>=y);
    if (label) return label;
    let best=12, path='';
    for (const n of scene.view?.nodes || []) {
      if (n.occluded || !Number.isFinite(n.x)) continue;
      const d = Math.hypot(n.x+rect.left-e.clientX,n.y+rect.top-e.clientY);
      if (d<best) { best=d; path=n.path; }
    }
    return {path};
  }
  canvas.onpointerdown = e => {
    canvas.setPointerCapture(e.pointerId);
    drag = {x:e.clientX,y:e.clientY,angle:scene.rotation,pitch:scene.pitch};
  };
  canvas.onpointermove = e => {
    if (drag) {
      scene.rotation = drag.angle-(e.clientX-drag.x)*.008;
      scene.pitch = Math.max(-1.48,Math.min(1.48,drag.pitch+(e.clientY-drag.y)*.007));
    }
    const pick=drag?{}:hit(e);
    scene.hover=pick.cluster?'':pick.path||'';
    canvas.style.cursor=drag?'grabbing':pick.path?'pointer':'grab';
    invalidate();
  };
  canvas.onpointerleave = () => {scene.hover=''; invalidate();};
  canvas.onlostpointercapture = canvas.onpointercancel = () => {drag=null;};
  canvas.onpointerup = e => {
    if (drag && Math.hypot(drag.x-e.clientX,drag.y-e.clientY)<4) {
      const pick=hit(e);
      if (pick.cluster) showCluster(pick.path);
      else choose(pick.path);
    }
    canvas.style.cursor='grab';
    drag = null;
  };
  function animate(now) {
    if (!root.isConnected) { release(); return; }
    if (!visible) {frame=null;return;}
    frame = requestAnimationFrame(animate);
    if (!dirty && (paused || now-last < 1000/30)) return;
    scene.frameMs = last ? now-last : 0;
    const delta = paused || !last ? 0 : Math.min(.08,(now-last)/1000);
    last = now;
    scene.time += delta;

    if (dirty) {
      scene.w = canvas.clientWidth; scene.h = canvas.clientHeight;
      const scale = Math.min(1.75,window.devicePixelRatio || 1);
      if (canvas.width!==Math.round(scene.w*scale) || canvas.height!==Math.round(scene.h*scale)) {
        canvas.width = Math.round(scene.w*scale); canvas.height = Math.round(scene.h*scale);
        ctx.setTransform(scale,0,0,scale,0,0);
      }
      dirty=false;
    }
    if (!scene.w || !scene.h) return;
    if (!initialized) initialize();
    if (graphChanged) {
      scene.coordinates=layout(scene);
      graphChanged=false;
      view();
      clusters.disabled=!scene.clusters.size;
      if (clusters.disabled) listing=false;
      displayPanel();
    }
    if (!info.hidden) {
      scene.panel={x:info.offsetLeft,y:info.offsetTop,w:info.offsetWidth,h:info.offsetHeight};
    } else scene.panel=null;
    if (renderer) {
      renderer.draw(scene,paused);
      ctx.clearRect(0,0,scene.w,scene.h);
      labels(ctx,scene,scene.eye.x,scene.eye.y,scene.hover||scene.selected,10);
    } else drawOrbit(ctx,scene);
  }
  const observer = new IntersectionObserver(entries=>{
    visible = entries.at(-1).isIntersecting;
    if (!root.isConnected) { release(); }
    else if (visible && !frame) {invalidate(); frame=requestAnimationFrame(animate);}
  });
  const resize = new ResizeObserver(invalidate);
  resize.observe(canvas); observer.observe(root);
  controls(); update(run);
  scenes.set(root,{id:run.id,saved,root,update});
  return root;
}
