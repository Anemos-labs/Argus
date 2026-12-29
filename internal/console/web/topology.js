// Undirected weights are for layout only. All rendered arcs retain their
// original direction and kind, including config and module relationships.
const TAU=2*Math.PI, golden=Math.PI*(3-Math.sqrt(5));
const pathOf=node=>typeof node==='string'?node:node?.path;
const point=(angle,radius,height)=>[radius*Math.cos(angle),height,radius*Math.sin(angle)];
const folder=path=>path.slice(0,Math.max(0,path.lastIndexOf('/')));
function scatter(path) {
  let h=2166136261;
  for (let i=0;i<path.length;i++) h=Math.imul(h^path.charCodeAt(i),16777619);
  h=Math.imul(h^(h>>>16),0x45d9f3b);
  return ((h^(h>>>16))>>>0)/4294967296;
}

function graph(nodes,links) {
  const paths=[...new Set(nodes.map(pathOf).filter(p=>typeof p==='string' && p))].sort();
  const index=new Map(paths.map((p,i)=>[p,i]));
  const near=paths.map(()=>new Map()), dirs=paths.map(folder);
  for (const edge of links) {
    const a=index.get(pathOf(edge?.from ?? edge?.a));
    const b=index.get(pathOf(edge?.to ?? edge?.b));
    if (a===undefined || b===undefined || a===b) continue;
    const metadata=edge.kind==='module'||edge.kind==='config';
    const local=dirs[a] && dirs[a]===dirs[b];
    const weight=metadata ? (local ? .14 : .035) : (local ? 1.65 : 1);
    const best=Math.max(near[a].get(b)||0,weight);
    near[a].set(b,best);near[b].set(a,best);
  }
  const adj=near.map(m=>[...m].sort((a,b)=>a[0]-b[0]));
  const degree=adj.map(list=>list.reduce((sum,[,w])=>sum+w,0));
  return {paths,adj,degree};
}

// Greedy modularity optimization on the observed graph. Merge neighboring
// communities when their shared weight exceeds what their degrees predict.
// Aggregate bridges between whole groups, so a dense subsystem can have
// several hubs. A common config file has little pull on source modules.
function communities({paths,adj,degree}) {
  const groups=adj.map((list,i)=>({members:[i],volume:degree[i],edges:new Map(list)}));
  // Normalize within each connected component. Adding an unrelated
  // package must never merge two existing communities.
  const totals=new Float64Array(paths.length);
  for (let root=0;root<paths.length;root++) {
    if (!degree[root] || totals[root]) continue;
    const queue=[root];
    totals[root]=-1;
    let sum=0;
    for (const id of queue) {
      sum+=degree[id];
      for (const [other] of adj[id]) if (!totals[other]) {
        totals[other]=-1;
        queue.push(other);
      }
    }
    for (const id of queue) totals[id]=sum;
  }
  const active=groups.map((_,i)=>i).filter(i=>degree[i]);
  for (let round=0;round<16;round++) {
    const pairs=[];
    for (const a of active) {
      const g=groups[a];
      if (!g.members.length) continue;
      for (const [b,w] of g.edges) {
        if (a>=b) continue;
        const h=groups[b];
        const gain=w-g.volume*h.volume/totals[a];
        if (gain>1e-9) pairs.push([a,b,gain/Math.sqrt(g.volume*h.volume)]);
      }
    }
    if (!pairs.length) break;
    pairs.sort((a,b)=>b[2]-a[2]||a[0]-b[0]||a[1]-b[1]);
    const used=new Set();
    for (const [a,b] of pairs) {
      if (used.has(a)||used.has(b)) continue;
      used.add(a);used.add(b);
      const g=groups[a],h=groups[b];
      g.members.push(...h.members);
      g.volume+=h.volume;
      g.edges.delete(b);
      for (const [to,w] of h.edges) {
        if (to===a) continue;
        const sum=(g.edges.get(to)||0)+w;
        g.edges.set(to,sum);
        groups[to].edges.delete(b);
        groups[to].edges.set(a,sum);
      }
      h.members=[];h.edges.clear();
    }
  }
  const clusters=[];
  for (const i of active) {
    const members=groups[i].members;
    if (!members.length) continue;
    members.sort((a,b)=>degree[b]-degree[a]||a-b);
    clusters.push({members,key:paths[members[0]]});
  }
  return clusters.sort((a,b)=>b.members.length-a.members.length||a.members[0]-b.members[0]);
}

// Reuse the centre with the greatest membership overlap. New communities
// occupy open space between existing ones without renumbering their orbits.
function place(groups,paths,prior) {
  const occupied=[],claimed=new Set(),matches=[];
  for (const g of groups) {
    const votes=new Map();
    for (const i of g.members) {
      const slot=prior?.get(paths[i]);
      if (slot) votes.set(slot,(votes.get(slot)||0)+1);
    }
    for (const [slot,n] of votes) matches.push({g,slot,n});
  }
  for (const {g,slot} of matches.sort((a,b)=>b.n-a.n)) {
    if (g.slot || claimed.has(slot)) continue;
    g.slot=slot;claimed.add(slot);occupied.push(slot);
  }
  const count=Math.max(64,groups.length*2);
  const candidates=Array.from({length:count},(_,j)=>{
    const angle=.16+j*golden;
    const radius=.69+.087*Math.sin(j*1.31);
    const y=.235*Math.cos(j*1.87);
    const [x,,z]=point(angle,radius,y);
    return {angle,radius,x,y,z,space:Infinity};
  });
  let placed=0;
  for (const g of groups) {
    if (g.slot) continue;
    for (;placed<occupied.length;placed++) {
      const p=occupied[placed];
      for (const c of candidates) {
        const d=(c.x-p.x)**2+(c.y-p.y)**2+(c.z-p.z)**2;
        c.space=Math.min(c.space,d);
      }
    }
    const best=candidates.reduce((a,b)=>a.space>=b.space?a:b);
    g.slot={...best};
    occupied.push(g.slot);
  }
}

const manifest=/(^|\/)(go[.](mod|sum|work)|package(-lock)?[.]json|tsconfig[^/]*[.]json|pyproject[.]toml|cargo[.]toml|pom[.]xml|requirements[.]txt)$/i;
const generic=/^(src|lib|pkg|app|internal|cmd|examples?|fixtures?|testdata|tests?|bench|base|head|before|after|expected|actual|golden)$/i;
function labelParts({key,files}) {
  // A manifest can be the best-connected file in every fixture. Use the
  // deepest common directory, including a parent for generic leaves.
  const common=folder(key).split('/').filter(Boolean);
  for (const file of files) {
    const parts=folder(file).split('/');
    let i=0;
    while (i<common.length && common[i]===parts[i]) i++;
    common.length=i;
    if (!i) break;
  }
  if (common.length) {
    let start=common.length-1;
    while (start>0 && generic.test(common[start])) start--;
    return {parts:common,start,end:'/'};
  }
  const source=files.find(file=>!manifest.test(file))||key;
  const parts=source.split('/');
  const leaf=parts.at(-1);
  const needsParent=manifest.test(source)||/^(index|main|mod|config)[.]/i.test(leaf);
  return {parts,start:Math.max(0,parts.length-(needsParent?2:1)),end:''};
}

function nameGroups(clusters) {
  const proposed=new Map(), used=new Set();
  for (const group of clusters.values()) {
    const {parts,start,end}=labelParts(group);
    const name=parts.slice(start).join('/')+end;
    if (!proposed.has(name)) proposed.set(name,[]);
    proposed.get(name).push({group,parents:parts.slice(0,start)});
  }
  for (const [leaf,entries] of proposed) {
    // Skip identical intermediate folders. For example two fixture
    // trees ending in /service/src can still be told apart by case.
    let depth=1;
    if (entries.length>1) {
      while (entries[0].parents.length>=depth &&
        entries.every(e=>e.parents.at(-depth)===entries[0].parents.at(-depth))) depth++;
    }
    for (const {group,parents} of entries) {
      let name=leaf;
      if (entries.length>1 && parents.at(-depth)) name=parents.at(-depth)+'/'+leaf;
      else if (entries.length>1 && leaf.endsWith('/')) {
        name+=(group.files.find(p=>!manifest.test(p))||group.key).split('/').pop();
      }
      const chars=[...name];
      const base=chars.length>22 ? chars.slice(0,10).join('')+'…'+chars.slice(-11).join('') : name;
      group.name=base;
      for (let i=2;used.has(group.name);i++) group.name=base+' #'+i;
      used.add(group.name);
    }
  }
}

// Active assignments get first choice of label space. Rank actual source
// links ahead of a high fan-out manifest. The camera and layout stay fixed.
export function clusterPriorities(scene) {
  const scores=new Map();
  for (const group of scene.clusters.values()) {
    scores.set(group.key,(group.sourceLinks?10000:0)+group.sourceLinks+group.files.length);
  }
  for (const node of scene.nodes) {
    if (!node.target) continue;
    const group=scene.membership.get(node.path);
    if (group) scores.set(group.key,100000+group.sourceLinks+group.files.length);
  }
  return scores;
}

function layout(nodes,links,prior) {
  const data=graph(nodes,links);
  const {paths,degree,adj}=data;
  const groups=communities(data);
  place(groups,paths,prior);
  const slots=new Map(), coords=[], centers=new Map(), clusters=new Map(), membership=new Map();
  for (const {members,key,slot} of groups) {
    const size=members.length;
    const radius=Math.min(.179,.061+.023*Math.sqrt(size));
    const {angle,radius:r,y}=slot;
    centers.set(key,size);
    if (size>=2) {
      const files=members.map(id=>paths[id]);
      const group={key,files,sourceLinks:0};
      clusters.set(key,group);
      for (const path of files) membership.set(path,group);
    }
    for (const [j,id] of members.entries()) {
      slots.set(paths[id],slot);
      const f=radius*Math.sqrt(j/size),theta=golden*j;
      coords[id]=point(angle+f*Math.cos(theta)/r,r+f*.68*Math.sin(j*1.733),y+f*.97*Math.sin(theta));
    }
  }
  for (const [i,connections] of adj.entries()) {
    const group=membership.get(paths[i]);
    if (!group) continue;
    for (const [j,weight] of connections) {
      if (i<j && weight>=1 && membership.get(paths[j])===group) group.sourceLinks++;
    }
  }
  nameGroups(clusters);
  // A stable per-path orbit prevents a changing target list from moving
  // every unlinked file. No directory similarity is drawn as a dependency.
  for (let i=0;i<paths.length;i++) if (!degree[i]) {
    const p=paths[i];
    coords[i]=point(TAU*scatter(p),1.012+.043*Math.cos(32*scatter('r'+p)),.27*Math.sin(TAU*scatter('h'+p)));
  }
  // Pull close collaborators together inside each neighborhood without
  // drawing bridge endpoints out of the group or collapsing the cloud.
  const positions=new Map();
  for (const [i,path] of paths.entries()) {
    const p=coords[i], slot=slots.get(path);
    let sum=0,x=0,y=0,z=0;
    for (const [n,w] of adj[i]) if (slots.get(paths[n])===slot) {
      sum+=w; x+=coords[n][0]*w;y+=coords[n][1]*w;z+=coords[n][2]*w;
    }
    positions.set(path,!sum||centers.has(path)?p:
      [p[0]*.84+.16*x/sum,p[1]*.84+.16*y/sum,p[2]*.84+.16*z/sum]);
  }
  return {positions,slots,centers,clusters,membership};
}

export function layoutTopology(nodes=[],links=[]) {
  return layout(nodes,links).positions;
}

export function topologyCache() {
  let signature,current;
  return scene=>{
    if (!current || scene.signature==null || signature!==scene.signature) {
      current=layout(scene.nodes,scene.links,current?.slots);
      signature=scene.signature;
    }
    scene.centers=current.centers;
    scene.clusters=current.clusters;
    scene.membership=current.membership;
    return current.positions;
  };
}


// Selection is a visibility filter on top of the existing layout. Never
// recompute the camera or repartition files just to inspect a dependency.
export function neighborhood(nodes,links,selected,cluster) {
  let visible, edges;
  if (selected) {
    visible=new Set([selected]);
    edges=links.filter(e=>e.from===selected || e.to===selected);
    for (const e of edges) {
      visible.add(e.from);
      visible.add(e.to);
    }
  } else if (cluster) {
    visible=new Set(cluster.files);
    edges=links.filter(e=>visible.has(e.from) && visible.has(e.to));
  } else return {nodes,links};
  return {nodes:nodes.filter(n=>visible.has(n.path)),links:edges};
}
