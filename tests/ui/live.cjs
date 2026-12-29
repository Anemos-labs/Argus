// Browser snapshots only. All requests are intercepted by the shared harness.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,session,role,link,heading,navigate,auditLayout} = require('./browser.cjs');

const at = seconds => new Date(Date.now()+seconds*1000).toISOString();
const region = (page,name) => page.getByRole('region',{name,exact:true});
const activity = page => region(page,'Live activity');
const progress = page => region(page,'Run progress');
const groups = board => board.getByRole('list',{name:'Current pass groups',exact:true});
const metric = (board,label) => board.locator('dl.live-stats').getByText(label,{exact:true}).locator('..').locator('dd');
const running = (p, overrides={}) => ({
  repo:p.repo,projectId:p.id,id:'active',number:13,reason:'manual',status:'running',
  depth:'standard',team:8,workers:0,inputTokens:0,outputTokens:0,posted:0,findings:[],
  createdAt:at(-85),startedAt:at(-80),finishedAt:null,coverage:{started:2,planned:5,verified:3,paths:12,binary:1,excluded:2},
  live:{stage:'review',since:at(-40),lastEvent:at(-6),deadline:at(600),
    responses:19,events:31,inputTokens:14204,outputTokens:382,groups:[
      {label:'First <b>group</b>',expected:4,workers:3,responses:12,events:20,lastEvent:at(-8),done:false},
      {label:'Second group',expected:4,workers:1,responses:7,events:11,lastEvent:at(-6),done:false}
    ]},
  ...overrides
});
const queued = (p,overrides={}) => running(p,{id:'waiting',status:'queued',number:14,
  startedAt:null,live:null,coverage:null,...overrides});

test('active snapshots distinguish worker replies, turns, verified paths and usage across passes',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{workers:8,inputTokens:18232,outputTokens:724});
  state.runs=[run,queued(state.projects[1])];
  const {page,calls}=await session(t,{state});
  const live=activity(page);
  await live.locator('.live-stage').filter({hasText:'Reviewing changes'}).waitFor();
  assert.equal(await live.locator('.live-pass').innerText(),'Pass 2 of 5');
  for (const [label,value] of Object.entries({'Paths verified':'3 of 12','Worker replies':'4 of 8',
    'Provider turns':'19','Events':'31','Input tokens':'14,204','Response tokens':'382'})) {
    assert.equal(await metric(live,label).innerText(),value);
  }
  const bar=live.locator('dl.live-stats').getByRole('progressbar',{name:'Paths verified'});
  assert.equal(await bar.getAttribute('value'),'3');
  assert.equal(await bar.getAttribute('max'),'12');
  assert.match(await metric(live,'Last event').innerText(),/ago$/);
  assert.equal(await groups(live).locator('b').count(),0);
  assert.match(await groups(live).innerText(),/First <b>group<\/b>/);
  assert.match(await groups(live).innerText(),/3 of 4 workers/);
  assert.match(await groups(live).innerText(),/12 turns/);
  await live.getByText('Queued',{exact:true}).waitFor();
  await page.getByLabel('Organization').selectOption('Lyra');
  assert.doesNotMatch(await live.innerText(),/Atlas\/client/);
  await link(live,'Open live run for Lyra/merchant #13').click();
  const detail=progress(page);
  await detail.waitFor();
  assert.match(await detail.innerText(),/Deadline · .* left/);
  assert.match(await detail.innerText(),/Provider turns include coordinator and tool activity/);
  assert.equal(await metric(detail,'Input tokens').innerText(),'14,204');
  const usage=heading(page,'Sleipnir usage').locator('../..');
  assert.match(await usage.innerText(),/Earlier passes/);
  assert.match(await usage.innerText(),/18,232/);
  assert.doesNotMatch(await usage.innerText(),/14,204/);
  await page.getByText('Awaiting review results.',{exact:true}).waitFor();
  assert.equal(await heading(page,'No findings recorded').count(),0);
  assert.equal(await role(page,'Cancel run').isVisible(),true);
  assert.deepEqual(calls,[]);
});

test('clocks advance across conditional polls, changed snapshots replace progress and completion removes it',async t=>{
  const state=fixture();
  const run=running(state.projects[0]);
  state.runs=[run];
  let version=1,unchanged=0;
  const {page,calls}=await session(t,{state,respondState:headers=>{
    const tag='"version'+version+'"';
    if(headers['if-none-match']===tag) {
      unchanged++;
      return {status:304,headers:{ETag:tag}};
    }
    return {json:state,headers:{ETag:tag}};
  }});
  const live=activity(page);
  const before=await metric(live,'Last event').innerText();
  const request=page.waitForResponse(r=>r.url().endsWith('/api/state'));
  await page.waitForFunction(before=>{
    const age=document.querySelector('.live-stats [data-live-clock="age"]');
    return age && age.textContent!==before;
  },before);
  await request;
  assert.ok(unchanged>0);
  assert.equal(await metric(live,'Worker replies').innerText(),'4 of 8');
  assert.equal(await page.getByText(/Connection lost/).count(),0);
  Object.assign(run.live,{stage:'verify',since:at(-1),events:64,responses:25});
  Object.assign(run.coverage,{started:5,verified:10});
  version++;
  await live.locator('.live-stage').filter({hasText:'Verifying results'}).waitFor();
  assert.equal(await metric(live,'Paths verified').innerText(),'10 of 12');
  assert.equal(await metric(live,'Provider turns').innerText(),'25');
  await link(live,'Open live run for Lyra/merchant #13').click();
  await progress(page).waitFor();
  Object.assign(run,{status:'completed',finishedAt:at(0),live:null});
  version++;
  await heading(page,'No findings recorded').waitFor();
  assert.equal(await progress(page).count(),0);
  await navigate(page,'overview');
  assert.equal(await live.count(),0);
  assert.deepEqual(calls,[]);
});

test('queued, indexing and older jobs render only known progress and no empty success',async t=>{
  const state=fixture();
  const job=queued(state.projects[0]);
  const old=running(state.projects[1],{id:'index',number:0,live:undefined,coverage:null,message:'Preparing code map.'});
  state.runs=[job,old];
  const {page,calls}=await session(t,{state});
  const live=activity(page);
  await live.getByText('In progress',{exact:true}).waitFor();
  assert.equal(await live.locator('dl.live-stats').count(),0);
  const metrics=region(page,'Review metrics');
  assert.match(await metrics.innerText(),/Awaiting results/);
  assert.match(await metrics.innerText(),/Awaiting completion/);
  assert.match(await metrics.innerText(),/Awaiting usage/);
  await link(live,'Open live run for Lyra/merchant #14').click();
  await progress(page).getByText('Queued',{exact:true}).waitFor();
  assert.match(await progress(page).innerText(),/Waiting /);
  assert.doesNotMatch(await progress(page).innerText(),/Elapsed|Deadline|turns|Paths verified|Pass 0/);
  assert.equal(await heading(page,'No findings recorded').count(),0);
  await navigate(page,'reviews/index');
  await page.getByText('Preparing code map.',{exact:true}).waitFor();
  assert.equal(await heading(page,'Findings').count(),0);
  Object.assign(old,{live:{stage:'map',since:at(-2),groups:null,events:0,responses:0,deadline:at(-1)}});
  await progress(page).locator('.live-stage').filter({hasText:'Mapping code'}).waitFor();
  assert.match(await progress(page).innerText(),/Deadline reached/);
  assert.equal(await progress(page).locator('dl.live-stats').count(),0);
  assert.deepEqual(calls,[]);
});

test('panel groups include the independent coordinator without counting it as a worker and fit a phone',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{panel:true});
  const longName='Example-'+'a'.repeat(75);
  run.live.groups=Array.from({length:8},(_,i)=>({label:i===0?longName:'Worker '+(i+1),
    expected:1,workers:0,responses:0,events:0,done:false}));
  run.live.groups.push({label:'Coordinator',expected:0,workers:0,responses:0,events:0,done:false});
  Object.assign(run.live,{events:0,responses:0,inputTokens:0,outputTokens:0,lastEvent:null});
  state.runs=[run];
  const {page,calls}=await session(t,{state,width:320});
  await page.emulateMedia({reducedMotion:'reduce'});
  await page.evaluate(axe.source);
  const live=activity(page);
  assert.equal(await metric(live,'Worker replies').innerText(),'8 expected');
  assert.equal(await metric(live,'Provider turns').innerText(),'Pending');
  assert.equal(await metric(live,'Last event').count(),0);
  assert.equal(await groups(live).getByRole('listitem').count(),4);
  assert.equal(await live.locator('.live-dot').evaluate(el=>getComputedStyle(el).animationName),'none');
  assert.deepEqual(await auditLayout(page),[]);
  await link(live,'View all 9 groups').click();
  const detail=progress(page);
  await detail.waitFor();
  assert.equal(await groups(detail).getByRole('listitem').count(),9);
  assert.match(await groups(detail).innerText(),/Coordinator/);
  assert.doesNotMatch(await groups(detail).innerText(),/0 of 0|0 turns|0 workers/);
  assert.equal(await metric(detail,'Response tokens').innerText(),'Pending');
  for (const width of [320,768,1360]) {
    await page.setViewportSize({width,height:820});
    assert.deepEqual(await auditLayout(page),[]);
  }
  assert.deepEqual(calls,[]);
});
