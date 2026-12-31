const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {role,link,heading,last,revision,project,fixture,origin,session,navigate,submit,approveReview,auditLayout} = require('./browser.cjs');

const pullList = (id='p1') => ({target:'/api/projects/'+id+'/pulls',method:'GET',data:null});

suite('Console workflows',{concurrency:2},()=>{
test('same-origin login, failed attempt, session expiry and sign out leave no browser storage', async t => {
  const {page, expire} = await session(t, {signedIn:false});
  const password = page.getByLabel('Console access token');
  await password.fill('wrong');
  await role(page,'Sign in').click();
  await page.getByRole('alert').waitFor();
  assert.equal(await password.inputValue(), '');
  await password.fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Review overview').waitFor();
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
  assert.equal(page.url().includes('token'), false);
  await navigate(page,'projects');
  await role(page,'Edit').first().click();
  expire();
  await role(page,'Save settings').click();
  await password.waitFor();
  assert.equal(await page.getByRole('dialog').count(), 0);
  assert.equal((await page.locator('body').innerText()).includes('Lyra'), false);
  await password.fill('synthetic-token');
  await role(page,'Sign in').click();
  await role(page,'Sign out').click();
  await password.waitFor();
});

test('offline setup only sends explicitly submitted credentials and never tries discovery', async t => {
  const state = fixture();
  state.system = {...state.system, offline:true, engine:false, github:false, webhook:false};
  state.projects = state.runs = null;
  const {page, calls} = await session(t, {state});
  await role(page,'Connect GitHub').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Numeric App ID/).fill('42');
  await dialog.getByLabel(/Private key/).setInputFiles({name:'example.pem',mimeType:'text/plain',
    buffer:Buffer.from('-----BEGIN PRIVATE KEY-----\nexample\n-----END PRIVATE KEY-----')});
  assert.equal(await dialog.getByRole('checkbox',{name:/Use signed webhooks/}).isChecked(),false);
  assert.equal(await dialog.getByLabel(/Webhook secret/).isVisible(),false);
  await submit(page,'Save credentials');
  assert.equal(calls.length, 1);
  assert.equal(last(calls).target, '/api/setup');
  assert.equal(last(calls).data.appId,42);
  assert.equal(last(calls).data.generateWebhookSecret,true);
  assert.equal('webhookSecret' in last(calls).data,false);
  assert.equal((await page.content()).includes('-----BEGIN'), false);
  await heading(page,'Settings').waitFor();
  assert.equal(await role(page,'Add project').count(),0);
  assert.equal(await link(page,'Sleipnir v1.22.2 license').count(),0);
});

test('managed provider links lead to Settings without saving project edits or starting work', async t => {
  const state = fixture();
  Object.assign(state.system,{engine:false,runtime:'file-only',providerSetup:{
    managed:true,phase:'idle',busy:false,chatgpt:false,heimdallm:false,revision:'synthetic-setup'}});
  const {page,calls} = await session(t,{state,width:320});
  const main = page.locator('main');
  for (const path of ['overview','reviews','projects','projects/p1']) {
    await navigate(page,path);
    assert.equal(await link(main,'Sign in with ChatGPT in Settings').getAttribute('href'),'#/settings');
    if (path !== 'projects') assert.equal(await role(main,'Run review').isDisabled(),true);
  }
  await role(main,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  await dialog.getByLabel('Heimdallm model ID').fill('heimdallm/sample/one');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/Review providers in Settings/}).waitFor();
  await dialog.getByText(/Heimdallm is unavailable.*Leaving discards unsaved edits/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await link(dialog,'Add a Heimdallm key in Settings').click();
  await role(page,'Keep editing').click();
  assert.equal(await dialog.getByLabel('Heimdallm model ID').inputValue(),'heimdallm/sample/one');
  await link(dialog,'Add a Heimdallm key in Settings').click();
  await role(page,'Discard changes').click();
  await dialog.waitFor({state:'hidden'});
  await heading(page,'Settings').waitFor();
  state.system.providerSetup.busy = true;
  await role(page,'Refresh state').click();
  await page.waitForFunction(() => !document.querySelector('#refresh').hasAttribute('aria-busy'));
  await navigate(page,'projects/p1');
  await link(main,'Review providers in Settings').waitFor();
  assert.equal(await link(main,'Sign in with ChatGPT in Settings').count(),0);
  assert.deepEqual(calls,[]);
});

test('externally managed and offline setup keeps unavailable actions disabled and status guidance local', async t => {
  const state = fixture();
  Object.assign(state.system,{engine:false,github:false,setupLocked:true,runtime:'file-only',
    providerSetup:{managed:false}});
  const {page,calls} = await session(t,{state});
  await navigate(page,'projects/p1');
  assert.equal(await role(page,'Run review').isDisabled(),true);
  await page.locator('.note').getByText(/GitHub access is managed externally/).waitFor();
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByText(/Astra is unavailable.*Accounts are managed externally/).waitFor();
  assert.equal(await link(dialog,'Sign in with ChatGPT in Settings').count(),0);
  await submit(page,'Cancel');
  state.projects = [];
  await navigate(page,'overview');
  await role(page,'Refresh state').click();
  await heading(page,'GitHub connection unavailable').waitFor();
  await page.locator('.intro').getByText(/GitHub credentials are managed externally/).waitFor();
  assert.equal(await role(page,'Connect GitHub').count(),0);
  assert.equal(await role(page,'Register App').count(),0);
  assert.equal(await link(page,'View settings').getAttribute('href'),'#/settings');
  Object.assign(state.system,{offline:true,runtime:'offline',github:true,setupLocked:false,providerSetup:{managed:true}});
  await role(page,'Refresh state').click();
  await heading(page,'GitHub credentials saved').waitFor();
  assert.equal(await role(page,'Add project').count(),0);
  assert.equal(await role(page,'Register App').count(),0);
  await page.locator('.steps').getByText(/Live reviews are unavailable offline/).waitFor();
  assert.deepEqual(calls,[]);
});

test('file-only runtime is visible before starting work and the license opens only on the same origin', async t => {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',engineStatus:'Test status'});
  const {page,calls} = await session(t,{state});
  await navigate(page,'settings');
  await page.getByText('File-only',{exact:true}).waitFor();
  await page.getByText('Test status').waitFor();
  await page.getByText(/Read-only source review with shell execution disabled/).waitFor();
  const license = link(page,'Sleipnir v1.22.2 license');
  assert.equal(await license.getAttribute('href'),'/api/licenses/sleipnir');
  assert.equal(calls.length,0);
  const requests = [];
  await page.context().route('**/*',route => {
    if (route.request().url() !== origin + '/api/licenses/sleipnir') return route.abort();
    requests.push(route.request().method());
    return route.fulfill({contentType:'text/plain',body:'Test license'});
  });
  const opened = page.context().waitForEvent('page',{timeout:10000});
  await license.click();
  const popup = await opened;
  await popup.getByText('Test license').waitFor({timeout:10000});
  await popup.close();
  assert.deepEqual(requests,['GET']);
  await navigate(page,'reviews');
  await role(page,'Run review').click();
  await page.getByRole('dialog').getByText(/File-only.*shell execution disabled/).waitFor();
  await page.getByText('No open pull requests in this project.').waitFor();
  const picker=page.getByRole('dialog',{name:'Run review'});
  await picker.getByText('Check changes before opening a PR').click();
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async()=>{throw new Error('disabled');}}}));
  await role(picker,'Copy command').click();
  await picker.getByText(/Command selected/).waitFor();
  assert.equal(await page.evaluate(()=>getSelection().toString()),'argus check --html review.html');
  await role(picker,'Test list').press('Enter');
  await role(picker,'Copy test command').click();
  await picker.getByText(/Command selected/).waitFor();
  assert.equal(await page.evaluate(()=>getSelection().toString()),'argus check --tests=first');
  await role(picker,'Agent task').press('Space');
  await role(picker,'Copy task command').click();
  await picker.getByText(/Command selected/).waitFor();
  assert.equal(await page.evaluate(()=>getSelection().toString()),'argus check --task');
  await role(page,'Cancel').click();
  assert.deepEqual(calls,[pullList()]);
});

test('local change commands stay separate from the review form on a phone',async t=>{
  const {page,calls}=await session(t,{width:320});
  await navigate(page,'reviews');
  await role(page,'Run review').click();
  const picker=page.getByRole('dialog',{name:'Run review'});
  const local=picker.locator('.local-report');
  await local.getByText('Check changes before opening a PR').press('Enter');
  const target=local.getByRole('combobox',{name:'What to check locally'});
  const fields=()=>target.evaluate(el=>[...new FormData(el.form)]);
  const before=await fields();
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{
    async writeText(value){window.copied=value;}
  }}));
  for (const [value,flags] of [
    ['staged',' --staged'],['unstaged',' --unstaged'],['last',' --base HEAD~1'],
    ['next',' --base main --staged'],['branch',' --base main'],['edits',''],['working',' --base main --worktree']
  ]) {
    await target.selectOption(value);
    const cmd='argus check'+flags;
    const output=local.locator('.local-command code');
    assert.deepEqual(await output.allTextContents(),[cmd+(value==='staged'?' --html review.html':' --task')]);
    await role(local,'Offline report').click();
    assert.equal(await local.getByRole('status',{includeHidden:true}).textContent(),'');
    await role(local,'Copy command').press('Enter');
    assert.equal(await page.evaluate(()=>window.copied),cmd+' --html review.html');
    await role(local,'Test list').click();
    assert.deepEqual(await output.allTextContents(),[cmd+' --tests=first']);
    await role(local,'Copy test command').click();
    assert.equal(await page.evaluate(()=>window.copied),cmd+' --tests=first');
    await role(local,'Agent task').click();
    assert.deepEqual(await output.allTextContents(),[cmd+' --task']);
    assert.equal(await role(local,'Agent task').getAttribute('aria-pressed'),'true');
    await role(local,'Copy task command').click();
    assert.equal(await page.evaluate(()=>window.copied),cmd+' --task');
    assert.deepEqual(await fields(),before);
  }
  await local.getByText('Need the CLI?').click();
  await local.getByText('argus help check').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[pullList()]);
});

async function assertReviewNavigation(page) {
  assert.equal(await page.locator('a[href*="#/evaluations"]').count(),0);
  assert.doesNotMatch(await page.locator('body').innerText(),/\bevaluations?\b|\bbenchmarks?\b|preview plan|import report/i);
}

async function visitRetiredRoute(page, target) {
  await page.evaluate(target=>{ location.hash = '#/' + target; },target);
  await page.waitForFunction(()=>location.hash==='#/overview' &&
    document.querySelector('nav a[aria-current]')?.getAttribute('href')==='#/overview');
  await page.locator('main[data-page="overview"]').waitFor();
  await assertReviewNavigation(page);
}

test('an old bookmark opened at sign-in redirects only after the dashboard is ready', async t => {
  const {page,calls} = await session(t,{signedIn:false});
  await page.evaluate(() => new Promise(resolve => {
    window.addEventListener('hashchange',() => resolve(),{once:true});
    location.hash = '#/evaluations/history';
  }));
  await heading(page,'Sign in to Argus').waitFor();
  assert.equal(new URL(page.url()).hash,'#/evaluations/history');
  assert.equal(await page.locator('main[data-page]').count(),0);
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await page.locator('main[data-page="overview"]').waitFor();
  assert.equal(new URL(page.url()).hash,'#/overview');
  await assertReviewNavigation(page);
  assert.deepEqual(calls,[]);
});

test('legacy evaluation state and bookmarks leave desktop, mobile, search and Settings focused on reviews', async t => {
  // A server can still supply benchmark data to API clients.
  const state=fixture();
  Object.assign(state.system,{benchmark:true,benchmarkRunning:true,corpora:['fixtures'],planCorpora:['fixtures']});
  state.evaluations={model:'Synthetic benchmark',planned:2,completed:1,configs:[]};
  const {page,calls}=await session(t,{state});
  await assertReviewNavigation(page);
  await navigate(page,'settings');
  await heading(page,'Settings').waitFor();
  await assertReviewNavigation(page);
  await page.keyboard.press('Control+k');
  const search=page.getByLabel('Search console');
  await search.fill('eval');
  await assertReviewNavigation(page);
  await search.fill('');
  await page.keyboard.press('Escape');
  await search.waitFor({state:'hidden'});
  await visitRetiredRoute(page,'evaluations');
  await page.setViewportSize({width:320,height:760});
  await role(page,'Open navigation').click();
  const drawer=page.getByRole('dialog');
  await drawer.waitFor();
  await assertReviewNavigation(page);
  await link(drawer,'Settings').click();
  await heading(page,'Settings').waitFor();
  await assertReviewNavigation(page);
  await visitRetiredRoute(page,'evaluations/history');
  await visitRetiredRoute(page,'evaluations/'+'a'.repeat(64)+'?tab=details');
  assert.deepEqual(calls.filter(c=>c.target.startsWith('/api/evaluations')),[]);
});

test('sample data is opt-in, scoped, keyboard-searchable and read-only', async t => {
  const state = fixture();
  state.projects = [];
  const {page, calls} = await session(t, {state});
  await role(page.locator('main'),'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas-Studio');
  assert.equal((await page.locator('main').innerText()).includes('Lyra-Works'),false);
  await page.keyboard.press('Control+k');
  await page.getByLabel('Search console').fill('> review');
  await page.getByText('No matching actions.').waitFor();
  assert.equal(await role(page,'Actions').count(),0);
  await page.getByLabel('Search console').fill('https://github.com/Atlas-Studio/relay/pull/42');
  assert.equal(await page.locator('button.result').count(),0);
  await page.getByLabel('Search console').fill('Atlas-Studio/relay');
  await page.keyboard.press('Enter');
  await heading(page, 'Atlas-Studio/relay').waitFor();
  assert.equal(await role(page,'Edit settings').count(),0);
  for (const target of ['reviews','projects','memory','map','settings']) {
    await navigate(page,target);
    await assertReviewNavigation(page);
    assert.equal(await page.locator('main').getByRole('button', {name:/Run review|Add memory|Build code map|Start evaluation|Preview plan|Edit settings|Replace credentials/}).count(),0);
  }
  await visitRetiredRoute(page,'evaluations/history');
  await page.locator('.banner.sample').waitFor();
  assert.equal(calls.length,0);
  await role(page,'Exit preview').click();
  await page.locator('.intro').waitFor();
});

test('console search finds exact PR revisions before opening a scoped review picker',async t=>{
  const state=fixture();
  const run={number:9,status:'completed',repo:'Lyra/merchant',projectId:'p1',gateConclusion:'success'};
  state.runs=[
    {...run,id:'prior',head:'b'.repeat(40),createdAt:'2026-06-01T10:00:00Z'},
    {...run,id:'last',head:'a'.repeat(40),gateConclusion:'failure',createdAt:'2026-06-02T10:00:00Z'},
    {...run,id:'other',repo:'Atlas/client',projectId:'p2',createdAt:'2026-06-03T10:00:00Z'},
    {...run,id:'prefix',number:91,createdAt:'2026-06-03T10:00:00Z'}
  ];
  const {page,calls}=await session(t,{state});
  await page.getByLabel('Organization').selectOption('Lyra');
  const search=page.getByRole('dialog',{name:'Search'});
  const query=search.getByLabel('Search console');
  await page.keyboard.press('Control+k');
  await query.fill('https://github.com/Atlas/client/pull/9');
  await search.getByText('No matches in this workspace.').waitFor();
  await query.fill('#9');
  const items=search.locator('.result');
  assert.equal(await items.count(),3);
  assert.equal(await items.first().getAttribute('href'),'#/reviews/last');
  assert.match(await items.first().innerText(),/aaaaaaaa.*Check failed/);
  assert.equal(await items.last().getAttribute('href'),'#/reviews/prior');
  await query.press('Enter');
  await page.waitForURL('**/#/reviews/last');
  await page.getByText('Merge check failed',{exact:true}).waitFor();
  assert.deepEqual(calls,[]);
  await page.keyboard.press('Control+k');
  await query.fill('https://github.com/lyra/merchant/pull/9/files#diff-123');
  await page.evaluate(axe.source);
  for(const width of [320,390,768,1360]) {
    await page.setViewportSize({width,height:680});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await query.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  assert.equal(await items.nth(1).evaluate(el=>el===document.activeElement),true);
  assert.deepEqual(calls,[]);
  await page.keyboard.press('Enter');
  const picker=page.getByRole('dialog',{name:'Run review'});
  await picker.getByText('No open pull requests in this project.').waitFor();
  assert.equal(await picker.getByLabel('Pull request number').inputValue(),'9');
  assert.deepEqual(calls,[pullList()]);
  assert.equal(await page.evaluate(()=>JSON.stringify(localStorage).includes('github.com')),false);
  assert.equal(page.url().includes('github.com'),false);
});

test('console actions open the right editor and recheck paused projects on activation', async t=>{
  const {page,state,calls}=await session(t);
  await page.keyboard.press('Control+k');
  const search=page.getByRole('dialog',{name:'Search'});
  const query=search.getByLabel('Search console');
  await role(search,'Actions').click();
  assert.equal(await query.inputValue(),'> ');
  await query.fill('> edit client');
  await query.press('Enter');
  const editor=page.getByRole('dialog',{name:'Review settings'});
  await editor.getByText('Atlas/client',{exact:true}).waitFor();
  await submit(page,'Cancel');
  await page.keyboard.press('Control+k');
  await query.fill('Lyra/merchant#117');
  await search.getByText('Review Lyra/merchant #117').waitFor();
  state.projects[0].enabled=false;
  const response=page.waitForResponse(r=>r.url().endsWith('/api/state'));
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await (await response).finished();
  await query.press('Enter');
  await search.getByText(/Enable this project/).waitFor();
  assert.deepEqual(calls,[]);
});

test('discovery presents only unregistered repositories and registers the selected installation', async t => {
  const state = fixture();
  const {page,calls} = await session(t,{state,respond: call => call.target === '/api/discover' ?
    {json:{projects:[...state.projects,project('Lyra/new-project','p3')]}} : null});
  await navigate(page,'projects');
  await role(page,'Add project').click();
  const dialog = page.getByRole('dialog');
  const list = dialog.getByLabel(/GitHub repositories/);
  await list.waitFor();
  assert.equal(await list.locator('option').count(),1);
  await list.selectOption({index:0});
  await submit(page,'Add project');
  assert.deepEqual(last(calls), {target:'/api/projects', method:'POST', data:{installation:42,repo:'Lyra/new-project'}});
});

test('project review settings validate duplicate rules, preserve models and send explicit gate', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('GitHub merge check').selectOption('high');
  await dialog.getByLabel('Timeout (minutes)').fill('12');
  await dialog.getByLabel('Review depth').selectOption('deep');
  await dialog.getByRole('radio',{name:'Signed webhooks',exact:true}).check();
  for (const name of ['Tests','tests']) {
    await role(dialog,'Add rule').click();
    await dialog.getByLabel('Rule name').last().fill(name);
    await dialog.getByLabel('When this changes').last().fill('service/**');
    await dialog.getByLabel('Require a separate change').last().fill('tests/**');
  }
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await role(dialog,'Remove').last().click();
  await submit(page,'Save settings');
  assert.deepEqual(last(calls), {target:'/api/projects/p1/settings', method:'POST', data:{
    enabled:true,automatic:true,depth:'deep',team:8,budget:4,timeoutMinutes:12,memoryDays:30,
    gate:'high',rules:[{name:'Tests',when:'service/**',require:'tests/**'}],models:[]
  }});
});

test('reviews and baseline maps are distinct jobs and failures remain visible', async t => {
  const state = fixture();
  state.runs = [{id:'r1',projectId:'p1',repo:'Lyra/merchant',number:44,status:'running',createdAt:new Date().toISOString(),
    gateConclusion:'failure',message:'<i data-plain>example</i>',policyFailures:[{name:'Service tests',path:'service/one.go',reason:'Tests needed'}]}];
  const {page,calls} = await session(t,{state});
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('44');
  await approveReview(page);
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',data:{number:44,permit:revision(44).permit}});
  await link(page,'Lyra/merchant #44').click();
  await heading(page,'Safeguard failures').waitFor();
  assert.equal(await page.locator('[data-plain]').count(),0);
  assert.ok((await page.locator('main').innerText()).includes('<i data-plain>'));
  await role(page,'Cancel run').click();
  await submit(page,'Cancel run');
  assert.equal(last(calls).target,'/api/runs/r1/cancel');
  await navigate(page,'map/p1');
  await role(page,'Build code map').click();
  await submit(page,'Start indexing');
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',data:{number:0}});
  assert.deepEqual(calls.filter(call=>call.method==='GET'),[pullList()]);
});

test('opening, searching and selecting an open PR still requires a separate review action', async t => {
  const pulls = [
    {number:42,title:'Reconcile <i data-plain>totals</i>',draft:true,baseRef:'stable',head:'a7d3e1101bcc',updatedAt:new Date().toISOString()},
    {number:53,title:'New search',draft:false,baseRef:'main',head:'bf0353b1'}
  ];
  const {page,calls} = await session(t,{respond:call => {
    if (call.target.endsWith('/pulls')) return {json:{partial:true,pulls}};
  }});
  assert.deepEqual(calls,[]);
  await role(page,'Run review').click();
  const review = page.getByRole('dialog',{name:'Run review'});
  const picker = review.getByRole('region',{name:'Open pull requests'});
  await picker.getByText(/partial list/).waitFor();
  assert.equal(await page.getByRole('dialog').count(),1);
  assert.equal(await role(review,'Browse open PRs').count(),0);
  assert.deepEqual(calls,[pullList()]);
  assert.equal(await picker.locator('[data-plain]').count(),0);
  assert.equal(await picker.locator('.pull-item').count(),2);
  assert.match(await picker.innerText(),/a7d3e110/);
  const filter = picker.getByLabel('Pull request number');
  await filter.fill('missing');
  await picker.getByText('No matching pull requests.').waitFor();
  for (const query of ['#42','RECONCILE','stable','a7d3','draft']) {
    await filter.fill(query);
    assert.equal(await picker.locator('.pull-item').count(),1);
  }
  await filter.press('Enter');
  assert.equal(await picker.locator('.pull-item').evaluate(el=>document.activeElement===el),true);
  await page.keyboard.press('Enter');
  assert.equal(await filter.inputValue(),'42');
  assert.equal(await picker.locator('.pull-item').getAttribute('aria-pressed'),'true');
  assert.match(await review.innerText(),/publish comments on GitHub/);
  assert.equal(await picker.locator('.pull-item bdi').first().innerText(),pulls[0].title);
  await filter.fill('52');
  await picker.getByText(/#52 is outside this list/).waitFor();
  assert.equal(await picker.locator('.pull-item[aria-pressed="true"]').count(),0);
  await filter.fill('RECONCILE');
  assert.equal(await picker.locator('.pull-item').getAttribute('aria-pressed'),'false');
  await picker.locator('.pull-item').press('Enter');
  assert.deepEqual(calls,[pullList()]);
  await role(review,'Preview revision').click();
  const confirm = page.getByRole('dialog',{name:'Confirm review'});
  await confirm.getByText(/commits changed since your last view/).waitFor();
  assert.equal(await role(confirm,'Start review').isDisabled(),true);
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:42}}]);
  await confirm.getByLabel(/I approve reviewing PR #42/).check();
  await role(confirm,'Start review').click();
  await confirm.waitFor({state:'hidden'});
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',data:{number:42,permit:revision(42).permit}});
});

test('a PR link resolves locally, binds the repository and leaves preview and approval separate',async t=>{
  const {page,calls}=await session(t,{width:320});
  await role(page,'Run review').click();
  const dialog=page.getByRole('dialog',{name:'Run review'});
  const input=dialog.getByLabel('Pull request number');
  const preview=role(dialog,'Preview revision');
  await dialog.getByText('No open pull requests in this project.').waitFor();
  assert.equal(await preview.isDisabled(),true);
  for(const text of ['#91',' 91 ','lyra/Merchant#91','https://github.com/LYRA/merchant/pull/91/',
    'https://github.com/lyra/merchant/pull/91/commits/abcd123','https://github.com/Lyra/merchant/pull/91/changes#diff-abc']) {
    await input.fill(text);
    assert.equal(await preview.isEnabled(),true,text);
    await dialog.getByText('Lyra/merchant #91',{exact:true}).waitFor();
  }
  for(const value of ['0','1.2','#-1','3e3','2147483648','https://github.com/Lyra/merchant/issues/91',
    'https://other.test/Lyra/merchant/pull/91','https://github.com/Lyra/merchant/pull/91/other',
    'https://github.com/Elsewhere/unknown/pull/91','https://github.com/Lyra/merchant/pull/91/../92']) {
    await input.fill(value);
    assert.equal(await preview.isDisabled(),true,value);
  }
  await input.fill('https://github.com/Lyra/merchant/pull/91/files?diff=split#discussion_r1234');
  await input.press('Enter');
  assert.equal(await preview.evaluate(el=>el===document.activeElement),true);
  assert.deepEqual(calls,[pullList()]);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await preview.click();
  const confirm=page.getByRole('dialog',{name:'Confirm review'});
  await confirm.getByText('Lyra/merchant #91').waitFor();
  assert.equal(await role(confirm,'Start review').isDisabled(),true);
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:91}}]);
});

test('links cannot silently change project, reach a paused project or cross organization scope',async t=>{
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only',githubReports:true,githubThreads:true});
  Object.assign(state.projects[1],{private:false,githubReports:true});
  state.projects.push({...state.projects[0],id:'disabled',repo:'Lyra/disabled',enabled:false});
  const {page,calls}=await session(t,{state,width:1360});
  const picker=page.getByRole('dialog',{name:'Run review'});
  const input=picker.getByLabel('Pull request number');
  const choose=picker.getByLabel('Project');
  const target='https://github.com/Atlas/client/pull/42';
  await role(page,'Run review').click();
  await picker.getByText('No open pull requests in this project.').waitFor();
  await input.fill('Lyra/disabled#42');
  await picker.getByText(/project is unavailable here/).waitFor();
  await input.fill(target);
  assert.equal(await choose.inputValue(),'p1');
  await picker.getByText(/Findings for forks, bots and unverified authors stay local/).waitFor();
  assert.equal(await role(picker,'Preview revision').isDisabled(),true);
  assert.deepEqual(calls,[pullList()]);
  await role(picker,'Use Atlas/client #42').click();
  assert.equal(await choose.inputValue(),'p2');
  await picker.getByText(/Public PR.*summary and inline comments.*anyone to read/).waitFor();
  assert.equal(await input.inputValue(),'42');
  await picker.getByText('No open pull requests in this project.').waitFor();
  assert.deepEqual(calls,[pullList(),pullList('p2')]);
  await submit(page,'Cancel');
  await page.getByLabel('Organization').selectOption('Lyra');
  await role(page,'Run review').click();
  await picker.getByText('No open pull requests in this project.').waitFor();
  await input.fill(target);
  await picker.getByText(/project is unavailable here/).waitFor();
  assert.equal(await role(picker,'Use Atlas/client #42').count(),0);
  assert.equal(await role(picker,'Preview revision').isDisabled(),true);
  assert.deepEqual(calls,[pullList(),pullList('p2'),pullList()]);
});

test('inline PR list resets on project change, supports retry and keeps manual entry available', async t => {
  const {page,calls} = await session(t,{width:320,respond:call => {
    if (!call.target.endsWith('/pulls')) return;
    if (calls.length === 1) return {json:{pulls:[{number:71,title:'a'.repeat(250),baseRef:'b'.repeat(210)}]}};
    if (calls.length === 2) return {json:{pulls:null}};
    if (calls.length === 3) return {status:502,json:{error:'GitHub unavailable'}};
    return {json:{pulls:[{number:84,title:'Fresh result'}]}};
  }});
  await role(page,'Run review').click();
  const review = page.getByRole('dialog',{name:'Run review'});
  const picker = review.getByRole('region',{name:'Open pull requests'});
  const input = review.getByLabel('Pull request number');
  await picker.locator('.pull-item').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await input.fill('71');
  await picker.locator('.pull-item').click();
  assert.deepEqual(await auditLayout(page),[]);
  await review.getByLabel('Project').selectOption('p2');
  await picker.getByText('No open pull requests in this project.').waitFor();
  assert.equal(await input.inputValue(),'');
  assert.equal(await review.locator('.pull-summary').count(),0);
  assert.deepEqual(calls,[pullList(),pullList('p2')]);
  await input.fill('12');
  await role(picker,'Refresh list').click();
  await picker.getByText('GitHub unavailable').waitFor();
  assert.equal(await input.inputValue(),'12');
  await role(picker,'Retry').click();
  await picker.getByText('Fresh result').waitFor();
  assert.equal(await input.inputValue(),'12');
  assert.deepEqual(calls,[pullList(),pullList('p2'),pullList('p2'),pullList('p2')]);
  await approveReview(page);
  assert.deepEqual(last(calls),{target:'/api/projects/p2/run',method:'POST',data:{number:12,permit:revision(12).permit}});
});

test('a late PR list cannot replace a newer selection after switching away and back', async t => {
  let release, count = 0;
  const delayed = new Promise(resolve=>{release=resolve;});
  t.after(()=>release());
  const {page,calls} = await session(t,{respond:async call=>{
    if (!call.target.endsWith('/pulls')) return;
    const index = ++count;
    if (index === 1) await delayed;
    return {json:{pulls:[{number:index,title:'Result '+index}]}};
  }});
  const first = page.waitForRequest(req=>req.url().endsWith('/p1/pulls'));
  await role(page,'Run review').click();
  await first;
  const review = page.getByRole('dialog',{name:'Run review'});
  const picker = review.getByRole('region',{name:'Open pull requests'});
  await picker.getByText('Loading open pull requests…').waitFor();
  assert.equal(await role(picker,'Refresh list').isDisabled(),true);
  const choose = review.getByLabel('Project');
  await choose.selectOption('p2');
  await picker.getByText('Result 2').waitFor();
  await choose.selectOption('p1');
  await picker.getByText('Result 3').click();
  const firstDone = page.waitForResponse(res=>res.url().endsWith('/p1/pulls'));
  release();
  await (await firstDone).finished();
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  assert.equal(await picker.locator('.pull-item').count(),1);
  await picker.getByText('Result 3').waitFor();
  assert.equal(await review.getByLabel('Pull request number').inputValue(),'3');
  assert.deepEqual(calls,[pullList(),pullList('p2'),pullList()]);
});

test('manual preview can finish while the open PR list is still loading', async t => {
  let release;
  const delayed = new Promise(resolve=>{release=resolve;});
  t.after(()=>release());
  const {page,calls} = await session(t,{respond:async call=>{
    if (!call.target.endsWith('/pulls')) return;
    await delayed;
    return {json:{pulls:[{number:47,title:'Arrived late'}]}};
  }});
  const first = page.waitForRequest(req=>req.url().endsWith('/p1/pulls'));
  await role(page,'Run review').click();
  await first;
  await page.getByLabel('Pull request number').fill('36');
  await role(page,'Preview revision').click();
  const confirm = page.getByRole('dialog',{name:'Confirm review'});
  await confirm.getByText('Lyra/merchant #36').waitFor();
  const done = page.waitForResponse(res=>res.url().endsWith('/p1/pulls'));
  release();
  await (await done).finished();
  assert.equal(await page.getByText('Arrived late').count(),0);
  assert.equal(await role(confirm,'Start review').isDisabled(),true);
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:36}}]);
});

async function previewDialog(page, number) {
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill(String(number));
  await role(page,'Preview revision').click();
  const dialog = page.getByRole('dialog',{name:'Confirm review'});
  await dialog.waitFor();
  return dialog;
}

test('restricted previews require a file-only deployment and never offer confirmation when blocked', async t => {
  const state = fixture();
  const preview = revision(72,{allowed:false,permit:'',restricted:true,private:false,draft:true,baseRef:'<b data-plain>main</b>'});
  const {page,calls} = await session(t,{state,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  const dialog = await previewDialog(page,72);
  await dialog.getByText(/Review blocked/).waitFor();
  await dialog.getByText('Draft').waitFor();
  assert.equal(await dialog.locator('[data-plain]').count(),0);
  assert.match(await dialog.innerText(),/Project memory is excluded/);
  assert.equal(await dialog.getByRole('checkbox').count(),0);
  assert.equal(await role(dialog,'Start review').count(),0);
  await role(dialog,'Cancel').click();
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:72}}]);
});

test('a blocked file-only preview points to current provider and project settings', async t => {
  const state = fixture();
  state.system.runtime = 'file-only';
  const {page,calls} = await session(t,{state,respond:call => call.target.endsWith('/preview') ? {json:revision(call.data.number,
    {allowed:false,permit:'',restricted:call.data.number === 18})} : undefined});
  for (const number of [17,18]) {
    const dialog = await previewDialog(page,number);
    await dialog.getByText(/recheck the review provider in Settings/).waitFor();
    assert.equal(await dialog.getByText(/needs an available file-only worker/).count(),0);
    assert.equal(await role(dialog,'Start review').count(),0);
    await role(dialog,'Cancel').click();
  }
  assert.deepEqual(calls,[17,18].flatMap(number=>[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number}}]));
});

test('review permits are ephemeral, commit-bound and single-use even after failed submission', async t => {
  const first = revision(37);
  const second = revision(37,{head:'c'.repeat(64),permit:'synthetic-second-use'});
  let previews = 0, runs = 0;
  const {page,calls} = await session(t,{respond:call => {
    if (call.target.endsWith('/preview')) return {json:++previews === 1 ? first : second};
    if (call.target.endsWith('/run') && ++runs === 1) return {status:409,json:{error:'The head changed.'}};
  }});
  const dialog = await previewDialog(page,37);
  const start = role(dialog,'Start review');
  const approve = dialog.getByLabel(/I approve reviewing PR #37/);
  assert.equal(await start.isDisabled(),true);
  assert.equal((await page.content()).includes(first.permit),false);
  assert.equal(page.url().includes(first.permit),false);
  assert.equal(await page.evaluate(()=>localStorage.length + sessionStorage.length),0);
  await dialog.getByText(first.head,{exact:true}).waitFor();
  await dialog.getByText(first.base,{exact:true}).waitFor();
  await approve.check();
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:37}}]);
  await start.evaluate(button => {button.click();button.click();});
  await dialog.getByText(/The head changed/).waitFor();
  assert.equal(runs,1);
  assert.equal(await start.count(),0);
  assert.equal(await approve.isChecked(),false);
  assert.deepEqual(last(calls).data,{number:37,permit:first.permit});
  await role(dialog,'Refresh preview').click();
  await dialog.getByText(second.head,{exact:true}).waitFor();
  await dialog.getByText(/commits changed since your last view/).waitFor();
  assert.equal(await approve.isChecked(),false);
  assert.equal(await start.isDisabled(),true);
  await approve.check();
  await start.click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:37,permit:second.permit});
  assert.equal(previews,2);
  assert.equal(runs,2);
});

test('abandoned or expired revision approvals do not queue reviews', async t => {
  const {page,calls} = await session(t);
  await page.clock.install();
  let dialog = await previewDialog(page,16);
  await dialog.getByLabel(/I approve reviewing/).check();
  await role(dialog,'Cancel').click();
  dialog = await previewDialog(page,17);
  await dialog.getByLabel(/I approve reviewing/).check();
  await page.clock.fastForward(301000);
  await dialog.getByText(/This preview expired/).waitFor();
  assert.equal(await role(dialog,'Start review').count(),0);
  assert.deepEqual(calls,[16,17].flatMap(number=>[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number}}]));
});

test('mismatched previews keep the entered PR number and never expose an approval', async t => {
  const {page,calls} = await session(t,{respond:call=>call.target.endsWith('/preview') ? {json:revision(76)} : undefined});
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('75');
  await role(page,'Preview revision').click();
  await page.getByRole('alert').waitFor();
  assert.equal(await page.getByLabel('Pull request number').inputValue(),'75');
  assert.equal(await role(page,'Start review').count(),0);
  assert.deepEqual(calls,[pullList(),{target:'/api/projects/p1/preview',method:'POST',data:{number:75}}]);
  assert.equal((await page.content()).includes(revision(76).permit),false);
});

function supplyFixture() {
  const state = fixture();
  const preview = revision(81,{restricted:true,private:false,supplyRun:'prior',
    supplyChecks:['full_diff','publishers','versions_integrity']});
  state.system.runtime = 'file-only';
  state.runs = [{id:'prior',number:81,projectId:'p1',repo:state.projects[0].repo,status:'completed',
    createdAt:new Date().toISOString(),finishedAt:new Date().toISOString(),depth:'standard',team:8,
    head:preview.head,base:preview.base,baseRef:preview.baseRef,restricted:true,
    findings:[{path:'src/file.go',line:1,title:'Missing total',severity:'medium',confirms:2}],
    supplyChain:[{name:'Dependency manifests and locks',path:'package-lock.json',reason:'Verify the publisher.'}]}];
  return {state,preview};
}

test('obsolete build check fields never become a second approval or get submitted', async t => {
  const {state,preview} = supplyFixture();
  const {page,calls} = await session(t,{state,width:320,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:preview};
  }});
  await page.evaluate(axe.source);
  const dialog = await previewDialog(page,81);
  const approval = dialog.getByLabel(/I approve reviewing PR/);
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  assert.equal(await approval.isChecked(),false);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await approval.check();
  await role(dialog,'Start review').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls),{method:'POST',target:'/api/projects/p1/run',data:{number:81,permit:preview.permit}});
});

test('dependency changes stay searchable without adding a queue task or a memory shortcut', async t => {
  const {state} = supplyFixture();
  const {page,calls} = await session(t,{state});
  await page.getByText(/No queue entries/).waitFor();
  await navigate(page,'reviews');
  await page.getByLabel('Outcome').selectOption('supply');
  await page.getByLabel('Search runs').fill('package-lock.json');
  await link(page,'Lyra/merchant #81').click();
  await heading(page,'Dependencies and builds').waitFor();
  await page.getByText(/Findings stay local/).waitFor();
  await page.getByText('Dependency manifests and locks').waitFor();
  assert.equal(await page.getByText('Verify the publisher.').count(),0);
  assert.equal(await role(page,'Write project memory').count(),0);
  assert.equal(await role(page,'Rate finding').count(),1);
  assert.equal(calls.length,0);
});

test('project memories require distinct files, organization policies send no project evidence', async t => {
  const state = fixture();
  state.projects[0].memories = [{id:'m1',status:'stale',text:'Check service',paths:['src/x.go'],changedPaths:['src/x.go'],ttlDays:30}];
  const {page,calls} = await session(t,{state});
  await navigate(page,'memory/p1');
  await role(page,'Add memory').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Review note/).fill('Audit events');
  await dialog.getByLabel(/Evidence files/).fill('src/x.go\nsrc/x.go');
  await role(dialog,'Save memory').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await dialog.getByLabel(/Evidence files/).fill('src/x.go\nsrc/y.go');
  await submit(page,'Save memory');
  assert.deepEqual(last(calls).data,{text:'Audit events',org:false,paths:['src/x.go','src/y.go'],ttlDays:30});
  await role(page,'Add memory').click();
  await dialog.getByLabel(/Review note/).fill('Test changes');
  await dialog.getByLabel(/Evidence files/).fill('src/x.go');
  await dialog.getByLabel('Scope').selectOption('org');
  await submit(page,'Save memory');
  assert.deepEqual(last(calls).data,{text:'Test changes',org:true,paths:[],ttlDays:30});
  await role(page,'Reconfirm').click();
  await dialog.getByRole('checkbox').check();
  await submit(page,'Reconfirm memory');
  assert.equal(last(calls).target,'/api/projects/p1/memory/m1/reconfirm');
  await role(page,'Revoke').click();
  await submit(page,'Revoke memory');
  assert.equal(last(calls).target,'/api/projects/p1/memory/m1/revoke');
});

test('full index search checks the base, uses exact cached links and handles null arrays',async t => {
  const state = fixture();
  state.projects[0].map = {base:'abc',paths:['src/a.go'],links:null};
  const {page,calls} = await session(t,{state, respond:call => ({json:{
    base:call.target.includes('stale')?'def':'abc',focus:'extra/b.go',matches:['extra/b.go'],total:1,
    incoming:[{from:'extra/route.go',to:'extra/b.go',kind:'uses'}],outgoing:null}})});
  await navigate(page,'map/p1');
  await page.getByLabel('Find file').fill('extra/b.go');
  await role(page,'Search full index').click();
  await heading(page,'extra/b.go').waitFor();
  assert.equal(last(calls).target,'/api/projects/p1/map?q=extra%2Fb.go');
  assert.equal(last(calls).method,'GET');
  assert.equal(await page.getByRole('button',{name:'Inspect extra/route.go'}).count(),1);
  await page.getByLabel('Find file').fill('stale');
  await page.getByLabel('Find file').press('Enter');
  await page.getByText(/The map changed/).waitFor();
  await page.getByLabel('Find file').fill('');
  await heading(page,'src/a.go').waitFor();
});

test('starting a PR review does not offer experimental panel options', async t => {
  const {page} = await session(t,{width:320});
  await navigate(page,'reviews');
  await role(page,'Run review').click();
  const dialog = page.getByRole('dialog');
  await dialog.waitFor();
  assert.equal(await dialog.getByText(/Independent panel|Experimental/).count(),0);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('sample screens remain usable at narrow widths and are free of serious accessibility errors',async t => {
  const {page} = await session(t);
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.evaluate(axe.source);
  const issues = new Set();
  for (const target of ['overview','reviews','projects','memory','map','settings','reviews/run-2','map/run%3Arun-2']) {
    await navigate(page,target);
    await page.locator('.banner.sample').waitFor();
    for (const width of [320,390,768,1024,1440]) {
      await page.setViewportSize({width,height:880});
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      assert.equal(overflow,0,target + ' overflow at width ' + width);
    }
    const text = await page.locator('main').innerText();
    assert.doesNotMatch(text,/(^|\n)(false|null|undefined|NaN)(\n|$)/);
    const failures = await page.evaluate(async () => {
      const result = await window.axe.run(document);
      return result.violations.filter(v => ['serious','critical'].includes(v.impact)).map(v => v.id + ' ' + v.nodes[0].target);
    });
    failures.forEach(failure => issues.add(target + ' ' + failure));
  }
  assert.deepEqual([...issues],[]);
});

test('a missing Heimdallm configuration cannot be silently activated or used', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  await dialog.getByLabel('Heimdallm model ID').fill('heimdallm/example/test-model');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await dialog.getByLabel('Review provider').selectOption('astra');
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,[]);
});

test('provider selection validates model IDs, shows the split and scopes readiness per project', async t => {
  const state = fixture();
  state.system.engine = false;
  state.system.runtime = 'file-only';
  state.system.heimdallm = true;
  const {page,calls} = await session(t,{state,respond: call => {
    if (call.target.endsWith('/settings')) Object.assign(state.projects[0],call.data);
  }});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  const models = dialog.getByLabel('Heimdallm model ID');
  await models.first().fill('heimdallm/example/alpha-1');
  await role(dialog,'Add model').click();
  await models.last().fill('heimdallm/example/alpha-1');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await models.last().fill('heimdallm/example/.bad');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await models.last().fill('heimdallm/example/beta');
  await dialog.getByLabel('Concurrent reviewers').fill('9');
  await dialog.getByText('5 slots',{exact:true}).waitFor();
  await dialog.getByText('4 slots',{exact:true}).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,['heimdallm/example/alpha-1','heimdallm/example/beta']);
  await role(page,'Run review').click();
  assert.equal(await dialog.getByRole('combobox',{name:'Project',exact:true}).locator('option').count(),1);
  assert.equal(await dialog.getByText('4 on a one-pass PR',{exact:true}).count(),2);
  assert.doesNotMatch(await dialog.innerText(),/5 slots/);
  assert.match(await dialog.innerText(),/Heimdallm/);
  await role(dialog,'Cancel').click();
  await role(page,'Edit settings').click();
  assert.equal(await models.count(),2);
  await dialog.getByLabel('Review provider').selectOption('astra');
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,[]);
  assert.equal(await role(page,'Run review').isDisabled(),true);
});

test('model catalog loads explicitly, searches locally and fills only unclaimed team slots', async t => {
  const state = fixture();
  state.system.heimdallm = true;
  const models = Array.from({length:45}, (_,i) => ({
    id:'heimdallm/lyra/m-' + (i+1),title:'Example ' + (i+1),contextWindow:128000,
    tools:i === 0 ? true : i === 1 ? false : undefined
  }));
  models[0].title = '<b data-plain>Orbit</b>';
  models.push({id:'invalid',title:'Unsupported entry'});
  const {page,calls} = await session(t,{state,width:320,respond:call => {
    if (call.target === '/api/models/heimdallm') return {json:{
      status:'stale',fetchedAt:new Date().toISOString(),ageSeconds:405,truncated:true,models}};
  }});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const policy = page.getByRole('dialog',{name:'Review settings'});
  const picker = page.getByRole('dialog',{name:'Heimdallm models'});
  const browse = role(policy,'Browse models');
  await policy.getByLabel('Review provider').selectOption('heimdallm');
  const fields = policy.getByLabel('Heimdallm model ID');
  await fields.first().fill(models[1].id);
  await role(policy,'Add model').click();
  assert.equal(calls.length,0);
  await browse.click();
  await picker.getByText('Stale catalog').waitFor();
  assert.equal(await picker.locator('[data-plain]').count(),0);
  assert.equal(await picker.locator('.model-choice').count(),40);
  assert.equal(await picker.locator('.model-choice').nth(1).isDisabled(),true);
  assert.match(await picker.innerText(),/Tools not listed/);
  assert.match(await picker.innerText(),/Tool support unknown/);
  assert.match(await picker.innerText(),/truncated/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(picker,'Next').click();
  assert.equal(await picker.locator('.model-choice').count(),5);
  await picker.locator('.model-choice').first().click();
  await picker.getByText('1 of 7 selected').waitFor();
  await role(picker,'Previous').click();
  await picker.getByLabel('Search models').fill('LYRA/M-41');
  assert.equal(await picker.locator('.model-choice').count(),1);
  assert.equal(await picker.locator('.model-choice').getAttribute('aria-pressed'),'true');
  await picker.getByLabel('Tools listed').check();
  await picker.getByText('No matching models.').waitFor();
  await picker.getByLabel('Search models').fill('orbit');
  await picker.getByText(/128,000 context tokens/).waitFor();
  await picker.locator('.model-choice').click();
  await picker.getByText('2 of 7 selected').waitFor();
  await role(picker,'Add to team').click();
  assert.equal(await fields.count(),3);
  assert.equal(await fields.first().inputValue(),models[1].id);
  assert.equal(await fields.nth(1).inputValue(),models[40].id);
  assert.equal(await fields.last().inputValue(),models[0].id);
  assert.deepEqual(calls,[{target:'/api/models/heimdallm',method:'GET',data:null}]);
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,[models[1].id,models[40].id,models[0].id]);
});

test('catalog failures leave model entry available, enforce team limits and skip offline requests', async t => {
  const state = fixture();
  state.system.heimdallm = true;
  state.projects[0].models = Array.from({length:8},(_,i) => 'heimdallm/lyra/slot-' + i);
  const {page,calls} = await session(t,{state,respond:() => ({status:503,json:{error:'Model catalog unavailable'}})});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const policy = page.getByRole('dialog',{name:'Review settings'});
  const browse = role(policy,'Browse models');
  assert.equal(await browse.isDisabled(),true);
  const lastID = policy.getByLabel('Heimdallm model ID').last();
  await lastID.fill('');
  await browse.click();
  await page.getByText('Model catalog unavailable').waitFor();
  await role(page,'Enter an ID manually').click();
  await lastID.fill('heimdallm/lyra/manual');
  assert.equal(await browse.isDisabled(),true);
  await role(policy,'Cancel').click();
  await role(page,'Discard changes').click();
  state.system.offline = true;
  await page.reload();
  await role(page,'Edit settings').click();
  assert.equal(await browse.count(),0);
  assert.equal(calls.length,1);
});

test('catalog caps selections across search results and closing the picker discards unsaved choices', async t => {
  const state = fixture();
  state.system.heimdallm = true;
  state.projects[0].models = Array.from({length:7},(_,i) => 'heimdallm/lyra/slot-' + i);
  const {page,calls} = await session(t,{state,respond:()=>({json:{status:'fresh',fetchedAt:new Date().toISOString(),
    models:[{id:'heimdallm/lyra/first'},{id:'heimdallm/lyra/second'}]}})});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  await role(page,'Browse models').click();
  const picker = page.getByRole('dialog',{name:'Heimdallm models'});
  const options = picker.locator('.model-choice');
  await options.first().click();
  assert.equal(await options.last().isDisabled(),true);
  await picker.getByLabel('Search models').fill('second');
  assert.equal(await options.first().isDisabled(),true);
  await role(picker,'Clear').click();
  assert.equal(await role(picker,'Add to team').isDisabled(),true);
  await options.first().click();
  await role(picker,'Close dialog').click();
  assert.equal(await page.getByLabel('Heimdallm model ID').count(),7);
  assert.deepEqual(calls.map(call=>call.method),['GET']);
});

test('organization changes and invalid project routes never apply writes to the first project', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'memory/p1');
  await page.getByLabel('Project',{exact:true}).selectOption('p2');
  await page.waitForURL('**/#/memory/p2');
  await page.reload();
  await role(page,'Add memory').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Review note/).fill('Checked');
  await dialog.getByLabel(/Evidence files/).fill('one.go');
  await submit(page,'Save memory');
  assert.equal(last(calls).target, '/api/projects/p2/memory');
  await navigate(page,'memory/unknown');
  await heading(page,'Project unavailable').waitFor();
  assert.equal(await role(page,'Add memory').count(),0);
  await navigate(page,'map/unknown');
  await heading(page,'Project unavailable').waitFor();
  assert.equal(await role(page,'Build code map').count(),0);
});

test('a rejected write displays the server reason and preserves non-secret inputs', async t => {
  const {page,calls} = await session(t,{respond:() => ({status:409,json:{error:'Project settings unavailable'}})});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Timeout (minutes)').fill('13');
  await role(dialog,'Save settings').click();
  await dialog.getByText('Project settings unavailable').waitFor();
  assert.equal(await dialog.getByLabel('Timeout (minutes)').inputValue(),'13');
  assert.equal(await role(dialog,'Save settings').isEnabled(),true);
  assert.equal(calls.length,1);
});


test('removing a project requires the exact full name, a confirmation and no active jobs',async t => {
  const state = fixture();
  state.runs = [{id:'r2',projectId:'p2',repo:'Atlas/client',number:50,status:'queued',createdAt:new Date().toISOString()}];
  const {page,calls} = await session(t,{state});
  await navigate(page,'projects/p2');
  await heading(page,'Atlas/client').waitFor();
  assert.equal(await role(page,'Remove project').isDisabled(),true);
  await navigate(page,'projects/p1');
  await heading(page,'Lyra/merchant').waitFor();
  await role(page,'Remove project').click();
  const dialog = page.getByRole('dialog');
  const submitButton = role(dialog,'Remove project');
  const input = dialog.getByLabel(/Type Lyra\/merchant to confirm/);
  await input.fill('lyra/merchant');
  assert.equal(await submitButton.isDisabled(),true);
  await input.fill('Lyra/merchant');
  assert.equal(await submitButton.isEnabled(),true);
  await role(dialog,'Cancel').click();
  assert.equal(calls.length,0);
  await role(page,'Remove project').click();
  await input.fill('Lyra/merchant');
  await submit(page,'Remove project');
  assert.deepEqual(last(calls),{target:'/api/projects/p1/remove',method:'POST',data:{repo:'Lyra/merchant',confirm:true}});
});

test('current-check alerts ignore superseded results and filters retain older safeguard failures', async t => {
  const state = fixture();
  state.runs = [
    {id:'latest',number:29,gateConclusion:'success'},
    {id:'old',number:29,gateConclusion:'failure',policyFailures:[{name:'Service tests',path:'service/a.go'}]},
    {id:'recent',number:31,gateConclusion:'action_required'}
  ].map((r,i)=>({...r,status:'completed',createdAt:new Date(Date.now()-i*60000).toISOString(),projectId:'p1',repo:'Lyra/merchant'}));
  const {page} = await session(t,{state});
  await link(page,'1 PR needs attention before merging').click();
  await page.getByLabel('Outcome').waitFor();
  assert.equal(await page.locator('tbody tr').count(),1);
  assert.equal(await link(page,'Lyra/merchant #31').count(),1);
  await page.getByLabel('Outcome').selectOption('rules');
  assert.equal(await link(page,'Lyra/merchant #29').count(),1);
  await page.getByLabel('Search runs').fill('service/a.go');
  assert.equal(await page.locator('tbody tr').count(),1);
});

test('conditional polling sends a previous ETag and clears it across sessions', async t => {
  const state = fixture();
  const tags = [];
  const {page} = await session(t,{state,respondState: headers => {
    const tag = headers['if-none-match'];
    tags.push(tag);
    return {json:state,headers:{ETag:'"one"'}};
  }});
  const updated = page.waitForResponse(r => r.url().endsWith('/api/state'));
  await role(page,'Refresh state').click();
  await updated;
  await heading(page,'Review overview').waitFor();
  await role(page,'Sign out').click();
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Review overview').waitFor();
  assert.deepEqual(tags,[undefined,'"one"',undefined]);
});

test('run usage distinguishes response tokens and provider costs from subscription billing', async t => {
  const state = fixture();
  state.runs = [{id:'r1',models:[],costUsd:0},{id:'r2',models:['heimdallm/example/one'],costUsd:0.875}].map((r,i)=>({
    ...r,team:8,status:'completed',number:7,createdAt:new Date(Date.now()-i*60000).toISOString(),projectId:'p1',repo:'Lyra/merchant',outputTokens:1634
  }));
  const {page} = await session(t,{state});
  await navigate(page,'reviews/r1');
  await page.getByText('Subscription · no estimate').waitFor();
  await page.getByText('1,634').waitFor();
  await navigate(page,'reviews/r2');
  await page.getByText('$0.8750').waitFor();
});

test('narrow project settings and modal forms keep long identifiers usable', async t => {
  const state = fixture();
  const project = state.projects[0];
  project.repo = 'o'.repeat(38) + '/' + 'p'.repeat(100);
  project.enabled = false;
  project.rules = [{name:'A'.repeat(80),when:'service/**',require:'tests/**'}];
  const {page} = await session(t,{state,width:320});
  await navigate(page,'projects/p1');
  await page.evaluate(axe.source);
  const problems = new Set();
  async function audit(label) {
    const result = await auditLayout(page);
    result.forEach(issue => problems.add(label + ' ' + issue));
  }
  await audit('Project');
  await role(page,'Edit settings').click();
  await audit('Settings');
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  await audit('Models');
  await role(dialog,'Cancel').click();
  await audit('Discard changes');
  await role(page,'Discard changes').click();
  await role(page,'Remove project').click();
  await audit('Removal');
  await role(dialog,'Cancel').click();
  await navigate(page,'memory/p1');
  await role(page,'Add memory').click();
  await audit('Memory');
  await role(dialog,'Cancel').click();
  await role(page,'Open navigation').click();
  await audit('Drawer');
  assert.deepEqual([...problems],[]);
});

test('team participation and corroboration are distinct from coordinated suggestions',async t => {
  const state = fixture();
  state.runs = [{id:'team',status:'completed',projectId:'p1',repo:state.projects[0].repo,number:42,
    createdAt:new Date().toISOString(),team:8,unresolved:3,models:['heimdallm/example/first','heimdallm/example/second'],
    teams:[{model:'heimdallm/example/first',focus:'Service contracts',requested:4,responded:4,usable:3,inputTokens:400,
      outputTokens:72,costUsd:0.098,nominated:3,corroborated:1}],
    findings:[{severity:'medium',title:'Total calculation',confirms:2,supportingModels:['heimdallm/example/second']}]}];
  const {page} = await session(t,{state});
  await navigate(page,'reviews/team');
  await heading(page,'Review teams').waitFor();
  await page.getByText('3 unconfirmed',{exact:true}).waitFor();
  await page.getByText('Unconfirmed concerns · 3',{exact:true}).waitFor();
  await page.getByText('2 confirmations').waitFor();
  assert.match(await page.locator('.team-table').innerText(),/0.0980/);
  assert.match(await page.locator('.evidence-badges').innerText(),/example\/second/);
});

function feedbackFixture() {
  const state = fixture();
  const when = new Date().toISOString();
  state.projects[0].feedbackSummary = {eligible:2,rated:0,helpful:0,incorrect:0,duplicate:0,followUp:0};
  state.runs = [{id:'first',status:'partial',depth:'deep',team:8,projectId:'p1',repo:'Lyra/merchant',
    number:48,head:'e'.repeat(64),createdAt:when,startedAt:when,finishedAt:when,findings:[
      {severity:'low',title:'Total rounding',path:'src/total.go',line:42,confirms:3},
      {severity:'high',title:'Missing <b data-plain>invoice</b>',path:'src/invoice.go',line:18,confirms:3},
      {severity:'medium',title:'Insufficient confirmations',path:'src/rate.go',line:13,confirms:2}
    ]}];
  return state;
}

test('private feedback uses stored finding order, retains the selection on conflict and supports all outcomes', async t => {
  const state = feedbackFixture();
  const run = state.runs[0];
  let conflict = true;
  const {page,calls} = await session(t,{state,width:320,respond:call => {
    if (conflict) {conflict = false;return {status:409,json:{error:'The reviewed revision does not match.'}};}
    const {index,outcome} = call.data;
    run.feedback = outcome === 'clear' ? [] : [{index,outcome,updatedAt:new Date().toISOString()}];
  }});
  await navigate(page,'reviews/first');
  assert.equal(await role(page,'Rate finding').count(),2);
  const first = page.locator('.findings li').first();
  await role(first,'Rate finding').click();
  const dialog = page.getByRole('dialog');
  assert.equal(await dialog.locator('[data-plain]').count(),0);
  assert.match(await dialog.innerText(),/Only Argus administrators/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await dialog.getByLabel('Rating').selectOption('helpful');
  await role(dialog,'Save feedback').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(await dialog.getByLabel('Rating').inputValue(),'helpful');
  await submit(page,'Save feedback');
  assert.deepEqual(last(calls),{method:'POST',target:'/api/projects/p1/runs/first/feedback',
    data:{index:1,head:run.head,outcome:'helpful'}});
  assert.deepEqual(await auditLayout(page),[]);
  for (const outcome of ['incorrect','duplicate','follow_up','clear']) {
    await role(first,'Edit feedback').click();
    await dialog.getByLabel('Rating').selectOption(outcome);
    await submit(page,'Save feedback');
    assert.deepEqual(last(calls).data,{index:1,head:run.head,outcome});
  }
  assert.equal(await role(first,'Rate finding').count(),1);
  assert.equal(await page.locator('.findings li').count(),3);
  assert.ok(calls.every(c=>c.target.endsWith('/feedback')));
});

test('project memory from a finding copies only one path and requires an explicit human note', async t => {
  const state = feedbackFixture();
  state.runs[0].findings[0].path = 'src/one.go\nsrc/other.go';
  const {page,calls} = await session(t,{state});
  await navigate(page,'reviews/first');
  assert.equal(await role(page,'Write project memory').count(),1);
  await role(page,'Write project memory').click();
  const dialog = page.getByRole('dialog');
  assert.equal(await dialog.getByLabel('Scope').count(),0);
  assert.equal(await dialog.getByLabel(/Evidence files/).inputValue(),'src/invoice.go');
  assert.equal(await dialog.getByLabel(/Review note/).inputValue(),'');
  assert.doesNotMatch(await dialog.innerText(),/data-plain|Missing/);
  await role(dialog,'Save memory').click();
  assert.equal(calls.length,0);
  await dialog.getByLabel(/Review note/).fill('Use the project invoice type.');
  await submit(page,'Save memory');
  assert.deepEqual(calls,[{target:'/api/projects/p1/memory',method:'POST',data:{
    text:'Use the project invoice type.',org:false,paths:['src/invoice.go'],ttlDays:30}}]);
});

test('feedback controls require a finished retained PR with an exact head and sufficient confirmations', async t => {
  const state = feedbackFixture();
  state.runs = [{number:0},{head:'abcd'},{status:'running'},{status:'failed'},{finishedAt:null},
    {findings:[{...state.runs[0].findings[0],line:0}]}].map((override,i)=>({...state.runs[0],...override,id:'run-'+i}));
  const {page,calls} = await session(t,{state});
  for (const run of state.runs) {
    await navigate(page,'reviews/' + run.id);
    assert.equal(await role(page,'Rate finding').count(),0);
    assert.equal(await role(page,'Write project memory').count(),0);
  }
  assert.equal(calls.length,0);
});

test('memory health and ranked test paths link to inspectable context without running commands', async t => {
  const state = fixture();
  state.projects[0].memoryHealth = {verificationDue:1,expiringSoon:2,pending:0,shared:1,evidencePaths:3};
  state.runs = [{id:'impact',status:'completed',projectId:'p1',repo:state.projects[0].repo,number:42,
    createdAt:new Date().toISOString(),map:{base:'base',head:'head',paths:['src/handler.go'],changed_paths:['src/handler.go'],
      impacted_paths:['src/handler_test.go'],test_paths:['src/handler_test.go'],links:[{from:'src/handler_test.go',to:'src/handler.go',kind:'uses'}]}}];
  const {page,calls} = await session(t,{state});
  await link(page,'1 project needs a memory check').click();
  await page.getByText(/1 project note last checked/).waitFor();
  await page.getByText(/2 memories nearing/).waitFor();
  await navigate(page,'map/run%3Aimpact');
  await page.getByText(/Suggested tests/).click();
  await role(page.locator('.test-options'),'src/handler_test.go').click();
  await heading(page,'src/handler_test.go').waitFor();
  assert.equal(calls.length,0);
});

test('independent sessions require the standard Astra profile and can be switched off', async t => {
  const state = fixture();
  const {page,calls} = await session(t,{state});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  const panel = dialog.getByLabel(/Independent reviewer sessions/);
  assert.equal(await panel.isChecked(),false);
  await panel.check();
  await dialog.getByLabel('Review depth').selectOption('survey');
  assert.equal(await panel.isDisabled(),true);
  assert.equal(await panel.isChecked(),false);
  await dialog.getByLabel('Review depth').selectOption('standard');
  await panel.check();
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  assert.equal(await panel.isDisabled(),true);
  assert.equal(await panel.isChecked(),false);
  await dialog.getByLabel('Review provider').selectOption('astra');
  await panel.check();
  await submit(page,'Save settings');
  assert.equal(last(calls).data.panel,true);
  assert.deepEqual(last(calls).data.models,[]);
  state.projects[0].panel = true;
  await page.reload();
  await page.getByText('Independent panel',{exact:true}).waitFor();
  await role(page,'Edit settings').click();
  assert.equal(await panel.isChecked(),true);
  await panel.uncheck();
  await submit(page,'Save settings');
  assert.equal(last(calls).data.panel,false);
});

test('dependency changes use text, distinguish partial results and stay separate from approval', async t => {
  const {state,preview} = supplyFixture();
  state.runs[0].dependencies = {total:3,partial:true,changes:[
    {path:'package-lock.json',package:'@sample/library',section:'packages',before:'1.2.3',after:'1.2.4',
      checksumChanged:true,registryChanged:true,count:2},
    {path:'go.mod',package:'<b data-plain>not-markup</b>',section:'require',before:'',after:'v1.2.3',count:1}]};
  const {page} = await session(t,{state,width:360,respond:call => {
    if (call.target.endsWith('/preview')) return {json:preview};
  }});
  await navigate(page,'reviews/prior');
  const table = page.getByRole('table').filter({hasText:'@sample/library'});
  await table.getByText('Registry changed').waitFor();
  await table.getByText('Checksum changed').waitFor();
  await table.getByText('2 entries').waitFor();
  assert.equal(await page.locator('[data-plain]').count(),0);
  await page.getByText(/Partial list/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(page,'Run again').click();
  assert.equal(await page.getByLabel('Pull request number').inputValue(),'81');
  await role(page,'Preview revision').click();
  const dialog = page.getByRole('dialog',{name:'Confirm review'});
  await dialog.getByLabel(/I approve reviewing PR/).waitFor();
  assert.equal(await dialog.getByText('1.2.4',{exact:true}).count(),0);
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  assert.equal(await dialog.getByLabel(/I approve reviewing PR/).isChecked(),false);
  assert.deepEqual(await auditLayout(page),[]);
});
});
