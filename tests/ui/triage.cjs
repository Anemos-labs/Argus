// All PRs, reports and provider outcomes are fabricated locally. The overview
// uses only local, intercepted status responses for retained PRs.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,role,link,heading,session,auditLayout} = require('./browser.cjs');

const queue = page => page.getByRole('region',{name:'Review queue'});
const reports = page => queue(page).getByRole('list',{name:'Matching PR reports'}).getByRole('link');
const filter = (page,key) => queue(page).locator('#triage-' + key);
const href = id => '#/reviews/' + encodeURIComponent(id);
const ids = page => reports(page).evaluateAll(links => links.map(a => decodeURIComponent(a.getAttribute('href').slice(10))));
const raw = 'private-placeholder';
const rule = {name:raw,path:raw,reason:raw};
const previous = {name:'Dependency manifests and locks',path:raw,reason:raw};
const high = {severity:'high',title:raw,path:raw,category:raw};
const critical = {...high,severity:'critical'};
function run(id,number,minutes,patch={}) {
  const createdAt = new Date(Date.now()-minutes*60000).toISOString();
  return {id,number,repo:'Lyra/merchant',projectId:'p1',status:'completed',createdAt,finishedAt:createdAt,
    depth:'standard',team:8,head:'abcd1234'.repeat(5),base:'b'.repeat(40),baseRef:'main',findings:[],...patch};
}

function history() {
  const data = fixture();
  data.runs = [
    run('earlier',21,98,{policyFailures:[rule],gateConclusion:'failure',findings:[critical]}),
    run('newest',21,7,{gateConclusion:'success',supplyChain:[previous],supplyReviewed:'earlier'}),
    run('independent',21,81,{repo:'Atlas/client',projectId:'p2',supplyChain:[previous],gateConclusion:'failure'}),
    run('pending',22,9,{supplyChain:[previous],supplyInventory:true,gateConclusion:'action_required'}),
    run('rules/old?report',23,11,{policyFailures:[rule,rule],gateConclusion:'failure',findings:[high,critical]}),
    run('risk',24,66*1440,{findings:[high],message:raw,head:raw}),
    run('waiting',25,3,{status:'queued',finishedAt:null}),
    run('active',26,2,{status:'running',finishedAt:null}),
    run('replaced',26,6,{gateConclusion:'failure',supplyChain:[previous]}),
    run('partial',27,4,{status:'partial'}),
    run('baseline',0,1,{status:'failed',gateConclusion:'failure'})
  ];
  return data;
}

test('review queue separates overlapping outcomes and links the exact retained report', async t => {
  const {page,calls} = await session(t,{state:history()});
  const panel = queue(page);
  await panel.getByText('7 of 8 PRs').waitFor();
  const help=role(panel,'How the review queue works');
  assert.equal(await help.getAttribute('aria-expanded'),'false');
  await help.focus();
  await page.keyboard.press('Space');
  assert.equal(await help.getAttribute('aria-expanded'),'true');
  await panel.getByText(/across all dates.*overlap.*current PR status/).waitFor();
  await help.click();
  await panel.getByText(/across all dates.*overlap/).waitFor({state:'hidden'});
  const counts = {all:7,rules:1,checks:3,high:2,incomplete:1,active:2};
  for (const [key,n] of Object.entries(counts)) {
    assert.equal(await filter(page,key).locator('span').textContent(),String(n));
  }
  assert.deepEqual(await ids(page),['rules/old?report','pending','independent','risk']);
  assert.equal(await panel.getByRole('button',{pressed:true}).count(),1);
  assert.ok(!(await panel.innerHTML()).includes(raw));
  await panel.getByText('2 unmet rules').waitFor();
  await panel.getByText('1 critical · 1 high').waitFor();
  await reports(page).first().getByText(/Inspect the findings/).waitFor();
  await filter(page,'active').click();
  assert.deepEqual(await ids(page),['active','waiting']);
  await panel.getByText('Queued',{exact:true}).waitFor();
  await panel.getByText('Running',{exact:true}).waitFor();
  await filter(page,'incomplete').click();
  assert.deepEqual(await ids(page),['partial']);
  assert.equal(await filter(page,'supply').count(),0);
  await filter(page,'checks').click();
  assert.deepEqual(await ids(page),['rules/old?report','pending','independent']);
  await panel.getByText('Earlier check').waitFor();
  await panel.getByText(/Argus now checks dependency and build files automatically/).waitFor();
  assert.equal(await panel.getByText('Check failed').count(),2);
  await filter(page,'high').click();
  await page.getByLabel('Date range').selectOption('7');
  assert.equal(await filter(page,'high').getAttribute('aria-pressed'),'true');
  assert.deepEqual(await ids(page),['rules/old?report','risk']);
  await filter(page,'rules').click();
  await panel.getByText(/Inspect the project rules/).waitFor();
  assert.equal(await reports(page).getAttribute('href'),href('rules/old?report'));
  await reports(page).click();
  await heading(page,'Lyra/merchant #23').waitFor();
  await heading(page,'Safeguard failures').waitFor();
  assert.ok(page.url().endsWith(href('rules/old?report')));
  assert.deepEqual(calls,[]);
});

test('GitHub discussions distinguish delivery and last sync from merge checks and private ratings', async t => {
  const state = fixture();
  const syncedAt = new Date().toISOString();
  state.runs = [
    run('synced',21,4,{gateConclusion:'failure',githubReport:{syncedAt,
      threads:[{index:0,url:raw},{index:1,resolved:true,outdated:true}]}}),
    run('unsynced',22,1,{githubReport:{threads:[{index:0,resolved:true}]}}),
    run('unknown',23,2,{githubReport:{failed:true}}),
    run('partial-delivery',24,3,{githubReport:{threadFailure:true,syncedAt,threads:[{index:0,resolved:true}]}}),
    run('rating',25,1,{feedback:[{index:0,outcome:'follow_up'}]})
  ];
  const {page,calls} = await session(t,{state,width:320});
  const panel = queue(page);
  await panel.getByText('4 of 5 PRs').waitFor();
  await filter(page,'discussions').click();
  assert.deepEqual(await ids(page),['synced','unsynced','unknown','partial-delivery']);
  await reports(page).first().getByText('Last sync · 1 open · 1 resolved · 1 outdated').waitFor();
  await reports(page).nth(1).getByText('Discussions unsynced').waitFor();
  assert.doesNotMatch(await reports(page).nth(1).innerText(),/open|resolved/i);
  await panel.getByText('GitHub delivery unconfirmed').waitFor();
  await panel.getByText('Some discussions unconfirmed').waitFor();
  await panel.getByText('Last sync · 1 resolved',{exact:true}).waitFor();
  await link(panel,'1 PR needs attention before merging').waitFor();
  assert.ok(!(await panel.innerHTML()).includes(raw));
  await filter(page,'checks').click();
  assert.deepEqual(await ids(page),['synced']);
  await panel.getByText('Check failed').waitFor();
  assert.deepEqual(calls,[]);
});

test('queue separates PR-wide requirements at check time from the last sync of this report',async t=>{
  const state=fixture();
  const syncedAt=new Date().toISOString();
  const resolved={syncedAt,threads:[{index:0,resolved:true}]};
  const blocked={gateConclusion:'action_required'};
  const clean={total:1,open:0,missingReasons:0};
  state.runs=[
    run('done',20,1,{gateConclusion:'success',githubReport:resolved,discussionGate:clean}),
    run('reason',21,2,{...blocked,discussionGate:{...clean,missingReasons:1},githubReport:resolved}),
    run('open',22,3,{...blocked,discussionGate:{total:3,open:2,missingReasons:1}}),
    run('invalid',23,4,{...blocked,discussionGate:{...clean,open:2}}),
    run('strict',24,5,{...blocked,discussionGate:clean,unresolved:10,unconfirmed:[{path:raw}]}),
    run('advisory',25,6,{gateConclusion:'success',discussionGate:clean,unresolved:10})
  ];
  const {page,calls}=await session(t,{state,width:320});
  const panel=queue(page);
  await reports(page).first().waitFor();
  assert.deepEqual(await ids(page),['reason','open','invalid','strict']);
  assert.equal(await filter(page,'discussions').locator('span').textContent(),'3');
  const first=await reports(page).first().innerText();
  assert.match(first,/At check · 1 missing reason/);
  assert.match(first,/Last sync · 1 resolved/);
  assert.match(first,/Reply.*reason.*rechecks automatically/i);
  assert.match(await reports(page).nth(1).innerText(),/At check · 2 open · 1 missing reason/);
  assert.match(await reports(page).nth(2).innerText(),/Threads unverified/);
  assert.match(await reports(page).nth(3).innerText(),/10 unconfirmed.*\n.*Resolving discussions alone/);
  assert.doesNotMatch(await panel.innerHTML(),new RegExp(raw));
  await filter(page,'discussions').click();
  assert.deepEqual(await ids(page),['reason','open','invalid']);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await reports(page).first().click();
  await page.getByRole('region',{name:'PR discussion requirements'}).getByText(/1 missing a valid reason/).waitFor();
  await link(page,'Next PR').click();
  await heading(page,'Lyra/merchant #22').waitFor();
  assert.deepEqual(calls,[]);
});

test('a queued or failed rerun links earlier discussions once, under their own revision', async t => {
  const state = fixture();
  const githubReport = {threads:[{index:0}]};
  const latest = run('retry',21,1,{status:'queued',finishedAt:null});
  state.runs = [run('retained/job',21,4,{head:'d'.repeat(40),githubReport,findings:[critical]}), latest,
    run('older',21,8,{githubReport}),run('unrelated',21,2,{projectId:'removed',githubReport})];
  const {page,calls} = await session(t,{state});
  const panel = queue(page);
  await filter(page,'discussions').click();
  await panel.getByText('1 of 1 PR').waitFor();
  for (const label of ['Queued','Review failed']) {
    if (label === 'Review failed') {
      latest.status = 'failed';
      latest.finishedAt = latest.createdAt;
      await role(page,'Refresh state').click();
    }
    await reports(page).first().getByText(label,{exact:true}).waitFor();
    assert.deepEqual(await ids(page),['retry','retained/job']);
    assert.equal(await panel.getByRole('listitem').count(),1);
    assert.equal(await filter(page,'discussions').locator('span').textContent(),'1');
    assert.doesNotMatch(await reports(page).first().innerText(),/discussions|critical|dddddddd/i);
    await reports(page).last().getByText('Earlier discussions').waitFor();
    await reports(page).last().getByText('dddddddd').waitFor();
    await reports(page).last().getByText('Discussions unsynced').waitFor();
    assert.equal(await filter(page,'high').locator('span').textContent(),'0');
  }
  Object.assign(latest,{status:'completed',githubReport});
  await role(page,'Refresh state').click();
  await panel.getByText('Earlier discussions').waitFor({state:'hidden'});
  assert.deepEqual(await ids(page),['retry']);
  assert.deepEqual(calls,[]);
});

test('clean and counts-only reruns keep earlier open or unsynced discussions on their own revisions', async t => {
  const state = fixture();
  const syncedAt = new Date().toISOString();
  const earlier = run('open/report',21,8,{head:'d'.repeat(40),findings:[critical],gateConclusion:'failure',
    githubReport:{syncedAt,threads:[{index:0,outdated:true},{index:1,resolved:true}]}});
  state.runs = [
    run('clean',21,1,{gateConclusion:'success'}),earlier,
    run('unsynced',22,9,{head:'e'.repeat(40),githubReport:{threads:[{index:0,resolved:true}]}}),
    run('counts',22,2,{githubReport:{mode:'summary',threads:[]}}),
    run('resolved',23,9,{githubReport:{syncedAt,threads:[{index:0,resolved:true}]}}),
    run('empty',23,3,{githubReport:{mode:'threads',threads:[]}})
  ];
  const {page,calls} = await session(t,{state,width:320});
  const panel = queue(page);
  await panel.getByText('2 of 3 PRs').waitFor();
  await filter(page,'discussions').click();
  assert.deepEqual(await ids(page),['clean','open/report','counts','unsynced']);
  assert.equal(await panel.getByRole('listitem').count(),2);
  for (const key of ['high','checks','incomplete']) {
    assert.equal(await filter(page,key).locator('span').textContent(),'0');
  }
  assert.equal(await panel.getByText('Latest review completed').count(),2);
  assert.doesNotMatch(await reports(page).first().innerText(),/dddddddd|critical|1 open|Check failed/);
  const prior = reports(page).nth(1);
  await prior.getByText('Earlier discussions').waitFor();
  await prior.getByText('dddddddd').waitFor();
  await prior.getByText('Last sync · 1 open · 1 resolved · 1 outdated').waitFor();
  await reports(page).last().getByText('Discussions unsynced').waitFor();
  earlier.githubReport.threads[0].resolved=true;
  await role(page,'Refresh state').click();
  await panel.getByText('1 of 3 PRs').waitFor();
  assert.deepEqual(await ids(page),['counts','unsynced']);
  assert.deepEqual(calls,[]);
});

test('the queue counts current PRs and keeps earlier discussions only while a current review exists', async t => {
  const state = fixture();
  state.system.pullStatus = true;
  const archived = {gateConclusion:'failure',policyFailures:[rule],findings:[critical],supplyChain:[previous],
    githubReport:{syncedAt:new Date().toISOString(),threads:[{index:0}]}};
  state.runs = [
    run('merged',21,1,{...archived,pullState:'merged'}),
    run('closed',22,2,{...archived,pullState:'closed'}),
    run('old-only',23,3,{...archived,pullState:'outdated'}),
    run('older',24,7,{...archived,pullState:'outdated'}),
    run('current',24,4,{pullState:'open',gateConclusion:'failure'}),
    run('unknown',25,5,{pullState:'unknown'}),
    run('missing',26,6)
  ];
  const {page,calls} = await session(t,{state});
  const panel=queue(page);
  await panel.getByText('1 of 3 PRs').waitFor();
  assert.deepEqual(await ids(page),['current','older']);
  assert.equal(await panel.getByText('PR status unknown',{exact:true}).count(),0);
  await panel.getByText(/GitHub status unavailable for 2 PRs/).waitFor();
  await panel.getByText('Earlier discussions').waitFor();
  await link(panel,'1 PR needs attention before merging').waitFor();
  for (const [key,n] of Object.entries({rules:0,checks:1,high:0,discussions:1})) {
    assert.equal(await filter(page,key).locator('span').textContent(),String(n));
  }
  await filter(page,'discussions').click();
  assert.deepEqual(await ids(page),['current','older']);
  for (const run of state.runs) if (run.number>=24 && run.pullState!=='outdated') run.pullState='merged';
  await role(page,'Refresh state').click();
  await panel.getByText('No current PR reviews').waitFor();
  assert.equal(await reports(page).count(),0);
  assert.deepEqual(calls,[{method:'GET',target:'/api/projects/p1/pull-status',data:null}]);
});

test('organization scope, latest success and earlier attempts agree with Reviews attention', async t => {
  const {page,calls} = await session(t,{state:history()});
  await link(queue(page),'3 PRs need attention before merging').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas');
  await queue(page).getByText('1 of 1 PR').waitFor();
  assert.deepEqual(await ids(page),['independent']);
  assert.ok(!(await queue(page).innerText()).includes('Lyra'));
  await filter(page,'high').focus();
  await page.keyboard.press('Space');
  await queue(page).getByText(/This filter matches no PRs/).waitFor();
  assert.equal(await reports(page).count(),0);
  await page.getByLabel('Organization').selectOption('Lyra');
  await queue(page).getByText('6 of 7 PRs').waitFor();
  assert.equal(await filter(page,'all').getAttribute('aria-pressed'),'true');
  assert.ok(!(await queue(page).innerText()).includes('Atlas'));
  await link(queue(page),'2 PRs need attention before merging').click();
  await page.getByLabel('Outcome').waitFor();
  assert.equal(await page.getByLabel('Outcome').inputValue(),'attention');
  assert.equal(await page.locator('tbody tr').count(),2);
  await link(page,'Lyra/merchant #22').waitFor();
  await link(page,'Lyra/merchant #23').waitFor();
  assert.deepEqual(calls,[]);
});

test('incomplete statuses, canceled checks, sorting and pagination survive history updates', async t => {
  const state = fixture();
  state.runs = ['skipped','failed','partial','canceled','completed','failed','partial','failed','partial']
    .map((status,i)=>run('job-'+i,20+i,i+1,{status,gateConclusion:i===4 || i===3 ? 'cancelled' : ''}));
  state.runs.reverse();
  state.runs.push(run('current',41,0,{status:'running'}));
  const {page,calls} = await session(t,{state});
  const panel = queue(page);
  const sort = panel.getByLabel('Sort review queue');
  await panel.getByText('1–4 of 10 PRs').waitFor();
  await panel.getByText('Skipped').waitFor();
  await panel.getByText('Review failed').waitFor();
  await panel.getByText('Review canceled').waitFor();
  await sort.selectOption('newest');
  assert.deepEqual(await ids(page),['current','job-0','job-1','job-2']);
  await filter(page,'incomplete').click();
  assert.deepEqual(await ids(page),['job-0','job-1','job-2','job-3']);
  await sort.selectOption('oldest');
  assert.deepEqual(await ids(page),['job-8','job-7','job-6','job-5']);
  const next = role(panel,'Next queue page');
  const back = role(panel,'Previous queue page');
  assert.equal(await back.isDisabled(),true);
  await next.click();
  assert.equal(await panel.getByText('Check canceled').count(),2);
  await panel.getByText('5–8 of 9 PRs').waitFor();
  await next.click();
  assert.equal(await next.isDisabled(),true);
  assert.deepEqual(await ids(page),['job-0']);
  await back.click();
  assert.deepEqual(await ids(page),['job-4','job-3','job-2','job-1']);
  state.runs = state.runs.filter(job=>job.number < 22);
  await role(page,'Refresh state').click();
  await panel.getByText('2 of 2 PRs').waitFor();
  assert.deepEqual(await ids(page),['job-1','job-0']);
  assert.equal(await next.count(),0);
  assert.equal(await sort.inputValue(),'oldest');
  assert.equal(await filter(page,'incomplete').getAttribute('aria-pressed'),'true');
  assert.deepEqual(calls,[]);
});

test('empty installs, code maps and unrelated projects make no claims about PRs', async t => {
  const state = fixture();
  const projects = state.projects;
  state.projects = [];
  const {page,calls} = await session(t,{state});
  await page.locator('.intro').waitFor();
  assert.equal(await queue(page).count(),0);
  state.projects = projects;
  state.runs = [run('map',0,1,{status:'failed'}),run('other',24,3,{projectId:'removed',gateConclusion:'failure'}),
    run('wrongRepo',42,2,{repo:'Lyra/renamed',findings:[critical]})];
  await role(page,'Refresh state').click();
  await heading(page,'Review overview').waitFor();
  assert.equal(await queue(page).count(),0);
  state.runs.push(run('done',25,6,{findings:[],gateConclusion:''}));
  await role(page,'Refresh state').click();
  await queue(page).getByText(/No queue entries/).waitFor();
  assert.equal(await queue(page).getByRole('link').count(),0);
  assert.equal(await queue(page).locator('.green').count(),0);
  assert.doesNotMatch(await queue(page).innerText(),/passed|safe to merge|all clear/i);
  assert.deepEqual(calls,[]);
});

test('queue remains readable and keyboard accessible with long names and dense overlapping labels', async t => {
  const state = history();
  const longName = 'Lyra/' + 'merchant-service-'.repeat(5);
  state.projects[0].repo=longName;
  for (const item of state.runs) if (item.projectId === 'p1') item.repo = longName;
  Object.assign(state.runs.find(r=>r.number===23),{supplyChain:[previous],status:'partial',
    githubReport:{threadFailure:true,syncedAt:new Date().toISOString(),threads:[{index:0},{index:1,resolved:true,outdated:true}]}});
  const {page,calls} = await session(t,{state});
  await page.evaluate(axe.source);
  for (const width of [320,390,560,768,1024,1360]) {
    await page.setViewportSize({width,height:780});
    assert.deepEqual(await auditLayout(page),[],String(width));
    const overflow = await queue(page).evaluate(panel => [...panel.querySelectorAll('a,button,div,small')]
      .filter(el=>el.clientWidth && el.scrollWidth>el.clientWidth+1).map(el=>el.className));
    assert.deepEqual(overflow,[],String(width));
  }
  await filter(page,'rules').focus();
  await page.keyboard.press('Enter');
  assert.equal(await filter(page,'rules').getAttribute('aria-pressed'),'true');
  assert.deepEqual(await ids(page),['rules/old?report']);
  assert.deepEqual(calls,[]);
});

test('sample queue uses sample reports only and never submits an action', async t => {
  const {page,calls}=await session(t,{state:history()});
  await role(page,'Explore sample data').click();
  await page.getByLabel('Organization').selectOption('Atlas-Studio');
  await queue(page).getByText(/No queue entries/).waitFor();
  await page.getByLabel('Organization').selectOption('Lyra-Works');
  await reports(page).first().waitFor();
  assert.ok((await ids(page)).every(id=>id.startsWith('run-')));
  assert.ok(!(await queue(page).innerText()).includes('Atlas'));
  await filter(page,'discussions').click();
  assert.deepEqual(await ids(page),['run-9']);
  await queue(page).getByText('At check · 1 missing reason').waitFor();
  await reports(page).first().click();
  await page.getByRole('region',{name:'PR discussion requirements'}).getByText(/0 open · 1 missing a valid reason/).waitFor();
  const context=page.getByRole('region',{name:'Supporting context'});
  await context.getByText('5 excerpts and search details').press('Enter');
  await context.getByText(/suggested 3 locations outside this PR.*requested 1 by file and line.*included code for 1/).waitFor();
  await role(page,'View sample threads').click();
  const dialog=page.getByRole('dialog',{name:'Current PR discussions'});
  await dialog.getByText('Reply with a reason').waitFor();
  assert.equal(await dialog.getByRole('link').count(),0);
  assert.equal(await role(dialog,'Check again').count(),0);
  await role(dialog,'Done').click();
  await heading(page,'Run details').waitFor();
  assert.equal(await role(page,'Run again').count(),0);
  await role(page,'Exit preview').click();
  await queue(page).getByText('7 of 8 PRs').waitFor();
  assert.deepEqual(calls,[]);
});

test('large unsorted history keeps one queue entry per PR and builds only the current page', async t => {
  const {page,calls} = await session(t,{width:320});
  const ms = await page.evaluate(async () => {
    const {safeguardsOverview} = await import('/triage.js');
    const projects = [{id:'one',repo:'Lyra/example'}];
    const runs = Array.from({length:2000},(_,i) => ({
      id:'job-'+i,number:1+i%1000,projectId:'one',repo:'Lyra/example',
      createdAt:new Date(Date.UTC(2026,0,1,0,i)).toISOString(),
      status:i<1000 ? 'completed' : 'partial',gateConclusion:i<1000 ? 'success' : 'failure',
      policyFailures:i<1000 ? [] : [{}],findings:i<1000 ? [] : [{severity:'critical'}]
    }));
    const start = performance.now();
    const panel = safeguardsOverview({projects,runs,view:{}});
    const elapsed = performance.now() - start;
    document.querySelector('main').replaceChildren(panel);
    return elapsed;
  });
  t.diagnostic('Queue construction for 2,000 synthetic requests took ' + ms.toFixed(1) + ' ms before layout.');
  assert.deepEqual(await ids(page),['job-1999','job-1998','job-1997','job-1996']);
  await queue(page).getByText('1–4 of 1,000 PRs').waitFor();
  assert.equal(await queue(page).evaluate(item=>item.clientWidth >= item.scrollWidth),true);
  await queue(page).getByLabel('Sort review queue').selectOption('oldest');
  assert.deepEqual(await ids(page),['job-1000','job-1001','job-1002','job-1003']);
  assert.deepEqual(calls,[]);
});

test('project and category filters follow the operator across reports and return to the right page',async t=>{
  const state=history();
  const {page,calls}=await session(t,{state});
  const selector=page.getByLabel('Filter queue by project');
  const sort=page.getByLabel('Sort review queue');
  await selector.selectOption('p1');
  assert.equal(await filter(page,'all').locator('span').textContent(),'6');
  await queue(page).getByText('6 of 7 PRs').waitFor();
  await sort.selectOption('newest');
  await filter(page,'high').click();
  assert.deepEqual(await ids(page),['rules/old?report','risk']);
  await reports(page).first().click();
  const nav=page.getByRole('group',{name:'Queue navigation'});
  await nav.getByText('1 of 2').waitFor();
  await link(nav,'Next PR').click();
  await nav.getByText('2 of 2').waitFor();
  await heading(page,'Lyra/merchant #24').waitFor();
  await page.goBack();
  await nav.getByText('1 of 2').waitFor();
  await link(nav,'Review queue').click();
  assert.equal(await filter(page,'high').getAttribute('aria-pressed'),'true');
  assert.equal(await selector.inputValue(),'p1');
  assert.equal(await sort.inputValue(),'newest');
  await filter(page,'all').click();
  await reports(page).last().click();
  await link(nav,'Next PR').click();
  await nav.getByText('5 of 6').waitFor();
  await link(nav,'Review queue').click();
  await queue(page).getByText('5–6 of 6 PRs').waitFor();
  assert.equal(await reports(page).first().evaluate(el=>el===document.activeElement),true);
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.deepEqual(await ids(page),['independent']);
  assert.equal(await selector.count(),0);
  assert.deepEqual(calls,[]);
});

test('the queue names the recorded blocker before secondary discussions and keeps details local',async t=>{
  const state=fixture();
  const options={discussionGate:{total:1,open:1,missingReasons:0},unresolved:2,unconfirmed:[{path:raw}],
    gateConclusion:'action_required'};
  state.runs=[
    run('confirmed',41,1,{...options,gateConclusion:'failure',findings:[critical],checkDecision:{mode:'high',reason:'finding'}}),
    run('strict',42,2,{...options,checkDecision:{mode:'all-strict',reason:'strict'}}),
    run('discussion',43,3,{...options,checkDecision:{mode:'all',reason:'discussions'}}),
    run('unavailable',44,4,{...options,discussionGate:{unavailable:true},checkDecision:{mode:'all',reason:'discussion_access'}})
  ];
  const {page,calls}=await session(t,{state,width:320});
  const panel=queue(page);
  await reports(page).first().waitFor();
  assert.deepEqual(await ids(page),['confirmed','strict','discussion','unavailable']);
  assert.match(await reports(page).nth(0).innerText(),/Finding blocked check/);
  assert.match(await reports(page).nth(0).innerText(),/Check the confirmed findings/);
  assert.match(await reports(page).nth(1).innerText(),/Inspect the unconfirmed concerns/);
  assert.match(await reports(page).nth(2).innerText(),/Resolve open threads/);
  assert.match(await reports(page).nth(3).innerText(),/Check GitHub access/);
  assert.equal(await panel.getByText('Threads unverified',{exact:true}).count(),1);
  assert.doesNotMatch(await panel.innerHTML(),new RegExp(raw));
  await filter(page,'discussions').click();
  assert.match(await reports(page).nth(1).innerText(),/Resolve open threads/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('neutral reviews stay visible as incomplete and leave the merge check count alone',async t=>{
  const state=fixture();
  state.runs=[
    run('gap',21,1,{status:'partial',gateConclusion:'neutral',checkDecision:{mode:'all',reason:'incomplete'},
      coverage:{paths:5,verified:4,planned:1,started:1,completed:1}}),
    run('issue',22,2,{status:'partial',gateConclusion:'failure',checkDecision:{mode:'all',reason:'finding'},
      findings:[{...high,severity:'medium'}]}),
    run('worker',23,3,{status:'failed',gateConclusion:'neutral',checkDecision:{mode:'all',reason:'interrupted'}})
  ];
  const {page,calls}=await session(t,{state,width:375});
  assert.deepEqual(await ids(page),['issue','gap','worker']);
  assert.equal(await queue(page).getByText(/Not blocking/).count(),2);
  await filter(page,'checks').click();
  assert.deepEqual(await ids(page),['issue']);
  await filter(page,'incomplete').click();
  assert.deepEqual(await ids(page),['issue','gap','worker']);
  assert.deepEqual(calls,[]);
});

test('unconfirmed GitHub delivery keeps the report, links the check and stays in the merge queue',async t=>{
  const data=fixture();
  data.system.pullStatus=true;
  data.runs=[
    run('saved',51,1,{checkProblem:'finish',findings:[{...high,severity:'medium',title:'Amount rounded early',line:3,confirms:4}],
      coverage:{paths:2,verified:2,planned:1,started:1,completed:1}}),
    run('start',52,2,{status:'failed',checkProblem:'start'}),
    run('old',53,4,{checkProblem:'finish',pullState:'merged'}),
    run('delivered',54,5,{checkProblem:'finish',gateConclusion:'success'}),
    run('invalid',55,6,{checkProblem:raw})
  ];
  const {page,calls}=await session(t,{state:data,width:360});
  await filter(page,'checks').click();
  assert.deepEqual(await ids(page),['saved','start']);
  await reports(page).first().getByText('GitHub check not confirmed').waitFor();
  await reports(page).last().getByText('Check start not confirmed').waitFor();
  assert.equal((await queue(page).textContent()).includes(raw),false);
  await reports(page).first().click();
  const result=page.getByRole('region',{name:'Review outcome'});
  await result.getByRole('heading',{name:'GitHub check not confirmed'}).waitFor();
  assert.match(await result.innerText(),/before retrying/);
  assert.doesNotMatch(await result.innerText(),/Not blocking|Merge check passed|Review failed/);
  await page.getByText('Amount rounded early',{exact:true}).first().waitFor();
  const checks=link(page,'Checks on GitHub');
  assert.equal(await checks.getAttribute('href'),'https://github.com/Lyra/merchant/pull/51/checks');
  assert.equal(await checks.getAttribute('rel'),'noopener noreferrer');
  assert.equal(await checks.evaluate(el=>el.classList.contains('primary')),true);
  assert.equal(await role(page,'Run again').evaluate(el=>el.classList.contains('primary')),false);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  assert.deepEqual(calls,[{method:'GET',target:'/api/projects/p1/pull-status',data:null}]);
});

function titledQueue() {
  const state=fixture();
  state.system.pullStatus=true;
  const finding={severity:'high',title:'Guest orders lose the address',line:21,confirms:2,path:'src/address.ts'};
  const charge={severity:'critical',title:'A refund goes to the wrong account',line:9,confirms:4,path:'src/refund.ts'};
  const failed={gateConclusion:'failure',checkDecision:{mode:'high',reason:'finding'}};
  state.runs=[
    run('guest',32,1,{...failed,findings:[finding]}),
    run('card',320,3,{...failed,findings:[finding,charge],baseRef:'release-7'}),
    run('other',32,4,{projectId:'p2',repo:state.projects[1].repo,status:'partial',
      gateConclusion:'neutral',checkDecision:{mode:'all',reason:'incomplete'},
      coverage:{paths:3,verified:2,omissions:[{path:'src/ship.ts',reason:'unverified',cause:'readers'}]}}),
    run('archive',77,5,{gateConclusion:'success',findings:[]}),
    run('older',32,6,{...failed,findings:[{...charge,title:'Earlier issue'}],head:'f'.repeat(40)})
  ];
  const titles={guest:'Guest checkout',card:'Save a card at checkout',other:'Schedule delivery',archive:'Print receipts'};
  const respond=({target})=>({json:{pulls:state.runs.filter(r=>titles[r.id] && target==='/api/projects/'+r.projectId+'/pull-status')
    .map(({id,number,head,base,baseRef})=>({number,head,base,baseRef,title:titles[id],state:id==='archive'?'merged':'open'}))}});
  return {state,titles,respond};
}

test('queue search combines exact PR links, titles and evidence and keeps keyboard navigation scoped',async t=>{
  const {page,calls}=await session(t,titledQueue());
  const panel=queue(page);
  await panel.getByText('Schedule delivery').waitFor();
  await panel.getByText('Guest checkout').waitFor();
  assert.deepEqual(await ids(page),['card','guest','other']);
  assert.match(await reports(page).first().innerText(),/refund goes to the wrong account/);
  assert.match(await reports(page).last().innerText(),/src\/ship.ts .*Too few independent/);
  assert.doesNotMatch(await panel.innerText(),/Earlier issue|Print receipts/);
  const input=panel.getByRole('searchbox',{name:'Search review queue'});
  for (const [term,expected] of [
    ['#32',['guest','other']],['LYRA/merchant#032',['guest']],
    ['https://github.com/Atlas/client/pull/32/files?x=foo#bar',['other']],
    ['checkout addrEss.ts:21',['card','guest']],['release-7 refund',['card']],
    ['guest orders',['card','guest']],['ship.ts',['other']],['earlier issue',[]]
  ]) {
    await input.fill(term);
    assert.deepEqual(await ids(page),expected,term);
    assert.equal(await filter(page,'all').locator('span').textContent(),String(expected.length));
    assert.equal(await input.evaluate(el=>el===document.activeElement),true);
  }
  await input.press('Escape');
  assert.equal(await input.inputValue(),'');
  await input.fill('checkout');
  await filter(page,'incomplete').click();
  await panel.getByText(/Matches found in other categories/).waitFor();
  await role(panel,'Clear queue filters').click();
  assert.equal(await input.inputValue(),'');
  assert.deepEqual(await ids(page),['card','guest','other']);
  await input.fill('checkout');
  await input.press('ArrowDown');
  assert.ok(await reports(page).first().evaluate(el=>el===document.activeElement));
  await page.keyboard.press('Enter');
  const nav=page.getByRole('group',{name:'Queue navigation'});
  await nav.getByText('1 of 2').waitFor();
  await link(nav,'Next PR').click();
  await nav.getByText('2 of 2').waitFor();
  await page.locator('.heading .review-title').filter({hasText:'Guest checkout'}).waitFor();
  assert.equal(await link(nav,'Next PR').count(),0);
  await link(nav,'Review queue').click();
  await input.waitFor();
  assert.deepEqual(await ids(page),['card','guest']);
  assert.equal(await input.inputValue(),'checkout');
  await input.fill('refund');
  await input.press('Enter');
  await heading(page,'Lyra/merchant #320').waitFor();
  assert.equal(calls.length,2);
  assert.ok(calls.every(call=>call.method==='GET' && call.target.endsWith('/pull-status')));
});

test('queue carries a private search to history and back without putting it in a URL',async t=>{
  const {page,calls}=await session(t,titledQueue());
  const input=queue(page).getByLabel('Search review queue');
  await queue(page).getByText('Guest checkout').waitFor();
  await input.fill('print receipts');
  await queue(page).getByText(/No matching PRs in this queue/).waitFor();
  await link(queue(page),'Search all reviews').click();
  const history=page.getByLabel('Search runs');
  await history.waitFor();
  assert.equal(await history.inputValue(),'print receipts');
  assert.equal(await page.locator('.runs-table tbody tr').count(),1);
  await page.locator('.runs-table').getByText('Print receipts').waitFor();
  await page.getByText('PR merged',{exact:true}).waitFor();
  assert.ok(page.url().endsWith('#/reviews?scope=all'));
  await page.goBack();
  await input.waitFor();
  assert.ok(await input.evaluate(el=>el===document.activeElement));
  assert.equal(await input.inputValue(),'print receipts');
  assert.doesNotMatch(page.url(),/receipts/);
  await role(queue(page),'Clear queue search').click();
  await input.fill('schedule');
  await page.getByLabel('Organization',{exact:true}).first().selectOption('Lyra');
  assert.equal(await input.inputValue(),'');
  await page.keyboard.press('Control+k');
  const query=page.getByLabel('Search console');
  await query.fill('schedule');
  await page.getByText('No matches in this workspace.').waitFor();
  await query.fill('save card');
  const result=page.locator('.result');
  assert.equal(await result.count(),1);
  assert.match(await result.innerText(),/Save a card at checkout/);
  await query.press('Enter');
  await heading(page,'Lyra/merchant #320').waitFor();
  assert.doesNotMatch(await page.evaluate(()=>JSON.stringify([localStorage,sessionStorage])),/receipts|checkout|schedule/i);
  assert.equal(calls.length,2);
});

test('PR titles are optional text and long titles stay usable at phone width',async t=>{
  const setup=titledQueue();
  const title='ترقية <button>Home</button> '+ 'A'.repeat(840);
  setup.titles.guest='\u202e\t'+title;
  setup.titles.card={text:'unsupported'};
  setup.titles.other='B'.repeat(1025);
  const {page,calls}=await session(t,setup);
  await page.getByLabel('Color theme').selectOption('system');
  await page.setViewportSize({width:320,height:828});
  const panel=queue(page);
  await panel.getByText(title,{exact:true}).waitFor();
  await reports(page).last().getByText('Atlas/client #32').waitFor();
  assert.equal(await panel.locator('.triage-title').count(),1);
  assert.equal(await panel.locator('a button').count(),0);
  assert.doesNotMatch(await panel.textContent(),/unsupported|BBBBB|\u202e|unknown/);
  assert.equal(await panel.locator('.triage-title bdi').textContent(),title);
  const search=panel.getByLabel('Search review queue');
  await search.fill('#32');
  await page.evaluate(axe.source);
  for(const colorScheme of ['light','dark']){
    await page.emulateMedia({colorScheme});
    await page.waitForFunction(scheme=>document.documentElement.dataset.scheme===scheme,colorScheme);
    assert.deepEqual(await auditLayout(page),[]);
    assert.ok(await panel.evaluate(el=>el.scrollWidth<=el.clientWidth));
  }
  await reports(page).first().click();
  await page.locator('.heading .review-title').waitFor();
  assert.equal(await page.locator('.heading .review-title').textContent(),title);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.length,2);
});

test('refreshing PR metadata can rename a PR without reusing the title when the read fails',async t=>{
  const setup=titledQueue();
  setup.state.runs=setup.state.runs.filter(r=>r.id==='guest');
  const read=setup.respond;
  let unavailable=false;
  const {page,calls}=await session(t,{...setup,respond:call=>unavailable?{status:502,json:{}}:read(call)});
  const panel=queue(page);
  await panel.getByText('Guest checkout').waitFor();
  const now=Date.now();
  setup.titles.guest='Save a guest order';
  await page.clock.setFixedTime(new Date(now+45000));
  await role(page,'Refresh state').click();
  await panel.getByText('Save a guest order').waitFor();
  assert.doesNotMatch(await panel.innerText(),/Guest checkout/);
  unavailable=true;
  await page.clock.setFixedTime(new Date(now+90000));
  await role(page,'Refresh state').click();
  await panel.getByText('PR status unknown').waitFor();
  assert.doesNotMatch(await panel.innerText(),/Save a guest order|Guest checkout/);
  assert.deepEqual(await ids(page),['guest']);
  assert.equal(calls.length,3);
  assert.ok(calls.every(c=>c.method==='GET' && c.target==='/api/projects/p1/pull-status'));
});

test('saved issues use the recorded rule or the most serious confirmed finding that could block',async t=>{
  const setup=titledQueue();
  const [guest,card,other]=setup.state.runs;
  guest.checkDecision={mode:'high',reason:'rules'};
  guest.policyFailures=[{name:'Service changes need tests',path:raw,reason:raw}];
  const [high,critical]=card.findings;
  card.findings=[{...high,severity:'low',title:'Below threshold'},{...critical,confirms:1,title:raw},high];
  other.coverage.omissions=[{reason:'withheld',path:'../'+raw,cause:raw}];
  const {page}=await session(t,setup);
  const panel=queue(page);
  await panel.getByText('Service changes need tests').waitFor();
  await panel.getByText(/2 of 3 files verified/).waitFor();
  await panel.getByText('Guest orders lose the address').waitFor();
  assert.doesNotMatch(await panel.innerText(),new RegExp(raw+'|Below threshold'));
  await filter(page,'high').click();
  assert.equal(await panel.getByText('Guest orders lose the address').count(),2);
  assert.equal(await panel.getByText('Service changes need tests').count(),0);
});

test('a late title fills an active search and preserves the selection even during composition',async t=>{
  const setup=titledQueue();
  let finish;
  const {page,calls}=await session(t,{...setup,respond:call=>call.target.includes('p2') ?
    new Promise(resolve=>{finish=()=>resolve(setup.respond(call));}) : setup.respond(call)});
  await queue(page).getByText('Guest checkout').waitFor();
  const input=queue(page).getByLabel('Search review queue');
  await input.fill('schedule');
  await input.evaluate(el=>el.setSelectionRange(2,5));
  await input.dispatchEvent('compositionstart');
  const returned=page.waitForResponse(/p2\/pull-status/);
  finish();
  await returned;
  await input.dispatchEvent('compositionend');
  await queue(page).getByText('Schedule delivery').waitFor();
  assert.deepEqual(await input.evaluate(el=>[el===document.activeElement,el.selectionStart,el.selectionEnd]),[true,2,5]);
  assert.deepEqual(await ids(page),['other']);
  assert.equal(calls.length,2);
});

test('a late status reply fills an already open command search without triggering a review',async t=>{
  const setup=titledQueue();
  let finish;
  const {page,calls}=await session(t,{...setup,respond:call=>call.target.includes('p1') ?
    new Promise(resolve=>{finish=()=>resolve(setup.respond(call));}) : setup.respond(call)});
  await queue(page).getByText('Schedule delivery').waitFor();
  await page.keyboard.press('Control+k');
  const query=page.getByLabel('Search console');
  await query.fill('save card');
  await page.getByText('No matches in this workspace.').waitFor();
  finish();
  await page.locator('.result').getByText('Save a card at checkout').waitFor();
  assert.ok(await query.evaluate(el=>el===document.activeElement));
  await query.press('Enter');
  await heading(page,'Lyra/merchant #320').waitFor();
  assert.equal(calls.length,2);
});
