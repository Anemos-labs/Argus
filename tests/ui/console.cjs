const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,link,heading,last,revision,project,fixture,origin,session,navigate,submit,approveReview,auditLayout,launchSingle} = require('./browser.cjs');

const pullList = (id='p1') => ({target:'/api/projects/'+id+'/pulls',method:'GET',data:null});

test('same-origin login, failed attempt, session expiry and sign out leave no browser storage', async t => {
  const {page, expire} = await session(t, {signedIn:false});
  const password = page.getByLabel('Console access token');
  await password.fill('wrong');
  await role(page,'Sign in').click();
  await page.getByRole('alert').waitFor();
  assert.equal(await password.inputValue(), '');
  await password.fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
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
  Object.assign(state.system,{runtime:'file-only',engineStatus:'Test status',benchmark:true});
  state.evaluations = report('a',0.8,{runtime:'file-only'});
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
  await role(page,'Cancel').click();
  await navigate(page,'evaluations');
  await page.getByText('File-only runtime').waitFor();
  await role(page,'Start evaluation').click();
  await page.getByRole('dialog').getByText(/File-only.*shell execution disabled/).waitFor();
  assert.deepEqual(calls,[pullList()]);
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
  await page.getByLabel('Search console').fill('Atlas-Studio/relay');
  await page.keyboard.press('Enter');
  await heading(page, 'Atlas-Studio/relay').waitFor();
  assert.equal(await role(page,'Edit settings').count(),0);
  for (const target of ['reviews','projects','memory','map','evaluations','settings']) {
    await navigate(page,target);
    assert.equal(await page.locator('main').getByRole('button', {name:/Run review|Add memory|Build code map|Start evaluation|Preview plan|Edit settings|Replace credentials/}).count(),0);
  }
  assert.equal(calls.length,0);
  await role(page,'Exit preview').click();
  await page.locator('.intro').waitFor();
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
  await dialog.getByLabel('Workers per review').fill('12');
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
    enabled:true,automatic:true,depth:'deep',team:12,budget:4,timeoutMinutes:90,memoryDays:30,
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
  const filter = picker.getByLabel('Search open pull requests');
  await filter.fill('missing');
  await picker.getByText('No matching pull requests.').waitFor();
  for (const query of ['#42','RECONCILE','stable','a7d3','draft']) {
    await filter.fill(query);
    assert.equal(await picker.locator('.pull-item').count(),1);
  }
  const number = review.getByLabel('Pull request number');
  await number.fill('53');
  await filter.press('Enter');
  assert.equal(await number.inputValue(),'53');
  await picker.getByText('Draft').click();
  assert.equal(await number.inputValue(),'42');
  assert.equal(await picker.locator('.pull-item').getAttribute('aria-pressed'),'true');
  assert.match(await review.innerText(),/publish comments on GitHub/);
  assert.equal(await review.locator('.pull-preview bdi').first().innerText(),pulls[0].title);
  await number.fill('52');
  assert.equal(await review.locator('.pull-preview .pull-summary').count(),0);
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
  const search = picker.getByLabel('Search open pull requests');
  await picker.locator('.pull-item').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await search.fill('71');
  await picker.locator('.pull-item').click();
  assert.deepEqual(await auditLayout(page),[]);
  await review.getByLabel('Project').selectOption('p2');
  await picker.getByText('No open pull requests in this project.').waitFor();
  assert.equal(await input.inputValue(),'');
  assert.equal(await search.inputValue(),'');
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

test('supply verification is separate from approval, optional, and valid only for the exact prior revision', async t => {
  const {state,preview} = supplyFixture();
  let count = 0;
  const {page,calls} = await session(t,{state,width:320,respond:call=>{
    if (call.target.endsWith('/preview')) {
      ++count;
      const changes = [{base:'d'.repeat(40)},{baseRef:'release'},{private:true,restricted:false}];
      return {json:{...preview,permit:'approval-'+count,...changes[count-3]}};
    }
  }});
  await page.evaluate(axe.source);
  for (const verify of [false,true]) {
    const dialog = await previewDialog(page,81);
    await dialog.getByText('Dependency manifests and locks').waitFor();
    const approval = dialog.getByLabel(/I approve reviewing PR/);
    const attestation = dialog.getByRole('group',{name:'Independent verification'}).getByRole('checkbox');
    assert.equal(await attestation.count(),3);
    assert.deepEqual(await attestation.evaluateAll(boxes=>boxes.map(b=>b.checked)),[false,false,false]);
    assert.equal(await approval.isChecked(),false);
    assert.deepEqual(await auditLayout(page),[]);
    if (verify) for (const box of await attestation.all()) await box.check();
    assert.equal(await role(dialog,'Start review').isDisabled(),true);
    await approval.check();
    await role(dialog,'Start review').click();
    await dialog.waitFor({state:'hidden'});
    assert.deepEqual(last(calls),{method:'POST',target:'/api/projects/p1/run',data:{
      number:81,permit:'approval-'+count,...(verify ? {supplyRun:'prior',supplyChecks:preview.supplyChecks} : {})}});
  }
  for (let i=0;i<3;i++) {
    const dialog = await previewDialog(page,81);
    assert.equal(await dialog.getByRole('group',{name:'Independent verification'}).count(),0);
    await dialog.getByText(/prior supply-chain report is unavailable/).waitFor();
    await role(dialog,'Cancel').click();
  }
});

test('supply alerts are independent of merge checks and restricted reviews omit memory shortcuts', async t => {
  const {state} = supplyFixture();
  const {page,calls} = await session(t,{state});
  await link(page,'1 PR needs a merge check or safeguard review').click();
  await page.getByLabel('Outcome').selectOption('supply');
  await page.getByText('Supply verification',{exact:true}).waitFor();
  await page.getByLabel('Search runs').fill('package-lock.json');
  await link(page,'Lyra/merchant #81').click();
  await heading(page,'Review safeguards').waitFor();
  await page.getByText(/Findings stay local/).waitFor();
  await page.getByText('Verify the publisher.').waitFor();
  assert.equal(await role(page,'Write project memory').count(),0);
  assert.equal(await role(page,'Rate finding').count(),1);
  state.runs.unshift({...state.runs[0],id:'verified',createdAt:new Date(Date.now()+1000).toISOString(),supplyReviewed:'prior'});
  await page.reload();
  await navigate(page,'reviews/verified');
  await link(page,'View prior review').click();
  await page.waitForURL('**/#/reviews/prior');
  await navigate(page,'overview');
  assert.equal(await link(page,'1 PR needs a merge check or safeguard review').count(),0);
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

test('evaluation start defaults to A/B/C and a small development split; missing scores stay blank',async t => {
  const state = fixture();
  state.system.benchmark = true;
  state.evaluations = {model:'Example model',planned:4,completed:0,failed:1,configs:[
    {id:'A',team:8,depth:'survey',planned:4,completed:0,f1:null,precision:null,recall:null}],
    comparisons:null,breakdown:null};
  const {page,calls} = await session(t,{state, respond:call => {state.system.benchmarkRunning = call.target.endsWith('/run');}});
  await navigate(page,'evaluations');
  assert.equal((await page.locator('.score').innerText()).trim(),'—');
  await role(page,'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  assert.equal(await dialog.getByLabel('Corpus').inputValue(),'fixtures');
  assert.equal(await dialog.getByLabel('Corpus').isDisabled(),true);
  assert.equal(await dialog.getByLabel('Evidence-only review').count(),0);
  await launchSingle(page,calls,{configs:'A,B,C',split:'dev',limit:2,maxNewTrials:1});
  await role(page,'Cancel evaluation').click();
  await submit(page,'Cancel evaluation');
  assert.equal(last(calls).target,'/api/evaluations/cancel');
});

test('matrix choices lock held-out corpora and require explicit opt-in for evidence-only runs', async t => {
  const state = fixture();
  Object.assign(state.system,{benchmark:true,runtime:'file-only',
    corpora:['selfreview','fixtures','challenge','challenge','constraints','unsupported']});
  const {page,calls} = await session(t,{state,width:320});
  await navigate(page,'evaluations');
  await role(page,'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  const corpus = dialog.getByLabel('Corpus');
  const split = dialog.getByLabel('Split');
  const limit = dialog.getByLabel('Cases per configuration');
  const restricted = dialog.getByLabel('Evidence-only review');
  const choices = select => select.locator('option').evaluateAll(options => options.map(o => o.value));
  assert.deepEqual(await choices(corpus),['fixtures','challenge','selfreview','constraints']);
  assert.equal(await corpus.inputValue(),'fixtures');
  assert.equal(await split.inputValue(),'dev');
  assert.equal(await restricted.isChecked(),false);
  assert.deepEqual(await choices(limit),['2','4','6','8','0']);
  await corpus.selectOption('challenge');
  assert.equal(await split.inputValue(),'holdout');
  assert.equal(await split.isDisabled(),true);
  assert.deepEqual(await choices(limit),['2','4','6','8','10','12','0']);
  await limit.selectOption('10');
  await dialog.getByText('30 planned trials, one at a time.').waitFor();
  await corpus.selectOption('fixtures');
  assert.equal(await split.isDisabled(),false);
  assert.equal(await split.inputValue(),'dev');
  assert.equal(await limit.inputValue(),'2');
  await split.selectOption('holdout');
  await corpus.selectOption('selfreview');
  await corpus.selectOption('fixtures');
  assert.equal(await split.inputValue(),'holdout');
  await corpus.selectOption('selfreview');
  await limit.selectOption('0');
  await dialog.getByText('36 planned trials, one at a time.').waitFor();
  await dialog.getByRole('checkbox',{name:/Independent panel/}).check();
  await dialog.getByText(/4 KiB of extra/).waitFor();
  await restricted.check();
  await dialog.getByText(/Panels can receive paired merge-base and HEAD excerpts/).waitFor();
  await dialog.getByText(/Clipped changes make the trial unavailable/).waitFor();
  assert.equal(await dialog.getByText(/4 KiB of extra/).count(),0);
  await dialog.getByText('48 planned trials, one at a time.').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.length,0);
  await launchSingle(page,calls,{configs:'A,B,C,E',split:'holdout',limit:0,maxNewTrials:1,corpus:'selfreview',restricted:true});
  await role(page,'Start evaluation').click();
  assert.equal(await restricted.isChecked(),false);
  assert.equal(await corpus.inputValue(),'fixtures');
  await corpus.selectOption('challenge');
  await limit.selectOption('12');
  await launchSingle(page,calls,{configs:'A,B,C',split:'holdout',limit:12,maxNewTrials:1,corpus:'challenge'});
  await role(page,'Start evaluation').click();
  await corpus.selectOption('challenge');
  await limit.selectOption('12');
  await corpus.selectOption('constraints');
  assert.equal(await split.isDisabled(),true);
  assert.equal(await split.inputValue(),'holdout');
  assert.equal(await limit.inputValue(),'2');
  assert.deepEqual(await choices(limit),['2','4','6','8','0']);
  await dialog.getByText(/8 cases · Holdout only.*Supported input/).waitFor();
  await limit.selectOption('0');
  await dialog.getByText('24 planned trials, one at a time.').waitFor();
  await restricted.check();
  await launchSingle(page,calls,{configs:'A,B,C',split:'holdout',limit:0,maxNewTrials:1,corpus:'constraints',restricted:true});
  await role(page,'Start evaluation').click();
  await restricted.check();
  await launchSingle(page,calls,{configs:'A,B,C',split:'dev',limit:2,maxNewTrials:1,restricted:true});
});

test('an unavailable corpus never falls back silently to a different benchmark', async t => {
  const state = fixture();
  Object.assign(state.system,{benchmark:true,corpora:['challenge']});
  const {page,calls} = await session(t,{state,respond:() => ({status:409,json:{error:'Corpus changed'}})});
  await navigate(page,'evaluations');
  await role(page,'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  assert.equal(await dialog.getByLabel('Corpus').inputValue(),'challenge');
  assert.equal(await dialog.getByLabel('Corpus').isDisabled(),true);
  assert.equal(await dialog.getByLabel('Split').isDisabled(),true);
  assert.equal(await dialog.getByLabel('Evidence-only review').count(),0);
  state.system.corpora = [];
  await role(dialog,'Preview plan').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(await role(dialog,'Launch evaluation').count(),0);
  assert.equal(last(calls).target,'/api/evaluations/preview');
  assert.deepEqual(last(calls).data,{configs:'A,B,C',split:'holdout',limit:2,maxNewTrials:1,corpus:'challenge'});
  await submit(page,'Cancel');
  await role(page,'Refresh state').click();
  await page.getByText('No supported benchmark corpus is available.').waitFor();
  assert.equal(await role(page,'Start evaluation').count(),0);
  assert.equal(calls.length,1);
});

test('experimental independent panels are explicit evaluation choices only and stay distinct from standard impact reviews', async t => {
  const state = fixture();
  state.system.benchmark = true;
  const configs = ['D','E'].map(id => ({id,depth:'standard',team:8,impact:true,planned:2,completed:2,f1:0.8}));
  state.evaluations = {model:'Example model',planned:4,completed:4,failed:0,configs};
  const {page,calls} = await session(t,{state,width:320});
  await navigate(page,'evaluations');
  const rows = page.locator('.compare-row');
  assert.match(await rows.first().innerText(),/Standard \+ map/);
  assert.match(await rows.last().innerText(),/Independent panel/);
  assert.match(await rows.last().innerText(),/Experimental/);
  await role(page,'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  const panel = dialog.getByRole('checkbox',{name:/Independent panel/});
  assert.equal(await panel.isChecked(),false);
  assert.equal(await dialog.getByRole('checkbox',{name:/Standard with impact map/}).isChecked(),false);
  assert.equal(await dialog.getByText(/All nine sessions/).isVisible(),false);
  for (const id of ['A','B','C']) await dialog.locator('input[value="' + id + '"]').uncheck();
  await panel.check();
  await dialog.getByText(/All nine sessions share/).waitFor();
  await dialog.getByLabel('Split').selectOption('holdout');
  await dialog.getByLabel('Cases per configuration').selectOption('0');
  await dialog.getByText('All available cases for 1 configuration.').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await launchSingle(page,calls,{configs:'E',split:'holdout',limit:0,maxNewTrials:1});
  await navigate(page,'reviews');
  await role(page,'Run review').click();
  assert.equal(await dialog.getByText(/Independent panel|Experimental/).count(),0);
});

test('sample screens remain usable at narrow widths and are free of serious accessibility errors',async t => {
  const {page} = await session(t);
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.evaluate(axe.source);
  const issues = new Set();
  for (const target of ['overview','reviews','projects','memory','map','evaluations','settings','reviews/run-2','map/run%3Arun-2']) {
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
  await dialog.getByLabel('Workers per review').fill('9');
  await dialog.getByText('5 workers',{exact:true}).waitFor();
  await dialog.getByText('4 workers',{exact:true}).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,['heimdallm/example/alpha-1','heimdallm/example/beta']);
  await role(page,'Run review').click();
  assert.equal(await dialog.locator('option').count(),1);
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
  await dialog.getByLabel('Workers per review').fill('13');
  await role(dialog,'Save settings').click();
  await dialog.getByText('Project settings unavailable').waitFor();
  assert.equal(await dialog.getByLabel('Workers per review').inputValue(),'13');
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
  await link(page,'1 PR needs a merge check or safeguard review').click();
  await page.getByLabel('Outcome').waitFor();
  assert.equal(await page.locator('tbody tr').count(),1);
  assert.equal(await link(page,'Lyra/merchant #31').count(),1);
  await page.getByLabel('Outcome').selectOption('rules');
  assert.equal(await link(page,'Lyra/merchant #29').count(),1);
  await page.getByLabel('Search runs').fill('service/a.go');
  assert.equal(await page.locator('tbody tr').count(),1);
});

test('configuration comparison preserves null rates and distinguishes unknown token usage', async t => {
  const state = fixture();
  state.evaluations = {model:'Example model',planned:4,completed:1,failed:1,configs:[
    {id:'A',team:8,depth:'survey',planned:2,completed:1,attempts:2,missing_usage:0,input_tokens:987,output_tokens:13,true_positives:2,f1:0.5},
    {id:'B',team:8,depth:'standard',planned:2,completed:0,attempts:1,missing_usage:1,input_tokens:0,f1:null}],
    comparisons:[{left:'A',right:'B',pairs:0,excluded:2,clusters:0,delta_f1:null,delta_seconds:null}]};
  const {page} = await session(t,{state});
  await navigate(page,'evaluations');
  const rows = page.locator('.compare-row');
  assert.equal(await rows.first().locator('strong').last().innerText(),'50%');
  assert.equal(await rows.last().locator('strong').last().innerText(),'—');
  await page.getByLabel('Compare metric').selectOption('input_tokens');
  assert.equal(await rows.first().locator('strong').last().innerText(),'987');
  assert.equal(await rows.last().locator('strong').last().innerText(),'—');
  await page.getByLabel('Compare metric').selectOption('per_completion');
  assert.equal(await rows.first().locator('strong').last().innerText(),'1,000');
  await page.getByLabel('Compare metric').selectOption('per_match');
  assert.equal(await rows.first().locator('strong').last().innerText(),'500');
  assert.equal(await rows.last().locator('strong').last().innerText(),'—');
  await page.getByRole('tab',{name:'Usage and cost'}).click();
  assert.equal(await page.locator('.cost-table tbody tr').last().locator('td').nth(4).innerText(),'—');
  await page.getByRole('tab',{name:'Paired trials'}).click();
  assert.equal(await page.locator('.paired-table tbody tr td').last().innerText(),'—');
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
  await heading(page,'Security overview').waitFor();
  await role(page,'Sign out').click();
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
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

function report(id, score, overrides = {}) {
  const item = {id:id.repeat(64),source:'archive',retained:true,splits:['dev'],protocol:'argus-bench/v1',
    assessment:'argus-readonly/v2',model:'Example model',effort:'medium',sleipnir_version:'example',
    generated_at:'2025-01-12T13:05:00Z',corpus:'abc-123',plan_id:'plan-01',
    planned:2,completed:2,failed:0,retries:0,configs:[{id:'A',depth:'survey',team:8,planned:2,planned_labels:1,
      completed:2,failed:0,f1:score,precision:score,recall:score,clean_false_alarm_rate:0,median_seconds:100}],
    ...overrides};
  return item;
}

test('evaluation history distinguishes imported provenance and hides incompatible or incomplete differences', async t => {
  const rows = [
    report('a',0.875,{source:'import'}),
    report('b',0.75),
    report('c',0.625,{corpus:'other-corpus'}),
    report('d',null,{completed:0,failed:2}),
    report('e',0.625,{plan_id:'plan-02'}),
    report('f',1,{splits:['holdout']}),
    report('0',0.75,{runtime:'file-only'}),
    report('1',0.75,{runtime:'docker'})
  ];
  const {page} = await session(t,{respond: call => {
    if (call.target === '/api/evaluations/history') return {json:{items:rows,limit:24,skipped:2}};
    return {json:rows.find(r => call.target.endsWith(r.id))};
  }});
  await navigate(page,'evaluations');
  await link(page,'History').click();
  await page.getByText(/2 reports could not/).waitFor();
  await page.getByRole('tab',{name:'Compare reports'}).click();
  await page.getByText(/origin and execution are unverified/).waitFor();
  await page.locator('.comparison-result').first().getByText('+12.5 pp').first().waitFor();
  await page.evaluate(axe.source);
  await page.setViewportSize({width:320,height:880});
  assert.deepEqual(await auditLayout(page),[]);
  const reference = page.getByLabel('Reference evaluation');
  await reference.selectOption(rows[2].id);
  await page.getByText(/hidden because.*corpus/).waitFor();
  await reference.selectOption(rows[3].id);
  await page.getByText(/requires two complete/).waitFor();
  await reference.selectOption(rows[4].id);
  await page.getByText(/plan or Sleipnir version changed/).waitFor();
  await reference.selectOption(rows[5].id);
  await page.getByText(/hidden because.*split/).waitFor();
  await reference.selectOption(rows[6].id);
  await page.getByText(/hidden because.*runtime/).waitFor();
  assert.equal(await page.locator('.comparison-table').count(),0);
  await reference.selectOption(rows[7].id);
  await page.locator('.comparison-result').first().getByText('+12.5 pp').first().waitFor();
  await page.getByRole('tab',{name:'Saved reports'}).click();
  await page.locator('.history-table').getByText('File-only runtime').waitFor();
  await role(page,'Inspect').first().click();
  await heading(page,'Saved evaluation').waitFor();
  await page.getByText(/origin and execution are unverified/).waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  await page.getByLabel('Compare metric').selectOption('median_seconds');
  await page.locator('.compare-row').getByText('1m 40s').waitFor();
  await role(page,'Compare this run').click();
  assert.equal(await page.getByLabel('Candidate evaluation').inputValue(),rows[0].id);
});

test('history compares E with E only even when depth, team and impact match D', async t => {
  const rows = ['a','b','c'].map((id,i) => {
    const item = report(id,0.9-i*0.1);
    Object.assign(item.configs[0],{id:i === 2 ? 'D' : 'E',depth:'standard',impact:true});
    return item;
  });
  const {page} = await session(t,{respond:call => call.target.endsWith('/history') ?
    {json:{items:rows,limit:24}} : {json:rows[0]}});
  await navigate(page,'evaluations/history');
  await page.getByRole('tab',{name:'Compare reports'}).click();
  await page.locator('.comparison-result').first().getByText('E · Independent panel').waitFor();
  assert.equal(await page.locator('.history-table').getByText('E · Experimental panel').count(),2);
  await page.getByLabel('Reference evaluation').selectOption(rows[2].id);
  await page.getByText(/No shared configuration/).waitFor();
  await page.getByRole('tab',{name:'Saved reports'}).click();
  await role(page,'Inspect').first().click();
  await page.getByRole('tab',{name:'Run details'}).click();
  await page.getByText(/Eight independent Astra/).waitFor();
});

test('evidence-only comparisons require matching evidence-only reports', async t => {
  const rows = ['a','b','c'].map((id,i) => {
    const item = report(id,0.9-i*0.1,{runtime:i === 2 ? 'file-only' : 'evidence-only'});
    Object.assign(item.configs[0],{id:'E',depth:'standard',impact:true});
    return item;
  });
  const {page} = await session(t,{respond:call => call.target.endsWith('/history') ?
    {json:{items:rows,limit:24}} : {json:rows[0]}});
  await navigate(page,'evaluations/history');
  await page.getByRole('tab',{name:'Compare reports'}).click();
  await page.locator('.comparison-table').getByText('+10 pp').first().waitFor();
  assert.equal(await page.locator('.history-table').getByText('Evidence-only runtime').count(),2);
  const selectors = page.locator('.history-choices');
  assert.equal(await selectors.locator('.badge').getByText('Evidence-only runtime').count(),2);
  assert.equal(await selectors.getByText(/dev · Corpus/).count(),2);
  await page.getByLabel('Reference evaluation').selectOption(rows[2].id);
  await selectors.getByText('File-only runtime').waitFor();
  await page.getByText(/hidden because.*runtime/).waitFor();
  await page.getByRole('tab',{name:'Saved reports'}).click();
  await role(page,'Inspect').first().click();
  await page.getByText(/supplied change evidence in an empty workspace/).waitFor();
  assert.equal(await page.getByText(/4 KiB of extra/).count(),0);
});

test('bounded summary import rejects malformed files locally then opens the saved report', async t => {
  const item = report('c',1,{source:'import'});
  let imported = false;
  const {page,calls} = await session(t,{respond: call => {
    if (call.method === 'POST') {imported = true; return {json:{id:item.id}};}
    if (call.target.endsWith(item.id)) return {json:item};
    return {json:{items:imported?[item]:[],limit:24,skipped:0,maxBytes:1024}};
  }});
  await navigate(page,'evaluations/history');
  await heading(page,'Saved reports').waitFor();
  await role(page,'Import report').click();
  const dialog = page.getByRole('dialog');
  const upload = buffer => dialog.getByLabel(/Report file/).setInputFiles({name:'summary.json',mimeType:'application/json',buffer});
  await upload(Buffer.alloc(1025,'x'));
  await role(dialog,'Import report').click();
  await dialog.getByRole('alert').waitFor();
  await upload(Buffer.from('{}'));
  await role(dialog,'Import report').click();
  await dialog.getByText(/Choose an Argus evaluation/).waitFor();
  assert.equal(calls.filter(c=>c.method === 'POST').length,0);
  const summary = {protocol:item.protocol,model:item.model,corpus:item.corpus,generated_at:item.generated_at,configs:item.configs};
  const buffer = Buffer.from(JSON.stringify(summary,null,2) + '\n');
  const request = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/api/evaluations/history'));
  await upload(buffer);
  await submit(page,'Import report');
  await heading(page,'Saved evaluation').waitFor();
  assert.deepEqual((await request).postDataBuffer(),buffer);
  assert.deepEqual(calls.find(c=>c.method === 'POST'),{target:'/api/evaluations/history',method:'POST',data:summary});
  assert.equal(last(calls).target,'/api/evaluations/history/' + item.id);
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
  await page.getByText('3 unresolved').waitFor();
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
  await dialog.getByText('1.2.4',{exact:true}).waitFor();
  const checks = dialog.getByRole('group',{name:'Independent verification'}).getByRole('checkbox');
  assert.deepEqual(await checks.evaluateAll(boxes=>boxes.map(b=>b.checked)),[false,false,false]);
  assert.equal(await dialog.getByLabel(/I approve reviewing PR/).isChecked(),false);
  assert.deepEqual(await auditLayout(page),[]);
});
