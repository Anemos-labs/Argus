const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture, session, navigate, heading, link, role, auditLayout} = require('./browser.cjs');

const base = 'a'.repeat(40);
const focus = 'src/price.ts';
const dependency = 'shared/tax.ts';
const indexed = 'app/checkout.ts';
const callers = Array.from({length:7}, (_,i) => 'ui/step-' + i + '.ts');
const edge = (from,to,kind = 'imports') => ({from,to,kind});
const time = day => '2031-01-' + day + 'T12:00:00Z';
const region = (page,name) => page.getByRole('region',{name,exact:true});
const focused = el => el.evaluate(node => document.activeElement === node);
const run = (overrides = {}) => ({id:'build',status:'running',projectId:'p1',repo:'Lyra/merchant',
  number:0,createdAt:time(12),...overrides});

function workspace() {
  const state = fixture();
  const project = state.projects[0];
  project.mapAt = time(11);
  project.map = {base,files:42,edges:57,parsed:4,reused:38,languages:{TypeScript:40,Go:2},
    paths:[focus,...callers,dependency],
    links:[edge(focus,dependency), ...callers.map(path => edge(path,focus)), edge(callers[0],focus,'uses')]};
  project.memories = [
    {id:'later',status:'active',text:'Later project note',paths:['src/later.ts'],expiresAt:time(23)},
    {id:'new',status:'pending',text:'Pending evidence',paths:['src/new.ts'],expiresAt:time(13)},
    {id:'first',status:'active',text:'Earlier project note',paths:[focus],expiresAt:time(18)},
    {id:'past',status:'expired',text:'Past expiry',paths:['src/past.ts'],expiresAt:time(10)},
    {id:'stale',status:'stale',text:'Check changed files',paths:[focus,dependency],changedPaths:[dependency],
      verifiedAt:time(11),checkedSHA:base,expiresAt:time(14)},
    {id:'shared',org:true,status:'active',text:'Policy up for renewal',expiresAt:time(17)}
  ].map(entry => ({confirmedAt:time(10),ttlDays:30,...entry}));
  project.memoryHealth = {active:3,stale:1,expired:1,pending:1,evidencePaths:6,
    shared:1,expiringSoon:1,nextExpiry:time(17),verificationDue:0};
  return state;
}

test('the next expiry follows visible active memories and never reconfirms or starts work',async t => {
  const {page,calls} = await session(t,{state:workspace()});
  await navigate(page,'memory/p1');
  const next = role(page,'Inspect next expiry');
  const rows = page.locator('.memory-entry');
  const order = page.getByLabel('Memory order');
  const search = page.getByLabel('Search memory');
  const policy = rows.filter({hasText:'Policy up for renewal'});
  await next.press('Enter');
  assert.equal(await focused(policy.locator('summary')),true);
  assert.equal(await policy.locator('details[open]').count(),1);
  assert.doesNotMatch(await policy.innerText(),/Verified/);
  await order.selectOption('expiry');
  assert.deepEqual((await rows.locator('p').allTextContents()).slice(0,3),
    ['Policy up for renewal','Earlier project note','Later project note']);
  await search.fill('src/');
  await next.click();
  const early = rows.filter({hasText:'Earlier project note'});
  assert.equal(await focused(early.locator('summary')),true);
  assert.equal(await early.locator('details[open]').count(),1);
  await order.selectOption('decision');
  assert.deepEqual((await rows.locator('p').allTextContents()).slice(0,3),
    ['Check changed files','Past expiry','Pending evidence']);
  await page.getByLabel('Memory status').selectOption('stale');
  assert.equal(await next.count(),0);
  assert.equal(await rows.count(),1);
  await rows.getByText(/2 files · 1 to check/).click();
  assert.match(await rows.innerText(),/Check the claim and every path/);
  assert.equal(await rows.locator('.file-list li').filter({hasText:'Check file'}).locator('code').textContent(),dependency);
  await role(page,'Build code map').click();
  await role(page.getByRole('dialog'),'Start indexing').waitFor();
  await page.keyboard.press('Escape');
  await navigate(page,'memory/p2');
  await heading(page,'No memories yet').waitFor();
  assert.equal(await next.count(),0);
  assert.deepEqual(calls,[]);
});

test('expiry ordering respects nanoseconds, time offsets and missing dates without using the browser clock',async t => {
  const state = workspace(), project = state.projects[0];
  const note = project.memories[0];
  project.memoryHealthAsOf = '2021-04-01T12:00:00Z';
  project.memories = [
    ['Unknown','0001-01-01T00:00:00Z'],
    ['Later','2021-04-02T12:00:00.000000002Z'],
    ['Sooner','2021-04-02T08:00:00.000000001-04:00'],
    ['Missing',undefined]
  ].map(([text,expiresAt]) => ({...note,id:text,text,expiresAt}));
  const {page,calls} = await session(t,{state});
  await navigate(page,'memory/p1');
  await page.getByLabel('Memory order').selectOption('expiry');
  assert.deepEqual(await page.locator('.memory-entry p').allTextContents(),['Sooner','Later','Unknown','Missing']);
  await role(page,'Inspect next expiry').click();
  const row = page.locator('.memory-entry').filter({hasText:'Sooner'});
  assert.equal(await focused(row.locator('summary')),true);
  const before = await row.elementHandle();
  await role(page,'Refresh state').click();
  await before.waitForElementState('hidden');
  await row.locator('details[open]').waitFor();
  await page.getByLabel('Search memory').fill('Unknown');
  assert.equal(await role(page,'Inspect next expiry').count(),0);
  assert.equal(await page.locator('.memory-entry time').count(),0);
  await page.locator('.memory-entry summary').click();
  await page.getByText('Expiry unavailable').waitFor();
  assert.deepEqual(calls,[]);
});

test('healthy projects start with a compact list and keep selected date filters visible when collapsed',async t => {
  const state = workspace(), project = state.projects[0];
  const windows = (week,month) => ({withinDay:0,oneToSevenDays:week,sevenToThirtyDays:month,overThirtyDays:0,unknown:0});
  const scope = (week,month) => ({active:1,pending:0,expired:0,stale:0,activeExpiry:windows(week,month),
    confirmationAge:windows(1,0)});
  project.memories = [{...project.memories[0],verifiedAt:time(11)},project.memories.at(-1)];
  project.memoryHealth = {active:2,verificationDue:0,expiringSoon:0,evidencePaths:1,shared:1};
  project.memoryBreakdown = {project:scope(0,1),policies:scope(1,0),staleReasons:{}};
  const {page,calls} = await session(t,{state,respondState:() => ({json:state,headers:{'X-Argus-Observed-At':time(12)}})});
  await navigate(page,'memory/p1');
  const disclosure = page.getByText(/Expiry and confirmation filters/);
  const chart = region(page,'Memory health');
  assert.equal(await chart.count(),0);
  await disclosure.press('Enter');
  await role(chart,'1–7 days 1').click();
  assert.deepEqual(await page.locator('.memory-entry p').allTextContents(),['Policy up for renewal']);
  await disclosure.click();
  assert.match(await disclosure.innerText(),/1 of 2 selected/);
  await disclosure.press('Enter');
  await role(chart,'Clear filters').click();
  assert.equal(await page.locator('.memory-entry').count(),2);
  assert.deepEqual(calls,[]);
});

test('direct callers are unique, include overflow and support keyboard backtracking without a request',async t => {
  const state = workspace();
  state.runs = [run({projectId:'p2',id:'other'}),run()];
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/p1');
  const snapshot = region(page,'Map snapshot');
  assert.deepEqual(await snapshot.locator('dd').allTextContents(),['42','57','38','4']);
  assert.equal(await snapshot.locator('time').getAttribute('datetime'),time(11));
  assert.match(await snapshot.innerText(),/running/);
  assert.equal(await link(snapshot,'View update').getAttribute('href'),'#/reviews/build');
  const list = region(page,'Direct callers');
  await heading(list,'Direct callers · 7').waitFor();
  await heading(page,'Dependencies · 1').waitFor();
  assert.equal(await list.getByRole('button').count(),5);
  assert.equal(await list.locator('li small').first().textContent(),'imports, uses');
  await list.getByText('2 more direct callers').press('Enter');
  await role(list,callers[6]).press('Enter');
  assert.equal(await focused(heading(page,callers[6])),true);
  await role(page,'Previous file').press('Enter');
  assert.equal(await focused(heading(page,focus)),true);
  await role(page,'Inspect ' + dependency).press('Space');
  assert.equal(await focused(heading(page,dependency)),true);
  await role(page,'Previous file').click();
  assert.equal(await role(page,'Previous file').count(),0);
  await navigate(page,'memory/p1');
  assert.equal(await link(page,'View update').getAttribute('href'),'#/reviews/build');
  assert.equal(await role(page,'Build code map').count(),0);
  assert.deepEqual(calls,[]);
});

test('only an applicable failed update is flagged and no freshness is inferred when the saved timestamp is absent',async t => {
  const state = workspace(), project = state.projects[0];
  project.mapAt = '2031-01-11T15:15:00.000000010Z';
  state.runs = [run({status:'failed',finishedAt:'2031-01-11T15:15:00.000000011Z'})];
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/p1');
  const snapshot = region(page,'Map snapshot');
  await snapshot.getByText(/last update failed/).waitFor();
  assert.equal(await link(snapshot,'View update').getAttribute('href'),'#/reviews/build');
  project.mapAt = '2031-01-11T15:15:00.000000012Z';
  await role(page,'Refresh state').click();
  await link(snapshot,'View update').waitFor({state:'detached'});
  project.mapAt = null;
  await role(page,'Refresh state').click();
  await snapshot.getByText('Update time unavailable').waitFor();
  assert.equal(await snapshot.locator('time').count(),0);
  assert.equal(await link(snapshot,'View update').count(),0);
  project.map = null;
  await role(page,'Refresh state').click();
  await heading(page,'No code map yet').waitFor();
  await link(page,'View update').waitFor();
  assert.deepEqual(calls,[]);
});

test('full index lookups stay bound to the saved revision and backtracking reuses the selected neighborhood',async t => {
  const state = workspace();
  const {page,calls} = await session(t,{state,respond:call => {
    const value = call.target.endsWith(encodeURIComponent(focus)) ? focus : indexed;
    return {json:{base,focus:value,matches:[value],total:1,
      incoming:value === focus ? [edge(indexed,focus)] : [],outgoing:value === indexed ? [edge(indexed,focus)] : []}};
  }});
  await navigate(page,'map/p1');
  await role(page,'Load indexed links').click();
  await role(page,'Inspect ' + indexed).press('Enter');
  await heading(page,indexed).waitFor();
  await role(page,'Previous file').click();
  await role(page,'Inspect ' + indexed).waitFor();
  assert.equal(await page.getByLabel('Find file').inputValue(),focus);
  await role(page,'Previous file').click();
  await heading(page,'Direct callers · 7').waitFor();
  assert.equal(await page.getByLabel('Find file').inputValue(),'');
  assert.equal(await role(page,'Inspect ' + indexed).count(),0);
  await role(page,'Load indexed links').click();
  await role(page,'Inspect ' + indexed).waitFor();
  state.projects[0].map = {base:'b'.repeat(40),paths:['new/path.ts']};
  await role(page,'Refresh state').click();
  await heading(page,'new/path.ts').waitFor();
  assert.equal(await role(page,'Previous file').count(),0);
  assert.equal(await page.getByLabel('Find file').inputValue(),'');
  assert.equal(new URL(page.url()).hash,'#/map/p1');
  assert.deepEqual(calls.map(c => [c.method,c.target]),
    [focus,indexed,focus].map(path => ['GET','/api/projects/p1/map?q=' + encodeURIComponent(path)]));
});

test('an inexact neighbor result clears indexed paths and history with only the original sample left to browse',async t => {
  const {page,calls} = await session(t,{state:workspace(),respond:call => {
    if (call.target.endsWith(encodeURIComponent(focus))) {
      return {json:{base,focus,matches:[focus],total:1,incoming:[edge(indexed,focus)]}};
    }
    return {json:{base,focus:'old/' + indexed,matches:['old/' + indexed],total:1}};
  }});
  await navigate(page,'map/p1');
  await role(page,'Load indexed links').click();
  await role(page,'Inspect ' + indexed).click();
  await page.getByText(/Refresh before searching/).waitFor();
  await heading(page,'Direct callers · 7').waitFor();
  assert.equal(await role(page,'Search full index').isDisabled(),true);
  for (const label of ['Previous file','Inspect ' + indexed,'Load indexed links','Trace paths']) {
    assert.equal(await role(page,label).count(),0);
  }
  await role(page,'Inspect ' + dependency).click();
  await heading(page,dependency).waitFor();
  assert.equal(await role(page,'Trace paths').count(),0);
  assert.equal(calls.length,2);
});

test('a late index response cannot transfer links across projects, even if both use the same base and path',async t => {
  const state = workspace();
  state.projects[1].map = state.projects[0].map;
  let release;
  const wait = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state,respond:async () => {
    await wait;
    return {json:{base,focus,matches:[focus],total:1,incoming:[edge(indexed,focus)]}};
  }});
  await navigate(page,'map/p1');
  const response = page.waitForResponse(r => r.url().includes('/projects/p1/map?'));
  await role(page,'Load indexed links').click();
  await page.getByText('Searching…').waitFor();
  await navigate(page,'map/p2');
  release();
  await (await response).finished();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  await heading(page,'Direct callers · 7').waitFor();
  assert.equal(await role(page,'Previous file').count(),0);
  assert.equal(await role(page,'Inspect ' + indexed).count(),0);
  assert.equal(calls.length,1);
});

test('map limits distinguish a partial index from a saved sample and link to PR progress',async t => {
  const state = workspace();
  const map = state.projects[0].map;
  map.truncated = true;
  state.runs = [run({id:'impact',number:42,status:'failed',finishedAt:time(13),
    map:{...map,head:'c'.repeat(40),partial:true,skipped:0,pr_index:{files:1249,edges:2840,overlay:false}}})];
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/run%3Aimpact');
  const snapshot = region(page,'Map snapshot');
  assert.match(await snapshot.innerText(),/PR head index · 1,249 files · 2,840 links/);
  assert.match(await snapshot.innerText(),/Saved impact sample · 9 links/);
  state.runs[0].map.pr_index.overlay = true;
  await role(page,'Refresh state').click();
  await snapshot.getByText(/Base with PR changes/).waitFor();
  assert.doesNotMatch(await snapshot.innerText(),/PR head index/);
  const warning = page.locator('.note.amber').filter({hasText:'The dependency index is partial'});
  assert.doesNotMatch(await warning.innerText(),/skipped|reached|sample|Coverage is incomplete/i);
  assert.equal(await link(warning,'View PR review progress').getAttribute('href'),'#/reviews/impact');
  await navigate(page,'map/p1');
  const sample = page.locator('.note.blue').filter({hasText:'This saved map shows a sample'});
  assert.match(await sample.innerText(),/9 of 42 paths and 9 of 57 links shown/);
  assert.match(await sample.innerText(),/Search full index/);
  assert.equal(await warning.count(),0);
  Object.assign(map,{partial:true,skipped:1});
  await role(page,'Refresh state').click();
  await warning.getByText(/Indexing skipped 1 file[.]/).waitFor();
  assert.equal(await link(page,'View PR review progress').count(),0);
  assert.deepEqual(calls,[]);
});

test('tentative and unmatched Go imports do not indicate a partial index',async t => {
  const state = workspace(), map = state.projects[0].map;
  const source = 'internal/checkout.go', target = 'shared/tax.go';
  Object.assign(map,{candidate_links:2,unresolved_imports:1,paths:[source,target],links:[edge(source,target,'candidate')]});
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/p1');
  const info = page.locator('.note.blue').filter({hasText:'2 tentative Go links'});
  assert.match(await info.innerText(),/External imports matched multiple targets/);
  assert.match(await info.innerText(),/1 Go import had no matching package in the same module/);
  assert.match(await info.innerText(),/no links to sibling copies/);
  assert.doesNotMatch(await info.innerText(),/partial|sample/i);
  assert.equal(await page.locator('.note.amber').filter({hasText:'dependency index'}).count(),0);
  await region(page,'Dependencies').getByText('tentative Go import',{exact:true}).waitFor();
  await role(page,'Inspect ' + target).click();
  await region(page,'Direct callers').getByText('tentative Go import',{exact:true}).waitFor();
  assert.deepEqual(calls,[]);
});

test('parse and resolution losses are identified without a generic display limit warning',async t => {
  const state = workspace(), map = state.projects[0].map;
  map.parse_gaps = 3;
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/p1');
  const warning = page.locator('.note.amber').filter({hasText:'The dependency index is partial'});
  assert.match(await warning.innerText(),/3 files were only partly parsed/);
  assert.doesNotMatch(await warning.innerText(),/skipped|sample|ambiguous/i);
  Object.assign(map,{parse_gaps:0,resolution_gap:true});
  await role(page,'Refresh state').click();
  await warning.getByText(/Ambiguous references or graph limits/).waitFor();
  assert.doesNotMatch(await warning.innerText(),/partly parsed|skipped|sample/i);
  Object.assign(map,{skipped:2,parse_gaps:1,truncated:true});
  await role(page,'Refresh state').click();
  await warning.getByText(/1 file was only partly parsed/).waitFor();
  assert.match(await warning.innerText(),/Indexing skipped 2 files/);
  assert.match(await warning.innerText(),/9 of 42 paths and 9 of 57 links shown/);
  assert.deepEqual(calls,[]);
});

test('PR impact samples use distinct file paths without comparing them to base or head totals',async t => {
  const state = workspace();
  state.runs = [run({id:'impact',number:42,status:'completed',finishedAt:time(13),
    map:{...state.projects[0].map,head:'c'.repeat(40),truncated:true,changed_paths:[focus,indexed],
      impacted_paths:[focus],candidate_links:1,unresolved_imports:2,pr_index:{files:52,edges:73,overlay:false}}})];
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/run%3Aimpact');
  const snapshot = region(page,'Map snapshot');
  assert.match(await snapshot.innerText(),/Saved impact sample · 9 links · 10 paths/);
  const info = page.locator('.note.blue').filter({hasText:'PR head · 1 tentative Go link'});
  assert.match(await info.innerText(),/PR head · 2 Go imports/);
  assert.doesNotMatch(await info.innerText(),/ of (42|57|52|73)|Search full index|partial/i);
  assert.equal(await link(info,'View PR review progress').getAttribute('href'),'#/reviews/impact');
  assert.deepEqual(calls,[]);
});

test('a historical impact snapshot groups sampled changes, callers and suggested tests independently of the saved map',async t => {
  const state = workspace();
  const candidate = 'test/price.spec.ts';
  state.runs = [run({id:'impact',number:42,status:'completed',finishedAt:time(13),
    map:{...state.projects[0].map,head:'c'.repeat(40),changed:20,impacted:36,head_parsed:1,
      changed_paths:[focus,'new/module.ts'],impacted_paths:callers,test_paths:[candidate]}})];
  const {page,calls} = await session(t,{state});
  await navigate(page,'map/run%3Aimpact');
  const snapshot = region(page,'Map snapshot');
  assert.equal(await snapshot.locator('time').getAttribute('datetime'),time(13));
  assert.match(await snapshot.innerText(),/Finished/);
  assert.deepEqual(await snapshot.locator('dd').allTextContents(),['20','36','42','57']);
  assert.doesNotMatch(await snapshot.innerText(),/PR head index|Base with PR changes/);
  assert.match(await snapshot.innerText(),/1 file newly parsed at the head/);
  assert.equal(await link(snapshot,'Saved branch map').getAttribute('href'),'#/map/p1');
  for (const label of ['Search full index','Load indexed links','Trace paths']) assert.equal(await role(page,label).count(),0);
  const group = page.getByLabel('File group');
  await group.selectOption('changed');
  assert.equal(await page.locator('.map-files button').count(),2);
  await group.selectOption('impacted');
  assert.equal(await page.locator('.map-files button').count(),callers.length);
  await page.getByLabel('Find file').fill('STEP-4');
  await role(page,'Inspect ' + focus).press('Enter');
  assert.equal(await group.inputValue(),'');
  assert.equal(await page.getByLabel('Find file').inputValue(),'');
  await role(page,'Previous file').click();
  assert.equal(await group.inputValue(),'impacted');
  assert.equal(await page.getByLabel('Find file').inputValue(),'STEP-4');
  assert.equal(await focused(heading(page,callers[4])),true);
  await page.getByText('Suggested tests · 1').click();
  await role(page.locator('.test-options'),candidate).click();
  assert.equal(await group.inputValue(),'tests');
  assert.equal(await focused(heading(page,candidate)),true);
  await link(snapshot,'Saved branch map').click();
  await role(page,'Load indexed links').waitFor();
  assert.deepEqual(calls,[]);
});

test('expanded evidence and high fan-out maps preserve long paths and fit narrow viewports',async t => {
  const state = workspace();
  const path = 'src/<b data-raw=1>/' + 'x'.repeat(145) + '/Résumé.ts';
  state.projects[0].memories[0].paths = [path];
  const map = state.projects[0].map;
  map.links.push(edge(path,focus));
  const {page,calls} = await session(t,{state});
  await page.evaluate(axe.source);
  for (const route of ['memory/p1','map/p1']) {
    await navigate(page,route);
    if (route.startsWith('memory')) {
      await page.locator('.memory-entry summary').first().click();
      assert.equal(await page.locator('.file-list code').first().textContent(),path);
    } else {
      await page.getByText('3 more direct callers').click();
      await page.getByText('Languages · 2').click();
      await role(region(page,'Direct callers'),path).waitFor();
    }
    assert.equal(await page.locator('[data-raw]').count(),0);
    for (const width of [320,740,1380]) {
      await page.setViewportSize({width,height:880});
      assert.deepEqual(await auditLayout(page),[],route + ' at ' + width);
    }
  }
  assert.deepEqual(calls,[]);
});
