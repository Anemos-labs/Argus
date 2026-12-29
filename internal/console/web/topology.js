// Layout works on undirected adjacency. The renderer still receives the
// original directed links, including their kinds and any parallel edges.
const TAU = 2*Math.PI;
const golden = Math.PI*(3-Math.sqrt(5));
const pathOf = node => typeof node==='string' ? node : node?.path;
const point = (angle,radius,height) => [radius*Math.cos(angle),height,radius*Math.sin(angle)];

function graph(nodes,links) {
  const paths=[...new Set(nodes.map(pathOf).filter(p=>typeof p==='string' && p))].sort();
  const index=new Map(paths.map((p,i)=>[p,i]));
  const near=paths.map(()=>new Set());
  for (const edge of links) {
    const a=index.get(pathOf(edge?.from ?? edge?.a));
    const b=index.get(pathOf(edge?.to ?? edge?.b));
    if (a===undefined || b===undefined || a===b) continue;
    near[a].add(b);
    near[b].add(a);
  }
  // Lexical order resolves ties only. Directory names never imply a link.
  const rank=(a,b)=>near[b].size-near[a].size || a-b;
  return {paths,near,rank};
}

function neighborhoods(near,rank) {
  const groups=[], owner=new Int32Array(near.length).fill(-1);
  const connected=near.map((_,i)=>i).filter(i=>near[i].size).sort(rank);
  for (const hub of connected) {
    if (owner[hub]!==-1) continue;
    const group={id:groups.length,members:[hub],edges:new Map()};
    owner[hub]=group.id;
    groups.push(group);
    for (const next of near[hub]) {
      if (owner[next]!==-1) continue;
      // An adjacent hub with its own neighborhood deserves its own centre.
      // A clique, by contrast, belongs together. Reserve the candidate only
      // if at least half its links reach less-connected files of its own.
      // This also keeps regular graphs from becoming all singleton hubs.
      if (near[next].size>=3) {
        let outside=0;
        for (const n of near[next]) {
          if (n!==hub && near[n].size<near[next].size && !near[hub].has(n)) outside++;
          if (outside*2>=near[next].size) break;
        }
        if (outside*2>=near[next].size) continue;
      }
      owner[next]=group.id;
      group.members.push(next);
    }
    group.members.sort(rank);
  }
  for (const i of connected) {
    const group=groups[owner[i]];
    for (const j of near[i]) {
      if (owner[i]===owner[j]) continue;
      group.edges.set(owner[j],(group.edges.get(owner[j]) || 0)+1);
    }
  }
  // Traverse strongest bridges first. Keep unrelated components in separate
  // arcs while letting the closest collaborators occupy adjacent sectors.
  const seen=new Set(), ordered=[];
  for (const root of groups) {
    if (seen.has(root.id)) continue;
    const stack=[root.id];
    while (stack.length) {
      const id=stack.pop();
      if (seen.has(id)) continue;
      seen.add(id);
      const group=groups[id];
      ordered.push(group);
      const next=[...group.edges].sort((a,b)=>a[1]-b[1] || b[0]-a[0]);
      for (const [other] of next) if (!seen.has(other)) stack.push(other);
    }
  }
  return ordered;
}

export function layoutTopology(nodes=[],links=[]) {
  const {paths,near,rank}=graph(nodes,links);
  const groups=neighborhoods(near,rank);
  const weights=groups.map(g=>Math.pow(g.members.length,.68));
  const total=weights.reduce((sum,w)=>sum+w,0);
  const base=new Array(paths.length), pinned=new Set();
  let angle=.31;
  for (const [i,group] of groups.entries()) {
    const size=group.members.length;
    const span=TAU*weights[i]/total;
    if (i) angle+=.5*(span+TAU*weights[i-1]/total);
    const width=Math.min(.41+.16*Math.sqrt(size),.46*span+.04);
    const height=.115*Math.sin(angle*2+.41)+.067*Math.sin(i*golden);
    const hub=group.members[0];
    const radius=.46+.26/(1+.33*near[hub].size);
    pinned.add(hub);
    base[hub]=point(angle,radius,height);
    // A sunflower disc in the tangent plane, with variation along the
    // third axis. The largest collaborators sit closest to their hub.
    for (let j=1;j<size;j++) {
      const id=group.members[j];
      const f=Math.sqrt(j/size);
      const theta=j*golden+.47*i;
      const a=angle+width*f*Math.cos(theta);
      const distance=radius+(.16+.092*Math.cos(j*1.337+i))*f;
      base[id]=point(a,distance,height+.214*f*Math.sin(theta));
    }
  }
  // Unlinked files occupy a distinct outer belt. They neither change the
  // allocation of the connected sectors nor exert any attraction on them.
  let isolated=0;
  for (let i=0;i<paths.length;i++) if (!near[i].size) {
    const j=isolated++;
    base[i]=point(j*golden+.72,1.012+.043*Math.cos(j*1.325),.115*Math.sin(j*1.913));
    pinned.add(i);
  }

  // Fixed, simultaneous spring steps make bridge ends lean toward actual
  // neighbors. Rest positions prevent collapse, even on a dense graph.
  const adjacent=near.map(set=>[...set].sort((a,b)=>a-b));
  let coords=base;
  for (let step=0;step<4;step++) {
    coords=base.map((rest,i)=>{
      if (pinned.has(i)) return rest;
      let x=0,y=0,z=0;
      for (const n of adjacent[i]) {
        x+=coords[n][0]; y+=coords[n][1]; z+=coords[n][2];
      }
      const k=1/adjacent[i].length;
      x=x*k-rest[0]; y=y*k-rest[1]; z=z*k-rest[2];
      const gain=Math.min(.23,.113/Math.max(.001,Math.hypot(x,y,z)));
      x=rest[0]+gain*x; z=rest[2]+gain*z;
      const scale=Math.max(1,.425/Math.max(.001,Math.hypot(x,z)));
      return [x*scale,rest[1]+gain*y,z*scale];
    });
  }
  return new Map(paths.map((path,i)=>[path,coords[i]]));
}

// Keep only the current scene, never a global path cache. The signature
// includes every node path and link, and ignores other changes to run state.
export function topologyCache() {
  let signature,positions;
  return scene=>{
    if (!positions || scene.signature==null || signature!==scene.signature) {
      positions=layoutTopology(scene.nodes,scene.links);
      signature=scene.signature;
    }
    return positions;
  };
}
