// Browser snapshots only. All requests are intercepted by the shared harness.
const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {fixture,session,role,link,heading,navigate,auditLayout} = require('./browser.cjs');

const at = seconds => new Date(Date.now()+seconds*1000).toISOString();
const region = (page,name) => page.getByRole('region',{name,exact:true});
const activity = page => region(page,'Live activity');
const progress = page => region(page,'Run progress');
const groups = board => board.getByRole('list',{name:'Current pass groups',exact:true});
const wave = board => board.getByRole('list',{name:'Current wave groups',exact:true});
const metric = (board,label) => board.locator('dl.live-stats').getByText(label,{exact:true}).locator('..').locator('dd');
const usageButton = board => board.getByRole('button',{name:/^Usage and assignments for /});
const replies = (board,label='Reviewer replies') => board.getByRole('progressbar',{name:label,exact:true});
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

suite('Live reviews',{concurrency:2},()=>{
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
  assert.match(await bar.getAttribute('aria-description'),/every piece has had a complete independent review/);
  assert.match(await live.locator('.live-verification').innerText(),/Indexed paths can still be pending/);
  assert.match(await live.innerText(),/distinct participants observed in this pass/);
  assert.equal(await live.locator('.live-dispatch,.live-wave').count(),0);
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
  assert.match(await detail.locator('.live-verification').innerText(),/every piece has had a complete independent review/);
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

test('parallel waves count dispatched, active and replying workers across collapsed groups and switch to lead checks',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{coverage:{parallel:true,batch:2,started:5,planned:9,verified:0,paths:7}});
  run.live.groups=[
    {label:'First',expected:4,started:3,active:2,workers:1,responses:5,events:9,lastEvent:at(-1),done:false},
    // One request finished without a reply. In-flight counts must come from dispatch reports.
    {label:'Second',expected:2,started:2,active:0,workers:1,responses:4,events:6,done:true},
    {label:'Third',expected:2,started:0,active:0,workers:0,responses:0,events:0,done:false},
    {label:'Fourth',expected:1,started:1,active:0,workers:1,responses:3,events:5,done:true},
    {label:'Fifth',expected:3,started:2,active:1,workers:1,responses:7,events:11,done:false},
    {label:'Coordinator',expected:0,started:0,active:0,workers:0,responses:0,events:0,done:false}
  ];
  state.runs=[run];
  const {page,calls}=await session(t,{state,width:320});
  await page.evaluate(axe.source);
  const live=activity(page);
  assert.equal(await live.locator('.live-pass').innerText(),'Passes started 5 of 9');
  assert.equal(await live.locator('.live-wave').innerText(),'2 passes scheduled in this wave');
  assert.equal(await wave(live).getByRole('listitem').count(),4);
  for(const [label,value] of Object.entries({'Active workers':'3','Workers dispatched':'8 of 12',
    'Worker replies':'4 of 12','Provider turns':'19','Paths verified':'0 of 7'})) {
    assert.equal(await metric(live,label).innerText(),value);
  }
  const first=wave(live).getByRole('listitem').first();
  for(const value of ['2 active','3 of 4 dispatched','1 of 4 replies','9 events']) {
    assert.equal(await first.getByText(value,{exact:true}).count(),1);
  }
  assert.match(await first.innerText(),/Last event .* ago/);
  assert.deepEqual(await auditLayout(page),[]);
  await link(live,'View all 6 groups').click();
  const detail=progress(page);
  await detail.waitFor();
  assert.equal(await wave(detail).getByRole('listitem').count(),6);
  assert.equal(await metric(detail,'Workers dispatched').innerText(),'8 of 12');
  assert.doesNotMatch(await wave(detail).getByRole('listitem').last().innerText(),/dispatched|active|0 of 0/);
  assert.equal(await detail.locator('.pool-status progress').getAttribute('max'),'12');
  assert.match(await detail.locator('.pool-status').innerText(),/4 queued/);
  assert.deepEqual(await auditLayout(page),[]);
  // Same pass counters and stage. New dispatches and group events still update.
  Object.assign(run.live.groups[2],{started:2,active:2,events:1,lastEvent:at(-1)});
  run.live.events++;
  await metric(detail,'Workers dispatched').filter({hasText:'10 of 12'}).waitFor();
  assert.equal(await metric(detail,'Active workers').innerText(),'5');
  assert.equal(await metric(detail,'Worker replies').innerText(),'4 of 12');
  assert.equal(await wave(detail).getByRole('listitem').nth(2).getByText('1 event',{exact:true}).count(),1);
  Object.assign(run.live,{stage:'synthesis',responses:1,events:2,groups:[
    {label:'Verifier',expected:2,started:2,active:1,workers:1,responses:1,events:2,done:false}
  ]});
  await detail.locator('.live-stage').filter({hasText:'Checking responses'}).waitFor();
  assert.equal(await replies(detail,'Verification replies').getAttribute('aria-valuetext'),'1 of 2');
  await usageButton(detail).click();
  assert.equal(await metric(detail,'Worker replies').count(),0);
  assert.equal(await metric(detail,'Active leads').innerText(),'1');
  assert.equal(await metric(detail,'Leads dispatched').innerText(),'2 of 2');
  assert.equal(await metric(detail,'Lead replies').innerText(),'1 of 2');
  assert.match(await detail.innerText(),/Leads check completed worker responses/);
  Object.assign(run.live,{stage:'search',responses:0,events:1,groups:[
    {label:'Model',expected:1,started:1,active:1,workers:0,responses:0,events:1,done:false}
  ]});
  await detail.locator('.live-stage').filter({hasText:'Selecting context'}).waitFor();
  assert.equal(await replies(detail,'Search replies').getAttribute('aria-valuetext'),'0 of 1');
  assert.equal(await usageButton(detail).getAttribute('aria-expanded'),'true');
  assert.equal(await metric(detail,'Worker replies').count(),0);
  assert.equal(await metric(detail,'Lead replies').count(),0);
  assert.equal(await metric(detail,'Active searches').innerText(),'1');
  assert.equal(await metric(detail,'Searches dispatched').innerText(),'1 of 1');
  assert.equal(await metric(detail,'Search replies').innerText(),'0 of 1');
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('live replies track the current assignments without predicting verification or losing keyboard focus',async t=>{
  const state=fixture();
  state.system.activityFeed=true;
  const run=running(state.projects[0],{team:128,providerTurns:1,coverage:{parallel:true,paths:1,verified:0,batch:1,started:1,planned:1}});
  const group={label:'First',expected:8,started:8,active:2,workers:6,responses:6,done:false};
  const target='src/<strong>price</strong>-'+'a'.repeat(125)+'.go';
  Object.assign(run.live,{responses:6,targets:[target],groups:[group]});
  state.runs=[run];
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    assert.equal(call.target,'/api/activity');
    return {json:{runs:{active:run.live}}};
  }});
  const live=activity(page), button=usageButton(live);
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'6 of 8');
  assert.equal(await replies(live).getAttribute('max'),'8');
  assert.equal(await live.locator('.reply-explanation bdi').innerText(),target);
  assert.equal(await live.locator('.reply-explanation strong,.live-wave,.live-pass').count(),0);
  assert.match(await live.innerText(),/2 active/);
  assert.match(await live.innerText(),/7 provider turns/);
  assert.match(await live.innerText(),/1 file unverified/);
  assert.doesNotMatch(await live.innerText(),/Input tokens|128|Assignments returned/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await button.focus();
  await button.press('Enter');
  assert.equal(await button.getAttribute('aria-expanded'),'true');
  assert.equal(await metric(live,'Paths verified').innerText(),'0 of 1');
  Object.assign(group,{active:1,workers:7,retrying:1});
  await live.locator('.reply-heading').getByText('1 retried').waitFor();
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'7 of 8');
  assert.equal(await metric(live,'Worker replies').innerText(),'7 of 8');
  assert.equal(await button.evaluate(el=>document.activeElement===el),true);
  assert.deepEqual(await auditLayout(page),[]);
  await button.press('Space');
  Object.assign(group,{active:0,workers:7,done:true});
  await live.locator('.reply-heading').getByText('1 missing').waitFor();
  assert.equal(await button.getAttribute('aria-expanded'),'false');
  assert.match(await live.innerText(),/1 file unverified/);
  // An incomplete roster cannot establish the denominator. Inconsistent
  // counters cannot either.
  Object.assign(group,{expected:5,started:5,workers:5,retrying:0});
  const second={label:'Second',expected:0,started:0,active:0,workers:0,done:false};
  run.live.groups.push(second);
  await replies(live).waitFor({state:'detached'});
  Object.assign(second,{expected:3,started:1,active:1,workers:1});
  await wave(live).getByText('1 of 3 replies').waitFor();
  assert.equal(await replies(live).count(),0);
  Object.assign(second,{active:0});
  await live.locator('.reply-heading').getByText('2 waiting to start').waitFor();
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'6 of 8');
  assert.ok(calls.length>0);
});

test('sample snapshot shows an eight-reader review and one job slot without simulating live events',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  const live=activity(page);
  await live.getByText('Sample snapshot').waitFor();
  assert.match(await live.innerText(),/Another job is using the only slot/);
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'6 of 8');
  await page.clock.setFixedTime(new Date(Date.now()+3600000));
  await link(live,'Open live run for Lyra-Works/orbit-api #832').click();
  const detail=progress(page);
  await detail.getByText('src/orders/pricing.go').waitFor();
  assert.match(await detail.innerText(),/Last event 6s ago/);
  assert.match(await detail.innerText(),/Elapsed 4m 0s/);
  await role(detail,'Stage times').press('Enter');
  await detail.locator('[data-stage="review"]').getByText('30s',{exact:true}).waitFor();
  assert.match(await role(detail,'Stage times').innerText(),/Selecting context · 2m 8s/);
  await role(detail,'Stage times').press('Space');
  await page.getByText('Duration',{exact:true}).locator('..').getByText('4m 0s').waitFor();
  await usageButton(detail).click();
  assert.equal(await metric(detail,'Worker replies').innerText(),'6 of 8');
  await page.getByText('Up to 8 reviewers per file · 128 total at once').waitFor();
  assert.equal(await role(page,'Cancel run').count(),0);
  await navigate(page,'reviews');
  await page.locator('.runs-table tr').filter({hasText:'#832'}).getByText('4m 0s').waitFor();
  assert.deepEqual(calls,[]);
});

test('setup distinguishes GitHub from Git and announces stage changes without reading clocks',async t=>{
  const state=fixture(),now=Date.now(),iso=ms=>new Date(now+ms).toISOString();
  const access={stage:'access',ms:100,visits:1};
  const run=running(state.projects[0],{startedAt:iso(-6000),coverage:null,
    live:{stage:'github',since:iso(-5900),stageTimes:[access,{stage:'github',ms:0,visits:1}]}});
  state.runs=[run];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/active?timing=stages');
  const detail=progress(page);
  await detail.locator('.live-stage').filter({hasText:'GitHub setup'}).waitFor();
  assert.match(await detail.innerText(),/checks repository access/);
  assert.equal(await detail.locator('.live-stats').count(),0);
  const notice=page.locator('#stage-notice[role=status][aria-atomic=true]');
  assert.equal(await notice.textContent(),'');
  await notice.evaluate(el=>{
    window.stageChanges=[];
    new MutationObserver(()=>window.stageChanges.push(el.textContent)).observe(el,{childList:true});
  });
  run.live={stage:'checkout',since:iso(-4100),stageTimes:[access,{stage:'github',ms:1800,visits:1},{stage:'checkout',ms:0,visits:1}]};
  await detail.locator('.live-stage').filter({hasText:'Fetching commits'}).waitFor();
  await detail.locator('[data-stage=github]').getByText('1.8s').waitFor();
  await detail.locator('[data-stage=checkout]').getByText('Now').waitFor();
  assert.match(await detail.innerText(),/temporary workspace/);
  assert.equal(await detail.locator('.live-stats').count(),0);
  assert.equal(await notice.textContent(),'Review · Fetching commits');
  // A fresh snapshot of the same stage should not retrigger the live region.
  run.live.deadline=iso(60000);
  await detail.getByText(/Deadline · /).waitFor();
  assert.deepEqual(await page.evaluate(()=>window.stageChanges),['Review · Fetching commits']);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  Object.assign(run,{status:'failed',finishedAt:iso(0),live:null});
  await notice.filter({hasText:'Finished. Check the outcome.'}).waitFor({state:'attached'});
  await navigate(page,'overview');
  assert.equal(await notice.textContent(),'');
  assert.deepEqual(calls,[]);
});

test('preparation explains the work before dispatch and explicit zeros stay distinct from missing counters',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{coverage:{parallel:true,batch:0,started:0,planned:4,verified:0,paths:3},
    live:{stage:'map',since:at(-2),groups:null,events:0,responses:0}});
  state.runs=[run,running(state.projects[1],{id:'preflight',number:21,coverage:null,live:{stage:'inventory'}})];
  const {page,calls}=await session(t,{state});
  const live=activity(page);
  await live.locator('.live-stage').filter({hasText:'Mapping code'}).waitFor();
  const preflight=live.locator('.live-job').filter({hasText:'Planning review'});
  assert.match(await preflight.innerText(),/checks the full change list/);
  assert.match(await live.innerText(),/find related files and tests/);
  assert.equal(await live.locator('.live-dispatch').count(),0);
  assert.equal(await live.locator('.live-wave').count(),0);
  assert.equal(await live.locator('.live-pass').innerText(),'Passes started 0 of 4');
  assert.equal(await metric(live,'Paths verified').innerText(),'0 of 3');
  assert.match(await live.locator('.live-verification').innerText(),/every piece has had a complete independent review/);
  run.live.stage='review';
  await live.locator('.live-dispatch').waitFor();
  for(const label of ['Active workers','Workers dispatched','Worker replies']) {
    assert.equal(await metric(live,label).innerText(),'Pending');
  }
  Object.assign(run.coverage,{batch:1,started:1});
  Object.assign(run.live,{stage:'review',groups:[
    {label:'Snapshot',expected:3,started:0,active:0,workers:0,responses:0,events:0,done:false}
  ]});
  await live.locator('.live-wave').filter({hasText:'1 pass scheduled in this wave'}).waitFor();
  await usageButton(live).click();
  assert.equal(await metric(live,'Active workers').innerText(),'0');
  assert.equal(await metric(live,'Workers dispatched').innerText(),'0 of 3');
  assert.equal(await metric(live,'Worker replies').innerText(),'0 of 3');
  Object.assign(run.live.groups[0],{started:undefined,active:undefined,workers:1,responses:1,events:2});
  Object.assign(run.live,{responses:1,events:2});
  await metric(live,'Worker replies').filter({hasText:'1 of 3'}).waitFor();
  assert.equal(await metric(live,'Active workers').innerText(),'Pending');
  assert.equal(await metric(live,'Workers dispatched').innerText(),'Pending');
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
  Object.assign(state.system,{active:1,workers:1,waiting:1});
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
  assert.match(await progress(page).innerText(),/Another job is using the only slot.*review hasn’t started/);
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

test('queue wait stays separate as a review starts and finishes',async t=>{
  const state=fixture();
  const job=queued(state.projects[0],{createdAt:at(-200),message:'Waiting for an available worker.',
    team:128,models:['heimdallm/example/test']});
  Object.assign(state.system,{active:0,waiting:1,runtime:'file-only'});
  state.runs=[job];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/waiting');
  const detail=progress(page);
  await detail.getByText(/Waiting for a job slot/).waitFor();
  await page.getByText('Up to 8 reviewers per file · 128 total at once',{exact:true}).waitFor();
  assert.doesNotMatch(await page.locator('body').innerText(),/only slot|slots are busy|Waiting for an available worker/);
  const start=Date.parse(job.createdAt)+131000;
  Object.assign(job,{status:'running',startedAt:new Date(start).toISOString(),message:'',live:{stage:'review'}});
  await detail.getByText('Waited 2m 11s').waitFor();
  assert.doesNotMatch(await detail.innerText(),/job slot|hasn’t started/);
  Object.assign(job,{status:'completed',finishedAt:new Date(start+19500).toISOString(),live:null});
  await region(page,'Review outcome').getByText('Time in queue 2m 11s · Review time 19s').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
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

test('a server update offers a reload without interrupting live work',async t=>{
  const state=fixture();
  state.system.version='first';
  const {page}=await session(t,{state});
  const reload=role(page,'Reload dashboard');
  assert.equal(await reload.count(),0);
  state.system.version='second';
  await role(page,'Refresh state').click();
  await reload.waitFor();
  assert.equal(await reload.count(),1);
  await Promise.all([page.waitForEvent('load'),reload.click()]);
  await role(page,'Refresh state').waitFor();
  assert.equal(await reload.count(),0);
});

test('single-model waves keep previous token usage visible without duplicating the roster',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{team:128,providerTurns:600,inputTokens:12000,outputTokens:700,
    coverage:{parallel:true,batch:91,started:219,planned:219,verified:316,paths:1603}});
  run.live.groups=[{label:'Synthetic',expected:364,started:364,active:4,workers:360,responses:360,events:1120,done:false}];
  state.runs=[run];
  const {page}=await session(t,{state,width:350});
  await page.evaluate(axe.source);
  const live=activity(page);
  await usageButton(live).click();
  assert.equal(await live.locator('.live-group').count(),0);
  assert.match(await live.locator('.pool-owner').innerText(),/All assignments dispatched/);
  assert.equal(await metric(live,'Input tokens').innerText(),'26,204');
  assert.equal(await metric(live,'Response tokens').innerText(),'1,082');
  assert.equal(await metric(live,'Provider turns').innerText(),'619');
  assert.equal(await metric(live,'Active workers').innerText(),'4');
  assert.deepEqual(await auditLayout(page),[]);
});

test('second review explains new assignments and counts the replacement passes once',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{coverage:{parallel:true,started:9,planned:9,repacked:1,completed:6,
    batch:2,verified:30,paths:36,ballots:{valid:24}}});
  state.runs=[run];
  const {page}=await session(t,{state});
  await activity(page).getByText(/1 incomplete pass was split into smaller groups/).waitFor();
  Object.assign(run,{status:'completed',finishedAt:at(-3),live:null});
  Object.assign(run.coverage,{verified:36,completed:8,ballots:{valid:32}});
  await role(page,'Refresh state').click();
  await navigate(page,'reviews/active');
  const summary=region(page,'Review coverage');
  await summary.getByText(/1 pass split for a second review/).waitFor();
  assert.equal(await summary.getByText('8 / 8',{exact:true}).count(),1);
  assert.equal(await summary.getByText('36 / 36',{exact:true}).count(),1);
});

test('deletion retries stay distinct from splits and only replacement passes count toward verification',async t=>{
  const state=fixture();
  const run=running(state.projects[0],{coverage:{parallel:true,started:7,planned:7,repacked:1,deletionRetries:1,
    completed:4,batch:1,verified:4,paths:9,ballots:{valid:16}}});
  state.runs=[run];
  const {page}=await session(t,{state});
  const live=activity(page);
  await live.getByText(/1 deletion retry\./).waitFor();
  assert.doesNotMatch(await live.innerText(),/split into smaller groups/);
  Object.assign(run.coverage,{started:10,planned:10,repacked:3,deletionRetries:2});
  await role(page,'Refresh state').click();
  await live.getByText(/2 deletion retries\./).waitFor();
  await live.getByText(/1 incomplete pass was split into smaller groups/).waitFor();
  Object.assign(run,{status:'completed',finishedAt:at(-3),live:null});
  Object.assign(run.coverage,{verified:9,completed:7});
  await role(page,'Refresh state').click();
  await live.waitFor({state:'detached'});
  await navigate(page,'reviews/active');
  const summary=region(page,'Review coverage');
  await summary.getByText(/1 pass split for a second review/).waitFor();
  assert.match(await summary.innerText(),/2 deletion retries/);
  assert.equal(await summary.getByText('7 / 7',{exact:true}).count(),1);
  assert.equal(await summary.getByText('9 / 9',{exact:true}).count(),1);
});

test('inconsistent retry counters cannot produce negative splits or inflate verified coverage',async t=>{
  const state=fixture();
  state.runs=[running(state.projects[0],{status:'completed',finishedAt:at(-2),live:null,
    coverage:{parallel:true,planned:4,repacked:1,deletionRetries:3,verified:4,paths:4,completed:3,ballots:{valid:16}}})];
  const {page}=await session(t,{state});
  await navigate(page,'reviews/active');
  const summary=region(page,'Review coverage');
  await summary.getByText('3 / 3',{exact:true}).waitFor();
  assert.doesNotMatch(await summary.innerText(),/deletion retr|pass(es)? split/);
  for (const counters of [{repacked:5}, {planned:null}, {planned:4,repacked:-1}, {repacked:1,completed:4}]) {
    Object.assign(state.runs[0].coverage,counters);
    await role(page,'Refresh state').click();
    await summary.getByText('Unavailable',{exact:true}).waitFor();
    assert.doesNotMatch(await summary.innerText(),/NaN|\/ -|deletion retr|pass(es)? split/);
  }
});

test('unconfirmed locations are distinguishable from findings in the local report',async t=>{
  const state=fixture();
  state.runs=[running(state.projects[0],{status:'completed',finishedAt:at(-2),live:null,coverage:null,
    teams:[{model:'example',focus:'correctness',requested:8,responded:8,usable:8,nominated:1,corroborated:0}],
    unresolved:1,unconfirmed:[{path:'src/example.js',line:51,severity:'medium',confirms:1}]})];
  const {page}=await session(t,{state});
  await navigate(page,'reviews/active');
  await page.getByText('Unconfirmed locations · 1 shown',{exact:true}).click();
  const rows=page.getByRole('list',{name:'Unconfirmed locations'});
  await rows.getByText('src/example.js:51',{exact:true}).waitFor();
  await rows.getByText('Medium · 1 confirmation',{exact:true}).waitFor();
});

test('a check needing attention exposes its unconfirmed lines even without a team table',async t=>{
  const state=fixture();
  const head='a'.repeat(40);
  state.runs=[running(state.projects[0],{head,status:'completed',finishedAt:at(-2),live:null,coverage:null,
    gateConclusion:'action_required',unresolved:3,unconfirmed:[
      {path:'src/a #b.js',line:77,severity:'medium',confirms:1},
      {path:'../other',line:8,severity:'low',confirms:0}]})];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/active');
  await heading(page,'Merge check needs action').waitFor();
  await page.getByText(/Resolving GitHub threads alone cannot clear this check/).waitFor();
  const concerns=page.getByRole('list',{name:'Unconfirmed locations'});
  await concerns.waitFor();
  assert.equal(await concerns.getByRole('link').count(),1);
  const location=link(concerns,'src/a #b.js:77');
  assert.equal(await location.getAttribute('href'),'https://github.com/Lyra/merchant/blob/'+head+'/src/a%20%23b.js#L77');
  assert.equal(await location.getAttribute('rel'),'noopener noreferrer');
  await page.getByText(/Some locations were omitted/).waitFor();
  await page.getByText('Unconfirmed locations · 2 shown').click();
  await role(page,'3 unconfirmed concerns').click();
  await concerns.waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(await role(page,'Rate finding').count(),0);
  assert.deepEqual(calls,[]);
});

test('a recorded passing check keeps advisory concerns visible even if the policy later becomes strict',async t=>{
  const state=fixture();
  state.projects[0].gate='all-strict';
  state.runs=[running(state.projects[0],{status:'completed',finishedAt:at(-2),live:null,
    gateConclusion:'success',unresolved:10,unresolvedHigh:1,findings:[],
    discussionGate:{total:1,open:0,missingReasons:0},
    unconfirmed:[{path:'app.js',line:20,severity:'high',confirms:1}]})];
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/active');
  const result=page.getByRole('region',{name:'Review outcome'});
  await heading(result,'Merge check passed').waitFor();
  await role(result,'0 confirmed findings').waitFor();
  await result.getByText(/advisory for this check/).waitFor();
  await role(result,'10 unconfirmed concerns').click();
  await page.getByText('app.js:20',{exact:true}).waitFor();
  assert.equal(await role(page,'Rate finding').count(),0);
  assert.deepEqual(calls,[]);
});

test('comparing thresholds keeps the historical check and uses only supplied examples',async t=>{
  const state=fixture();
  const checkComparison={all:'success',high:'success','all-strict':'action_required','high-strict':'action_required'};
  const job=running(state.projects[0],{status:'completed',live:null,number:12,finishedAt:at(-1),
    gateConclusion:'action_required',unresolved:10,unresolvedHigh:1,findings:[],checkComparison,
    coverage:{paths:34,verified:34,planned:1,started:1,completed:1},
    discussionGate:{total:1,open:0,missingReasons:0}});
  state.runs=[job,{...job,id:'old',number:14,checkComparison:null},
    {...job,id:'missing',number:15,checkComparison:{...checkComparison,'all-strict':'unknown'}}];
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/active');
  const outcome=region(page,'Review outcome');
  const toggle=outcome.getByText('Compare merge rules',{exact:true});
  await toggle.focus();
  await page.keyboard.press('Enter');
  const table=outcome.getByRole('table',{name:'Merge check examples'});
  assert.deepEqual(await table.getByRole('cell').allTextContents(),['Pass','Needs action','Pass','Needs action']);
  await outcome.getByText(/leaves the original result unchanged/).waitFor();
  await heading(outcome,'Merge check needs action').waitFor();
  await role(outcome,'0 confirmed findings').waitFor();
  await page.evaluate(axe.source);
  for(const width of [320,390,1001,1440]) {
    await page.setViewportSize({width,height:750});
    assert.deepEqual(await auditLayout(page),[]);
    assert.equal(await table.evaluate(el=>el.getBoundingClientRect().right<=innerWidth &&
      [...el.querySelectorAll('td,th,.badge')].every(n=>n.scrollWidth<=n.clientWidth+1)),true);
  }
  for(const id of ['old','missing']) {
    await navigate(page,'reviews/'+id);
    assert.equal(await toggle.count(),0);
  }
  assert.deepEqual(calls,[]);
});

function checkedRun(state,mode,reason,gateConclusion,extra={}) {
  return running(state.projects[0],{status:'completed',finishedAt:at(-2),live:null,coverage:null,
    head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',checkDecision:{mode,reason},gateConclusion,
    discussionGate:{total:1,open:1,missingReasons:0},...extra});
}

test('check delivery warnings respect earlier revisions, live results, and invalid repository names',async t=>{
  const state=fixture();
  const result=(id,number,extra={})=>checkedRun(state,'all','passed','',
    {id,number,checkDecision:null,discussionGate:null,checkProblem:'finish',...extra});
  state.runs=[
    result('new',14,{gateConclusion:'success'}),
    result('old',14,{createdAt:at(-480)}),
    result('broken',15,{repo:'Lyra/..'}),
    result('start',16,{status:'failed',checkProblem:'start'}),
    result('partial',17,{status:'partial',coverage:{paths:3,verified:2,parallel:true,planned:2,started:2,completed:1}})
  ];
  const {page,calls}=await session(t,{state,width:320});
  const outcome=region(page,'Review outcome');
  await navigate(page,'reviews/old');
  await heading(outcome,'Earlier review').waitFor();
  assert.equal(await link(page,'Checks on GitHub').count(),0);
  await navigate(page,'reviews/new');
  await heading(outcome,'Merge check passed').waitFor();
  assert.equal(await link(page,'Checks on GitHub').count(),0);
  await navigate(page,'reviews/broken');
  await heading(outcome,'GitHub check not confirmed').waitFor();
  assert.equal(await link(page,'Checks on GitHub').count(),0);
  await navigate(page,'reviews/start');
  await heading(outcome,'Check start not confirmed').waitFor();
  assert.match(await outcome.innerText(),/GitHub App can write checks/);
  await navigate(page,'reviews/partial');
  await heading(outcome,'GitHub check not confirmed').waitFor();
  assert.match(await outcome.innerText(),/2 of 3 paths verified/);
  assert.equal(await link(page,'Checks on GitHub').getAttribute('href'),'https://github.com/Lyra/merchant/pull/17/checks');
  assert.deepEqual(calls,[]);
});

test('a neutral check shows the gap without calling it a pass or asking for a rerun',async t=>{
  const state=fixture();
  const coverage={paths:11,verified:10,planned:2,started:2,completed:2,parallel:true,excluded:1,
    omissions:[{path:'src/example.ts',reason:'withheld',line:15}]};
  const partial={status:'partial',coverage,discussionGate:{total:0,open:0,missingReasons:0}};
  state.runs=[
    checkedRun(state,'all','incomplete','neutral',partial),
    checkedRun(state,'high','interrupted','neutral',{id:'failed',number:14,status:'failed',
      discussionGate:null,message:'A reviewer could not start.'}),
    checkedRun(state,'all','finding','failure',{...partial,id:'issue',number:15,
      findings:[{severity:'medium',path:'src/order.ts',line:9,title:'Update dropped',category:'correctness',confirms:3}]}),
    checkedRun(state,'all','discussions','action_required',{...partial,id:'discussion',number:16,discussionGate:{total:1,open:1,missingReasons:1}})
  ];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/active');
  const result=region(page,'Review outcome');
  assert.match(await result.innerText(),/Partial review · Not blocking/);
  await page.getByText('0 saved',{exact:true}).waitFor();
  assert.equal(await role(page,'Run again').evaluate(b=>b.classList.contains('primary')),false);
  assert.match(await result.innerText(),/verify 1 file.*neutral.*No rerun is required/);
  assert.doesNotMatch(await result.innerText(),/passed|needs action|merge check failed/i);
  await result.getByRole('button',{name:/10 of 11 paths verified.*View gaps/}).press('Enter');
  await page.getByRole('list',{name:'Paths without verified coverage'}).getByText('src/example.ts:15').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/failed');
  assert.match(await result.innerText(),/Review failed · Not blocking/);
  await page.getByText('A reviewer could not start.').waitFor();
  await navigate(page,'reviews/issue');
  assert.match(await result.innerText(),/A confirmed finding blocked/);
  assert.doesNotMatch(await result.innerText(),/Not blocking/);
  assert.match(await result.getByRole('button').first().innerText(),/1 saved finding/);
  await navigate(page,'reviews/discussion');
  assert.match(await result.innerText(),/Merge check needs action/);
  assert.match(await result.innerText(),/resolve open threads/);
  await navigate(page,'reviews?focus=neutral');
  assert.equal(await page.getByLabel('Outcome',{exact:true}).inputValue(),'neutral');
  const rows=page.locator('tbody tr');
  assert.equal(await rows.count(),2);
  for (const text of await rows.allTextContents()) assert.match(text,/Not blocking/);
  assert.deepEqual(calls,[]);
});

test('the saved finding rule opens just the blockers and their fix plan even with a pending thread',async t=>{
  const state=fixture();
  state.projects[0].gate='all-strict';
  const findings=['low','critical','medium','high'].map((severity,i)=>({
    severity,path:'src/file-'+i+'.js',line:23,title:'Issue '+i,category:'correctness',confirms:3}));
  state.runs=[checkedRun(state,'high','finding','failure',{findings,
    message:'Review complete. Report published on GitHub.',checkComparison:{
      all:'failure',high:'failure','all-strict':'failure','high-strict':'failure'}})];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/active');
  const summary=region(page,'Review outcome');
  assert.match(await summary.innerText(),/Confirmed high or critical findings/);
  assert.match(await summary.innerText(),/A confirmed finding blocked this check.*Discussions also/);
  await summary.getByText('Compare merge rules').click();
  const cells=summary.getByRole('cell');
  assert.deepEqual(await cells.allTextContents(),['Fail','Fail','FailUsed here','Fail']);
  const level=page.getByLabel('Finding severity');
  await level.selectOption('low');
  await page.getByLabel('Search findings').fill('Issue 0');
  const jump=role(summary,'Show 2 blocking findings');
  await jump.press('Enter');
  assert.equal(await level.evaluate(n=>n===document.activeElement),true);
  assert.equal(await level.inputValue(),'blocking');
  assert.equal(await page.getByLabel('Search findings').inputValue(),'');
  const visible=page.locator('#saved-findings>li:visible');
  assert.deepEqual(await visible.locator('strong').allTextContents(),['Issue 1','Issue 3']);
  await role(page,'Plan fixes').click();
  const plan=page.getByRole('group',{name:'Findings in this plan'});
  assert.equal(await plan.getByRole('checkbox').count(),2);
  assert.doesNotMatch(await plan.innerText(),/Issue [02]/);
  await page.keyboard.press('Escape');
  await role(page,'Clear finding filters').click();
  assert.equal(await visible.count(),4);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('the saved strict decision distinguishes same-line reports, matches and advisory severities',async t=>{
  const state=fixture();
  state.projects[0].gate='off';
  const extra={unresolved:5,unresolvedHigh:2,unconfirmed:[
    {path:'src/'+('long-').repeat(25)+'item.js',line:20,severity:'medium',confirms:0,evidence:{required:3,different:1,kind:'policy'}},
    {path:'src/b.js',line:12,severity:'high',confirms:2,evidence:{required:3,kind:'correctness'}},
    {path:'src/retry.js',line:6,severity:'low',confirms:0,evidence:{required:3,kind:'reliability'}},
    {path:'src/order.js',line:17,severity:'low',confirms:0,evidence:{required:3,kind:'performance'}},
    {path:'src/a.js',line:19,severity:'critical',confirms:1,evidence:{required:3,different:2,opposite:1,kind:'unexpected-value'}}]};
  state.runs=[checkedRun(state,'high-strict','strict','action_required',extra)];
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/active');
  const summary=region(page,'Review outcome');
  await summary.getByText(/Strict mode blocked this check on 2 unconfirmed concerns/).waitFor();
  assert.match(await summary.getByRole('button').first().innerText(),/5 unconfirmed concerns/);
  const list=page.getByRole('list',{name:'Unconfirmed locations'});
  const rows=list.getByRole('listitem');
  assert.match(await rows.first().innerText(),/src\/a.js:19/);
  await list.getByText('1 of 3 required confirmations').waitFor();
  assert.match(await rows.first().innerText(),/1 other review described the opposite result.*2 other reviews/);
  assert.doesNotMatch(await list.innerText(),/unexpected-value/);
  for (const label of ['Written rule','Code behavior','Performance','Reliability']) {
    assert.ok((await list.innerText()).includes(label));
  }
  await rows.nth(1).getByText('Blocking',{exact:true}).waitFor();
  await rows.last().getByText('Advisory',{exact:true}).waitFor();
  assert.equal(await rows.first().getByRole('link').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+'a'.repeat(40)+'/src/a.js#L19');
  await page.evaluate(axe.source);
  for (const width of [320,690,1360]) {
    await page.setViewportSize({width,height:800});
    assert.deepEqual(await auditLayout(page),[]);
  }
  assert.equal(await role(page,'Rate finding').count(),0);
  assert.deepEqual(calls,[]);
});

test('advisory concerns stay closed for discussion checks, missing access and archived decisions',async t=>{
  const state=fixture();
  state.projects[0].gate='all-strict';
  const extra={unresolved:10,unconfirmed:[{path:'a.js',line:19,severity:'high',confirms:1,evidence:{required:2}}]};
  const job=checkedRun(state,'all','discussions','action_required',extra);
  state.runs=[job,{...job,id:'access',number:14,discussionGate:{unavailable:true},
    checkDecision:{mode:'all',reason:'discussion_access'}},
    {...job,id:'archive',number:15,pullState:'merged',checkDecision:{mode:'all-strict',reason:'strict'}},
    {...job,id:'bad',number:16,checkDecision:{mode:'all',reason:'passed'}},
    {...job,id:'old',number:17,checkDecision:null},
    {...job,id:'passed',number:18,gateConclusion:'success',checkDecision:{mode:'all',reason:'passed'},
      discussionGate:{total:1,open:0,missingReasons:0}}];
  const {page,calls}=await session(t,{state});
  const summary=region(page,'Review outcome');
  const list=page.getByRole('list',{name:'Unconfirmed locations'});
  for(const id of ['active','access','archive','bad','old','passed']) {
    await navigate(page,'reviews/'+id);
    await summary.waitFor();
    const text=await summary.innerText();
    if (id==='bad' || id==='old') {
      assert.doesNotMatch(text,/Finding rule|Strict mode/);
      continue;
    }
    assert.equal(await list.isVisible(),false);
    if (id==='archive') {
      assert.match(text,/Archived report/);
      assert.equal(await summary.locator('.check-cause').count(),0);
      continue;
    }
    assert.match(text,/Any confirmed finding/);
    if (id==='passed') assert.match(text,/advisory for this check/);
    else {
      assert.match(text,/Unconfirmed concerns didn’t block/);
      assert.match(text,id==='access'?/Check GitHub access/:/Resolve the open Argus threads/);
      assert.match(await summary.getByRole('button').first().innerText(),/Discussion requirements/);
    }
    await role(summary,'10 unconfirmed concerns').click();
    await list.waitFor();
  }
  assert.deepEqual(calls,[]);
});

test('stage times sum repeated rounds and keep the keyboard selection through finalization',async t=>{
  const state=fixture(), now=Date.now(), iso=ms=>new Date(now+ms).toISOString();
  const run=running(state.projects[0],{createdAt:iso(-106000),startedAt:iso(-91000),providerTurns:22,
    coverage:{parallel:true,batch:2,started:4,planned:4,verified:1,paths:2}});
  const times=[
    {stage:'access',ms:150,visits:1},{stage:'fetch',ms:2850,visits:1},{stage:'map',ms:35000,visits:1},
    {stage:'review',ms:14000,visits:2},{stage:'synthesis',ms:8000,visits:1}
  ];
  Object.assign(run.live,{stageTimes:times,since:iso(-31000),
    groups:[{label:'Reader',expected:8,started:8,active:2,workers:6,responses:6,done:false}]});
  state.runs=[run];
  let version=1;
  const {page,calls}=await session(t,{state,respondState:headers=>{
    const tag='"timing'+version+'"';
    return headers['if-none-match']===tag?{status:304,headers:{ETag:tag}}:{json:state,headers:{ETag:tag}};
  }});
  await page.clock.setFixedTime(new Date(now));
  const timesButton=role(page,'Stage times');
  assert.equal(await timesButton.count(),0);
  await navigate(page,'reviews/active');
  const table=page.locator('.stage-chart'), review=table.locator('[data-stage="review"]');
  assert.equal(await timesButton.getAttribute('aria-expanded'),'false');
  await timesButton.press('Enter');
  await review.getByText('45s',{exact:true}).waitFor();
  await table.locator('[data-stage=fetch]').getByText('GitHub and Git combined').waitFor();
  assert.match(await progress(page).innerText(),/This round 31s/);
  assert.match(await progress(page).innerText(),/Waited 15s/);
  assert.match(await timesButton.innerText(),/Longest so far · Reviewing changes · 45s/);
  assert.match(await review.innerText(),/2 rounds/);
  assert.equal(await review.locator('rect').getAttribute('width'),String(Math.round(45000/91)));
  await review.getByText('Now').waitFor();
  assert.equal(await table.locator('.longest').count(),1);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const width of [860,560,345,320]) {
    await page.setViewportSize({width,height:790});
    assert.equal(await table.evaluate(el=>el.scrollWidth>el.clientWidth+1),false);
  }
  await page.clock.setFixedTime(new Date(now+21000));
  await review.getByText('1m 6s',{exact:true}).waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  times[3].ms=66000;
  times.push({stage:'finalize',ms:0,visits:1});
  Object.assign(run.live,{stage:'finalize',since:iso(21000)});
  run.providerTurns=36;
  version++;
  await progress(page).locator('.live-stage').filter({hasText:'Finalizing the check'}).waitFor();
  await table.locator('[data-stage="finalize"]').getByText('Now').waitFor();
  assert.equal(await metric(progress(page),'Provider turns').innerText(),'36');
  assert.doesNotMatch(await progress(page).innerText(),/Worker replies|Active workers|Assignments returned|Reader/);
  assert.equal(await timesButton.evaluate(el=>document.activeElement===el),true);
  times[5].ms=2000;
  Object.assign(run,{status:'completed',finishedAt:iso(23000),stageTimes:times,live:null});
  version++;
  await heading(page,'No findings recorded').waitFor();
  await table.locator('[data-stage="finalize"]').getByText('2s',{exact:true}).waitFor();
  assert.equal(await table.locator('[data-stage="fetch"] strong').innerText(),'2.85s');
  assert.match(await timesButton.innerText(),/Longest stage · Reviewing changes · 1m 6s/);
  assert.equal(await table.locator('.stage-now').count(),0);
  assert.equal(await timesButton.evaluate(el=>document.activeElement===el),true);
  await timesButton.press('Space');
  assert.equal(await timesButton.getAttribute('aria-expanded'),'false');
  assert.equal(await table.isVisible(),false);
  assert.deepEqual(calls,[]);
});

test('stage times require a complete, consistent record with known stage names',async t=>{
  const state=fixture(), now=Date.now();
  const base={startedAt:new Date(now-80000).toISOString(),finishedAt:new Date(now-20000).toISOString()};
  const row={stage:'access',ms:60000,visits:1};
  state.runs=[undefined,[],[row,row],[{...row,ms:59999}],[{...row,stage:'raw value'}],
    [{...row,visits:-1}],[{...row,ms:0},{...row,stage:'<script>'}],[row]]
    .map((stageTimes,i)=>running(state.projects[0],{...base,id:'saved-'+i,number:i+1,stageTimes,status:'failed',live:null}));
  const {page}=await session(t,{state});
  for (const [i,run] of state.runs.entries()){
    await navigate(page,'reviews/'+run.id);
    await heading(page,run.repo+' #'+run.number).waitFor();
    assert.equal(await role(page,'Stage times').count(),i===state.runs.length-1?1:0);
  }
  await role(page,'Stage times').click();
  await page.locator('.stage-chart').getByText('1m 0s').waitFor();
});

function timingExample(project) {
  const now=Date.now();
  const stamp=seconds=>new Date(now+seconds*1000).toISOString();
  const record=(id,number,start,review,extra={})=>({
    repo:project.repo,projectId:project.id,id,number,reason:'manual',status:'completed',depth:'standard',team:8,
    head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',models:[],findings:[],posted:0,
    coverage:{paths:2,verified:2,started:1,planned:1,completed:1},workers:8,inputTokens:11000,outputTokens:300,
    createdAt:stamp(start-4),startedAt:stamp(start),finishedAt:stamp(start+review+2),
    stageTimes:[{stage:'access',ms:1000,visits:1},{stage:'review',ms:review*1000,visits:1},{stage:'finalize',ms:1000,visits:1}],
    ...extra
  });
  return {record,stamp,now};
}

test('stage times prefer the latest comparable PR and link directly to the saved breakdown',async t=>{
  const state=fixture(),{record,stamp}=timingExample(state.projects[0]);
  const run=record('current',4,-125,85,{createdAt:stamp(-138)});
  const prior=record('previous',4,-350,35,{head:'c'.repeat(40),coverage:{...run.coverage,paths:1,verified:1}});
  state.runs=[run,record('newer',4,-24,12),record('overlap',4,-150,90),record('older',4,-600,13),
    record('incomplete',4,-230,35,{status:'partial'}),record('other',3,-195,25),prior,
    record('other-project',4,-210,40,{repo:'Atlas/client',projectId:'p2'})];
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/current');
  await role(page,'Stage times').click();
  const comparison=page.getByRole('group',{name:'Timing comparison'});
  assert.match(await comparison.innerText(),/1 file then, 2 files now/);
  assert.match(await comparison.innerText(),/Active time · 1m 27s/);
  assert.match(await comparison.innerText(),/Prior 37s · 50s longer.*Reviewing changes \(\+50s\)/);
  assert.match(await comparison.innerText(),/Queue wait · 13s\s*Prior 4s/);
  const priorLink=link(comparison,'Previous matching review of this PR');
  assert.equal(await priorLink.getAttribute('href'),'#/reviews/previous?timing=stages');
  await page.evaluate(axe.source);
  for (const width of [1360,870,710,560,345,320]) {
    await page.setViewportSize({width,height:770});
    assert.equal(await page.locator('.stage-times').evaluate(el=>[el,...el.querySelectorAll('div,dd,dt')].some(x=>x.scrollWidth>x.clientWidth+1)),false,String(width));
  }
  assert.deepEqual(await auditLayout(page),[]);
  await priorLink.press('Enter');
  await page.locator('.stage-toggle[aria-expanded=true]:focus').waitFor();
  await page.locator('.stage-summary').getByText(/Reviewing changes · 35s/).waitFor();
  await role(page,'Stage times').press('Space');
  assert.equal(await comparison.isVisible(),false);
  assert.deepEqual(calls,[]);
});

test('stage times use one earlier observation per similar PR and never count absent stages as zero',async t=>{
  const state=fixture(),{record}=timingExample(state.projects[0]);
  const run=record('current',22,-170,35);
  const second=record('second',41,-350,15);
  second.stageTimes[2].stage='publish';
  const invalid=[
    {baseRef:'other'},{base:'short'},{status:'failed'},{panel:true},{models:['heimdallm/example/demo']},
    {team:16},{depth:'survey'},{discussionContext:true},{mergedDiscussions:true},{earlierCode:true},{restricted:true},
    {stageTimes:[]},{coverage:{...run.coverage,parallel:true}},{coverage:{...run.coverage,paths:1,verified:1}},
    {coverage:{...run.coverage,verified:0}},{coverage:{...run.coverage,stop:'incomplete'}}
  ];
  state.runs=[run,record('first',30,-240,8),record('retry',30,-340,70),second,
    ...invalid.map((extra,i)=>record('invalid'+i,50+i,-400-i,65,extra))];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/current?timing=stages');
  const comparison=page.getByRole('group',{name:'Timing comparison'});
  await comparison.getByText('2 similar PRs').waitFor();
  assert.match(await comparison.innerText(),/Median 13.5s · 23.5s longer/);
  await page.locator('[data-stage="review"] .stage-then').getByText('Median 11.5s',{exact:true}).waitFor();
  await page.locator('[data-stage="finalize"] .stage-then').getByText('Median 1s · 1/2',{exact:true}).waitFor();
  await navigate(page,'reviews/invalid0?timing=stages');
  await page.locator('.stage-toggle[aria-expanded=true]').waitFor();
  assert.equal(await comparison.count(),0);
  assert.deepEqual(calls,[]);
});

test('stage times use the live clock without calling an unfinished review faster',async t=>{
  const state=fixture(),p=state.projects[0],{record,stamp,now}=timingExample(p);
  const run=running(p,{...record('active',48,-10,8),finishedAt:null,status:'running'});
  Object.assign(run.live,{stage:'review',since:stamp(-8),stageTimes:[
    {stage:'access',ms:1000,visits:1},{stage:'map',ms:1000,visits:1},{stage:'review',ms:0,visits:1}
  ]});
  delete run.stageTimes;
  state.runs=[run,record('past',47,-120,35)];
  const {page,calls}=await session(t,{state});
  await page.clock.setFixedTime(new Date(now));
  await navigate(page,'reviews/active?timing=stages');
  const comparison=page.getByRole('group',{name:'Timing comparison'});
  await comparison.getByText('Active so far · 10s').waitFor();
  await link(comparison,'Similar PR #47').waitFor();
  await page.locator('[data-stage="map"]').getByText('No prior time').waitFor();
  assert.doesNotMatch(await comparison.innerText(),/shorter|faster|increase/);
  await page.clock.setFixedTime(new Date(now+40000));
  await comparison.getByText(/Prior 37s · 13s longer.*Reviewing changes \(\+13s\)/).waitFor();
  assert.deepEqual(calls,[]);
});
});

test('PR status and title refreshes keep live replies connected to the activity feed',async t=>{
  const state=fixture();
  Object.assign(state.system,{activityFeed:true,pullStatus:true});
  const row={number:13,base:'b'.repeat(40),head:'a'.repeat(40),baseRef:'main'};
  const run=running(state.projects[0],{...row,coverage:{parallel:true,paths:1,verified:0,batch:1,started:1,planned:1}});
  run.live.groups=[{label:'First',expected:8,started:8,active:8,workers:0,responses:0}];
  state.runs=[run];
  const next=structuredClone(run.live);
  const {page,calls}=await session(t,{state,respond:({target})=>{
    if (target==='/api/projects/p1/pull-status') return {json:{pulls:[{...row,state:'open',title:'Update pricing'}]}};
    assert.equal(target,'/api/activity');
    return {json:{runs:{active:next}}};
  }});
  await page.locator('.triage-title').getByText('Update pricing').waitFor();
  const live=activity(page);
  await live.locator('.live-link').getByText('Update pricing').waitFor();
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'0 of 8');
  Object.assign(next.groups[0],{workers:5,active:3,responses:5});
  await live.getByText('5 of 8',{exact:true}).first().waitFor({timeout:4500});
  assert.equal(await replies(live).getAttribute('aria-valuetext'),'5 of 8');
  await live.locator('.live-link').click();
  await progress(page).waitFor();
  Object.assign(next.groups[0],{workers:7,active:1,responses:7});
  await progress(page).getByText('7 of 8',{exact:true}).first().waitFor({timeout:4500});
  assert.equal(await replies(progress(page)).getAttribute('aria-valuetext'),'7 of 8');
  assert.ok(calls.filter(c=>c.target==='/api/activity').length>=2);
  assert.equal(calls.filter(c=>c.target.endsWith('/pull-status')).length,1);
});
