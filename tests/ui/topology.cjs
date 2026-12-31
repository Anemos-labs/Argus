// Pure geometry tests. No DOM, rendering context, network or credentials.
const {test}=require('node:test');
const assert=require('node:assert/strict');
const {readFileSync}=require('node:fs');
const {join}=require('node:path');

// The embedded web modules are native ES modules. Load the dependency-free
// layout as such without changing the CommonJS browser test package.
const source=readFileSync(join(__dirname,'../../internal/console/web/topology.js'));
const moduleReady=import('data:text/javascript;base64,'+source.toString('base64'));
// Exercise the same layout entry point as the map. Each comparison
// starts without coordinates cached by a previous scene.
const freshLayout=moduleReady.then(({topologyCache})=>
  (nodes,links)=>topologyCache()({nodes,links}));
const distance=(a,b)=>Math.hypot(...a.map((v,i)=>v-b[i]));
const radial=([x,,z])=>Math.hypot(x,z);
const pair=(from,to)=>({from,to,kind:'uses'});

function neighborhood() {
  const nodes=['hubA','hubB',...Array.from({length:8},(_,i)=>'src/item'+i)].map(path=>({path}));
  const links=[pair('hubA','hubB'),...nodes.slice(2).map(({path},i)=>pair(path,i%2?'hubB':'hubA'))];
  return {nodes,links};
}

test('cross-directory neighbors follow their actual hub and move when those links change',async()=>{
  const layoutTopology=await freshLayout;
  const {nodes,links}=neighborhood();
  const before=layoutTopology(nodes,links);
  for (let i=0;i<8;i++) {
    const p=before.get('src/item'+i);
    const a=distance(p,before.get('hubA')), b=distance(p,before.get('hubB'));
    assert.ok(i%2 ? b<a : a<b);
  }
  links[1].to='hubB';
  links[2].to='hubA';
  const after=layoutTopology(nodes,links);
  assert.deepEqual(after.get('hubA'),before.get('hubA'));
  assert.deepEqual(after.get('hubB'),before.get('hubB'));
  const moved=after.get('src/item0');
  assert.ok(distance(moved,after.get('hubB'))<distance(moved,after.get('hubA')));
});

test('permutations, reciprocal edges, repeats, self links and missing endpoints do not change positions',async()=>{
  const layoutTopology=await freshLayout;
  const {nodes,links}=neighborhood();
  const before=layoutTopology(nodes,links);
  const other=links.slice().reverse().map(({from,to})=>({a:{path:to},b:{path:from}}));
  other.push(...links.slice(1,4),pair('hubA','hubA'),pair('hubB','unknown'));
  assert.deepEqual(layoutTopology([...nodes,nodes[0]].reverse(),other),before);
  assert.equal(layoutTopology([],links).size,0);
});

test('unlinked paths have an outer belt and cannot displace a linked neighborhood',async()=>{
  const layoutTopology=await freshLayout;
  const {nodes,links}=neighborhood();
  const before=layoutTopology(nodes,links);
  const extras=Array.from({length:45},(_,i)=>({path:'archive/'+i}));
  const after=layoutTopology([...nodes,...extras],[...links,pair('archive/2','archive/2')]);
  for (const [path,p] of before) {
    assert.deepEqual(after.get(path),p);
    assert.ok(radial(p)<.94);
  }
  for (const {path} of extras) assert.ok(radial(after.get(path))>.96);
});

test('the scene signature caches topology across state refreshes without sharing paths across scenes',async()=>{
  const {topologyCache}=await moduleReady;
  const cache=topologyCache(), other=topologyCache();
  const scene={...neighborhood(),signature:'first'};
  const initial=cache(scene);
  assert.equal(cache({...scene,nodes:scene.nodes.map(n=>({...n,changed:true})),selected:'hubA'}),initial);
  assert.notEqual(other(scene),initial);
  const next=cache({...scene,signature:'next',links:[]});
  assert.notEqual(next,initial);
  assert.ok(radial(next.get('hubA'))>.96);
  assert.deepEqual(cache(scene),initial);
  assert.equal(cache({nodes:[],links:[]}).size,0);
});

test('full snapshots, high-degree stars and dense networks stay finite and clear of the eye',async()=>{
  const layoutTopology=await freshLayout;
  const nodes=Array.from({length:900},(_,i)=>({path:'p/'+String(i).padStart(3,'0')}));
  const dense=Array.from({length:2000},(_,i)=>pair(nodes[i%900].path,
    nodes[(i+[1,37,173][Math.floor(i/900)])%900].path));
  const star=nodes.slice(1).map(n=>pair(nodes[0].path,n.path));
  for (const links of [dense,star,[]]) {
    const points=layoutTopology(nodes,links);
    assert.equal(points.size,900);
    assert.equal(new Set([...points.values()].map(p=>p.join(','))).size,900);
    for (const p of points.values()) {
      assert.ok(p.every(Number.isFinite));
      assert.ok(radial(p)>=.424 && radial(p)<=1.06);
      assert.ok(Math.abs(p[1])<.41);
    }
    assert.deepEqual(layoutTopology(nodes.slice().reverse(),links.slice().reverse()),points);
  }
});

test('dense groups stay distinct across shared manifests and cross-package bridges',async()=>{
  const layoutTopology=await freshLayout;
  const nodes=['go.mod'],links=[];
  const packages=['a','b','c','d'].map(dir=>Array.from({length:12},(_,i)=>dir+'/'+i));
  for(const group of packages) {
    nodes.push(...group);
    for(const [i,p] of group.entries()) {
      links.push({from:p,to:'go.mod',kind:'module'});
      for(const j of [1,2,3]) links.push(pair(p,group[(i+j)%group.length]));
    }
  }
  for(let i=1;i<packages.length;i++) links.push(pair(packages[i][0],packages[i-1][0]));
  const pos=layoutTopology(nodes,links);
  for(const group of packages) {
    const inside=group.flatMap(a=>group.map(b=>distance(pos.get(a),pos.get(b))));
    const outside=group.flatMap(a=>packages.filter(g=>g!==group).flat().map(b=>distance(pos.get(a),pos.get(b))));
    assert.ok(Math.max(...inside)<Math.min(...outside), 'a shared manifest overwhelmed a source community');
  }
});

test('growing a scene leaves existing communities and unrelated targets in place',async()=>{
  const {topologyCache}=await moduleReady;
  const layout=topologyCache();
  const {nodes,links}=neighborhood();
  nodes.push({path:'standalone'});
  const initial=layout({nodes,links,signature:'start'});
  const more=Array.from({length:30},(_,i)=>({path:'ahead/'+i}));
  const next=layout({nodes:[...more,...nodes,{path:'a-new-target'}],links:[...links,...more.slice(1).map(n=>pair(more[0].path,n.path))],signature:'growth'});
  for(const [path,p] of initial) assert.deepEqual(next.get(path),p);
});

test('focus filters exact incoming and outgoing links without relaying out the map',async()=>{
  const {topologyCache,neighborhood:visible}=await moduleReady;
  const layout=topologyCache();
  const {nodes,links}=neighborhood();
  const scene={nodes,links,signature:'base'};
  const world=layout(scene);
  const group=scene.membership.get('hubA');
  assert.equal(group.files.length,5);
  const cluster=visible(nodes,links,'',group);
  assert.deepEqual(cluster.nodes.map(n=>n.path),['hubA','src/item0','src/item2','src/item4','src/item6']);
  assert.equal(cluster.links.length,4);
  const focus=visible(nodes,links,'hubA',null);
  assert.equal(focus.links.length,5);
  assert.deepEqual(focus.nodes.map(n=>n.path),['hubA','hubB','src/item0','src/item2','src/item4','src/item6']);
  assert.deepEqual(visible(nodes,links,'',null),{nodes,links});
  assert.equal(layout({...scene,selected:'hubA'}),world);
});

test('shared manifest names resolve to distinct fixture labels, with active and source communities first',async()=>{
  const {topologyCache,clusterPriorities}=await moduleReady;
  const nodes=[],links=[];
  for (const name of ['billing','orders','search']) {
    const root='benchmarks/fixtures/'+name+'/base/';
    const manifest=root+'go.mod';
    nodes.push({path:manifest});
    for (let i=0;i<8;i++) {
      const path=root+'pkg/file'+i+'.go';
      nodes.push({path});
      links.push({from:path,to:manifest,kind:'module'});
    }
  }
  nodes.push({path:'internal/console/view.js'},{path:'internal/console/app.js'});
  links.push(pair('internal/console/view.js','internal/console/app.js'));
  const scene={nodes,links,signature:'labels'};
  topologyCache()(scene);
  const labels=[...scene.clusters.values()].map(g=>g.name);
  assert.deepEqual(labels.sort(),['billing/base/','console/','orders/base/','search/base/']);
  const source=scene.membership.get('internal/console/view.js');
  const fixture=scene.membership.get('benchmarks/fixtures/billing/base/go.mod');
  const initial=clusterPriorities(scene);
  assert.ok(initial.get(source.key)>initial.get(fixture.key));
  nodes[1].target=true;
  const live=clusterPriorities(scene);
  assert.ok(live.get(fixture.key)>live.get(source.key));
});

test('identical folder names in different modules retain distinguishing parents',async()=>{
  const {topologyCache}=await moduleReady;
  const nodes=[],links=[];
  for (const dir of ['billing','search']) {
    const a=dir+'/server/index.js', b=dir+'/server/api.js';
    nodes.push({path:a},{path:b});
    links.push(pair(a,b));
  }
  const scene={nodes,links,signature:'duplicate'};
  topologyCache()(scene);
  assert.deepEqual([...scene.clusters.values()].map(g=>g.name).sort(),['billing/server/','search/server/']);
});
