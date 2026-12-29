// Browser-only contract tests. All previews and confirmations below are
// synthetic requests caught in browser.cjs, including the timeouts.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,heading,fixture,session,navigate,submit,evaluationPreview,auditLayout} = require('./browser.cjs');

const preview = '/api/evaluations/preview';
const run = '/api/evaluations/run';
const base = {configs:'A,B,C',split:'dev',limit:2,maxNewTrials:1};
const opened = {paused:false,persisted:true,revision:''};
const paused = {paused:true,persisted:true,revision:'test-pause'};
const posted = (target,data) => ({target,method:'POST',data});
const confirmBatch = dialog => dialog.getByLabel(/I authorize multiple/);
const launch = dialog => role(dialog,'Launch evaluation');
const summary = dialog => heading(dialog,'Plan preview');

async function open(t, system = {}, respond, entry = 'Start evaluation') {
  const state = fixture();
  Object.assign(state.system,{benchmark:true,corpora:['fixtures'],planCorpora:['fixtures'],modelPause:opened},system);
  const result = await session(t,{state,respond});
  await navigate(result.page,'evaluations');
  await role(result.page,entry).click();
  return {...result,dialog:result.page.getByRole('dialog')};
}

async function inspect(dialog) {
  await role(dialog,'Preview plan').click();
  await summary(dialog).waitFor();
}

test('offline previews use only packaged choices, never approve a run or send anything in sample mode', async t => {
  const system = {offline:true,runtime:'offline',benchmark:false,engine:false,corpora:[],
    planCorpora:['continuity','unknown','continuity']};
  const {page,calls,dialog} = await open(t,system,call => ({json:evaluationPreview(call.data,
    {runtime:'file-only',launchable:false})}),'Preview plan');
  assert.equal(await dialog.getByLabel('Corpus').inputValue(),'continuity');
  assert.equal(await dialog.getByLabel('Corpus').isDisabled(),true);
  await dialog.getByLabel('Maximum new trials').selectOption('4');
  await inspect(dialog);
  await dialog.getByText('File-only runtime').waitFor();
  await dialog.getByText('Preview only').waitFor();
  await dialog.getByText('4 trials selected').waitFor();
  await dialog.getByText(/Live evaluation is unavailable/).waitFor();
  assert.equal(await launch(dialog).count(),0);
  assert.equal(await confirmBatch(dialog).count(),0);
  await role(dialog,'Edit selection').click();
  assert.equal(await dialog.getByLabel('Maximum new trials').inputValue(),'4');
  await submit(page,'Cancel');
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await navigate(page,'evaluations');
  assert.equal(await page.getByRole('button',{name:/Start evaluation|Preview plan|Launch evaluation/}).count(),0);
  assert.deepEqual(calls,[posted(preview,{...base,corpus:'continuity',split:'holdout',limit:0,maxNewTrials:4})]);
});

test('pause and per-corpus availability prevent launch even if a response still advertises it', async t => {
  const {page,dialog,calls,state} = await open(t,{modelPause:paused,planCorpora:['fixtures','ledger']},
    call => ({json:evaluationPreview(call.data)}),'Preview plan');
  await inspect(dialog);
  await dialog.getByText(/Model work is paused/).waitFor();
  assert.equal(await launch(dialog).count(),0);
  await submit(page,'Cancel');
  state.system.modelPause = opened;
  await role(page,'Refresh state').click();
  await role(page,'Start evaluation').click();
  await dialog.getByLabel('Corpus').selectOption('ledger');
  await inspect(dialog);
  await dialog.getByText('Preview only').waitFor();
  assert.equal(await launch(dialog).count(),0);
  assert.deepEqual(calls,[posted(preview,base),posted(preview,{...base,corpus:'ledger',split:'holdout'})]);
});

test('an empty packaged list wins over live defaults and missing configurations cannot preview', async t => {
  const {page,dialog,calls,state} = await open(t,{},call => ({json:evaluationPreview(call.data,{launchable:false})}));
  for (const id of 'ABC') await dialog.locator('input[name=arm][value=' + id + ']').uncheck();
  await role(dialog,'Preview plan').click();
  await dialog.getByRole('alert').filter({hasText:/Choose at least one/}).waitFor();
  assert.equal(calls.length,0);
  await dialog.locator('input[name=arm][value=D]').check();
  await inspect(dialog);
  assert.equal(await launch(dialog).count(),0);
  await dialog.getByText('Preview only').waitFor();
  await submit(page,'Cancel');
  state.system.planCorpora = [];
  await role(page,'Refresh state').click();
  await page.getByText('No supported benchmark corpus is available.').waitFor();
  assert.equal(await page.getByRole('button',{name:/Start evaluation|Preview plan/}).count(),0);
  assert.deepEqual(calls,[posted(preview,{...base,configs:'D'})]);
});

test('resume shows exact remaining work, server timing and retries, with keyboard and narrow layouts', async t => {
  const selection = {...base,maxNewTrials:6};
  const previewId = 'f'.repeat(64);
  const {page,dialog,calls} = await open(t,{},call => call.target === preview && {json:evaluationPreview(call.data,
    {mode:'resume',completed:2,retryable:1,exhausted:1,unattempted:2,eligible:3,selected:3,selectedRetries:1,
      trialSeconds:321,wallSeconds:5949,previewId})});
  await dialog.getByLabel('Maximum new trials').selectOption('6');
  await role(dialog,'Preview plan').focus();
  await page.keyboard.press('Enter');
  await summary(dialog).waitFor();
  assert.equal(await summary(dialog).evaluate(node => document.activeElement === node),true);
  await heading(dialog,'Resume plan').waitFor();
  await dialog.getByText('3 trials selected').waitFor();
  await dialog.getByText('1 retry · 24 requested workers and 3 coordinators').waitFor();
  await dialog.getByText('5m 21s per trial · 1h 39m 9s batch limit').waitFor();
  await dialog.getByText('aaaaaaaa',{exact:true}).waitFor();
  assert.deepEqual(await dialog.locator('dl div').evaluateAll(rows =>
    rows.map(row=>[row.firstElementChild.textContent,row.lastElementChild.textContent])),
    [['Plan size','6'],['Completed','2'],['Retryable','1'],['Exhausted','1'],['Unattempted','2'],['Eligible','3']]);
  assert.equal(await launch(dialog).isDisabled(),true);
  assert.deepEqual(calls,[posted(preview,selection)]);
  await page.evaluate(axe.source);
  for (const [width,height] of [[320,600],[390,744],[740,340],[1360,840]]) {
    await page.setViewportSize({width,height});
    assert.deepEqual(await auditLayout(page),[], 'preview at ' + width);
  }
  await confirmBatch(dialog).focus();
  await page.keyboard.press('Space');
  assert.equal(await launch(dialog).isEnabled(),true);
  assert.equal(await page.evaluate(id => location.href.includes(id) || document.body.innerHTML.includes(id) ||
    localStorage.length > 0 || sessionStorage.length > 0, previewId),false);
  await launch(dialog).focus();
  await page.keyboard.press('Enter');
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(calls,[posted(preview,selection),posted(run,{...selection,previewId})]);
});

for (const mode of ['repeat','replace']) test(mode + ' needs separate consent on every preview', async t => {
  const selection = {...base,maxNewTrials:2};
  let count = 0;
  const {page,dialog,calls} = await open(t,{},call => {
    if (call.target === preview) return {json:evaluationPreview(call.data,{mode,previewId:String(++count).repeat(64),
      ...(mode === 'repeat' ? {completed:5,exhausted:1,unattempted:0,eligible:0} : {})})};
  });
  await dialog.getByLabel('Maximum new trials').selectOption('2');
  const consent = dialog.getByLabel(mode === 'repeat' ? /I agree to repeat/ : /I agree to archive/);
  await inspect(dialog);
  await dialog.getByText(mode === 'repeat' ? /Repeating starts over/ : /lose the option to resume/).waitFor();
  await heading(dialog,mode === 'repeat' ? 'Previous plan' : 'Plan before launch').waitFor();
  await dialog.getByText('2 trials selected').waitFor();
  await confirmBatch(dialog).check();
  assert.equal(await launch(dialog).isDisabled(),true);
  await consent.check();
  assert.equal(await launch(dialog).isEnabled(),true);
  await role(dialog,'Edit selection').click();
  await inspect(dialog);
  assert.equal(await confirmBatch(dialog).isChecked(),false);
  assert.equal(await consent.isChecked(),false);
  await consent.check();
  assert.equal(await launch(dialog).isDisabled(),true);
  await confirmBatch(dialog).check();
  await submit(page,'Launch evaluation');
  assert.deepEqual(calls,[posted(preview,selection),posted(preview,selection),
    posted(run,{...selection,previewId:'2'.repeat(64),confirmTransition:true})]);
});

test('outdated and unconfirmed launches clear approval and never resubmit on their own', async t => {
  let id = 0;
  const {page,dialog,calls} = await open(t,{},call => {
    if (call.target === preview) return {json:evaluationPreview(call.data,{previewId:String(++id).repeat(64),mode:'replace'})};
    if (id < 3) return {status:id === 1 ? 409 : 503,json:{error:'Server detail'}};
  });
  const consent = dialog.getByLabel(/I agree to archive/);
  for (const reason of [/status changed/,/Could not confirm the launch/]) {
    await inspect(dialog);
    assert.equal(await consent.isChecked(),false);
    await consent.check();
    await launch(dialog).click();
    await dialog.getByRole('alert').filter({hasText:reason}).waitFor();
    assert.equal(await launch(dialog).count(),0);
    assert.equal(await consent.count(),0);
    assert.equal(await dialog.getByText(/Server detail/).count(),0);
  }
  await inspect(dialog);
  assert.equal(await consent.isChecked(),false);
  await consent.check();
  await submit(page,'Launch evaluation');
  assert.deepEqual(calls,[1,2,3].flatMap(n=>[posted(preview,base),
    posted(run,{...base,previewId:String(n).repeat(64),confirmTransition:true})]));
});

test('expired previews and a pause seen during confirmation discard previously checked consent', async t => {
  const {page,dialog,calls,state} = await open(t);
  await page.clock.install();
  await dialog.getByLabel('Maximum new trials').selectOption('2');
  await inspect(dialog);
  await confirmBatch(dialog).check();
  await page.clock.fastForward(301000);
  await dialog.getByRole('alert').filter({hasText:/expired/}).waitFor();
  assert.equal(await launch(dialog).count(),0);
  await inspect(dialog);
  assert.equal(await confirmBatch(dialog).isChecked(),false);
  await confirmBatch(dialog).check();
  state.system.modelPause = paused;
  const reloaded = page.waitForResponse(res=>res.url().endsWith('/api/state'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await (await reloaded).finished();
  await page.waitForFunction(() => !document.querySelector('#refresh').hasAttribute('aria-busy'));
  await launch(dialog).click();
  await dialog.getByRole('alert').filter({hasText:/status changed.*refresh/}).waitFor();
  assert.equal(await launch(dialog).count(),0);
  await role(dialog,'Preview plan').click();
  await dialog.getByRole('alert').filter({hasText:/status changed.*refresh/}).waitFor();
  await submit(page,'Cancel');
  await role(page,'Preview plan').waitFor();
  assert.deepEqual(calls,[1,2].map(()=>posted(preview,{...base,maxNewTrials:2})));
});

test('failed and inconsistent previews require a fresh choice without exposing an active launch', async t => {
  const invalid = [{previewId:''},{previewId:'F'.repeat(64)},{planId:'truncated'},{mode:'other'},{runtime:'file-only'},
    {selected:0},{selected:2},{completed:1},{exhausted:-1},{mode:'repeat'},{selectedRetries:1},{eligible:5},
    {unattempted:null},{trialSeconds:0},{wallSeconds:2.5},{launchable:'true'}];
  let attempt = 0;
  const {dialog,calls} = await open(t,{},call => {
    if (attempt++ === 0) return {status:503,json:{error:'Private detail'}};
    return {json:evaluationPreview(call.data,invalid[attempt-2])};
  });
  for (let i=0;i<=invalid.length;i++) {
    await role(dialog,'Preview plan').click();
    await dialog.getByRole('alert').filter({hasText:i ? /inconsistent plan/ : /Could not preview/}).waitFor();
    assert.equal(calls.length,i+1);
    assert.equal(await launch(dialog).count(),0);
  }
  await inspect(dialog);
  assert.equal(await launch(dialog).isEnabled(),true);
  assert.ok(calls.every(call=>call.target === preview));
});

test('a double activation sends only one preview and one confirmation, and locks launch until acknowledged', async t => {
  let releasePreview,releaseRun;
  const previewing = new Promise(resolve=>{releasePreview = resolve;});
  const running = new Promise(resolve=>{releaseRun = resolve;});
  const {page,dialog,calls} = await open(t,{},async call => {
    await (call.target === preview ? previewing : running);
  });
  const twice = node => { node.click(); node.click(); };
  const first = page.waitForRequest(req=>req.url().endsWith(preview));
  await role(dialog,'Preview plan').evaluate(twice);
  await first;
  assert.equal(await dialog.getByLabel('Maximum new trials').isDisabled(),true);
  assert.deepEqual(calls,[posted(preview,base)]);
  releasePreview();
  await summary(dialog).waitFor();
  const second = page.waitForRequest(req=>req.url().endsWith(run));
  await launch(dialog).evaluate(twice);
  await second;
  assert.equal(await role(dialog,'Launching…').isDisabled(),true);
  await page.keyboard.press('Escape');
  assert.equal(await dialog.isVisible(),true);
  releaseRun();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(calls,[posted(preview,base),posted(run,{...base,previewId:'b'.repeat(64)})]);
});

test('navigation and session expiry discard late previews without reviving an old dialog', async t => {
  let release;
  const wait = new Promise(resolve => {release = resolve;});
  const {page,calls,dialog,expire} = await open(t,{},async () => {await wait;});
  const response = page.waitForResponse(res => res.url().endsWith(preview));
  await role(dialog,'Preview plan').click();
  await role(dialog,'Previewing…').waitFor();
  await navigate(page,'overview');
  await dialog.waitFor({state:'hidden'});
  release();
  await (await response).finished();
  await navigate(page,'evaluations');
  assert.equal(await dialog.count(),0);
  await role(page,'Start evaluation').click();
  await inspect(dialog);
  expire();
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await heading(page,'Sign in to Argus').waitFor();
  assert.equal(await dialog.count(),0);
  assert.deepEqual(calls,[posted(preview,base),posted(preview,base)]);
});
