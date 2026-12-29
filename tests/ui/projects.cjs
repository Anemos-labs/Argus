// Synthetic console snapshots only. The browser harness intercepts every
// request. Saving a mode here cannot check GitHub or schedule a review.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,fixture,session,navigate,submit,auditLayout} = require('./browser.cjs');

const automatic = 'Check GitHub automatically';
const signed = 'Signed webhooks';
const manual = 'Manual';
const option = (dialog,name) => dialog.getByRole('radio',{name,exact:true});
const status = (changes={}) => ({
  baseline:true,reason:'current',inFlight:false,seen:81,limit:1024,failures:0,
  lastCheck:'2026-01-10T14:05:00Z',lastSuccess:'2026-01-10T14:02:00Z',nextDue:'2026-01-10T14:08:00Z',...changes
});
const saved = (changes={}) => ({method:'POST',target:'/api/projects/p1/settings',data:{
  enabled:true,automatic:false,depth:'standard',team:8,budget:4,timeoutMinutes:90,memoryDays:30,
  gate:'off',rules:[],models:[],...changes
}});

async function setup(t,project={},system={}) {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',webhook:false},system);
  Object.assign(state.projects[0],project);
  const context = await session(t,{state,respond:call=>{
    if (call.target !== '/api/projects/p1/settings') return;
    const previous = state.projects[0].polling;
    Object.assign(state.projects[0],call.data);
    if (call.data.polling && !previous) state.projects[0].watchStatus = {reason:'',baseline:false,failures:0,seen:0,limit:1024};
    if (!call.data.polling) delete state.projects[0].watchStatus;
  }});
  const {page} = context;
  await navigate(page,'projects/p1');
  const dialog = page.getByRole('dialog',{name:'Review settings'});
  const edit = async () => {
    await role(page,'Edit settings').click();
    await dialog.waitFor();
  };
  return {...context,dialog,edit,watch:page.getByRole('region',{name:'Outbound PR checks'})};
}

async function poll(page) {
  const response = page.waitForResponse(res=>res.url().endsWith('/api/state'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await (await response).finished();
  await page.waitForFunction(() => !document.querySelector('#refresh')?.hasAttribute('aria-busy'));
}

test('outbound mode is an explicit keyboard choice with baseline, publication and plan notices before save', async t => {
  const {page,dialog,calls,edit,watch} = await setup(t);
  assert.equal(await watch.count(),0);
  await page.getByText('ChatGPT subscription',{exact:true}).waitFor();
  await edit();
  assert.equal(await option(dialog,manual).isChecked(),true);
  assert.equal(await option(dialog,automatic).isChecked(),false);
  const save = role(dialog,'Save settings');
  assert.equal(await save.getAttribute('aria-describedby'),null);
  await option(dialog,manual).focus();
  await page.keyboard.press('ArrowRight');
  assert.equal(await option(dialog,automatic).isChecked(),true);
  await dialog.getByText(/every 3 minutes.*100 open PRs.*one new eligible revision/).waitFor();
  await dialog.getByText(/first complete check.*without reviewing.*Re-enabling/).waitFor();
  await dialog.getByText(/replaces automatic webhook scheduling.*Signed commands/).waitFor();
  await dialog.getByText(/Public, forked, bot and unverified PRs/).waitFor();
  await dialog.getByText(/provider plan.*charges.*publish on GitHub without further approval/).waitFor();
  assert.equal(await save.getAttribute('aria-describedby'),'review-activation');
  assert.deepEqual(calls,[]);
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({automatic:true,polling:true})]);
  await watch.getByText('Baseline pending').waitFor();
  await edit();
  assert.equal(await option(dialog,automatic).isChecked(),true);
  await dialog.getByText('Saved check status').waitFor();
  await option(dialog,manual).check();
  assert.equal(await save.getAttribute('aria-describedby'),null);
  await submit(page,'Cancel');
  assert.equal(calls.length,1);
});

test('switching scheduling modes clears an existing watch and preserves legacy payloads otherwise', async t => {
  const {page,dialog,calls,edit,watch} = await setup(t,{automatic:true},{webhook:true});
  await edit();
  assert.equal(await option(dialog,signed).isChecked(),true);
  await dialog.getByText(/handler is active.*signed pull request events/).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({automatic:true})]);
  await edit();
  await option(dialog,automatic).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({automatic:true,polling:true}));
  await watch.waitFor();
  await edit();
  await option(dialog,signed).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({automatic:true,polling:false}));
  assert.equal(await watch.count(),0);
  await edit();
  await option(dialog,manual).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved());
  await edit();
  await option(dialog,automatic).check();
  await submit(page,'Save settings');
  await edit();
  await option(dialog,manual).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({polling:false}));
  assert.equal(calls.length,6);
});

test('outbound mode stays unavailable for public, offline and unsupported projects', async t => {
  const {page,dialog,edit,calls,state} = await setup(t);
  for (const [privateRepo,runtime,offline] of [[false,'file-only',false],[undefined,'file-only',false],
    [true,'docker',false],[true,'file-only',true],[true,'offline',true],[true,'unknown',false]]) {
    state.projects[0].private = privateRepo;
    Object.assign(state.system,{runtime,offline});
    await poll(page);
    await edit();
    assert.equal(await option(dialog,automatic).isDisabled(),true);
    assert.equal(await option(dialog,signed).isDisabled(),!privateRepo);
    assert.equal(await option(dialog,manual).isChecked(),true);
    if (!privateRepo) await dialog.getByText('Requires a private project.').first().waitFor();
    else await dialog.getByText('Requires a live file-only deployment.').waitFor();
    await submit(page,'Cancel');
  }
  assert.deepEqual(calls,[]);
});

test('a saved unavailable mode never silently enables webhooks or changes manual policy', async t => {
  const {page,dialog,edit,calls,watch} = await setup(t,{automatic:true,polling:true,watchStatus:status()},{runtime:'docker'});
  await watch.getByText('Unavailable',{exact:true}).waitFor();
  await edit();
  assert.equal(await option(dialog,automatic).isChecked(),true);
  assert.equal(await option(dialog,automatic).isDisabled(),true);
  await dialog.getByText(/saved mode is unavailable/).waitFor();
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/mode is unavailable/}).waitFor();
  assert.deepEqual(calls,[]);
  await option(dialog,manual).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({polling:false})]);
});

test('a background deployment change cannot enable a stale mode from an open editor', async t => {
  const {page,dialog,edit,calls,state} = await setup(t);
  await edit();
  await option(dialog,automatic).check();
  state.system.offline = true;
  await poll(page);
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/mode is unavailable/}).waitFor();
  assert.deepEqual(calls,[]);
  await submit(page,'Cancel');
  await edit();
  assert.equal(await option(dialog,automatic).isDisabled(),true);
  await option(dialog,signed).check();
  await dialog.getByText(/handler is inactive/).waitFor();
  await submit(page,'Cancel');
});

test('an existing watch preserves provider and worker settings when the project is paused', async t => {
  const models = ['heimdallm/synthetic/one','heimdallm/synthetic/two'];
  const {page,dialog,edit,calls,watch} = await setup(t,{automatic:true,polling:true,
    watchStatus:status(),models,team:12,budget:3.25},{engine:false,heimdallm:true});
  await watch.getByText('No new revisions').waitFor();
  await page.getByText('$3.25',{exact:true}).waitFor();
  await edit();
  await dialog.getByLabel(/Enable project/).uncheck();
  assert.equal(await dialog.getByLabel('Heimdallm budget (USD)').inputValue(),'3.25');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({automatic:true,polling:true,enabled:false,models,team:12,budget:3.25})]);
  await watch.getByText('Project paused').waitFor();
});

test('project details distinguish check outcomes without inferring that a revision was reviewed', async t => {
  const {page,watch,edit,dialog,calls,state} = await setup(t,{automatic:true,polling:true,watchStatus:status()});
  await watch.getByText('No new revisions').waitFor();
  for (const [reason,label,explanation] of [
    ['baseline','Baseline saved',/without queuing reviews/],['queued','Review queued',/queued for review/],
    ['limited','More pending',/waiting for a later check/],['incomplete','Incomplete check',/full list.*delay/],
    ['unavailable','Check failed',/GitHub or the account/],['storage','Save failed',/could not save/],
    ['stale','Policy changed',/policy changed/],['busy','Project busy',/already active/],
    ['capacity','History full',/manual reviews/],['other','Status unavailable',/Refresh the console/],
    ['','Waiting',/next GitHub check/]
  ]) {
    state.projects[0].watchStatus = status({reason});
    await poll(page);
    await watch.getByText(label,{exact:true}).waitFor();
    await watch.getByText(explanation).waitFor();
  }
  state.projects[0].watchStatus = status({reason:'incomplete',seen:1024,failures:3});
  await poll(page);
  const expectedDates = await page.evaluate(status=>[status.lastCheck,status.lastSuccess,status.nextDue].map(iso=>
    new Date(iso).toLocaleString(undefined,{dateStyle:'medium',timeStyle:'short'})),state.projects[0].watchStatus);
  const expected = [...expectedDates,'Saved','1,024 of 1,024','3'];
  assert.deepEqual(await watch.locator('dd').allTextContents(),expected);
  await watch.getByText('How automatic checks work').click();
  await watch.getByText(/1,024 revision records.*skipped or queued/).waitFor();
  await edit();
  await dialog.getByText('Incomplete check',{exact:true}).waitFor();
  assert.deepEqual(await dialog.locator('dd').allTextContents(),expected);
  await submit(page,'Cancel');
  assert.deepEqual(calls,[]);
});

test('in-flight, paused, unconfigured and missing data have distinct status in details and the project list', async t => {
  const {page,watch,calls,state} = await setup(t,{automatic:true,polling:true,watchStatus:status({inFlight:true})});
  await watch.getByText('Checking GitHub',{exact:true}).waitFor();
  state.system.modelPause = {paused:true,revision:'test-pause',persisted:true};
  await poll(page);
  await watch.getByText('Reviews paused').waitFor();
  assert.equal(await watch.locator('dd').nth(2).textContent(),'Paused');
  state.projects[0].enabled = false;
  state.system.modelPause.paused = false;
  await poll(page);
  await watch.getByText('Project paused').waitFor();
  state.projects[0].enabled = true;
  state.system.engine = false;
  await poll(page);
  await watch.getByText('Setup needed').waitFor();
  state.system.engine = true;
  delete state.projects[0].watchStatus;
  await poll(page);
  await watch.getByText('Status unavailable').waitFor();
  assert.deepEqual(await watch.locator('dd').allTextContents(),Array(6).fill('—'));
  await navigate(page,'projects');
  const row = page.getByRole('row').filter({hasText:'Lyra/merchant'});
  await row.getByText('Checks GitHub').waitFor();
  await row.getByText('Status unavailable').waitFor();
  state.projects[0].watchStatus = status({reason:'limited'});
  await poll(page);
  await row.getByText('More pending').waitFor();
  assert.deepEqual(calls,[]);
});

test('watch settings, status and table fit a small phone and preserve keyboard access to advanced options', async t => {
  const {page,dialog,edit,watch,calls} = await setup(t,{automatic:true,polling:true,
    watchStatus:status({reason:'limited',seen:1005,failures:11}),repo:'o'.repeat(39)+'/'+'r'.repeat(100)});
  await page.evaluate(axe.source);
  async function audit(view) {
    for (const [width,height] of [[320,640],[390,805],[740,360],[820,740],[1360,920]]) {
      await page.setViewportSize({width,height});
      assert.deepEqual(await auditLayout(page),[],view+' '+width);
    }
  }
  await watch.getByText('How automatic checks work').click();
  await audit('detail');
  await edit();
  await audit('settings');
  await role(dialog,'Models').click();
  assert.equal(await dialog.getByLabel('Review provider').evaluate(el=>el===document.activeElement),true);
  await role(dialog,'Safeguards').click();
  assert.equal(await dialog.getByLabel('GitHub merge check').evaluate(el=>el===document.activeElement),true);
  await page.setViewportSize({width:320,height:640});
  await role(dialog,'Save settings').focus();
  const warning = dialog.locator('#review-activation');
  assert.equal(await warning.evaluate(el=>{
    const rect = el.getBoundingClientRect();
    return rect.top > 0 && rect.bottom < window.innerHeight &&
      el.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
  }),true);
  await submit(page,'Cancel');
  await navigate(page,'projects');
  await audit('list');
  assert.deepEqual(calls,[]);
});
