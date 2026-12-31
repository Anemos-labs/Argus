// Synthetic local history only. The browser intercepts every request.
const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {fixture,session,role,link,heading,navigate,auditLayout} = require('./browser.cjs');

function run(id,number,minutes,patch={}) {
  const createdAt = new Date(Date.now()-minutes*60000).toISOString();
  return {id,number,repo:'Lyra/merchant',projectId:'p1',pullState:'open',createdAt,
    status:'completed',startedAt:createdAt,finishedAt:createdAt,reason:'manual',team:8,depth:'standard',
    head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',findings:[],...patch};
}
function history(...runs) {
  const state=fixture();
  Object.assign(state.system,{pullStatus:true,runDeletion:true,githubReports:true,runtime:'file-only'});
  state.runs=runs;
  return state;
}
const table = page => page.locator('.runs-table');
const row = (page,id) => table(page).locator('tbody tr').filter({
  has:page.locator('a.row-link[href="#/reviews/'+encodeURIComponent(id)+'"]')
});
const ids = page => table(page).locator('a.row-link').evaluateAll(links=>links.map(a=>decodeURIComponent(a.hash.slice(10))));
const remove = locator => locator.getByRole('button',{name:/^Delete run for /});
const confirmation = page => page.getByRole('dialog',{name:'Delete run?',exact:true});
const action = id => ({method:'POST',target:'/api/projects/p1/runs/'+encodeURIComponent(id)+'/delete',data:{confirm:id}});

suite('Review history',{concurrency:2},()=>{
test('history search matches exact PR references, distinguishes saved evidence and reaches older matches',async t=>{
  const state=history(
    run('current',12,1,{gateConclusion:'success',unresolved:10,unconfirmed:[{path:'ui/checkout.js',line:82}]}),
    run('similar',120,2,{gateConclusion:'action_required',unresolved:2}),
    run('other',12,3,{projectId:'p2',repo:'Atlas/client',findings:null}),
    run('limited',124,4,{gateConclusion:'failure',unsavedFindings:3,findings:[{severity:'high',title:'Repeated request'}]}),
    run('earlier',12,5,{findings:[{severity:'medium',title:'Stale retry'}]}));
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews');
  const search=page.getByLabel('Search runs');
  await search.fill('#12');
  assert.deepEqual(await ids(page),['current','other']);
  await row(page,'current').getByText('0 confirmed',{exact:true}).waitFor();
  await row(page,'current').getByText('10 unconfirmed',{exact:true}).waitFor();
  assert.equal(await row(page,'other').locator('td').nth(2).innerText(),'—');
  for (const term of ['https://github.com/Lyra/merchant/pull/12/files?diff=split#work','LYRA/MERCHANT#12','merchant #12','ui/checkout.js:82']) {
    await search.fill(term);
    assert.deepEqual(await ids(page),['current']);
    assert.equal(new URL(page.url()).hash,'#/reviews');
  }
  await search.fill('stale retry');
  await role(page,'View all history').click();
  assert.deepEqual(await ids(page),['earlier']);
  assert.equal(await search.inputValue(),'stale retry');
  await role(page,'Clear filters').click();
  const outcome=page.getByLabel('Outcome',{exact:true});
  for (const [value,expected] of [['unconfirmed',['current','similar']],['action',['similar']],['passed',['current']],['failed',['limited']]]) {
    await outcome.selectOption(value);
    assert.deepEqual(await ids(page),expected);
  }
  assert.match(await row(page,'limited').locator('td').nth(2).innerText(),/1 saved.*3 more/s);
  await role(page,'Clear filters').click();
  await row(page,'other').locator('.row-link').click();
  await page.getByText(/Finding details are unavailable/).waitFor();
  await page.getByText(/finding count is unavailable/).waitFor();
  assert.doesNotMatch(await page.locator('main').innerText(),/recorded no findings|returned no findings/i);
  assert.deepEqual(calls,[]);
});

test('history filters stay visible as removable choices on phones and the delete button stays inside the row',async t=>{
  const state=history(run('first',12,1,{unresolved:3,gateConclusion:'action_required'}),run('next',13,2));
  const {page,calls}=await session(t,{state,width:375});
  await navigate(page,'reviews');
  const toggle=role(page,'Filters');
  const filters=page.getByLabel('Outcome',{exact:true});
  assert.equal(await filters.isVisible(),false);
  assert.equal(await toggle.getAttribute('aria-expanded'),'false');
  assert.ok((await row(page,'first').boundingBox()).y<400);
  await toggle.press('Enter');
  await filters.selectOption('unconfirmed');
  await page.getByLabel('Date range').selectOption('14');
  await toggle.click();
  assert.equal(await filters.isVisible(),false);
  assert.deepEqual(await ids(page),['first']);
  await page.evaluate(axe.source);
  for (const width of [320,375,600]) {
    await page.setViewportSize({width,height:780});
    await role(page,'Remove Last 14 days').waitFor();
    const line=row(page,'first');
    const bounds=await line.boundingBox(), trash=await remove(line).boundingBox();
    const open=await line.getByRole('link',{name:/^View /}).boundingBox();
    assert.ok(trash.x>=bounds.x && trash.x+trash.width<=bounds.x+bounds.width);
    assert.ok(open.x-trash.x-trash.width>=16);
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Remove Unconfirmed concerns').click();
  assert.equal(new URL(page.url()).hash,'#/reviews?days=14');
  assert.deepEqual(await ids(page),['first','next']);
  assert.equal(await toggle.evaluate(el=>el===document.activeElement),true);
  await page.setViewportSize({width:1360,height:900});
  assert.equal(await filters.isVisible(),true);
  assert.equal(await filters.inputValue(),'');
  assert.equal(await toggle.isVisible(),false);
  assert.deepEqual(calls,[]);
});

test('history search survives Back, Forward and Back without persisting the query',async t=>{
  const state=history(run('first',5,1),run('second',6,2));
  const {page}=await session(t,{state});
  await navigate(page,'reviews?status=completed');
  const search=page.getByLabel('Search runs');
  await search.fill('merchant');
  await row(page,'second').locator('.row-link').click();
  await link(page,'All runs').waitFor();
  await page.goBack();
  assert.equal(await search.inputValue(),'merchant');
  await page.goForward();
  await link(page,'All runs').waitFor();
  await page.goBack();
  assert.equal(await search.inputValue(),'merchant');
  assert.equal(await page.evaluate(()=>document.activeElement.hash),'#/reviews/second');
  assert.equal(new URL(page.url()).hash,'#/reviews?status=completed');
  await page.reload();
  assert.equal(await search.inputValue(),'');
});

test('current PRs keep active jobs and maps, history keeps older results without reopening attention', async t => {
  const issue={gateConclusion:'failure'};
  const state=history(
    run('old',4,30,issue),run('latest',4,1),run('unconfirmed',5,2,{pullState:'unknown',...issue}),
    run('other',4,3,{repo:'Atlas/client',projectId:'p2'}),
    run('queued',4,4,{status:'queued',finishedAt:null}),run('map',0,5),
    run('active',7,6,{status:'running',finishedAt:null,pullState:'outdated'}),
    run('merged',8,7,{pullState:'merged',...issue}),run('closed',9,8,{pullState:'closed',...issue}),
    run('outdated',10,9,{pullState:'outdated',...issue}),run('failed',11,10,{status:'failed'}));
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews');
  assert.equal(await role(page,'Current').getAttribute('aria-pressed'),'true');
  assert.deepEqual(await ids(page),['latest','unconfirmed','other','queued','map','active','failed']);
  await row(page,'unconfirmed').getByText('PR status unknown').waitFor();
  for (const id of ['queued','active','map','failed']) assert.equal(await row(page,id).locator('td').nth(2).innerText(),'—');
  assert.equal(await row(page,'latest').locator('td').nth(2).innerText(),'0');
  for (const id of ['queued','active']) assert.equal(await remove(row(page,id)).count(),0);
  await role(page,'All history').click();
  assert.equal(new URL(page.url()).hash,'#/reviews?scope=all');
  assert.equal((await ids(page)).length,state.runs.length);
  await row(page,'old').getByText(/Earlier run/).waitFor();
  await row(page,'outdated').getByText('Outdated revision').waitFor();
  await page.getByLabel('Outcome').selectOption('attention');
  assert.deepEqual(await ids(page),['unconfirmed']);
  await page.getByLabel('Outcome').selectOption('');
  await role(page,'Closed & merged').click();
  assert.deepEqual(await ids(page),['merged','closed']);
  await page.reload();
  await heading(page,'Reviews').waitFor();
  assert.equal(await role(page,'Closed & merged').getAttribute('aria-pressed'),'true');
  assert.deepEqual(await ids(page),['merged','closed']);
  await page.evaluate(axe.source);
  for (const width of [320,680,1200]) {
    await page.setViewportSize({width,height:820});
    assert.equal(await remove(row(page,'merged')).isVisible(),true);
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Clear filters').click();
  assert.equal(new URL(page.url()).hash,'#/reviews');
  assert.equal(await row(page,'old').count(),0);
  assert.deepEqual(calls,[]);
});

test('archived details allow local cleanup and block publication, closed PRs cannot be rerun', async t => {
  const state=history(...['closed','merged','outdated'].map((pullState,i)=>run(pullState,i+1,i+1,
    {restricted:true,pullState,coverage:{verified:1,paths:2,parallel:true,completed:3,planned:4,repacked:1,ballots:{}},status:'partial'})));
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews');
  await heading(page,'No current runs').waitFor();
  await role(page,'View all history').click();
  for (const run of state.runs) {
    await row(page,run.id).locator('a.row-link').click();
    await heading(page,'Partial coverage').waitFor();
    assert.equal(await role(page,'Run again').count(),run.pullState==='outdated'?1:0);
    assert.equal(await role(page,'Preview GitHub report').count(),0);
    assert.equal(await role(page,'Delete run').count(),1);
    await link(page,'All runs').click();
    await heading(page,'Reviews').waitFor();
    assert.equal(await role(page,'All history').getAttribute('aria-pressed'),'true');
  }
  assert.deepEqual(calls,[]);
});

test('overview deletion confirms the exact run, retains errors and never changes pages', async t => {
  const target=run('report/1?rev',33,2);
  const state=history(target,run('unrelated',0,1));
  const {page,calls}=await session(t,{state,respond:call=>{
    if (!call.target.endsWith('/delete')) return;
    if (calls.length===1) return {status:409,json:{error:'Wait for work using this run to finish before deleting it.'}};
    state.runs=state.runs.filter(r=>r.id!==call.data.confirm);
  }});
  const dialog=confirmation(page);
  const open=()=>remove(row(page,target.id)).click();
  await open();
  await dialog.getByText('Lyra/merchant #33',{exact:true}).waitFor();
  await dialog.getByText(target.head,{exact:true}).waitFor();
  await dialog.getByText(/Requested .*Completed/).waitFor();
  await dialog.getByText(/permanently deletes the local run.*GitHub comments and checks/).waitFor();
  await role(dialog,'Cancel').click();
  assert.deepEqual(calls,[]);
  await open();
  await role(dialog,'Delete run').click();
  await dialog.getByRole('alert').filter({hasText:/Wait for work/}).waitFor();
  assert.deepEqual(calls,[action(target.id)]);
  await role(dialog,'Delete run').click();
  await dialog.waitFor({state:'hidden'});
  await heading(page,'Review overview').waitFor();
  assert.deepEqual(await ids(page),['unrelated']);
  assert.deepEqual(calls,[action(target.id),action(target.id)]);
});

test('deleting from a row or detail preserves the scope, local search and bounded page', async t => {
  const state=history(...Array.from({length:18},(_,i)=>run('saved-'+i,80,i+1,{pullState:'merged'})));
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/delete')) state.runs=state.runs.filter(r=>r.id!==call.data.confirm);
  }});
  await navigate(page,'reviews?scope=closed&status=completed');
  const search=page.getByLabel('Search runs');
  await search.fill('merchant');
  await role(page,'Next').click();
  assert.deepEqual(await ids(page),['saved-15','saved-16','saved-17']);
  await remove(row(page,'saved-15')).click();
  await role(confirmation(page),'Delete run').click();
  await confirmation(page).waitFor({state:'hidden'});
  assert.deepEqual(await ids(page),['saved-16','saved-17']);
  await row(page,'saved-16').locator('a.row-link').click();
  await role(page,'Delete run').click();
  await role(confirmation(page),'Delete run').click();
  await heading(page,'Reviews').waitFor();
  assert.equal(await search.inputValue(),'merchant');
  assert.equal(new URL(page.url()).hash,'#/reviews?scope=closed&status=completed');
  assert.deepEqual(await ids(page),['saved-17']);
  await remove(row(page,'saved-17')).click();
  await role(confirmation(page),'Delete run').click();
  await confirmation(page).waitFor({state:'hidden'});
  assert.equal((await ids(page)).length,15);
  assert.equal(await role(page,'Next').count(),0);
  assert.deepEqual(calls,[action('saved-15'),action('saved-16'),action('saved-17')]);
});

test('older services and unfinished runs expose no destructive controls', async t => {
  const state=fixture();
  state.runs=[run('first',3,2),run('second',3,1,{finishedAt:null})];
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews');
  assert.deepEqual(await ids(page),['second','first']);
  assert.equal(await page.getByRole('group',{name:'Review history'}).count(),0);
  assert.equal(await remove(page).count(),0);
  state.system.runDeletion=true;
  await page.reload();
  await heading(page,'Reviews').waitFor();
  assert.equal(await remove(page).count(),1);
  await row(page,'second').locator('a.row-link').click();
  await heading(page,'Lyra/merchant #3').waitFor();
  assert.equal(await role(page,'Delete run').count(),0);
  await role(page,'Explore sample data').click();
  await navigate(page,'reviews');
  assert.equal(await remove(page).count(),0);
  assert.deepEqual(calls,[]);
});

test('coverage distinguishes trimmed surrounding lines from changed lines', async t => {
  const coverage={parallel:true,verified:2,paths:2,started:1,completed:1,planned:1};
  const state=history(
    run('done',1,1,{coverage:{...coverage,contextTrimmed:1}}),
    run('partial',2,2,{status:'partial',coverage:{...coverage,verified:1,contextTrimmed:2}}),
    run('full',3,3,{coverage:{...coverage,contextTrimmed:0}}),
    run('older',4,4,{coverage}));
  const {page,calls}=await session(t,{state});
  const result=page.getByRole('region',{name:'Review coverage'});
  for (const [id,count] of [['done','1 file'],['partial','2 files'],['full'],['older']]) {
    await navigate(page,'reviews/'+id);
    await result.waitFor();
    const note=result.getByText(/left out some unchanged lines/);
    if (count) assert.equal(await note.textContent(),'Argus left out some unchanged lines in '+count+'. Every edited line in '+
      (id==='done'?'that file':'those files')+' still counts toward coverage.');
    else assert.equal(await note.count(),0);
  }
  assert.deepEqual(calls,[]);
});

test('the PR discussion check keeps overlapping blockers across revisions separate from synced findings', async t=>{
  const state=history(run('blocked',42,1,{
    gateConclusion:'failure',discussionGate:{total:3,open:2,missingReasons:2},
    findings:[{title:'Missing case',path:'src/input.go',line:1,severity:'medium',category:'correctness'}],
    githubReport:{mode:'threads',shown:1,withheld:0,syncedAt:new Date().toISOString(),threads:[
      {index:0,url:'https://github.com/Lyra/merchant/pull/42#discussion_r100',resolved:true,replies:1}
    ]}
  }));
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/blocked');
  const gate=page.getByRole('region',{name:'PR discussion requirements'});
  await gate.getByText('Blocked',{exact:true}).waitFor();
  const text=await gate.innerText();
  assert.match(text,/3 threads across all revisions at check time · 2 open · 2 missing a valid reason/);
  assert.match(text,/can count in both groups/);
  assert.match(text,/repository owner, member or collaborator must reply in the same thread/);
  assert.deepEqual(await gate.locator('code').allTextContents(),['Fixed:','Intentional:','False positive:','Not applicable:']);
  assert.match(text,/at least three meaningful words/);
  assert.match(text,/Resolve each open thread and run the review again/);
  const files=link(gate,'View changed files on GitHub');
  assert.equal(await files.getAttribute('href'),'https://github.com/Lyra/merchant/pull/42/files');
  assert.equal(await files.getAttribute('rel'),'noopener noreferrer');
  assert.equal(await files.getAttribute('target'),'_blank');
  const delivery=page.getByRole('region',{name:'GitHub delivery'});
  await delivery.getByText('0 open',{exact:true}).waitFor();
  await delivery.getByText('1 resolved',{exact:true}).waitFor();
  assert.equal(await link(delivery,'View changed files on GitHub').count(),0);
  assert.deepEqual(calls,[]);
});

test('current threads link only outstanding Argus work and leave the recorded check unchanged',async t=>{
  const gate={total:4,open:2,missingReasons:2};
  const state=history(run('blocked',42,1,{gateConclusion:'action_required',discussionGate:gate}));
  state.system.discussionChecks=true;
  const pending=[
    {root:'9007199254740993',open:false,missingReason:true,outdated:true},
    {root:'12',open:true,missingReason:false,outdated:false},
    {root:'13',open:true,missingReason:true,outdated:false}
  ];
  const results=[{...gate,pending},{total:4,open:0,missingReasons:0,pending:[]}];
  const {page,calls}=await session(t,{state,width:320,respond:()=>({json:results.shift()})});
  await navigate(page,'reviews/blocked');
  const panel=page.getByRole('region',{name:'PR discussion requirements'});
  const check=role(panel,'Check current threads');
  await panel.getByText('Blocked',{exact:true}).waitFor();
  assert.deepEqual(calls,[]);
  assert.equal(await check.count(),1);
  await check.click();
  const dialog=page.getByRole('dialog',{name:'Current PR discussions'});
  await dialog.getByText('3 of 4 threads need attention').waitFor();
  const list=dialog.getByRole('list',{name:'Threads needing attention'});
  const links=list.getByRole('link');
  assert.deepEqual(await links.evaluateAll(items=>items.map(a=>[a.href,a.target,a.rel])),
    pending.map(t=>['https://github.com/Lyra/merchant/pull/42#discussion_r'+t.root,'_blank','noopener noreferrer']));
  const items=list.getByRole('listitem');
  assert.match(await items.first().innerText(),/Reply with a reason/);
  await items.first().getByText('Resolved').waitFor();
  await items.first().getByText('Outdated').waitFor();
  await items.nth(1).getByText('Resolve the thread').waitFor();
  await items.nth(2).getByText('Reply with a reason and resolve').waitFor();
  await dialog.getByText('How to write a valid reply').click();
  assert.deepEqual(await dialog.locator('code:visible').allTextContents(),['Fixed:','Intentional:','False positive:','Not applicable:']);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(dialog,'Check again').click();
  await dialog.getByText(/No open threads or missing reasons/).waitFor();
  assert.equal(await list.count(),0);
  await dialog.getByText(/rechecks automatically.*requirements/i).waitFor();
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  await panel.getByText('Blocked',{exact:true}).waitFor();
  await panel.getByText(/2 open · 2 missing/).waitFor();
  assert.deepEqual(calls,Array(2).fill({method:'POST',target:'/api/runs/blocked/discussions/check',data:{}}));
});

test('partial reviews can check the remaining discussions',async t=>{
  const gate={total:1,open:1,missingReasons:1};
  const state=history(run('part',42,1,{status:'partial',gateConclusion:'failure',discussionGate:gate}));
  state.system.discussionChecks=true;
  const {page,calls}=await session(t,{state,width:375,respond:()=>({json:{total:1,open:0,missingReasons:0,pending:[]}})});
  await navigate(page,'reviews/part');
  await role(page,'Check current threads').click();
  const dialog=page.getByRole('dialog',{name:'Current PR discussions'});
  await dialog.getByText('No open threads or missing reasons found.').waitFor();
  assert.deepEqual(calls,[{method:'POST',target:'/api/runs/part/discussions/check',data:{}}]);
});

test('thread lookup rejects inconsistent, incomplete and unsafe links without stale results',async t=>{
  const gate={total:2,open:1,missingReasons:1};
  const state=history(run('r',42,1,{gateConclusion:'action_required',discussionGate:gate}));
  state.system.discussionChecks=true;
  const thread={root:'11',open:true,missingReason:true,outdated:false};
  const malformed=[
    {...gate,pending:[]},{...gate,total:1,pending:[thread]},
    {...gate,pending:[{...thread,root:'12#outside'}]},
    {...gate,pending:[{...thread,root:11}]},
    {...gate,pending:[{...thread,open:'no'}]},
    {...gate,open:2,missingReasons:2,pending:[thread,thread]}
  ];
  const responses=[{json:{...gate,pending:[thread]}},...malformed.map(json=>({json})),
    {status:502,json:{error:'raw response detail'}}];
  const {page}=await session(t,{state,respond:()=>responses.shift()});
  await navigate(page,'reviews/r');
  const check=role(page,'Check current threads');
  await check.waitFor();
  await check.click();
  const dialog=page.getByRole('dialog',{name:'Current PR discussions'});
  await dialog.getByRole('listitem').waitFor();
  const refresh=role(dialog,'Check again');
  for (let i=0;i<=malformed.length;i++) {
    await refresh.click();
    await dialog.getByText(/Could not verify all Argus threads/).waitFor();
    assert.equal(await dialog.getByRole('listitem').count(),0);
    assert.doesNotMatch(await dialog.innerHTML(),/outside|raw response detail|discussion_r/);
  }
  assert.equal(responses.length,0);
  await role(dialog,'Done').click();
  await dialog.waitFor({state:'hidden'});
});

test('thread lookup pages locally, closes on navigation and stays off for archived reports',async t=>{
  const gate={total:15,open:15,missingReasons:0};
  const state=history(run('open',42,1,{gateConclusion:'action_required',discussionGate:gate}),
    run('past',43,2,{pullState:'merged',gateConclusion:'action_required',discussionGate:gate}));
  state.system.discussionChecks=true;
  const pending=Array.from({length:15},(_,i)=>({root:String(100+i),open:true,missingReason:false,outdated:false}));
  const {page,calls}=await session(t,{state,respond:()=>({json:{...gate,pending}})});
  const check=role(page,'Check current threads');
  await navigate(page,'reviews/open');
  await check.click();
  const dialog=page.getByRole('dialog',{name:'Current PR discussions'});
  const more=role(dialog,'Show more threads');
  await more.waitFor();
  assert.equal(await dialog.getByRole('link').count(),10);
  await more.focus();
  await page.keyboard.press('Enter');
  assert.equal(await dialog.getByRole('link').count(),15);
  assert.equal(await page.evaluate(()=>document.activeElement.innerText.trim()),'Thread 11');
  assert.equal(await more.count(),0);
  await navigate(page,'reviews/past');
  await dialog.waitFor({state:'hidden'});
  await heading(page,'Archived report').waitFor();
  assert.equal(await check.count(),0);
  assert.deepEqual(calls,[{method:'POST',target:'/api/runs/open/discussions/check',data:{}}]);
});

test('unavailable discussion checks block, cleared checks pass and older reports omit the check', async t=>{
  const clear={total:2,open:0,missingReasons:0};
  const state=history(
    run('unavailable',21,1,{discussionGate:{...clear,unavailable:true}}),
    run('open',22,2,{discussionGate:{...clear,open:1}}),
    run('missing',23,3,{discussionGate:{...clear,missingReasons:1}}),
    run('clear',24,4,{discussionGate:clear}),
    run('none',25,5,{discussionGate:{...clear,total:0}}),
    run('invalid',26,6,{repo:'Lyra/..',discussionGate:{open:0}}),
    run('legacy',27,7,{gateConclusion:'success'}));
  const {page,calls}=await session(t,{state});
  const gate=page.getByRole('region',{name:'PR discussion requirements'});
  const files=link(gate,'View changed files on GitHub');
  for (const id of ['unavailable','open','missing']) {
    await navigate(page,'reviews/'+id);
    await gate.getByText('Blocked',{exact:true}).waitFor();
    assert.equal(await files.count(),1);
    assert.doesNotMatch(await gate.innerText(),/both groups/);
    if (id==='unavailable') {
      assert.match(await gate.innerText(),/could not verify.*Check GitHub access and run the review again/);
      assert.doesNotMatch(await gate.innerText(),/0 open|Passed/);
    }
  }
  for (const id of ['clear','none']) {
    await navigate(page,'reviews/'+id);
    await gate.getByText('Passed',{exact:true}).waitFor();
    assert.match(await gate.innerText(),/0 open · 0 missing a valid reason/);
    assert.equal(await files.count(),0);
  }
  await navigate(page,'reviews/invalid');
  await gate.getByText('Blocked',{exact:true}).waitFor();
  assert.equal(await files.count(),0);
  assert.equal(await link(page,'GitHub').count(),0);
  await navigate(page,'reviews/legacy');
  assert.equal(await gate.count(),0);
  await heading(page,'Merge check').waitFor();
  assert.deepEqual(calls,[]);
});

test('navigation works collapsed, color follows the system when chosen and only display choices persist',async t=>{
  const {page,calls}=await session(t,{state:history(run('review',13,1))});
  const theme=page.getByRole('combobox',{name:'Color theme'});
  const background=()=>page.evaluate(()=>getComputedStyle(document.body).backgroundColor);
  const dark=await background();
  await theme.selectOption('light');
  const light=await background();
  assert.notEqual(light,dark);
  await theme.selectOption('system');
  for (const [colorScheme,expected] of [['dark',dark],['light',light]]) {
    await page.emulateMedia({colorScheme});
    await page.waitForFunction(color=>getComputedStyle(document.body).backgroundColor===color,expected);
  }
  await theme.selectOption('light');
  await role(page,'Collapse sidebar').click();
  await link(page,'Projects').click();
  await heading(page,'Projects').waitFor();
  await page.reload();
  await role(page,'Expand sidebar').click();
  assert.equal(await theme.inputValue(),'light');
  await page.evaluate(axe.source);
  for (const target of ['overview','reviews','reviews/review','projects/p1','map','memory','settings']) {
    await navigate(page,target);
    for (const width of [320,1001,1360]) {
      await page.setViewportSize({width,height:800});
      assert.deepEqual(await auditLayout(page),[],target+' at '+width);
    }
  }
  await page.setViewportSize({width:370,height:750});
  await role(page,'Open navigation').click();
  const drawer=page.getByRole('dialog');
  await drawer.getByLabel('Color theme').selectOption('dark');
  await role(drawer,'Sign out').click();
  await heading(page,'Sign in to Argus').waitFor();
  assert.deepEqual(await page.evaluate(()=>({...localStorage})),{'argus.theme':'dark','argus.sidebar':'open'});
  assert.equal(await background(),dark);
  assert.deepEqual(calls,[]);
});

test('when storage is unavailable the sidebar and theme work, and a phone still shows the selected organization',async t=>{
  const state=fixture();
  const org='Blue-moon-workspace-with-a-long-name';
  state.projects[0].repo=org+'/demo';
  const {page,calls}=await session(t,{state});
  await page.addInitScript(()=>Object.defineProperty(window,'localStorage',{get(){throw new Error('Storage disabled');}}));
  await page.reload();
  await page.getByLabel('Color theme').selectOption('light');
  await role(page,'Collapse sidebar').click();
  await page.getByLabel('Organization').selectOption(org);
  await role(page,'Expand sidebar').waitFor();
  assert.equal(await page.getByLabel('Color theme').inputValue(),'light');
  await page.setViewportSize({width:320,height:680});
  const switcher=role(page,'Open navigation for '+org);
  await switcher.waitFor();
  assert.equal(await page.evaluate(()=>document.body.scrollWidth),320);
  await switcher.click();
  await page.getByRole('dialog').getByLabel('Organization').selectOption('');
  await switcher.waitFor({state:'hidden'});
  assert.deepEqual(calls,[]);
});

function outcomeHistory() {
  const state = fixture();
  const now = new Date().toISOString();
  const current = {repo:state.projects[0].repo,projectId:'p1',id:'review',number:42,reason:'manual',
    createdAt:now,startedAt:now,finishedAt:now,head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',
    status:'completed',team:8,depth:'standard',gateConclusion:'failure',
    coverage:{verified:2,paths:2,started:1,planned:1},
    policyFailures:[{name:'Include tests',path:'orders.go',reason:'No matching tests changed.'}],
    findings:[
      {title:'Receipt date',category:'Display',severity:'low',path:'receipts.go',line:4,confirms:2},
      {title:'Repeat order',category:'Data integrity',severity:'high',path:'orders.go',line:9,confirms:3},
      {title:'Invoice total',category:'Data integrity',severity:'medium',path:'invoice.go',line:21,confirms:2}
    ],feedback:[{index:1,outcome:'follow_up',updatedAt:now}]};
  state.runs = [current,{...current,id:'old',createdAt:new Date(Date.now()-60000).toISOString(),head:'c'.repeat(40)}];
  return state;
}

test('private follow-ups surface earlier reviews and preserve the exact rated finding after sorting',async t=>{
  const state=outcomeHistory();
  state.system.pullStatus=true;
  const [current,old]=state.runs;
  current.pullState=old.pullState='open';
  current.feedback=[];
  old.feedback=[{index:0,outcome:'follow_up'},{index:1,outcome:'helpful'}];
  state.runs.push({...old,id:'closed',number:9,pullState:'merged',projectId:'p2',repo:'Atlas/client'});
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target==='/api/projects/p1/runs/old/feedback') old.feedback[0].outcome=call.data.outcome;
  }});
  await navigate(page,'reviews');
  assert.deepEqual(await ids(page),['review']);
  const tab=role(page,'Follow-ups');
  assert.equal(await tab.count(),1);
  await tab.click();
  assert.equal(new URL(page.url()).hash,'#/reviews?scope=followups');
  assert.deepEqual(await ids(page),['old','closed']);
  await row(page,'closed').getByText('PR merged').waitFor();
  await row(page,'old').getByText('1 follow-up',{exact:true}).waitFor();
  await row(page,'old').getByText('Receipt date',{exact:true}).waitFor();
  await row(page,'old').getByText('Low',{exact:true}).waitFor();
  await page.getByLabel('Search runs').fill('orders.go');
  await heading(page,'No matching runs').waitFor();
  await role(page,'Clear filters').click();
  await page.getByLabel('Outcome',{exact:true}).selectOption('critical');
  assert.deepEqual(await ids(page),[]);
  await role(page,'Clear filters').click();
  assert.equal(new URL(page.url()).hash,'#/reviews?scope=followups');
  await page.getByLabel('Organization').selectOption('Lyra');
  await row(page,'closed').waitFor({state:'detached'});
  assert.deepEqual(await ids(page),['old']);
  await page.setViewportSize({width:320,height:760});
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await row(page,'old').locator('a.row-link').click();
  await heading(page,'Earlier review').waitFor();
  const rating=page.getByLabel('Private rating');
  assert.equal(await rating.inputValue(),'follow_up');
  const visible=page.locator('#saved-findings li:visible');
  assert.equal(await visible.count(),1);
  await visible.getByText('Receipt date').waitFor();
  await role(visible,'Edit feedback').click();
  const dialog=page.getByRole('dialog',{name:'Finding feedback'});
  await dialog.getByText(/Reviews.*Follow-ups/).waitFor();
  await dialog.getByLabel('Rating').selectOption('incorrect');
  await dialog.getByText(/misunderstood/i).waitFor();
  await role(dialog,'Save feedback').click();
  await dialog.waitFor({state:'hidden'});
  assert.equal(await rating.inputValue(),'');
  assert.equal(await visible.count(),3);
  await link(page,'Follow-ups').click();
  await heading(page,'No follow-ups').waitFor();
  assert.equal(await tab.getAttribute('aria-pressed'),'true');
  assert.equal(await row(page,'closed').count(),0);
  assert.deepEqual(calls,[{method:'POST',target:'/api/projects/p1/runs/old/feedback',
    data:{head:old.head,index:0,outcome:'incorrect'}}]);
});

test('private follow-ups work without PR status tracking and never become a filter on a direct report',async t=>{
  const state=outcomeHistory();
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews');
  assert.equal(await role(page,'Follow-ups').count(),1);
  await role(page,'Follow-ups').click();
  assert.deepEqual(await ids(page),['review','old']);
  await row(page,'review').locator('a.row-link').click();
  await role(page,'Clear finding filters').click();
  assert.equal(await page.locator('#saved-findings li:visible').count(),3);
  await link(page,'Follow-ups').click();
  await role(page,'All runs').click();
  await row(page,'old').locator('a.row-link').click();
  assert.equal(await page.getByLabel('Private rating').inputValue(),'');
  assert.deepEqual(calls,[]);
});

test('search, severity and private ratings compose without changing original finding indices',async t=>{
  const state=outcomeHistory();
  const {page,calls}=await session(t,{state,respond:call=>{
    if(call.target.endsWith('/feedback')) state.runs[0].feedback.push({index:call.data.index,outcome:call.data.outcome});
  }});
  await navigate(page,'reviews/review');
  const search=page.getByLabel('Search findings');
  const rating=page.getByLabel('Private rating');
  const severity=page.getByLabel('Finding severity');
  const visible=page.locator('#saved-findings li:visible');
  await search.fill('integrity INVOICE.go');
  assert.equal(await visible.count(),1);
  await severity.selectOption('high');
  assert.equal(await visible.count(),0);
  await page.getByText('No findings match both filters.').waitFor();
  await role(page,'Clear finding filters').click();
  assert.equal(await visible.count(),3);
  await rating.selectOption('follow_up');
  await visible.getByText('Repeat order').waitFor();
  await rating.selectOption('unrated');
  await severity.selectOption('low');
  await visible.getByText('Receipt date').waitFor();
  await search.fill('receipts.go');
  await role(visible,'Rate finding').click();
  const dialog=page.getByRole('dialog');
  await dialog.getByLabel('Rating').selectOption('helpful');
  await role(dialog,'Save feedback').click();
  await dialog.waitFor({state:'hidden'});
  assert.equal(calls.length,1);
  assert.equal(calls[0].data.index,0);
  assert.equal(await visible.count(),0);
  assert.equal(await search.inputValue(),'receipts.go');
  assert.equal(page.url().includes('receipts'),false);
  assert.equal(await page.evaluate(()=>localStorage.length+sessionStorage.length),0);
  await role(page,'Clear finding filters').click();
  assert.equal(await visible.count(),3);
  await visible.last().getByText('Helpful').waitFor();
});

test('clearing the last rating removes its filter and preserves a separate search',async t=>{
  const state=outcomeHistory();
  const {page,calls}=await session(t,{state,respond:call=>{
    if(call.target.endsWith('/feedback') && call.data.outcome==='clear') state.runs[0].feedback=[];
  }});
  await navigate(page,'reviews/review');
  await page.getByLabel('Search findings').fill('integrity');
  await page.getByLabel('Private rating').selectOption('follow_up');
  const visible=page.locator('#saved-findings li:visible');
  assert.equal(await visible.count(),1);
  await role(visible,'Edit feedback').click();
  const dialog=page.getByRole('dialog');
  await dialog.getByLabel('Rating').selectOption('clear');
  await role(dialog,'Save feedback').click();
  await dialog.waitFor({state:'hidden'});
  await page.getByLabel('Private rating').waitFor({state:'detached'});
  assert.equal(await visible.count(),2);
  assert.equal(calls.length,1);
  assert.equal(calls[0].data.index,1);
});

test('the report separates execution from the check, and jumps to the evidence for this revision', async t => {
  const state=outcomeHistory();
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/review');
  const summary=page.getByRole('region',{name:'Review outcome'});
  await heading(summary,'Merge check failed').waitFor();
  assert.equal(await page.locator('.heading .badge.green').count(),0);
  assert.ok(await page.locator('#saved-findings').evaluate(el=>el.getBoundingClientRect().top<innerHeight));
  await role(summary,'1 unmet rule').click();
  assert.equal(await page.evaluate(()=>document.activeElement.querySelector('h2').textContent),'Safeguard failures');
  assert.equal(new URL(page.url()).hash,'#/reviews/review');
  await navigate(page,'reviews/old');
  await heading(summary,'Earlier review').waitFor();
  await link(summary,'View latest review').click();
  await heading(summary,'Merge check failed').waitFor();
  assert.deepEqual(calls,[]);
});

test('an earlier review explains the difference between replies and usable assessments',async t=>{
  const state=fixture();
  const message='A model group returned too few usable independent reviews.';
  const failed=run('short',41,10,{status:'failed',gateConclusion:'action_required',message,
    team:16,teams:[{requested:8,responded:8,usable:8},{requested:8,responded:8,usable:1}],
    coverage:{paths:1,verified:0,started:1,planned:1}});
  state.runs=[failed,
    {...failed,id:'missing',number:42,team:8,teams:[{requested:8,responded:6,usable:6}]},
    {...failed,id:'old',number:43,pullState:'closed'},
    {...failed,id:'counts',number:44,teams:[{requested:16,responded:7,usable:9}]},
    {...failed,id:'different',number:45,message:'The review stopped.'},
    {...failed,id:'parallel',number:46,coverage:{...failed.coverage,parallel:true}},
    {...failed,id:'split',number:47,coverage:{...failed.coverage,started:2,planned:2}},
    {...failed,id:'shortage',number:48,status:'partial',message:'Verified 0 of 1 changed paths.',
      coverage:{...failed.coverage,parallel:true,rejected:1,ballots:{valid:6}}}];
  const {page,calls}=await session(t,{state,width:320});
  const summary=page.getByRole('region',{name:'Review outcome'});
  await navigate(page,'reviews/short');
  await heading(summary,'Too few usable reviews').waitFor();
  assert.match(await summary.innerText(),/All 16 reviewers replied.*9 of the 16 assessments.*individual rejection reasons/);
  await summary.getByText(/Run again to preview/).waitFor();
  assert.equal(await page.getByText(message,{exact:true}).count(),0);
  assert.equal(await summary.getByRole('button',{name:'1 file unverified'}).count(),1);
  await role(summary,'GitHub · Action required').click();
  assert.equal(await page.evaluate(()=>document.activeElement.querySelector('h2').textContent),'Merge check');
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/missing');
  assert.match(await summary.innerText(),/6 of 8 reviewers replied.*6 of the 8 assessments/);
  assert.doesNotMatch(await summary.innerText(),/individual rejection/);
  await navigate(page,'reviews/old');
  await heading(summary,'Archived report').waitFor();
  assert.match(await summary.innerText(),/All 16 reviewers replied/);
  assert.doesNotMatch(await summary.innerText(),/Run again/);
  for(const id of ['counts','different','parallel','split']) {
    await navigate(page,'reviews/'+id);
    await heading(summary,'Review failed').waitFor();
    assert.doesNotMatch(await summary.innerText(),/reviewers replied/);
  }
  await navigate(page,'reviews/shortage');
  await summary.getByText(/1 pass fell short of independent verification/).waitFor();
  assert.doesNotMatch(await summary.innerText(),/16 assessments/);
  assert.deepEqual(calls,[]);
});

test('a failed review without findings is not counted as a clean result and local list search survives return',async t=>{
  const state=outcomeHistory();
  Object.assign(state.runs[0],{status:'failed',findings:[],policyFailures:[],gateConclusion:'',feedback:[]});
  const {page}=await session(t,{state});
  await navigate(page,'reviews');
  await page.getByLabel('Search runs').fill('merchant');
  const row=page.locator('tbody tr').first();
  assert.equal(await row.locator('td').nth(2).innerText(),'—');
  await row.locator('a.row-link').click();
  await heading(page,'Review failed').waitFor();
  await link(page,'All runs').click();
  assert.equal(await page.getByLabel('Search runs').inputValue(),'merchant');
  assert.equal(await page.evaluate(()=>document.activeElement.hash),'#/reviews/review');
  assert.equal(page.url().includes('merchant'),false);
});

test('file history separates path and line matches, ties feedback to original indices and stays local',async t=>{
  const location={path:'src/price bands.ts',line:12,category:'Behavior',severity:'medium',title:'Incorrect total',confirms:3};
  const earlier=(id,patch={})=>run(id,18,10,{head:'c'.repeat(40),findings:[location],...patch});
  const current=run('current',32,2,{findings:[location]});
  const discussion='https://github.com/Lyra/merchant/pull/18#discussion_r44';
  const state=history(
    run('after',45,1,{findings:[location]}),current,
    earlier('older',{findings:[{...location,path:'other.ts'},{...location,title:'Round at checkout',line:9}],
      feedback:[{index:0,outcome:'helpful'},{index:1,outcome:'incorrect'}],
      githubReport:{syncedAt:current.createdAt,threads:[{index:1,url:discussion,resolved:true}]}}),
    run('recheck',32,11,{head:'c'.repeat(40),status:'partial',findings:[{...location,title:'Unit totals'}],
      githubReport:{syncedAt:current.createdAt,threads:[{index:0,url:discussion}]}}),
    earlier('wrong-project',{projectId:'p2'}),earlier('wrong-repo',{repo:'Lyra/new'}),
    earlier('other-visibility',{restricted:true}),
    earlier('concurrent',{finishedAt:new Date().toISOString()}),
    earlier('failed',{status:'failed'}),
    earlier('weak',{depth:'deep',findings:[{...location,confirms:2}]}),
    earlier('case-sensitive',{findings:[{...location,path:'src/Price bands.ts'}]}));
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/current');
  const button=role(page,'File history · 2');
  await button.click();
  const dialog=page.getByRole('dialog',{name:'File history'});
  const list=dialog.getByRole('listitem');
  const filter=dialog.getByRole('combobox',{name:'Filter earlier findings'});
  assert.equal(await list.count(),2);
  assert.match(await list.first().innerText(),/Round at checkout/);
  assert.match(await list.first().innerText(),/Incorrect/);
  assert.match(await list.first().innerText(),/Resolved as of/);
  assert.doesNotMatch(await dialog.innerText(),/Helpful/);
  assert.equal(await link(dialog,'Line 9').getAttribute('href'),'https://github.com/Lyra/merchant/blob/'+'c'.repeat(40)+'/src/price%20bands.ts#L9');
  assert.equal(await link(dialog,'Open discussion').getAttribute('href'),discussion);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const key of ['pr','line']) {
    await filter.selectOption(key);
    assert.equal(await list.count(),1);
    assert.match(await list.innerText(),/Unit totals/);
    assert.match(await list.innerText(),/Same line number/);
    assert.equal(await link(dialog,'Open discussion').count(),0);
  }
  await filter.selectOption('feedback');
  assert.equal(await list.count(),1);
  assert.match(await list.innerText(),/Round at checkout/);
  await link(dialog,'PR #18').click();
  await dialog.waitFor({state:'detached'});
  assert.equal(new URL(page.url()).hash,'#/reviews/older?finding=2');
  assert.match(await page.locator('#saved-findings li:focus').innerText(),/Round at checkout/);
  assert.deepEqual(calls,[]);
});

test('file history pages long lists, supports an empty filter and returns focus on Escape',async t=>{
  const item={path:'lib/'+('longpath'.repeat(22))+'.ts',line:36,category:'Behavior',title:'Update rounding rules',severity:'low',confirms:2};
  const state=history(run('current',30,1,{findings:[item]}),
    ...Array.from({length:17},(_,i)=>run('old'+i,28-i,5+i,{findings:[{...item,line:37+i}]})));
  const {page}=await session(t,{state,width:360});
  await navigate(page,'reviews/current');
  const trigger=role(page,'File history · 17');
  await trigger.focus();
  await page.keyboard.press('Enter');
  const dialog=page.getByRole('dialog',{name:'File history'});
  const rows=dialog.getByRole('listitem');
  assert.equal(await rows.count(),6);
  await role(dialog,'Next').click();
  await dialog.getByText('7–12 of 17').waitFor();
  await role(dialog,'Next').click();
  assert.equal(await rows.count(),5);
  assert.equal(await role(dialog,'Next').isDisabled(),true);
  await role(dialog,'Previous').click();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await dialog.getByRole('combobox').selectOption('line');
  await dialog.getByText('No earlier findings match').waitFor();
  assert.equal(await rows.count(),0);
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'detached'});
  assert.ok(await trigger.evaluate(button=>document.activeElement===button));
});

const inboxPath='reviews?view=findings';
const inboxRows=page=>page.locator('.inbox-row');
const inboxSearch=page=>page.getByRole('searchbox',{name:'Search saved findings'});
const inboxTab=(page,name)=>page.getByRole('group',{name:'Finding views'}).getByRole('button',{name,exact:true});
const inboxFinding=(title,severity='medium',path='src/price.ts',line=12)=>({
  title,severity,path,line,category:'correctness',confirms:3
});
function inboxExample(){
  const now=Date.now();
  const report=(number,age,threads)=>({mode:'threads',shown:threads.length,syncedAt:new Date(now-age*60000).toISOString(),
    threads:threads.map(([index,n,flags])=>({index,url:'https://github.com/Lyra/merchant/pull/'+number+'#discussion_r'+n,...flags}))});
  const current=run('current',12,2,{findings:[
    inboxFinding('Round after applying the discount','low','src/amount.ts',5),
    inboxFinding('A retry can charge twice','critical','src/orders.ts',33),
    inboxFinding('The export loses the last row','high','src/export.ts',8)],
    githubReport:report(12,1,[[1,91,{outdated:true}],[0,92,{resolved:true}]]),gateConclusion:'failure'});
  const older=run('older',12,10,{head:'c'.repeat(40),pullState:'outdated',
    findings:[inboxFinding('Old discount calculation'),inboxFinding('Earlier open conversation','high')],
    githubReport:report(12,6,[[0,92,{}],[1,93,{}]])});
  const closed=run('closed',110,13,{pullState:'merged',findings:[inboxFinding('Verify receipt formatting','medium')],
    githubReport:report(110,4,[[0,96,{}]])});
  closed.feedback=[{index:0,outcome:'follow_up',updatedAt:closed.finishedAt}];
  const delayed=run('delayed',120,5,{pullState:'unknown',status:'partial',unsavedFindings:2,
    findings:[inboxFinding('Missing currency for a transfer','high','src/transfer.ts',77)],
    githubReport:{...report(120,3,[[0,94,{}]]),syncedAt:undefined}});
  const other=run('other',12,9,{projectId:'p2',repo:'Atlas/client',pullState:'open',
    findings:[inboxFinding('Wrong label on mobile','low','ui/cost.ts',17)]});
  const stale=run('stale',13,25,{findings:[inboxFinding('Superseded issue','critical')]});
  const clear=run('clear',13,3,{unresolved:8,unconfirmed:[{path:'hidden.md',line:5}],findings:[],gateConclusion:'success'});
  return history(current,older,closed,delayed,other,stale,clear);
}

test('findings inbox keeps latest reviews, older open discussions and private follow-ups distinct',async t=>{
  const {page,calls}=await session(t,{state:inboxExample()});
  await navigate(page,'reviews');
  await link(page,'Findings').click();
  await heading(page,'Findings').waitFor();
  assert.equal(new URL(page.url()).hash,'#/'+inboxPath);
  assert.equal(await inboxRows(page).count(),5);
  assert.match(await page.locator('main').innerText(),/2 findings exceeded the saved report limit/);
  assert.match(await inboxRows(page).first().innerText(),/A retry can charge twice/);
  assert.doesNotMatch(await page.locator('main').innerText(),/Old discount calculation|Verify receipt formatting|Superseded issue|hidden.md/);
  const delayed=inboxRows(page).filter({hasText:'Missing currency'});
  assert.match(await delayed.innerText(),/Partial/);
  assert.match(await delayed.innerText(),/Unsynced/);
  await inboxSearch(page).fill('#12');
  assert.equal(await inboxRows(page).count(),4);
  await inboxSearch(page).fill('https://github.com/Lyra/merchant/pull/12/files?diff=split');
  assert.equal(await inboxRows(page).count(),3);
  await inboxSearch(page).fill('orders.ts:33');
  assert.equal(await inboxRows(page).count(),1);
  await inboxSearch(page).fill('');
  await inboxTab(page,'Open discussions').click();
  assert.equal(await inboxRows(page).count(),2);
  assert.match(await page.locator('main').innerText(),/Earlier open conversation/);
  assert.doesNotMatch(await page.locator('main').innerText(),/Old discount calculation|Missing currency|Verify receipt/);
  const charge=inboxRows(page).filter({hasText:'A retry can charge twice'});
  assert.match(await charge.innerText(),/Outdated/);
  assert.equal(await charge.getByRole('link',{name:'Open discussion'}).getAttribute('href'),
    'https://github.com/Lyra/merchant/pull/12#discussion_r91');
  await inboxTab(page,'Follow-ups').click();
  assert.equal(await inboxRows(page).count(),1);
  assert.match(await inboxRows(page).first().innerText(),/Verify receipt formatting/);
  assert.match(await inboxRows(page).first().innerText(),/Merged/);
  await inboxTab(page,'All saved').click();
  assert.equal(await inboxRows(page).count(),9);
  await page.getByLabel('Organization',{exact:true}).first().selectOption('Atlas');
  await link(page,'Wrong label on mobile').waitFor();
  assert.equal(await inboxRows(page).count(),1);
  assert.equal(calls.length,0);
});

test('findings inbox restores search and keyboard focus after jumping to the exact unsorted finding',async t=>{
  const {page,calls}=await session(t,{state:inboxExample()});
  await navigate(page,inboxPath);
  const query='discount amount.ts';
  await inboxSearch(page).fill(query);
  const target=link(page,'Round after applying the discount');
  assert.equal(await target.getAttribute('href'),'#/reviews/current?finding=1');
  assert.equal(await link(page,'src/amount.ts:5').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+'a'.repeat(40)+'/src/amount.ts#L5');
  await target.press('Enter');
  const focused=page.locator('#saved-findings li:focus');
  assert.match(await focused.innerText(),/Round after applying the discount/);
  assert.equal(await focused.evaluate(el=>el.getBoundingClientRect().top < innerHeight),true);
  await link(page,'Findings').click();
  await target.waitFor();
  assert.equal(await inboxSearch(page).inputValue(),query);
  assert.ok(await target.evaluate(a=>document.activeElement===a));
  await target.click();
  await focused.waitFor();
  await page.goBack();
  await target.waitFor();
  assert.equal(await inboxSearch(page).inputValue(),query);
  await page.goForward();
  await focused.waitFor();
  await page.goBack();
  await target.waitFor();
  assert.equal(await inboxSearch(page).inputValue(),query);
  assert.equal(new URL(page.url()).hash,'#/'+inboxPath);
  assert.ok(!await page.evaluate(text=>JSON.stringify([history.state,localStorage,sessionStorage]).includes(text),query));
  await navigate(page,'reviews/current?finding=45');
  await page.getByText(/This finding is unavailable/).waitFor();
  assert.equal(await focused.count(),0);
  await navigate(page,'reviews/current?finding=1abc');
  assert.equal(await focused.count(),0);
  assert.deepEqual(calls,[]);
});

test('findings inbox rates only the chosen occurrence and does not move private feedback to a rerun',async t=>{
  const state=inboxExample();
  const current=state.runs.find(r=>r.id==='current');
  state.runs.push(run('copy',12,20,{findings:[...current.findings]}));
  const {page,calls}=await session(t,{state,respond:({data})=>{
    current.feedback=data.outcome==='clear'?[]:[{index:data.index,outcome:data.outcome,updatedAt:current.finishedAt}];
  }});
  await navigate(page,inboxPath);
  await page.getByLabel('Finding severity',{exact:true}).selectOption('critical');
  assert.equal(await inboxRows(page).count(),1);
  const charge=inboxRows(page).filter({hasText:'A retry can charge twice'});
  await role(charge,'Rate finding').click();
  const dialog=page.getByRole('dialog',{name:'Finding feedback'});
  await dialog.getByLabel('Rating',{exact:true}).selectOption('follow_up');
  await role(dialog,'Save feedback').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(calls,[{method:'POST',target:'/api/projects/p1/runs/current/feedback',
    data:{index:1,head:current.head,outcome:'follow_up'}}]);
  await inboxTab(page,'All saved').click();
  await inboxSearch(page).fill('charge twice');
  assert.equal(await charge.count(),2);
  await page.getByLabel('Private rating',{exact:true}).selectOption('follow_up');
  assert.equal(await charge.count(),1);
  await role(charge,'Edit feedback').click();
  await dialog.getByLabel('Rating',{exact:true}).selectOption('clear');
  await role(dialog,'Save feedback').click();
  await dialog.waitFor({state:'hidden'});
  await page.getByText('No matches',{exact:true}).waitFor();
  await role(page,'Clear filters').click();
  assert.equal(await charge.count(),2);
  assert.equal(calls.length,2);
  assert.deepEqual(calls[1].data,{index:1,head:current.head,outcome:'clear'});
});

test('findings inbox keeps missing details, failed reruns and unverified discussion links out of open work',async t=>{
  const wrong={url:'https://github.com/Lyra/merchant/pull/2#discussion_r1',index:0};
  const state=history(
    run('old',1,60,{findings:[inboxFinding('Unverified discussion')],githubReport:{threads:[wrong],syncedAt:new Date().toISOString()}}),
    run('failed',1,1,{status:'failed',findings:[inboxFinding('Incomplete result')]}),
    run('queued',2,2,{status:'queued',finishedAt:null}),
    run('missing',3,3,{findings:null}),
    run('unknown',4,4,{projectId:'gone',findings:[inboxFinding('Unregistered')]}),
    run('renamed',5,5,{repo:'Lyra/other',findings:[inboxFinding('Wrong project')]})
  );
  const {page,calls}=await session(t,{state});
  await navigate(page,inboxPath);
  assert.equal(await inboxRows(page).count(),0);
  assert.match(await page.locator('main').innerText(),/1 review pending\. Results unavailable for 2 runs/);
  await inboxTab(page,'Open discussions').click();
  assert.equal(await inboxRows(page).count(),0);
  await inboxTab(page,'All saved').click();
  assert.equal(await inboxRows(page).count(),1);
  assert.match(await inboxRows(page).first().innerText(),/Unverified discussion/);
  assert.equal(await link(page,'Open discussion').count(),0);
  assert.deepEqual(calls,[]);
});

test('findings inbox bounds long reports and stays usable with narrow light and dark layouts',async t=>{
  const many=Array.from({length:80},(_,i)=>inboxFinding('Calculation '+i,'medium','src/'+('orders'.repeat(24))+'.ts',i+1));
  const {page,calls}=await session(t,{state:history(run('many',120,2,{findings:many}))});
  await page.getByLabel('Color theme').selectOption('system');
  await page.setViewportSize({width:320,height:828});
  await navigate(page,inboxPath);
  assert.equal(await inboxRows(page).count(),12);
  await role(page,'Next').click();
  const middle=link(page,'Calculation 13');
  await middle.click();
  await link(page,'Findings').click();
  await middle.waitFor();
  assert.ok(await middle.evaluate(el=>el===document.activeElement));
  await role(page,'Previous').click();
  await link(page,'Calculation 0').waitFor();
  await inboxSearch(page).fill('Calculation ts:80');
  assert.equal(await inboxRows(page).count(),1);
  await page.evaluate(axe.source);
  for (const colorScheme of ['dark','light']){
    await page.emulateMedia({colorScheme});
    await page.waitForFunction(scheme=>document.documentElement.dataset.scheme===scheme,colorScheme);
    assert.equal(await page.evaluate(()=>getComputedStyle(document.querySelector('.mobile-brand .brand span')).color===
      getComputedStyle(document.body).color),true);
    assert.deepEqual(await auditLayout(page),[]);
  }
  assert.equal(calls.length,0);
});

test('findings inbox shortcuts locate a single occurrence from the keyboard inside the chosen organization',async t=>{
  const state=inboxExample();
  const {page,calls}=await session(t,{state});
  await page.getByLabel('Organization',{exact:true}).first().selectOption('Lyra');
  await page.keyboard.press('Control+k');
  const query=page.getByLabel('Search console');
  const results=page.getByRole('dialog',{name:'Search'}).locator('.result');
  await query.fill('Wrong label on mobile');
  assert.equal(await results.count(),0);
  await query.fill('orders.ts:33 #120');
  assert.equal(await results.count(),0);
  await query.fill('round orders.ts:33');
  assert.equal(await results.count(),0);
  await query.fill('twice orders.ts:33 #12');
  assert.equal(await results.count(),1);
  assert.equal(await results.first().getAttribute('href'),'#/reviews/current?finding=2');
  assert.match(await results.first().innerText(),/src\/orders.ts:33/);
  await query.press('Enter');
  assert.match(await page.locator('#saved-findings li:focus').innerText(),/A retry can charge twice/);
  await page.keyboard.press('Control+k');
  await query.fill('findings');
  await query.press('Enter');
  await page.getByRole('heading',{name:'Findings',level:1}).waitFor();
  assert.equal(await inboxRows(page).count(),4);
  assert.deepEqual(calls,[]);
});

test('findings inbox retains active mobile choices and recovers if a result is deleted',async t=>{
  const state=inboxExample();
  const {page,calls}=await session(t,{state,width:375,respond:({target})=>{
    if (target.endsWith('/delete')) state.runs=state.runs.filter(r=>r.id!=='current');
  }});
  await navigate(page,inboxPath);
  const controls=role(page,'Filters');
  const project=page.getByLabel('Repository',{exact:true});
  assert.equal(await project.isVisible(),false);
  await controls.click();
  await project.selectOption('p1');
  await page.getByLabel('Finding severity',{exact:true}).selectOption('high');
  await page.getByLabel('Sort findings',{exact:true}).selectOption('oldest');
  await controls.click();
  assert.equal(await inboxRows(page).count(),2);
  assert.match(await inboxRows(page).first().innerText(),/Missing currency/);
  await role(page,'Remove Oldest first').click();
  assert.match(await inboxRows(page).first().innerText(),/The export loses/);
  await role(page,'Remove High').click();
  await inboxSearch(page).fill('amount.ts');
  await link(page,'Round after applying the discount').click();
  await role(page,'Delete run').click();
  await role(confirmation(page),'Delete run').click();
  await heading(page,'Findings').waitFor();
  assert.equal(await inboxSearch(page).inputValue(),'amount.ts');
  assert.equal(await inboxRows(page).count(),0);
  assert.ok(await inboxSearch(page).evaluate(el=>el===document.activeElement));
  await role(page,'Clear filters').click();
  await link(page,'Wrong label on mobile').waitFor();
  assert.deepEqual(calls,[action('current')]);
});

function matchingExample(){
  const location=(title,line=12)=>inboxFinding(title,'medium','src/price.ts',line);
  const fresh=inboxFinding('A new rounding error','critical','src/sums.ts',42);
  const older=(id,prior)=>[{runId:id,pairs:[[0,prior]]}];
  const observed=(id,minutes,sha,findings,fields={})=>run(id,77,minutes,{
    head:sha.repeat(40),findings,summaryComplete:true,...fields
  });
  const prior=observed('earliest',45,'d',[fresh,location('Discount is applied before tax',9)],{
    feedback:[{index:0,outcome:'helpful'},{index:1,outcome:'incorrect'}],
    githubReport:{syncedAt:new Date().toISOString(),threads:[
      {index:1,resolved:true,url:'https://github.com/Lyra/merchant/pull/77#discussion_r44'}]}
  });
  return history(
    observed('current',1,'a',[location('Check the order of operations'),fresh],{earlierFindings:older('second',0)}),
    observed('clean',6,'e',[]),
    observed('second',20,'c',[location('Tax may be calculated too soon')],{earlierFindings:older('earliest',1)}),
    run('other',78,30,{findings:[location('Another PR touched this path')]}),prior);
}

test('earlier matches use original finding indices and show ratings and discussions only on their own revision',async t=>{
  const state=matchingExample();
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,inboxPath);
  const seen=inboxTab(page,'Seen before');
  await seen.click();
  assert.equal(await inboxRows(page).count(),1);
  const name='Seen in 2 earlier reviews Previously marked Incorrect';
  const entry=role(page,name);
  await entry.press('Enter');
  const dialog=page.getByRole('dialog',{name:'File history'});
  const list=dialog.getByRole('listitem');
  const filter=dialog.getByRole('combobox',{name:'Filter earlier findings'});
  assert.equal(await filter.inputValue(),'matching');
  await dialog.getByText('Discussion context was off for this review.').waitFor();
  assert.equal(await list.count(),2);
  assert.match(await list.first().innerText(),/Tax may be calculated too soon/);
  assert.match(await list.first().innerText(),/Same source line/);
  assert.match(await list.last().innerText(),/Possible move/);
  assert.match(await list.last().innerText(),/Incorrect/);
  assert.match(await list.last().innerText(),/Resolved as of/);
  assert.doesNotMatch(await dialog.innerText(),/Another PR|Helpful/);
  assert.equal(await link(dialog,'Open discussion').getAttribute('href'),
    'https://github.com/Lyra/merchant/pull/77#discussion_r44');
  assert.equal(await link(list.last(),'PR #77').getAttribute('href'),'#/reviews/earliest?finding=2');
  await filter.selectOption('file');
  assert.equal(await list.count(),3);
  assert.doesNotMatch(await dialog.innerText(),/context was off/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.keyboard.press('Escape');
  assert.equal(await entry.evaluate(el=>el===document.activeElement),true);
  await link(page,'Check the order of operations').click();
  const focused=page.locator('#saved-findings li:focus');
  await role(focused,name).waitFor();
  assert.equal(await role(focused,'Rate finding').count(),1);
  assert.equal(await role(focused,'Edit feedback').count(),0);
  assert.equal(await page.locator('#saved-findings li').first().getByRole('button',{name:/Seen in/}).count(),0);
  await role(focused,name).click();
  await link(list.last(),'PR #77').click();
  assert.match(await focused.innerText(),/Discount is applied before tax/);
  assert.equal(await role(focused,'Edit feedback').count(),1);
  assert.equal(calls.length,0);
});

test('earlier matches distinguish disagreeing ratings and refresh when a retained run disappears',async t=>{
  const state=matchingExample();
  state.runs.forEach(run=>{run.discussionContext=true});
  state.runs[0].sources={discussionEnabled:true,decisions:1,searchable:5};
  state.runs[2].feedback=[{index:0,outcome:'helpful'}];
  const {page,calls}=await session(t,{state,width:1060});
  await navigate(page,'reviews/current');
  await role(page,'Seen in 2 earlier reviews Earlier ratings differ').click();
  const dialog=page.getByRole('dialog',{name:'File history'});
  assert.match(await dialog.innerText(),/included 1 maintainer reply.*without identifying which replies/);
  assert.match(await dialog.innerText(),/Incorrect/);
  assert.match(await dialog.innerText(),/Helpful/);
  await role(dialog,'Done').click();
  state.runs.pop();
  await page.reload();
  await role(page,'Seen in 1 earlier review Previously marked Helpful').waitFor();
  assert.doesNotMatch(await page.locator('main').innerText(),/Earlier ratings differ|Previously marked Incorrect/);
  state.runs[0].pullState='merged';
  await page.reload();
  await navigate(page,inboxPath);
  assert.equal(await inboxTab(page,'Seen before').count(),0);
  assert.equal(calls.length,0);
});

test('earlier matches never infer identity from locations and ignore incomplete or inconsistent links',async t=>{
  const state=matchingExample();
  const {page,calls}=await session(t,{state});
  const initial=state.runs[0],prior=state.runs[2];
  for(const patch of [{earlierFindings:undefined},{earlierFindings:[{runId:'second',pairs:[[0,0],[1,0]]}]},
    {earlierFindings:[{runId:'other',pairs:[[0,0]]}]},{baseRef:'other'},{restricted:true},
    {earlierFindings:[{runId:'second',pairs:[['0',0]]}]},
    {head:prior.head.toUpperCase(),findings:[{...initial.findings[0],line:3}]},
    {summaryComplete:false},{base:'d'.repeat(40)},{depth:'survey'},{head:prior.head,findings:[{...initial.findings[0],line:3}]},
    {status:'partial'},{earlierFindings:[{runId:'current',pairs:[[0,0]]}]}]){
    state.runs[0]={...initial,...patch};
    await page.reload();
    await navigate(page,'reviews/current');
    assert.equal(await page.getByRole('button',{name:/Seen in/}).count(),0);
  }
  assert.equal(calls.length,0);
});

test('sample data demonstrates earlier matches without a live request',async t=>{
  const {page,calls}=await session(t,{state:history()});
  await role(page,'Explore sample data').click();
  await navigate(page,inboxPath);
  await inboxTab(page,'Seen before').click();
  await role(page,'Seen in 1 earlier review Previously marked Incorrect').click();
  const dialog=page.getByRole('dialog',{name:'File history'});
  await dialog.getByText('Possible move',{exact:true}).waitFor();
  assert.equal(await link(dialog,'Open discussion').count(),0);
  assert.equal(await role(page,'Rate finding').count(),0);
  assert.equal(calls.length,0);
});

test('earlier matches filter independently of current private ratings and keep conflicts visible',async t=>{
  const state=matchingExample();
  state.runs[2].feedback=[{index:0,outcome:'helpful'}];
  const {page,calls}=await session(t,{state,width:1180});
  await navigate(page,inboxPath);
  const selector=page.getByLabel('Private rating',{exact:true});
  await selector.selectOption('incorrect');
  assert.equal(await inboxRows(page).count(),0);
  for (const value of ['earlier_incorrect','earlier_helpful','earlier_mixed']){
    await selector.selectOption(value);
    assert.equal(await inboxRows(page).count(),1);
    assert.match(await inboxRows(page).innerText(),/Earlier ratings differ/);
  }
  await inboxTab(page,'Seen before').click();
  await link(page,'Check the order of operations').click();
  await link(page,'Findings').click();
  await link(page,'Check the order of operations').waitFor();
  assert.equal(await selector.inputValue(),'earlier_mixed');
  assert.equal(await inboxTab(page,'Seen before').getAttribute('aria-pressed'),'true');
  await selector.selectOption('unrated');
  assert.equal(await inboxRows(page).count(),1);
  await selector.selectOption('earlier_duplicate');
  assert.equal(await inboxRows(page).count(),0);
  await role(page,'Clear filters').click();
  assert.equal(await inboxRows(page).count(),1);
  assert.equal(calls.length,0);
});

test('earlier matches offer a blank evidence note only for eligible private reviews',async t=>{
  const state=matchingExample();
  const {page,calls}=await session(t,{state,width:680});
  await navigate(page,inboxPath);
  const previous='Seen in 2 earlier reviews Previously marked Incorrect';
  const dialog=page.getByRole('dialog',{name:'File history'});
  const write=role(dialog,'Write project memory');
  await role(page,previous).click();
  await write.waitFor();
  await dialog.getByLabel('Filter earlier findings').selectOption('file');
  assert.equal(await write.isVisible(),false);
  await dialog.getByLabel('Filter earlier findings').selectOption('matching');
  await write.click();
  const note=page.getByRole('dialog',{name:'Add memory'});
  assert.equal(await note.getByLabel(/Review note/).inputValue(),'');
  assert.equal(await note.getByLabel(/Evidence files/).inputValue(),'src/price.ts');
  assert.equal(await note.getByLabel('Scope').count(),0);
  assert.match(await note.innerText(),/provider can receive this note once verified/);
  assert.doesNotMatch(await note.innerText(),/Incorrect|Tax may be|Discount is applied/);
  assert.equal(await dialog.isVisible(),false);
  await role(note,'Cancel').click();
  for(const restricted of [true,false]){
    state.projects[0].private=restricted;
    state.runs.forEach(run=>{run.restricted=restricted});
    await page.reload();
    await role(page,previous).click();
    assert.equal(await write.count(),0);
    await role(dialog,'Done').click();
  }
  assert.deepEqual(calls,[]);
});
});
