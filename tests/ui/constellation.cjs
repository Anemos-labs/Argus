const {test} = require('node:test');
const assert = require('node:assert/strict');
const {fixture,session,role,auditLayout} = require('./browser.cjs');
const axe = require('axe-core');

async function openMap(page) {
  const summary=page.locator('details.live-map > summary').first();
  await summary.waitFor();
  await summary.click();
  const scene=page.locator('.orbit');
  await scene.waitFor();
  await scene.scrollIntoViewIfNeeded();
  await page.waitForFunction(()=>document.querySelector('.orbit-overlay')?.width>300);
  return scene;
}

function active() {
  const state = fixture();
  const paths = ['queue','store','review','github','harness','codemap','console','webhook'].flatMap(dir =>
    ['run','cache','graph','index','api','client','events','config','stream','policy'].map(name=>'internal/'+dir+'/'+name+'.go'));
  const links = paths.map((from,i)=>({from,to:paths[(i*7+1)%paths.length],kind:'import'}));
  const now = new Date().toISOString();
  const groups = ['Orion','Lyra','Atlas'].map((label,i)=>({
    label,agents:Array.from({length:6},(_,j)=>({main:j===0,events:20+j,responses:2,replied:j>0 && j<=i+2})),expected:5,events:146+i*27,workers:2+i,responses:9+i,lastEvent:now
  }));
  state.system.active = 1;
  state.runs.push({id:'live',projectId:'p1',repo:state.projects[0].repo,number:72,startedAt:now,createdAt:now,
    coverage:{started:2,planned:12,verified:32,paths:213},status:'running',
    live:{stage:'review',since:now,lastEvent:now,events:519,responses:30,inputTokens:87294,outputTokens:3842,
      graph:{phase:'complete',parsed:128,reused:3215,edges:7021,headParsed:213,paths,links,changedPaths:paths.slice(0,20)},targets:paths.slice(0,6),groups}});
  return state;
}

test('live topology updates without losing the selected dependency or map controls', async t=>{
  const state=active();
  const {page}=await session(t,{state});
  const scene=await openMap(page);
  // A visible DOM container alone is insufficient. Verify the renderer
  // painted visible labels even if initial visibility records coalesced.
  await page.waitForFunction(()=>{
    const c=document.querySelector('.orbit-overlay');
    return c.width>300 && c.getContext('2d').getImageData(0,0,c.width,c.height).data.some(x=>x>0);
  });
  const select=scene.locator('select');
  const surface=scene.locator('.orbit-space');
  const supportsGL=await surface.evaluate(c=>Boolean(c.getContext('webgl2')));
  assert.equal(await surface.isVisible(),supportsGL);
  if (supportsGL) {
    const overlay=scene.locator('.orbit-overlay');
    const scroll=await page.evaluate(()=>window.scrollY);
    await overlay.hover();
    await page.mouse.wheel(0,-120);
    await page.waitForFunction(()=>document.querySelector('.orbit-camera button:nth-child(2)').textContent==='127%');
    assert.equal(await page.evaluate(()=>window.scrollY),scroll);
    await overlay.dispatchEvent('wheel',{deltaY:120,deltaMode:0,cancelable:true});
    assert.equal(await role(scene,'Reset camera').innerText(),'100%');
    await overlay.dispatchEvent('wheel',{deltaY:-3,deltaMode:1,cancelable:true});
    assert.equal(await role(scene,'Reset camera').innerText(),'110%');
    await role(scene,'Reset camera').click();
    assert.equal(await surface.evaluate(c=>c.getContext('webgl2').getError()),0);
  }
  const live=state.runs[0].live;
  if (process.env.ARGUS_TEST_PREVIEW) {
    await page.waitForTimeout(1700);
    await page.screenshot({path:process.env.ARGUS_TEST_PREVIEW});
  }
  await role(scene,'Expand map').click();
  await role(scene,'Pause map motion').click();
  await role(scene,'Browse clusters').click();
  const panel=scene.locator('.orbit-info');
  await panel.getByText('Dependency clusters').waitFor();
  await panel.getByRole('button',{name:/· [0-9]+ files/}).first().click();
  await panel.getByText(/internal links/).waitFor();
  await role(scene,'Close clusters').click();
  await select.selectOption(live.targets[0]);
  await scene.getByText('→ internal/queue/cache.go · import').click();
  assert.equal(await select.inputValue(),live.targets[1]);
  await panel.getByText('1 incoming · 1 outgoing').waitFor();
  await scene.getByText('3 files · 2 links shown').waitFor();
  live.graph.paths.push('new.go');
  live.groups[0].events++;
  await page.waitForFunction(()=>document.querySelector('.orbit select')?.options.length===82);
  assert.equal(await select.inputValue(),live.targets[1]);
  await role(scene,'Play map motion').click();
  await role(scene,'Collapse map').click();
  await role(scene,'Clear file focus').click();
  await scene.getByText('81 files · 80 links shown').waitFor();
  await page.evaluate(axe.source);
  for (const width of [1360,375,320]) {
    await page.setViewportSize({width,height:820});
    assert.deepEqual(await auditLayout(page),[]);
  }
  state.runs[0].status='completed';
  await scene.waitFor({state:'detached'});
});

test('authenticated activity feed patches counters and preserves the camera until a pass ends', async t=>{
  const state=active();
  state.system.activityFeed=true;
  const live=state.runs[0].live;
  let closed=false;
  const {page}=await session(t,{state,respond:call=>{
    assert.equal(call.target,'/api/activity');
    return {json:{runs:closed?{}:{live}}};
  }});
  const scene=await openMap(page);
  await role(scene,'Expand map').click();
  const camera=await scene.locator('.orbit-overlay').elementHandle();
  const bounds=await camera.boundingBox();
  assert.ok(bounds.width>1300 && bounds.height>860,JSON.stringify(bounds));
  const select=scene.locator('select');
  await select.selectOption(live.targets[1]);
  const zoom=role(scene,'Reset camera');
  const hasCamera=await zoom.isVisible();
  if (hasCamera) {
    await scene.locator('.orbit-overlay').dispatchEvent('wheel',{deltaY:-120,deltaMode:0,cancelable:true});
    assert.equal(await zoom.innerText(),'127%');
  }
  // isConnected alone misses a synchronous removal followed by reattachment.
  const mounted=await camera.evaluateHandle(canvas=>{
    const root=canvas.closest('.orbit');
    const state={detached:false};
    state.observer=new MutationObserver(records=>{
      for (const record of records) for (const removed of record.removedNodes) {
        if (removed===root || removed.contains(canvas)) state.detached=true;
      }
    });
    state.observer.observe(document.body,{subtree:true,childList:true});
    return state;
  });
  live.groups[0].agents[1].events=354;
  live.groups[0].events=479;
  live.events=852;
  await scene.getByRole('img',{name:/354 events/}).waitFor();
  assert.ok(await camera.evaluate(e=>e.isConnected));
  assert.equal(await mounted.evaluate(state=>{
    state.observer.disconnect();
    return state.detached;
  }),false);
  await mounted.dispose();
  assert.equal(await select.inputValue(),live.targets[1]);
  if (hasCamera) assert.equal(await zoom.innerText(),'127%');
  assert.equal(await page.locator('.live-stats').getByText('852').count(),1);
  await role(scene,'Collapse map').click();
  closed=true;
  state.runs[0].status='failed';
  await scene.waitFor({state:'detached'});
});
