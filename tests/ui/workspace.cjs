// Only synthetic repositories. No browser requests leave the test harness.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,link,heading,session,navigate,fixture,auditLayout} = require('./browser.cjs');

function history() {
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

test('the first review explains its effects and a paused project explains why it cannot start',async t=>{
  const state=fixture();
  state.projects=[state.projects[0]];
  const {page,calls}=await session(t,{state,width:375});
  await heading(page,'Review a pull request').waitFor();
  await page.getByText(/can post comments on GitHub/).waitFor();
  assert.equal(await page.getByRole('region',{name:'Review metrics'}).count(),0);
  assert.ok(await role(page,'Run review').isEnabled());
  state.projects[0].enabled=false;
  await role(page,'Refresh state').click();
  await page.getByText(/All projects are paused/).waitFor();
  assert.ok(await role(page,'Run review').isDisabled());
  assert.equal(await page.locator('.disabled-control').getAttribute('title'),'Enable a project in Projects first.');
  assert.deepEqual(calls,[]);
});

test('the sample queue has distinct commits and a report to try the filters without writes',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  const list=page.getByRole('list',{name:'Matching PR reports'});
  await list.getByRole('link').first().waitFor();
  const commits=await list.locator('code').allTextContents();
  assert.ok(commits.length>1);
  assert.equal(new Set(commits).size,commits.length);
  await list.getByRole('link').first().click();
  await page.getByLabel('Finding severity').selectOption('medium');
  assert.equal(await page.locator('#saved-findings li:visible').count(),1);
  await role(page,'Clear finding filters').click();
  assert.equal(await page.locator('#saved-findings li:visible').count(),3);
  assert.deepEqual(calls,[]);
});

test('the report separates execution from the check, and jumps to the evidence for this revision', async t => {
  const state=history();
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

test('search, severity and private ratings compose without changing original finding indices',async t=>{
  const state=history();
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

test('a failed review without findings is not counted as a clean result and local list search survives return',async t=>{
  const state=history();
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

test('navigation works collapsed, color follows the system when chosen and only display choices persist',async t=>{
  const {page,calls}=await session(t,{state:history()});
  const theme=page.getByRole('combobox',{name:'Color theme'});
  await theme.selectOption('system');
  const background=()=>page.evaluate(()=>getComputedStyle(document.body).backgroundColor);
  await page.emulateMedia({colorScheme:'dark'});
  const dark=await background();
  await page.emulateMedia({colorScheme:'light'});
  assert.notEqual(await background(),dark);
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
