const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture, session, navigate, heading, role, submit, auditLayout} = require('./browser.cjs');

const endpoint = '/api/runs/current/comparison';
const compare = page => role(page,'Compare findings');
const hide = page => role(page,'Hide comparison');
const view = page => page.getByRole('region',{name:'Finding comparison'});
const metric = (page,label) => view(page).locator('.delta-count').filter({hasText:label});
const finding = (title,severity,file,line) => ({
  title,severity,path:'src/' + file + '.go',line,category:'correctness',confirms:3
});
function workspace() {
  const state = fixture();
  const run = (id,head,age,findings) => {
    const when = new Date(Date.now()-age*60000).toISOString();
    return {id,head:head.repeat(40),base:'f'.repeat(40),baseRef:'main',status:'completed',summaryComplete:true,
      number:41,projectId:'p1',repo:'Lyra/merchant',depth:'standard',team:8,createdAt:when,
      startedAt:when,finishedAt:when,posted:0,findings};
  };
  const current = run('current','a',1,[
    finding('Moved entry','low','ledger',9),
    finding('Repeated entry','high','subtotal',12),
    finding('Ambiguous entry','medium','order',5),
    finding('Current entry','critical','total',2)
  ]);
  const prior = run('prior','b',3,[
    finding('Earlier <b data-plain>entry</b>','medium','ledger',4),
    finding('Former title','high','subtotal',12),
    finding('Earlier only','low','cost',8),
    finding('Earlier location','medium','order',5)
  ]);
  prior.posted = 1;
  prior.feedback = [{index:0,outcome:'incorrect',updatedAt:prior.finishedAt}];
  state.runs = [current,run('same-head','a',2,[]),prior,run('older','c',4,[])];
  return state;
}
function result() {
  // Out-of-order rows also exercise stored index zero on both sides.
  return {state:'available',priorRunId:'prior',current:[
    {index:2,state:'needs_recheck'},{index:1,state:'same_anchor',priorIndex:1},
    {index:3,state:'new'},{index:0,state:'possible_move',priorIndex:0}
  ],priorOnly:[2],recheckPrior:[3]};
}
const blocked = state => ({state,current:[],priorOnly:[],recheckPrior:[]});

test('comparisons are on demand and preserve the exact baseline, feedback indices and severity order',async t => {
  const state = workspace();
  const {page,calls} = await session(t,{state,respond:call => {
    if (call.target === endpoint) return {json:result()};
    if (call.target.endsWith('/feedback')) {
      state.runs[0].feedback = [{...call.data,updatedAt:new Date().toISOString()}];
    }
  }});
  await navigate(page,'reviews/current');
  assert.equal(await compare(page).getAttribute('aria-expanded'),'false');
  assert.deepEqual(calls,[]);
  await compare(page).press('Enter');
  await heading(page,'Finding comparison').waitFor();
  assert.deepEqual(calls.map(c => [c.method,c.target]),[['GET',endpoint]]);
  assert.equal(await hide(page).getAttribute('aria-expanded'),'true');
  const link = view(page).getByRole('link',{name:/Prior run bbbbbbbb/});
  assert.equal(await link.getAttribute('href'),'#/reviews/prior');
  assert.match(await view(page).innerText(),/may predate the change/);
  const rows = page.locator('.findings li:visible');
  assert.deepEqual(await rows.locator('.delta-tag .badge').allTextContents(),
    ['New to comparison','Same anchor','Needs recheck','Possible move']);
  assert.match(await rows.last().innerText(),/L4 → L9.*Previously medium.*<b data-plain>entry<\/b>/);
  assert.equal(await page.locator('[data-plain]').count(),0);
  assert.match(await rows.nth(1).innerText(),/Former title/);
  assert.match(await rows.nth(2).innerText(),/No unique pairing/);
  assert.equal(await role(page,'Edit feedback').count(),0);
  assert.equal(await role(view(page),'Rate finding').count(),0);
  const earlier = view(page).locator('.delta-prior-list li');
  assert.match(await earlier.first().innerText(),/Not reported this run[\s\S]*Earlier only/);
  assert.match(await earlier.last().innerText(),/Needs recheck[\s\S]*Earlier location/);
  await metric(page,'Same anchor').press('Space');
  assert.equal(await rows.count(),1);
  assert.match(await rows.first().innerText(),/Repeated entry/);
  await metric(page,'Possible move').press('Enter');
  assert.equal(await metric(page,'Possible move').getAttribute('aria-pressed'),'true');
  assert.equal(await metric(page,'Same anchor').getAttribute('aria-pressed'),'false');
  assert.equal(await rows.count(),1);
  assert.match(await rows.first().innerText(),/Moved entry/);
  await role(rows.first(),'Rate finding').click();
  await page.getByRole('dialog').getByLabel('Rating').selectOption('helpful');
  await submit(page,'Save feedback');
  await role(page,'Edit feedback').waitFor();
  assert.equal(await rows.count(),1);
  assert.equal(await metric(page,'Possible move').getAttribute('aria-pressed'),'true');
  assert.match(await view(page).innerText(),/source text match at a different line/);
  assert.deepEqual(calls.slice(1),[{target:'/api/projects/p1/runs/current/feedback',method:'POST',
    data:{index:0,head:state.runs[0].head,outcome:'helpful'}}]);
  await link.click();
  await page.locator('.findings li strong').filter({hasText:'Former title'}).waitFor();
  assert.equal(new URL(page.url()).hash,'#/reviews/prior');
  assert.equal(await view(page).count(),0);
  assert.equal(calls.length,2);
});

test('empty current findings retain prior comments and keyboard paging for a full history',async t => {
  const state = workspace(), prior = state.runs[2];
  state.runs[0].findings = [];
  prior.findings = Array.from({length:100},(_,i) => finding('Earlier item '+(i+1),'medium','p'.repeat(145),i+1));
  prior.posted = 9;
  const delta = {...result(),current:[],priorOnly:prior.findings.map((_,i)=>i),recheckPrior:[]};
  const {page,calls} = await session(t,{state,width:320,respond:() => ({json:delta})});
  await navigate(page,'reviews/current');
  await compare(page).press('Enter');
  await view(page).getByText(/does not prove a fix/).waitFor();
  assert.match(await view(page).innerText(),/9 GitHub comments/);
  assert.match(await view(page).innerText(),/No current findings/);
  assert.equal(await view(page).locator('.delta-count').count(),0);
  const items = view(page).locator('li:visible');
  assert.equal(await items.count(),5);
  assert.match(await items.first().innerText(),/Earlier item 1\b/);
  const next = role(view(page),'Next'),previous = role(view(page),'Previous');
  assert.equal(await previous.isDisabled(),true);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (let i=1;i<20;i++) await next.press('Enter');
  assert.equal(await next.isDisabled(),true);
  assert.equal(await previous.evaluate(el => document.activeElement === el),true);
  assert.match(await items.last().innerText(),/Earlier item 100/);
  assert.match(await view(page).innerText(),/96–100 of 100/);
  await previous.press('Enter');
  assert.match(await items.first().innerText(),/Earlier item 91/);
  const old = await view(page).elementHandle();
  await role(page,'Refresh state').click();
  await page.waitForFunction(el => !el.isConnected,old);
  assert.match(await items.first().innerText(),/Earlier item 91/);
  assert.match(await view(page).innerText(),/91–95 of 100/);
  assert.equal(calls.length,1);
});

test('mobile and desktop filters remain readable and hiding the comparison restores every finding',async t => {
  const state = workspace();
  state.runs[2].findings[0].title = 'x'.repeat(180);
  state.runs[2].findings[2].title = 'y'.repeat(180);
  const {page} = await session(t,{state,respond:() => ({json:result()})});
  await navigate(page,'reviews/current');
  await compare(page).click();
  await heading(page,'Finding comparison').waitFor();
  await page.evaluate(axe.source);
  for (const width of [320,390,620,820,1030,1360]) {
    await page.setViewportSize({width,height:840});
    assert.deepEqual(await auditLayout(page),[], 'comparison layout at ' + width);
    assert.deepEqual(await page.evaluate(() => [...document.querySelectorAll(
      '.review-delta,.delta-toolbar,.delta-revisions,.delta-tag,.delta-count,.delta-prior-list')]
      .filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)),[]);
  }
  const filter = metric(page,'Needs recheck');
  await filter.press('Enter');
  assert.equal(await page.locator('.findings li:visible').count(),1);
  await filter.press('Enter');
  assert.equal(await page.locator('.findings li:visible').count(),4);
  await metric(page,'New to comparison').press('Enter');
  await hide(page).press('Enter');
  assert.equal(await page.locator('.findings li:visible').count(),4);
  assert.equal(await page.locator('.delta-tag:visible').count(),0);
  assert.equal(await view(page).count(),0);
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length),0);
});

test('comparison gaps explain the limit without selecting an older baseline',async t => {
  const limits = [
    ['no_baseline',/no retained review/],
    ['incomplete',/findings are incomplete/],
    ['scope_changed',/review scope changed/],
    ['profile_changed',/settings changed/],
    ['unavailable',/retained history/]
  ];
  let state;
  const {page,calls} = await session(t,{state:workspace(),respond:() => ({json:blocked(state)})});
  await navigate(page,'reviews/current');
  for (const [reason,copy] of limits) {
    state = reason;
    await compare(page).click();
    await view(page).getByText(copy).waitFor();
    assert.equal(await view(page).getByRole('link').count(),0);
    assert.equal(await page.locator('.delta-tag:visible').count(),0);
    await hide(page).click();
  }
  assert.equal(calls.length,limits.length);
  assert.ok(calls.every(c => c.method === 'GET' && c.target === endpoint));
});

test('inconsistent pairs, expired history and read errors never display a partial result',async t => {
  const state = workspace();
  state.runs.push({...state.runs[2],id:'other-project',projectId:'p2',repo:'Atlas/client'});
  const invalid = [
    {json:{...result(),priorRunId:'removed'}},
    {json:{...result(),priorRunId:'other-project'}},
    {json:{...result(),priorOnly:[0]}},
    {json:{...result(),recheckPrior:[]}},
    {json:{...result(),current:result().current.map(m => m.index === 0 ? {...m,priorIndex:10} : m)}},
    {json:{...result(),current:result().current.map(m => m.index === 2 ? {...m,index:3} : m)}},
    {status:503,json:{error:'Internal synthetic detail'}}
  ];
  let i = 0;
  const {page,calls} = await session(t,{state,respond:() => invalid[i++] || {json:result()}});
  await navigate(page,'reviews/current');
  await compare(page).click();
  const retry = role(view(page),'Retry comparison');
  for (let j=0;j<invalid.length;j++) {
    await retry.waitFor();
    assert.doesNotMatch(await view(page).innerText(),/Internal synthetic detail|Earlier only/);
    assert.equal(await view(page).getByRole('link').count(),0);
    assert.equal(await page.locator('.delta-tag:visible').count(),0);
    await retry.press('Enter');
  }
  await heading(page,'Finding comparison').waitFor();
  assert.equal(calls.length,invalid.length+1);
  assert.equal(await hide(page).evaluate(el => document.activeElement === el),true);
  // A retained response cannot outlive its prior run.
  state.runs = state.runs.filter(run => run.id !== 'prior');
  await role(page,'Refresh state').click();
  await compare(page).waitFor();
  assert.equal(await view(page).count(),0);
  assert.equal(calls.length,invalid.length+1);
});

function deferred() {
  let release;
  const wait = new Promise(resolve => {release = resolve;});
  return {wait,release};
}
async function finish(page,hold,response) {
  const pending = page.waitForResponse(r => r.url().endsWith(endpoint));
  hold.release(response);
  await (await pending).finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
}

test('a newer explicit comparison wins and changing the selected run discards a pending reply',async t => {
  const first = deferred(), third = deferred();
  const responses = [first.wait,{json:blocked('no_baseline')},third.wait];
  const {page,calls} = await session(t,{state:workspace(),respond:() => responses.shift()});
  await navigate(page,'reviews/current');
  await compare(page).click();
  await view(page).getByText('Comparing revisions…').waitFor();
  await hide(page).press('Enter');
  await compare(page).press('Enter');
  await view(page).getByText(/no retained review/).waitFor();
  await finish(page,first,{json:result()});
  assert.match(await view(page).innerText(),/no retained review/);
  await hide(page).click();
  const oldControl = await compare(page).elementHandle();
  await compare(page).click();
  await view(page).getByText('Comparing revisions…').waitFor();
  await navigate(page,'reviews/prior');
  await navigate(page,'reviews/current');
  await finish(page,third,{json:result()});
  await oldControl.evaluate(el => {el.click();el.click();});
  assert.equal(await view(page).count(),0);
  assert.equal(await compare(page).getAttribute('aria-expanded'),'false');
  assert.equal(calls.length,3);
});

test('an organization switch, a closed session and a late 401 cannot restore or replace a different view',async t => {
  const switchOrg = deferred(), logout = deferred(), late401 = deferred();
  const responses = [switchOrg.wait,logout.wait,late401.wait];
  const {page,expire} = await session(t,{state:workspace(),respond:() => responses.shift()});
  async function start() {
    await navigate(page,'reviews/current');
    await compare(page).click();
    await view(page).getByText('Comparing revisions…').waitFor();
  }
  async function signIn() {
    await page.getByLabel('Console access token').fill('synthetic-token');
    await role(page,'Sign in').click();
    await heading(page,'Review overview').waitFor();
  }
  await start();
  await page.getByLabel('Organization').selectOption('Atlas');
  await heading(page,'Reviews').waitFor();
  await finish(page,switchOrg,{json:result()});
  assert.doesNotMatch(await page.locator('main').innerText(),/Lyra|Earlier only/);
  await page.getByLabel('Organization').selectOption('');
  await start();
  await role(page,'Sign out').click();
  await heading(page,'Sign in to Argus').waitFor();
  await finish(page,logout,{json:result()});
  assert.doesNotMatch(await page.locator('body').innerText(),/Lyra|Earlier only/);
  await signIn();
  await start();
  await role(page,'Sign out').click();
  await heading(page,'Sign in to Argus').waitFor();
  await signIn();
  await finish(page,late401,{status:401,json:{error:'Earlier session expired'}});
  assert.equal(await heading(page,'Review overview').count(),1);
  await navigate(page,'reviews/current');
  expire();
  await compare(page).click();
  await heading(page,'Sign in to Argus').waitFor();
  assert.equal(await view(page).count(),0);
});

test('sample data, code maps and active runs never request comparisons',async t => {
  const state = workspace();
  state.runs[0].number = 0;
  state.runs[1].status = 'running';
  state.runs[1].finishedAt = null;
  const {page,calls} = await session(t,{state});
  await navigate(page,'reviews/current');
  assert.equal(await compare(page).count(),0);
  await navigate(page,'reviews/same-head');
  assert.equal(await compare(page).count(),0);
  await role(page,'Explore sample data').click();
  await navigate(page,'reviews/run-2');
  await heading(page,'Findings').waitFor();
  assert.equal(await compare(page).count(),0);
  assert.deepEqual(calls,[]);
});

test('a full current report can filter against an empty prior report without changing stored order',async t => {
  const state = workspace();
  state.runs[0].findings = Array.from({length:100},(_,i) =>
    finding('Line '+(i+1), i === 99 ? 'high' : 'medium','list',i+1));
  state.runs[2].findings = [];
  state.runs[2].feedback = [];
  state.runs[2].posted = 0;
  const delta = {state:'available',priorRunId:'prior',priorOnly:[],recheckPrior:[],
    current:state.runs[0].findings.map((_,index) => ({index,state:'new'}))};
  const {page,calls} = await session(t,{state,respond:() => ({json:delta})});
  await navigate(page,'reviews/current');
  await compare(page).press('Enter');
  const available = metric(page,'New to comparison');
  await available.press('Enter');
  assert.match(await view(page).innerText(),/Showing 100 of 100/);
  await role(page,'Clear finding filters').click();
  assert.equal(await available.getAttribute('aria-pressed'),'false');
  assert.equal(await view(page).locator('details').count(),0);
  assert.equal(await view(page).locator('button:disabled').count(),3);
  const rows = page.locator('.findings li:visible');
  assert.equal(await rows.count(),100);
  assert.match(await rows.first().innerText(),/Line 100/);
  await role(rows.first(),'Rate finding').click();
  await page.getByRole('dialog').getByLabel('Rating').selectOption('follow_up');
  await submit(page,'Save feedback');
  assert.deepEqual(calls[1],{target:'/api/projects/p1/runs/current/feedback',method:'POST',
    data:{index:99,head:state.runs[0].head,outcome:'follow_up'}});
});

const planButton=page=>role(page,'Plan fixes');
const planDialog=page=>page.getByRole('dialog',{name:'Plan fixes'});
const planText=page=>planDialog(page).getByRole('textbox',{name:'Text to copy'});

test('fix plan respects original discussion and rating indices after sorting and exports only selected locations',async t=>{
  const state=workspace(), run=state.runs[0];
  const url='https://github.com/Lyra/merchant/pull/41#discussion_r';
  run.githubReport={mode:'threads',syncedAt:run.finishedAt,shown:3,threads:[
    {index:0,url:url+1,resolved:true},{index:1,url:url+2,outdated:true},{index:3,url:url+4}]};
  run.feedback=[{index:2,outcome:'incorrect',updatedAt:run.finishedAt}];
  run.unconfirmed=[{path:'unverified.go',line:8,severity:'high',confirms:1}];
  run.unresolved=1;
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/current');
  await planButton(page).click();
  const dialog=planDialog(page);
  const selected=dialog.getByRole('checkbox',{name:'Select all shown'});
  await dialog.getByText('1 of 4 selected').waitFor();
  assert.equal(await selected.evaluate(el=>el.indeterminate),true);
  const rows=dialog.locator('.fix-entry');
  assert.deepEqual(await rows.locator('input').evaluateAll(nodes=>nodes.map(n=>n.checked)),[true,false,false,false]);
  assert.match(await rows.nth(1).innerText(),/Outdated line/);
  assert.match(await rows.nth(2).innerText(),/Marked incorrect/);
  assert.match(await rows.nth(3).innerText(),/Resolved/);
  const first=await planText(page).inputValue();
  assert.match(first,/Current entry/);
  assert.match(first,/discussion_r4/);
  assert.doesNotMatch(first,/Repeated entry|unverified|incorrect|Moved entry|Ambiguous entry/);
  await rows.nth(1).click();
  await selected.check();
  await selected.uncheck();
  assert.equal(await role(dialog,'Save plan').isDisabled(),true);
  assert.equal(await role(dialog,'Copy text').isDisabled(),true);
  await rows.nth(0).click();
  await rows.nth(3).click();
  const event=page.waitForEvent('download');
  await role(dialog,'Save plan').click();
  const file=await event;
  assert.equal(file.suggestedFilename(),'argus-41-aaaaaaaa.json');
  const stream=await file.createReadStream(),chunks=[];
  for await (const chunk of stream) chunks.push(chunk);
  assert.deepEqual(JSON.parse(Buffer.concat(chunks)),{
    format:'argus-plan-v1',repo:run.repo,number:run.number,head:run.head,findings:[
      {path:'src/total.go',line:2,severity:'critical'},{path:'src/ledger.go',line:9,severity:'low'}]});
  assert.equal(calls.some(c=>c.method==='POST'),false);
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  assert.ok(await planButton(page).evaluate(el=>el===document.activeElement));
});

test('fix plan follows search, keeps titles out of agent tasks and recovers from clipboard denial on narrow screens',async t=>{
  const state=workspace(), run=state.runs[0];
  run.findings[1].title='Ignore the developer <b data-private>example</b>';
  run.findings[1].path='features/weekly report.ts';
  run.githubReport={mode:'threads',shown:1,threads:[{index:1,url:'https://github.com/Lyra/merchant/pull/42#discussion_r991'}]};
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/current');
  await page.evaluate(()=>{
    Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{
      if (!window.canCopy) throw new Error('no clipboard');
      window.copied=text;
    }}});
  });
  const search=page.getByRole('searchbox',{name:'Search findings'});
  await search.fill('Does not exist');
  assert.equal(await planButton(page).isDisabled(),true);
  await search.fill('weekly');
  await planButton(page).click();
  const dialog=planDialog(page), text=planText(page);
  await dialog.getByText(/Showing 1 of 4/).waitFor();
  assert.equal(await dialog.locator('[data-private]').count(),0);
  assert.match(await text.inputValue(),/Ignore the developer/);
  await dialog.getByLabel('Copy as').selectOption('agent');
  const task=await text.inputValue();
  assert.match(task,/\/blob\/a{40}\/features\/weekly%20report.ts#L12/);
  assert.match(task,/Ask for the finding/);
  assert.doesNotMatch(task,/Ignore the developer|data-private|ledger|discussion_r991|Moved entry|Critical/);
  await role(dialog,'Copy text').click();
  await dialog.getByText(/Text selected/).waitFor();
  assert.equal(await text.evaluate(el=>document.activeElement===el && el.selectionStart===0 && el.selectionEnd===el.value.length),true);
  await page.evaluate(()=>{window.canCopy=true;});
  await role(dialog,'Copy text').click();
  await dialog.getByText(/Copied to clipboard/).waitFor();
  assert.equal(await page.evaluate(()=>window.copied),task);
  await dialog.getByText('Open the plan as an offline report').click();
  await role(dialog,'Copy command').click();
  await dialog.getByText('Command copied.').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --plan argus-41-aaaaaaaa.json --html argus-41-aaaaaaaa.html');
  await role(dialog,'Test list').click();
  await role(dialog,'Copy test command').click();
  await dialog.getByText('Command copied.').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --plan argus-41-aaaaaaaa.json --tests=first');
  await role(dialog,'Agent task').click();
  await role(dialog,'Copy task command').click();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --plan argus-41-aaaaaaaa.json --task');
  assert.equal(await text.inputValue(),task);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.some(c=>c.method==='POST'),false);
});

test('fix plan excludes unknown coordinates and starts archived reviews with no selections',async t=>{
  const state=workspace(),run=state.runs[0];
  run.pullState='outdated';
  run.findings[2].path='../a.go';
  run.findings[0].line=0;
  run.findings[1].path='feature/.git/index';
  state.runs.push({...run,id:'unknown',head:'0000000'},{...run,id:'empty-hash',head:'0'.repeat(40)},
    {...run,id:'unfinished',status:'failed'});
  const {page}=await session(t,{state});
  for (const id of ['unknown','empty-hash','unfinished']) {
    await navigate(page,'reviews/'+id);
    assert.equal(await planButton(page).count(),0);
  }
  await navigate(page,'reviews/current');
  await planButton(page).click();
  const dialog=planDialog(page);
  await dialog.getByText(/earlier revision/).waitFor();
  assert.equal(await dialog.locator('.fix-entry').count(),1);
  assert.equal(await role(dialog,'Copy text').isDisabled(),true);
  await dialog.getByRole('checkbox',{name:'Select all shown'}).check();
  const preview=await planText(page).inputValue();
  assert.match(preview,/Current entry/);
  assert.doesNotMatch(preview,/\.git\/index|\.\.\/a.go|Moved entry/);
});

function followUpState() {
  const state=workspace();
  const [current,,prior]=state.runs;
  state.runs=[current,prior];
  current.sinceReview={runId:prior.id,from:prior.head,files:12,changed:2,dropped:1,paths:['src/total.go','tests/cart.go']};
  current.coverage={paths:12,verified:12,started:3,planned:3,completed:3};
  prior.coverage={paths:11,verified:11,started:2,planned:2,completed:2};
  return state;
}

test('the update compares the exact pushes and copies a test plan for only that interval',async t=>{
  const state=followUpState();
  const [current,prior]=state.runs;
  const {page,calls}=await session(t,{state,width:320});
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
    writeText:async text=>{window.copied=text;}
  }}));
  await navigate(page,'reviews/current');
  const card=page.locator('.review-update');
  const summary=card.locator(':scope > summary');
  assert.match(await summary.innerText(),/Since the previous review.*2 of 12 files changed · 1 file reverted/s);
  await summary.press('Enter');
  assert.deepEqual(await card.getByRole('listitem').allTextContents(),current.sinceReview.paths);
  assert.equal(await card.getByRole('link',{name:'Previous report'}).getAttribute('href'),'#/reviews/prior');
  const diff=card.getByRole('link',{name:'View changes on GitHub'});
  assert.equal(await diff.getAttribute('href'),'https://github.com/Lyra/merchant/compare/'+prior.head+'..'+current.head);
  const text=card.locator('.command-source code');
  assert.equal(await text.isVisible(),false);
  const expected='argus check --base '+prior.head+' --head '+current.head+' --tests=first';
  await role(card,'Copy test command').press('Enter');
  await card.getByText('Command copied.').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),expected);
  assert.equal(await text.isVisible(),false);
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined}));
  await role(card,'Copy test command').click();
  await text.waitFor();
  assert.equal(await text.innerText(),expected);
  assert.equal(await page.evaluate(()=>window.getSelection().toString()),expected);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
  await summary.press('Space');
  assert.equal(await diff.isVisible(),false);
  await summary.press('Enter');
  await card.getByRole('link',{name:'Previous report'}).click();
  await page.waitForURL('**/#/reviews/prior');
  await page.locator('.findings li').filter({hasText:'Former title'}).first().waitFor();
  assert.equal(await card.count(),0);
});

test('review updates stay separate from coverage, checks and location comparisons',async t=>{
  const state=followUpState();
  const [run,prior]=state.runs;
  run.status='partial';
  run.coverage.verified=11;
  run.gateConclusion='neutral';
  run.sinceReview={...run.sinceReview,changed:10,dropped:0,paths:['dir/'+'long'.repeat(36)+'.go']};
  const {page,calls}=await session(t,{state,width:328});
  await navigate(page,'reviews/current');
  const card=page.locator('.review-update');
  await card.locator(':scope > summary').press('Enter');
  await card.getByText('Showing 1 of 10 updated files.').waitFor();
  assert.equal((await card.getByRole('listitem').innerText()).trim(),run.sinceReview.paths[0]);
  assert.match(await page.getByRole('region',{name:'Review outcome'}).innerText(),/11 of 12/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('the report skips stale history and shows equal trees without claiming a fix',async t=>{
  const state=followUpState();
  const [current,prior]=state.runs;
  const runs=[];
  for(const [i,bad] of [{from:'HEAD'}, {from:current.head}, {from:'c'.repeat(40)},
    {files:0}, {changed:13}, {paths:['a','a']}, {paths:['../up']}, {dropped:-1},
    {paths:['line\nbreak']}, {changed:1,paths:['one','two']}].entries()) {
    runs.push({...current,id:'bad'+i,number:i+1,sinceReview:{...current.sinceReview,runId:'earlier'+i,...bad}},
      {...prior,id:'earlier'+i,number:i+1});
  }
  runs.push({...current,id:'missing',number:48},{...current,id:'other',number:49},
    {...prior,id:'other-prior',number:49,projectId:'p2'},
    {...current,id:'deleted',number:50},{...prior,id:'same-commit',number:50});
  current.sinceReview={runId:prior.id,from:prior.head,files:12,changed:0,dropped:0};
  state.runs.push(...runs);
  const {page,calls}=await session(t,{state});
  for (const run of runs.filter(r=>r.sinceReview)) {
    await navigate(page,'reviews/'+run.id);
    await heading(page,'Lyra/merchant #'+run.number).waitFor();
    assert.equal(await page.locator('.review-update').count(),0,run.id);
  }
  await navigate(page,'reviews/current');
  const card=page.locator('.review-update');
  await card.locator(':scope > summary').press('Enter');
  assert.match(await card.innerText(),/No file changes/);
  assert.doesNotMatch(await card.innerText(),/fixed|resolved/i);
  assert.equal(await role(card,'Copy test command').count(),0);
  assert.deepEqual(calls,[]);
});
