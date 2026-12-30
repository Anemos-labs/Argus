const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture, project, session, navigate, role, link, heading, auditLayout} = require('./browser.cjs');

const endpoint = '/api/operations';
const selectProject = page => page.getByLabel('Performance project');
const refresh = page => role(page,'Refresh performance');
const summary = page => page.getByRole('region',{name:'Review outcomes'});
const metrics = page => summary(page).locator('.metric strong');
const region = (page,name) => page.getByRole('region',{name,exact:true});
const timing = (samples,medianMs = null,p95Ms = null) => ({samples,medianMs,p95Ms});
const noUsage = {started:0,usageSamples:0,inputTokens:null,outputTokens:null,costSamples:0,costUsd:null};

function card(attempts) {
  const times = attempts ? timing(attempts,60000,72000) : timing(0);
  return {
    attempts,completed:attempts,partial:0,failed:0,canceled:0,skipped:0,unavailable:0,
    repeatAttempts:0,revisionSamples:attempts,completion:times,execution:times,
    queue:attempts ? timing(attempts,0,0) : timing(0),
    checks:{reported:0,success:0,failure:0,actionRequired:0,neutral:0,canceled:0},
    providers:{astra:{...noUsage,started:attempts},heimdallm:noUsage}
  };
}
function report() {
  const all = {
    ...card(20),completed:12,partial:3,failed:1,canceled:1,skipped:2,unavailable:1,
    repeatAttempts:3,revisionSamples:17,queue:timing(18,350,1400),
    execution:timing(11,60250,180000),completion:timing(12,61250,182000),
    checks:{reported:9,success:3,failure:2,actionRequired:2,neutral:1,canceled:1},
    providers:{
      astra:{started:10,usageSamples:8,inputTokens:12934,outputTokens:5200,costSamples:7,costUsd:0},
      heimdallm:{started:8,usageSamples:6,inputTokens:8292,outputTokens:2384,costSamples:5,costUsd:0.078352}
    }
  };
  const lyra = {...all,attempts:13,completed:5,revisionSamples:10,queue:timing(11,520,1400),
    execution:timing(4,134000,180000),completion:timing(5,135000,182000),
    providers:{...all.providers,astra:{started:3,usageSamples:1,inputTokens:2934,outputTokens:1200,costSamples:1,costUsd:0}}};
  const atlas = {...card(7),providers:{...card(7).providers,
    astra:{started:7,usageSamples:7,inputTokens:10000,outputTokens:4000,costSamples:6,costUsd:0}}};
  return {sampleAt:'2026-12-03T20:11:10Z',all,organizations:{Lyra:lyra,Atlas:atlas},
    projects:{p1:lyra,p2:atlas,p3:card(0)}};
}
function workspace() {
  const state = fixture();
  state.projects.push(project('Lyra/'+'x'.repeat(94),'p3'));
  return state;
}

test('performance separates attempt outcomes, reported checks and partial provider totals for each scope',async t => {
  const data = report();
  let reply = {json:data};
  const {page,calls} = await session(t,{state:workspace(),respond:() => reply});
  assert.deepEqual(calls,[]);
  await link(page,'Performance').click();
  await heading(page,'Review timing').waitFor();
  assert.deepEqual(await metrics(page).allTextContents(),['20','60%','1m 1s','3']);
  assert.match(await summary(page).innerText(),/17 with revision data/);
  assert.deepEqual(await summary(page).locator('.ops-counts dd').allTextContents(),['12','3','1','1','2','1']);
  assert.deepEqual(await page.locator('.ops-interval strong').allTextContents(),
    ['350 ms','1.4 s','1m 0s','3m 0s','1m 1s','3m 2s']);
  assert.deepEqual(await page.locator('.ops-interval small').allTextContents(),['18 samples','11 samples','12 samples']);
  assert.deepEqual(await page.locator('.ops-checks dd').allTextContents(),['3','2','2','1','1']);
  assert.match(await page.locator('.ops-breakdown').innerText(),/9 of 20 attempts/);
  assert.deepEqual(await region(page,'Astra').locator('dd').allTextContents(),['12,934','5,200','$0.00']);
  assert.match(await region(page,'Astra').innerText(),/Token samples 8 of 10 · Cost samples 7 of 10/);
  assert.deepEqual(await region(page,'Heimdallm').locator('dd').allTextContents(),['8,292','2,384','$0.078352']);
  const list = page.getByRole('table',{name:'Project comparison'});
  await page.getByLabel('Sort projects by').selectOption('median');
  assert.deepEqual(await list.locator('tbody tr').first().locator('td').allTextContents(),['13','5','1','5','2m 15s','3m 2s']);
  await role(list,'Open performance for Lyra/merchant').press('Enter');
  assert.equal(await selectProject(page).inputValue(),'p1');
  assert.equal(await selectProject(page).evaluate(el => document.activeElement === el),true);
  assert.equal(await list.count(),0);
  await selectProject(page).selectOption('p3');
  await heading(page,'No finished PR attempts').waitFor();
  assert.equal(await summary(page).count(),0);
  await selectProject(page).selectOption('p2');
  assert.deepEqual(await metrics(page).allTextContents(),['7','100%','1m 0s','0']);
  assert.deepEqual(await region(page,'Heimdallm').locator('dd').allTextContents(),['—','—','—']);
  assert.equal(await page.locator('.ops-interval strong').first().innerText(),'0 ms');
  assert.equal(calls.length,1);
  await page.getByLabel('Organization').selectOption('Lyra');
  await heading(page,'Review timing').waitFor();
  assert.equal(await selectProject(page).inputValue(),'');
  assert.equal(await selectProject(page).locator('option[value=p2]').count(),0);
  assert.doesNotMatch(await list.innerText(),/Atlas/);
  assert.equal(await metrics(page).first().innerText(),'13');
  reply = {status:503,json:{error:'Synthetic service details'}};
  await refresh(page).click();
  await page.getByText(/Showing earlier measurements/).waitFor();
  assert.doesNotMatch(await page.locator('main').innerText(),/Synthetic service details/);
  assert.equal(await metrics(page).first().innerText(),'13');
  reply = {json:{...data,organizations:{Atlas:card(7)}}};
  await refresh(page).press('Enter');
  await heading(page,'Scope unavailable').waitFor();
  assert.equal(await summary(page).count(),0);
  await selectProject(page).selectOption('p1');
  assert.equal(await metrics(page).first().innerText(),'13');
  const canceled = {...card(0),attempts:1,canceled:1};
  reply = {json:{sampleAt:null,projects:{p1:canceled},organizations:{Lyra:canceled},all:canceled}};
  await refresh(page).click();
  await page.getByText('No finish time recorded').waitFor();
  assert.deepEqual(await metrics(page).allTextContents(),['1','0%','—','—']);
  assert.deepEqual(await page.locator('.ops-interval strong').allTextContents(),Array(6).fill('—'));
  assert.deepEqual(calls.map(c => [c.target,c.method]),Array(5).fill([endpoint,'GET']));
});

test('performance navigation works on short desktop and mobile screens with responsive measurements',async t => {
  const data = report(),state = workspace();
  for (let i = 4;i<=8;i++) {
    state.projects.push(project('Atlas/shop-'+i,'p'+i));
    data.projects['p'+i] = card(0);
  }
  const {page,calls} = await session(t,{state,respond:() => ({json:data})});
  await page.setViewportSize({width:1280,height:400});
  await link(page,'Performance').press('Enter');
  await heading(page,'Performance').waitFor();
  await heading(page,'Provider usage').waitFor();
  await page.evaluate(axe.source);
  for (const width of [320,390,570,740,850,1020,1200,1360]) {
    await page.setViewportSize({width,height:570});
    assert.deepEqual(await auditLayout(page),[], 'performance accessibility at ' + width);
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll(
      '.ops-controls,.ops-body,.ops-provider,.ops-metrics,.ops-breakdown,.ops-interval,.ops-counts,.ops-checks,.ops-table')]
      .filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)),[], 'overflow at '+width);
  }
  await page.setViewportSize({width:320,height:390});
  await navigate(page,'reviews');
  await role(page,'Open navigation').click();
  const drawer = page.getByRole('dialog');
  await link(drawer,'Performance').click();
  await heading(page,'Provider usage').waitFor();
  assert.equal(await drawer.count(),0);
  await page.getByLabel('Sort projects by').selectOption('failed');
  await role(page,'Next').press('Enter');
  await page.getByText('6–8 of 8 projects').waitFor();
  assert.equal(await role(page,'Previous').evaluate(el => document.activeElement === el),true);
  assert.equal(await page.locator('.ops-table tbody tr').count(),3);
  assert.deepEqual(await auditLayout(page),[]);
  await role(page,'Previous').press('Enter');
  assert.equal(await role(page,'Next').evaluate(el => document.activeElement === el),true);
  await selectProject(page).selectOption('p3');
  await heading(page,'No finished PR attempts').waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.length,2);
});

function deferred() {
  let release;
  const wait = new Promise(resolve => {release = resolve;});
  return {wait,release};
}
async function finish(page,hold) {
  const received = page.waitForResponse(r => r.url().endsWith(endpoint));
  hold.release({json:report()});
  await (await received).finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
}

test('performance joins unchanged reads, drops obsolete results and never fetches sample measurements',async t => {
  const pending = deferred(), formerOrg = deferred(), obsolete = deferred(), closing = deferred();
  const newer = report();
  newer.projects.p1 = card(8);
  const atlas = report();
  atlas.organizations.Atlas = atlas.projects.p2 = card(6);
  const responses = [{json:report()},pending.wait,{json:newer},formerOrg.wait,{json:atlas},obsolete.wait,closing.wait];
  let tag = '"1"';
  const state = workspace();
  const {page,calls} = await session(t,{state,respond:() => responses.shift(),respondState:headers =>
    headers['if-none-match'] === tag ? {status:304} : {json:state,headers:{ETag:tag}}});
  const updateState = async (unchanged = false) => {
    // Playwright's WebKit transport rejects route.fulfill with any 3xx
    // status. Give the browser the same bodyless 304 for this one GET.
    if (unchanged && process.env.ARGUS_UI_BROWSER === 'webkit') await page.evaluate(tag => {
      const original = window.fetch;
      window.fetch = (url, init) => {
        if (url !== '/api/state') return original(url,init);
        window.fetch = original;
        if (init.headers['If-None-Match'] !== tag) throw new Error('Expected state validator');
        return Promise.resolve(new Response(null,{status:304}));
      };
    },tag);
    const old = await selectProject(page).elementHandle();
    await role(page,'Refresh state').click();
    await page.waitForFunction(el => !el.isConnected,old);
  };
  await navigate(page,'operations');
  await heading(page,'Provider usage').waitFor();
  await updateState(true);
  assert.equal(calls.length,1);
  tag = '"2"';
  await updateState();
  await page.getByText('Updating performance…').waitFor();
  assert.equal(await metrics(page).first().innerText(),'20');
  await selectProject(page).selectOption('p1');
  await updateState(true);
  assert.equal(await metrics(page).first().innerText(),'13');
  assert.equal(calls.length,2);
  tag = '"3"';
  await updateState();
  await summary(page).getByText('8',{exact:true}).first().waitFor();
  await finish(page,pending);
  assert.equal(await metrics(page).first().innerText(),'8');
  await refresh(page).click();
  await page.getByText('Updating performance…').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas');
  await heading(page,'Review timing').waitFor();
  await finish(page,formerOrg);
  assert.equal(await metrics(page).first().innerText(),'6');
  assert.equal(await selectProject(page).inputValue(),'');
  assert.doesNotMatch(await page.locator('main').innerText(),/Lyra/);
  await refresh(page).click();
  await page.getByText('Updating performance…').waitFor();
  await navigate(page,'reviews');
  await finish(page,obsolete);
  assert.equal(await summary(page).count(),0);
  await navigate(page,'operations');
  await page.getByText('Loading performance…').waitFor();
  await role(page,'Sign out').click();
  await heading(page,'Sign in to Argus').waitFor();
  await finish(page,closing);
  assert.equal(await summary(page).count(),0);
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Review overview').waitFor();
  await role(page,'Explore sample data').click();
  await navigate(page,'operations');
  await page.getByText('Sample measurements',{exact:true}).waitFor();
  await heading(page,'Review timing').waitFor();
  assert.equal(await refresh(page).count(),0);
  assert.doesNotMatch(await page.locator('main').innerText(),/Heimdallm|Astra|\$|Lyra\/merchant/);
  const all = Number(await metrics(page).first().innerText());
  await page.getByLabel('Organization').selectOption('Atlas-Studio');
  await heading(page,'GitHub checks').waitFor();
  const selected = Number(await metrics(page).first().innerText());
  assert.ok(selected > 0 && selected < all);
  assert.equal(await selectProject(page).locator('option').count(),2);
  assert.match(await page.locator('main').innerText(),/no provider measurements/);
  assert.equal(calls.length,7);
  await page.setViewportSize({width:320,height:500});
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length),0);
});

function attempt(number,id,minutes,extra={}) {
  const time=delta=>new Date(Date.now()-(minutes*60+delta)*1000).toISOString();
  return {number,id,repo:'Lyra/merchant',projectId:'p1',reason:'manual',team:8,depth:'standard',
    createdAt:time(40),startedAt:time(30),finishedAt:time(0),status:'completed',
    head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',models:['heimdallm/example/demo'],
    coverage:{parallel:true,paths:1,verified:1,planned:1,started:1,completed:1,binary:0,excluded:0},
    inputTokens:900,outputTokens:100,reasoningTokens:50,providerTurns:10,costUsd:0.0000065,findings:[],
    ...extra};
}
const usageRegion=page=>region(page,'PR usage');
const usageDialog=page=>page.getByRole('dialog',{name:'PR usage',exact:true});
const usageRow=(page,ref)=>role(usageRegion(page),'Compare attempts for '+ref);

test('PR usage compares exact revisions within a single project and opens the right report',async t=>{
  const state=workspace();
  state.runs=[
    attempt(31,'new',1,{base:'c'.repeat(40),status:'failed',providerTurns:0,costUsd:0}),
    attempt(31,'rerun',2,{head:'A'.repeat(40)}),attempt(31,'first',3),
    attempt(31,'unknown',4,{base:'',startedAt:null,status:'skipped',inputTokens:0,outputTokens:0,costUsd:0,providerTurns:0}),
    attempt(31,'other',5,{repo:'Atlas/client',projectId:'p2',costUsd:0.25}),
    attempt(31,'wrong-repo',6,{repo:'Atlas/client',costUsd:14}),
    attempt(31,'active',7,{status:'running',finishedAt:null}),attempt(0,'index',8),
    attempt(32,'develop',10,{baseRef:'develop'}),attempt(32,'main',11),
    attempt(33,'subscription',12,{models:[],costUsd:4}),attempt(34,'zero',14,{costUsd:0})
  ];
  const {page,calls}=await session(t,{state,respond:()=>({json:report()})});
  await navigate(page,'operations');
  const row=usageRow(page,'Lyra/merchant #31');
  await row.waitFor();
  assert.match(await row.innerText(),/4 attempts · 1 rerun/);
  assert.deepEqual(await row.locator('.pr-stat strong').allTextContents(),['1m 30s','20','3,000','$0.000013']);
  assert.equal(await row.locator('.pr-stat small').count(),4);
  const filter=page.getByLabel('Filter PR usage');
  await filter.selectOption('repeat');
  assert.equal(await page.locator('.pr-usage-row').count(),1);
  await filter.selectOption('multiple');
  assert.equal(await page.locator('.pr-usage-row').count(),2);
  assert.doesNotMatch(await usageRow(page,'Lyra/merchant #32').innerText(),/rerun/);
  await filter.selectOption('all');
  await page.getByLabel('Sort PR usage').selectOption('cost');
  assert.equal(await page.locator('.pr-usage-id strong').first().innerText(),'Atlas/client #31');
  assert.equal(await usageRow(page,'Lyra/merchant #33').locator('.pr-stat strong').last().innerText(),'—');
  assert.equal(await usageRow(page,'Lyra/merchant #34').locator('.pr-stat strong').last().innerText(),'$0.00');
  await selectProject(page).selectOption('p2');
  assert.equal(await row.count(),0);
  await page.getByLabel('Organization').selectOption('Lyra');
  await row.waitFor();
  assert.equal(await usageRow(page,'Atlas/client #31').count(),0);
  await row.click();
  const dialog=usageDialog(page);
  await dialog.getByText(/4 attempts · 2 known revisions · 1 rerun · 1 unknown/).waitFor();
  assert.equal(await dialog.locator('.pr-attempts li').count(),4);
  await dialog.locator('.pr-usage-summary').getByText('2 of 4 reported').first().waitFor();
  const repeat=dialog.locator('li').filter({hasText:'Rerun'});
  assert.equal(await repeat.count(),1);
  assert.equal(await link(repeat,'Open report').getAttribute('href'),'#/reviews/rerun');
  await link(repeat,'Open report').click();
  await dialog.waitFor({state:'hidden'});
  await role(page,'PR usage · 4 attempts').click();
  await dialog.getByText('This report').waitFor();
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  assert.equal(calls.filter(c=>c.method!=='GET').length,0);
});

test('PR usage ranks measured values and keeps small screens and keyboard paging usable',async t=>{
  const state=workspace();
  state.runs=Array.from({length:12},(_,i)=>attempt(i+1,'usage-'+i,i+1,{
    repo:state.projects[2].repo,projectId:'p3',baseRef:'release'+'q'.repeat(220),
    inputTokens:10+i,costUsd:i===11?0.0000001:0.001*(i+1),providerTurns:12-i
  }));
  const {page}=await session(t,{state,respond:()=>({json:report()})});
  await page.evaluate(axe.source);
  await navigate(page,'operations');
  const usage=usageRegion(page);
  await usage.waitFor();
  const name=page.locator('.pr-usage-id strong').first();
  const sort=page.getByLabel('Sort PR usage');
  await sort.selectOption('turns');
  assert.match(await name.innerText(),/ #1$/);
  await sort.selectOption('tokens');
  assert.match(await name.innerText(),/ #12$/);
  assert.match(await usage.innerText(),/<\$0\.000001/);
  await role(usage,'Next page').focus();
  await page.keyboard.press('Enter');
  assert.match(await page.locator(':focus .pr-usage-id strong').innerText(),/ #6$/);
  await role(usage,'Previous page').click();
  for(const width of [1360,770,420,320]) {
    await page.setViewportSize({width,height:730});
    assert.deepEqual(await auditLayout(page),[],String(width));
    const row=page.locator('.pr-usage-row').first();
    await row.click();
    await usageDialog(page).waitFor();
    assert.deepEqual(await auditLayout(page),[],String(width));
    await page.keyboard.press('Escape');
    await usageDialog(page).waitFor({state:'hidden'});
  }
  await page.getByLabel('Filter PR usage').selectOption('repeat');
  await usage.getByText('No matching PRs').waitFor();
  await page.getByLabel('Filter PR usage').selectOption('all');
  assert.equal(await page.locator('.pr-usage-row').count(),6);
});

test('review stages rank measured work, open the slowest attempts and restore project scope',async t=>{
  const state=workspace();
  const record=(number,seconds,extra={})=>{
    const end=Date.now()-(400-number)*60000;
    return attempt(number,'stage-'+number,1,{
      createdAt:new Date(end-(seconds+8)*1000).toISOString(),
      startedAt:new Date(end-(seconds+2)*1000).toISOString(),finishedAt:new Date(end).toISOString(),
      stageTimes:[{stage:'access',ms:100,visits:1},
        ...number===1?[{stage:'fetch',ms:1900,visits:1}]:
          [{stage:'github',ms:800,visits:1},{stage:'checkout',ms:1100,visits:1}],
        {stage:'review',ms:seconds*1000,visits:2}],
      ...extra});
  };
  const atlas={repo:'Atlas/client',projectId:'p2'};
  state.runs=[
    ...Array.from({length:20},(_,i)=>record(i+1,i+1)),record(42,41,atlas),
    record(55,441,{projectId:'p2'}),record(0,312),
    record(66,70,{stageTimes:[{stage:'access',ms:3,visits:1}]}),
    record(77,83,{status:'partial'}),record(89,99,{stageTimes:undefined}),
    record(92,92,{status:'running',finishedAt:null})];
  const {page,calls}=await session(t,{state,respond:()=>({json:report()})});
  await navigate(page,'operations');
  const stages=region(page,'Review stages');
  const toggle=role(stages,'Review stages');
  const table=page.getByRole('table',{name:'Completed review stages'});
  await stages.getByText(/Reviewing changes · 11s · 21 reviews/).waitFor();
  assert.equal(await toggle.getAttribute('aria-expanded'),'false');
  await toggle.press('Space');
  await table.waitFor();
  await selectProject(page).selectOption('p1');
  const reviews=role(stages,'Reviews for Reviewing changes');
  await stages.getByText(/Reviewing changes · 10.5s · 20 reviews/).waitFor();
  assert.deepEqual(await table.locator('tr:visible').nth(1).locator('td').allTextContents(),['20','10.5s','19s']);
  for (const [stage,count,median] of [['GitHub and Git combined','1','1.9s'],['GitHub setup','19','800 ms'],['Fetching commits','19','1.1s']]) {
    const row=table.getByRole('row').filter({has:role(page,'Reviews for '+stage)});
    assert.deepEqual(await row.locator('td').allTextContents(),[count,median,median]);
  }
  await stages.getByText(/Older reviews keep one combined time/).waitFor();
  await reviews.press('Enter');
  const list=stages.getByRole('list',{name:'Longest times for Reviewing changes'});
  assert.equal(await list.getByRole('link').count(),5);
  const slowest=list.getByRole('link').first();
  assert.match(await slowest.innerText(),/Lyra\/merchant #20.*20s · 2 rounds/s);
  const href='#/reviews/stage-20?timing=stages';
  assert.equal(await slowest.getAttribute('href'),href);
  await page.evaluate(axe.source);
  for (const width of [1300,925,774,748,550,320]) {
    await page.setViewportSize({width,height:730});
    assert.equal(await stages.evaluate(el=>el.scrollWidth>el.clientWidth+1),false,String(width));
  }
  assert.deepEqual(await auditLayout(page),[]);
  await slowest.click();
  await page.locator('.stage-toggle[aria-expanded=true]:focus').waitFor();
  await page.locator('main').getByRole('link',{name:'Performance',exact:true}).click();
  await list.waitFor();
  assert.equal(await selectProject(page).inputValue(),'p1');
  assert.equal(await slowest.evaluate(el=>el===document.activeElement),true);
  await reviews.click();
  assert.equal(await list.isVisible(),false);
  await selectProject(page).selectOption('p2');
  await stages.getByText(/Reviewing changes · 41s · 1 review$/).waitFor();
  assert.equal(await reviews.getAttribute('aria-expanded'),'false');
  await selectProject(page).selectOption('p3');
  assert.equal(await stages.count(),0);
  assert.equal(calls.filter(c=>c.method!=='GET').length,0);
});
