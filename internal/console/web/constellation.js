import {spaceRenderer} from './space.js';
import {h} from './ui.js';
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
  const roster = h('div',{class:'orbit-roster',tabindex:0,'aria-label':'Observed agent activity',role:'group'});
  const progress = h('div','orbit-progress');
  const guide = h('div','orbit-guide','◇ Agent   ·   ● Replied   ·   Arcs point to dependencies');
  const key = h('div','orbit-key');
  const root = h('section',{class:'orbit','aria-label':'Dependency constellation'},
    canvas,space,camera,roster,progress,guide,h('div','orbit-top',h('div','orbit-heading',title,totals,scope,filter),h('div','orbit-controls',motion,expand)),
    h('div','orbit-base',key,select),info);
  const ctx = canvas.getContext('2d');
  let renderer;
  try {renderer=spaceRenderer(space);} catch { /* The 2D view remains usable. */ }
  camera.hidden=space.hidden=!renderer;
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
  const scene = {nodes:[],links:[],groups:[],rotation:.32,pitch:.31,zoom:1,time:0,selected:'',hover:'',saved};
  let paused = matchMedia('(prefers-reduced-motion: reduce)').matches;
  let manual=false, drag, frame, last, visible = false, dirty = true;
  const invalidate = () => {dirty = true;};
  function choose(path) {
    scene.selected = path;
    select.value = path;
    info.hidden = !path;
    info.replaceChildren();
    if (path) {
      const links = scene.links.filter(e => e.from === path || e.to === path);
      info.append(h('button',{'aria-label':'Clear file focus',onclick:()=>choose('')},'×'),
        h('strong','',path), h('div','',links.length+' sampled links'),
        ...links.map(e => {
          const out = path === e.from, other = out ? e.to : e.from;
          return h('button',{onclick:()=>choose(other)},(out?'→ ':'← ')+other+' · '+e.kind);
        }));
    }
    invalidate();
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
    const old = new Map(scene.nodes.map(node=>[node.path,node]));
    const nodes = [...files].slice(0,940).map(path => ({
      path, transient:!mapped.has(path) && !endpoints.has(path) && !changed.has(path), born:old.get(path)?.born ?? scene.time,
      target:targets.has(path), changed:changed.has(path), degree:0
    }));
    const index = new Map(nodes.map(n=>[n.path,n]));
    scene.links = links.filter(e=>index.has(e.from) && index.has(e.to)).map(e=>{
      const a=index.get(e.from), b=index.get(e.to);
      a.degree++; b.degree++;
      return {...e,a,b};
    });
    const names = nodes.map(n=>n.path);
    const signature = JSON.stringify([names,links]);
    if (signature !== scene.signature) {
      scene.signature = signature;
      select.replaceChildren(h('option',{value:''},files.size?'Inspect file…':'Waiting for files'),
        ...names.sort().map(p=>h('option',{value:p},p)));
      select.disabled = !files.size;
      scene.nodes = nodes;
      choose(index.has(scene.selected)?scene.selected:'');
    }
    scene.nodes = nodes;
    const samePass = scene.pass===live.since;
    scene.pass = live.since;
    scene.groups = (live.groups || []).map((g,i)=>{
      const prev = samePass ? scene.groups[i] : null;
      const pulse = prev && g.events>prev.events ? scene.time : prev?.pulse ?? -10;
      const observed = (g.agents || []).map((a,j)=>({
        ...a, fresh:!!prev && a.events>(prev.observed[j]?.events || 0),
        pulse:prev && a.events>(prev.observed[j]?.events || 0)?scene.time:prev?.observed[j]?.pulse ?? -10
      }));
      return {...g,pulse,observed};
    });
    scene.stage = live.stage;
    scene.agent=null;
    const scroll = roster.scrollTop;
    roster.hidden = !scene.groups.length;
    roster.replaceChildren(...scene.groups.map((g,i)=>{
      const workers = g.observed;
      return h('div','orbit-group',
        h('div','orbit-model',h('b','',String(i+1).padStart(2,'0')),h('span',{title:g.label},g.label.replace(/^heimdallm\//,''))),
        h('div','orbit-status',g.done?'Complete':g.events?g.events+' events':'Awaiting signal',
          h('span','',g.expected?g.workers+'/'+g.expected:'Lead')),
        workers.length>0 && h('div','orbit-workers',workers.map((a,j)=>{
          const text=(a.main?'Lead':'Agent '+(j+1))+' · '+a.events+' events · '+a.responses+' turns'+(a.replied?' · Replied':'');
          return h('span',{class:(a.main?'lead ':'')+(a.replied?'answered ':'')+(a.fresh?'signal':''),role:'img','aria-label':text,title:text,
            onpointerenter:()=>{scene.agent=[i,j];invalidate();},
            onpointerleave:()=>{scene.agent=null;invalidate();}});
        })));
    }));
    roster.scrollTop = scroll;
    guide.hidden = !scene.groups.length;
    progress.textContent = '';
    if (!saved && Number.isInteger(map.parsed)) {
      progress.textContent = [map.parsed+' parsed',map.reused+' reused',map.headParsed+' PR files parsed',map.edges+' base links'].join('   /   ');
    }
    if (saved && next.repo) progress.textContent = next.repo;
    scene.expanded = root.classList.contains('expanded');
    const exact=map.phase==='complete' && Number.isInteger(map.nodesTotal);
    const shown=nodes.length-targetsOutside(map, nodes);
    const allLinks=exact && map.linksTotal===scene.links.length && shown===map.nodesTotal;
    const kind=next.number?'PR':'Base';
    title.textContent=(saved?'Saved ':live.stage==='map' && map.phase!=='complete'?(map.phase||'Indexing')+' · ':'')+kind+(allLinks?' graph':' sample');
    totals.textContent=nodes.length ? nodes.length+' files · '+scene.links.length+' links shown':'Awaiting index';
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
  minus.onclick = () => {manual=true;setZoom(scene.zoom/1.2);};
  plus.onclick = () => {manual=true;setZoom(scene.zoom*1.2);};
  reset.onclick = () => {manual=false;scene.rotation=.32;scene.pitch=.31;setZoom(1);choose('');};
  canvas.addEventListener('wheel',event=>{
    if (!renderer || !event.deltaY) return;
    event.preventDefault();
    manual=true;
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
    if (e.key === 'Escape' && root.classList.contains('expanded')) {
      root.classList.remove('expanded'); controls(); expand.focus();
    }
  };
  select.onchange = () => choose(select.value);
  function hit(e) {
    const rect = canvas.getBoundingClientRect();
    let best = 16, path = '';
    for (const n of scene.nodes) {
      if (n.occluded) continue;
      const d = Math.hypot(n.x+rect.left-e.clientX,n.y+rect.top-e.clientY);
      if (d<best) { best=d; path=n.path; }
    }
    return path;
  }
  canvas.onpointerdown = e => {
    canvas.setPointerCapture(e.pointerId);
    drag = {x:e.clientX,y:e.clientY,angle:scene.rotation,pitch:scene.pitch};
  };
  canvas.onpointermove = e => {
    if (drag) {
      manual=true;
      scene.rotation = drag.angle-(e.clientX-drag.x)*.008;
      scene.pitch = Math.max(-1.48,Math.min(1.48,drag.pitch+(e.clientY-drag.y)*.007));
    }
    scene.hover = drag?'':hit(e); invalidate();
  };
  canvas.onpointerleave = () => {scene.hover=''; invalidate();};
  canvas.onlostpointercapture = canvas.onpointercancel = () => {drag=null;};
  canvas.onpointerup = e => {
    if (drag && Math.hypot(drag.x-e.clientX,drag.y-e.clientY)<4) choose(hit(e));
    drag = null;
  };
  function animate(now) {
    if (!root.isConnected) { release(); return; }
    if (!visible) {frame=null;return;}
    frame = requestAnimationFrame(animate);
    if (!dirty && (paused || now-last < 1000/50)) return;
    scene.frameMs = last ? now-last : 0;
    const delta = paused || !last ? 0 : Math.min(.08,(now-last)/1000);
    last = now;
    scene.time += delta;
    if (!manual && !drag && !scene.hover && !scene.selected) scene.rotation += delta*.092;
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
    if (renderer) {
      renderer.draw(scene,paused);
      ctx.clearRect(0,0,scene.w,scene.h);
      const left=scene.groups.length && scene.w>800 ? 205 : 0;
      labels(ctx,scene,scene.eye.x,scene.eye.y,scene.hover||scene.selected,left+6);
    } else drawOrbit(ctx,scene,paused);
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
