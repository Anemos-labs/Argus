// Synthetic console snapshots only. The browser harness intercepts every
// request. Saving a mode here cannot check GitHub or schedule a review.
const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {role,fixture,revision,session,navigate,submit,auditLayout} = require('./browser.cjs');
const {signed,manual,option,usage,commands,mapCheck,poll} = require('./support/project.cjs');

const automatic = 'Check GitHub automatically';
const status = (changes={}) => ({
  baseline:true,reason:'current',inFlight:false,seen:81,limit:1024,failures:0,
  lastCheck:'2026-01-10T14:05:00Z',lastSuccess:'2026-01-10T14:02:00Z',nextDue:'2026-01-10T14:08:00Z',...changes
});
const daily = (changes={}) => ({
  reason:'current',failures:0,lastCheck:'2027-01-01T10:02:00Z',
  lastSuccess:'2027-01-01T10:02:00Z',nextDue:'2027-01-02T10:02:00Z',...changes
});
const dailyLimit = dialog => dialog.getByRole('spinbutton',{name:'Daily start limit'});
const saved = (changes={}) => ({method:'POST',target:'/api/projects/p1/settings',data:{
  enabled:true,automatic:false,depth:'standard',team:8,budget:4,timeoutMinutes:90,memoryDays:30,
  gate:'off',rules:[],models:[],...changes
}});

// Each case has its own browser context and intercepted responses.
suite('Project administration',{concurrency:2},()=>{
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

test('discussion context is a project choice independent of earlier code and GitHub posting',async t=>{
  const {page,edit,dialog,calls}=await setup(t,{}, {discussionContext:true});
  const options=dialog.getByRole('group',{name:'Resolved discussions'});
  const history=options.getByRole('radio',{name:'This PR only'});
  await edit();
  assert.equal(await options.getByRole('radio').count(),2);
  assert.equal(await history.isChecked(),false);
  await history.check();
  await dialog.getByText('Discussion context on',{exact:true}).waitFor();
  await dialog.getByText(/the provider can see earlier Argus titles/).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({discussionContext:true})]);
  await page.getByText('Same PR and file').waitFor();
  await edit();
  assert.equal(await history.isChecked(),true);
  await options.getByRole('radio',{name:'Off'}).check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({discussionContext:true}),saved({discussionContext:false})]);
});

test('merged discussions have a separate saved scope with clear disclosure and an explicit return to same PR only',async t=>{
  const {page,edit,dialog,calls}=await setup(t,{private:false},{discussionContext:true,mergedDiscussions:true});
  const options=dialog.getByRole('group',{name:'Resolved discussions'});
  const choice=name=>options.getByRole('radio',{name,exact:true});
  await role(page,'Edit context').click();
  assert.ok(await choice('Off').evaluate(el=>el===document.activeElement));
  assert.ok(await choice('Off').isChecked());
  await choice('This PR and merged PRs').check();
  await dialog.getByText(/matching edits in merged PRs/).waitFor();
  await dialog.getByText(/even if its line number changed/).waitFor();
  await page.evaluate(axe.source);
  for (const width of [1360,940,860,711,375,320]) {
    await page.setViewportSize({width,height:830});
    await role(dialog,'Rules').click();
    await role(dialog,'Context').click();
    assert.ok(await choice('This PR and merged PRs').evaluate(el=>el===document.activeElement));
    assert.equal(await role(dialog,'Context').getAttribute('aria-current'),'location');
    const nav=dialog.locator('.policy-sections');
    assert.deepEqual(await nav.locator('[data-edited]').allTextContents(),['Context']);
    assert.equal(await nav.evaluate(el=>new Set([...el.children].map(b=>b.offsetTop)).size),1);
    assert.deepEqual(await auditLayout(page),[],String(width));
  }
  assert.equal(calls.length,0);
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({discussionContext:true,mergedDiscussions:true})]);
  await page.locator('#main').getByText('This PR and merged PRs',{exact:true}).waitFor();
  await edit();
  assert.ok(await choice('This PR and merged PRs').isChecked());
  await choice('This PR only').check();
  await submit(page,'Save settings');
  assert.deepEqual(calls[1],saved({discussionContext:true,mergedDiscussions:false}));
  await edit();
  assert.ok(await choice('This PR only').isChecked());
  await choice('Off').check();
  await submit(page,'Save settings');
  assert.deepEqual(calls[2],saved({discussionContext:false}));
});

test('source history is a saved choice and discloses deleted code before enabling it',async t=>{
  const {page,edit,dialog,calls}=await setup(t);
  const history=dialog.getByRole('checkbox',{name:/Include earlier versions of changed files/});
  await edit();
  assert.equal(await history.isChecked(),false);
  await history.check();
  await dialog.getByText('Source history on',{exact:true}).waitFor();
  await dialog.getByText(/include code you deleted/).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({earlierCode:true})]);
  await page.getByText('Earlier versions included when available').waitFor();
  await edit();
  assert.equal(await history.isChecked(),true);
  await history.uncheck();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({earlierCode:true}),saved({earlierCode:false})]);
  await page.getByText('Current PR only',{exact:true}).waitFor();
});

async function discardPolicy(page) {
  const editor=page.getByRole('dialog',{name:'Review settings'});
  await role(editor,'Cancel').click();
  await role(page,'Discard changes').click();
  await editor.waitFor({state:'hidden'});
}

const publication = dialog => dialog.getByRole('region',{name:'PRs that need manual approval',exact:true});
const postSummary = dialog => publication(dialog).getByRole('checkbox',{name:/^Post a summary( and inline comments)? on GitHub$/});
const mergeCheck = dialog => dialog.getByRole('combobox',{name:'GitHub merge check',exact:true});

async function describedBy(control) {
  return control.evaluate(el=>(el.getAttribute('aria-describedby')||'').split(/\s+/)
    .map(id=>document.getElementById(id)?.innerText||'').join(' ').replace(/\s+/g,' '));
}

async function checkReportLayout(dialog) {
  const widths = await publication(dialog).evaluate(el =>
    [el,el.closest('.dialog-content'),el.closest('dialog'),document.documentElement]
      .map(node=>node.scrollWidth-node.clientWidth));
  assert.ok(widths.every(width=>width<=1),'Report explanation or settings content overflowed at phone width');
}

test('restricted GitHub reports require a supported, per-project opt-in independent of automatic reviews', async t => {
  const {page,dialog,edit,calls,state} = await setup(t,{private:false});
  const reports = postSummary(dialog);
  const check = mergeCheck(dialog);
  await edit();
  assert.equal(await publication(dialog).count(),0);
  assert.equal(await dialog.locator('input[name=githubReports]').count(),0);
  assert.equal(await check.inputValue(),'off');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved()]);
  state.system.githubReports = true;
  await poll(page);
  await page.setViewportSize({width:320,height:640});
  await edit();
  await role(dialog,'GitHub').click();
  const copy = (await publication(dialog).innerText()).replace(/\s+/g,' ');
  assert.match(copy,/Every PR in this public repository needs manual approval/i);
  assert.match(copy,/Project memory is excluded/i);
  assert.match(copy,/Findings stay in Argus.*merge check can still run/i);
  assert.match(await describedBy(reports),/Every PR in this public repository.*exact commits.*Anyone can read/i);
  assert.match(copy,/screened finding titles and file links/i);
  assert.match(copy,/partial coverage/i);
  assert.match(copy,/Anyone can read/i);
  assert.doesNotMatch(copy,/inline comments|In this private repository/i);
  assert.equal(await reports.isChecked(),false);
  await reports.check();
  assert.equal(await check.inputValue(),'off');
  assert.equal(await option(dialog,manual).isChecked(),true);
  assert.equal(await option(dialog,automatic).isDisabled(),true);
  assert.equal(await option(dialog,signed).isDisabled(),true);
  assert.equal(await commands(dialog).isChecked(),false);
  assert.equal(await dailyLimit(dialog).count(),0);
  assert.equal(await role(dialog,'Save settings').getAttribute('aria-describedby'),null);
  await checkReportLayout(dialog);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({githubReports:true}));
  await page.getByText('GitHub report',{exact:true}).waitFor();
  await edit();
  assert.equal(await reports.isChecked(),true);
  await reports.uncheck();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({githubReports:false}));
  await page.getByText('Local findings',{exact:true}).waitFor();
  assert.equal(calls.length,3);
});

test('inline discussion support changes the report disclosure without adding a second policy', async t => {
  const {page,dialog,edit,calls}=await setup(t,{}, {githubReports:true,githubThreads:true});
  await edit();
  const section=publication(dialog);
  const copy=(await section.innerText()).replace(/\s+/g,' ');
  assert.match(copy,/In this private repository.*forks.*bots.*outside or unverified contributors.*manual approval/i);
  assert.match(copy,/Other private PRs are unchanged/i);
  assert.match(copy,/People with repository access can read/i);
  assert.match(copy,/one PR summary/i);
  assert.match(copy,/inline comments/i);
  assert.match(await describedBy(postSummary(dialog)),/forks.*manual approval.*inline comments.*repository access/i);
  assert.doesNotMatch(copy,/Anyone can read|Every PR in this public repository/i);
  assert.equal(await section.getByRole('checkbox').count(),1);
  assert.equal(await section.getByRole('combobox').count(),0);
  assert.equal(await section.getByRole('radio').count(),0);
  const reports=postSummary(dialog);
  assert.equal(await reports.isChecked(),false);
  await reports.check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({githubReports:true})]);
  await page.getByText('Summary and inline discussions',{exact:true}).waitFor();
});

test('GitHub summaries, merge checks and review scheduling save and reopen independently',async t=>{
  const {page,dialog,edit,calls}=await setup(t,
    {automatic:true,polling:true,watchStatus:status(),gate:'high'},
    {githubReports:true,githubThreads:true,webhook:true});
  const reports=postSummary(dialog);
  const check=mergeCheck(dialog);
  const row=page.getByRole('row').filter({hasText:'Lyra/merchant'});
  const other=page.getByRole('row').filter({hasText:'Atlas/client'});
  await edit();
  await role(dialog,'GitHub').click();
  const policy=dialog.getByRole('region',{name:'Merge policy',exact:true});
  assert.match(await describedBy(check),/Critical and high findings fail the check.*progress and the outcome separately from PR comments.*Checks write.*Argus \/ review.*branch rules/);
  assert.equal(await policy.getByRole('checkbox',{name:/Also block on unconfirmed concerns/}).isChecked(),false);
  assert.match(await describedBy(check),/Unconfirmed concerns are advisory/);
  await policy.getByText('What else can stop the check from passing?',{exact:true}).click();
  await policy.getByText(/earlier revisions.*maintainer reply.*resolved/i).waitFor();
  assert.match(await policy.innerText(),/Fixed:.*Intentional:.*False positive:.*Not applicable:.*three meaningful words/);
  assert.equal(await reports.isChecked(),false);
  await reports.check();
  assert.equal(await check.inputValue(),'high');
  assert.equal(await option(dialog,automatic).isChecked(),true);
  assert.equal(await commands(dialog).isChecked(),false);
  assert.equal(await role(dialog,'Save settings').getAttribute('aria-describedby'),'review-activation');
  assert.deepEqual(calls,[]);
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({automatic:true,polling:true,gate:'high',githubReports:true})]);

  await navigate(page,'projects');
  await row.getByText(/Merge check · Critical and high/).waitFor();
  await other.getByText('Merge check · Off',{exact:true}).waitFor();
  await role(row,'Edit').click();
  assert.equal(await reports.isChecked(),true);
  await option(dialog,signed).check();
  assert.equal(await check.inputValue(),'high');
  await check.selectOption('off');
  assert.match(await describedBy(check),/Off sends no check to GitHub/);
  assert.equal(await reports.isChecked(),true);
  assert.equal(await option(dialog,signed).isChecked(),true);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({automatic:true,polling:false,githubReports:true}));
  await row.getByText('Merge check · Off',{exact:true}).waitFor();

  await role(row,'Edit').click();
  assert.equal(await option(dialog,signed).isChecked(),true);
  assert.equal(await check.inputValue(),'off');
  await option(dialog,manual).check();
  await check.selectOption('all');
  assert.match(await describedBy(check),/Any confirmed finding fails the check/);
  assert.equal(await reports.isChecked(),true);
  await reports.uncheck();
  assert.equal(await check.inputValue(),'all');
  assert.equal(await option(dialog,manual).isChecked(),true);
  assert.equal(await role(dialog,'Save settings').getAttribute('aria-describedby'),null);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({gate:'all',githubReports:false}));
  await row.getByText('Merge check · Any confirmed finding',{exact:true}).waitFor();
  await other.getByText('Merge check · Off',{exact:true}).waitFor();
  await role(row,'Edit').click();
  assert.equal(await reports.isChecked(),false);
  assert.equal(await check.inputValue(),'all');
  assert.equal(await option(dialog,manual).isChecked(),true);
  await submit(page,'Cancel');
  assert.equal(calls.length,3);
});

test('strict checking is explicit, survives editing and has no effect when checks are off',async t=>{
  const {page,dialog,edit,calls}=await setup(t,{gate:'all'},{githubReports:true,githubThreads:true});
  const check=mergeCheck(dialog);
  const strict=dialog.getByRole('checkbox',{name:/Also block on unconfirmed concerns/});
  await edit();
  assert.equal(await strict.isChecked(),false);
  await strict.check();
  assert.match(await describedBy(check),/Unconfirmed concerns at this severity also require action/);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({gate:'all-strict'}));
  await page.getByText('Any confirmed finding · Strict',{exact:true}).waitFor();
  await page.locator('.saved-preview').getByText('Strict merge check').waitFor();
  await edit();
  assert.equal(await check.inputValue(),'all');
  assert.equal(await strict.isChecked(),true);
  await check.selectOption('high');
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({gate:'high-strict'}));
  await edit();
  assert.equal(await check.inputValue(),'high');
  assert.equal(await strict.isChecked(),true);
  await strict.uncheck();
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({gate:'high'}));
  await edit();
  await strict.check();
  await check.selectOption('off');
  assert.equal(await strict.isVisible(),false);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved());
});

test('synthetic fixture directories are opt-in on live file-only deployments and can be explicitly cleared', async t => {
  const {page,dialog,edit,calls,state}=await setup(t);
  const field=dialog.getByRole('textbox',{name:'Synthetic fixture directories',exact:true});
  for (const [fixturePaths,runtime,offline] of [[false,'file-only',false],[true,'docker',false],[true,'file-only',true]]) {
    Object.assign(state.system,{fixturePaths,runtime,offline});
    await poll(page);
    await edit();
    assert.equal(await field.count(),0);
    await submit(page,'Cancel');
  }
  state.system.offline=false;
  await poll(page);
  await edit();
  assert.equal(await field.inputValue(),'');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved()]);
  await edit();
  await dialog.getByText(/intentional examples.*origin requires approval.*applies project rules/).waitFor();
  const fixturePaths=['benchmarks/*/*/head/**','tests/example-1.seed_v2/**'];
  await field.fill(fixturePaths.join('\n\n')+'\n');
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({fixturePaths}));
  await page.getByText('2 patterns',{exact:true}).waitFor();
  await edit();
  assert.equal(await field.inputValue(),fixturePaths.join('\n'));
  await field.fill('');
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({fixturePaths:[]}));
});

test('a fixture pattern requires a literal root, whole wildcard segments and a recursive suffix', async t => {
  const {page,dialog,edit,calls}=await setup(t,{}, {fixturePaths:true});
  await edit();
  const field=dialog.locator('textarea[name=fixturePaths]');
  for (const path of ['**','*/head/**','/root/**','root//head/**','./head/**','root/../head/**',
      'root/*head/**','root/**/head/**','root/head*','root/?/**','é/**','a'.repeat(254)+'/**',
      Array.from({length:17},(_,i)=>'test'+i+'/**').join('\n')]) {
    await field.fill(path);
    await role(dialog,'Save settings').click();
    await dialog.getByRole('alert').filter({hasText:/fixture patterns/}).waitFor();
  }
  assert.deepEqual(calls,[]);
  const fixturePaths=Array.from({length:16},(_,i)=>i?'test'+i+'/**':'a'.repeat(253)+'/**');
  await field.fill(fixturePaths.join('\n'));
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({fixturePaths})]);
});

test('the operator sees fixture exclusions only on restricted approvals and never submits patterns from the picker', async t => {
  const state=fixture();
  const fixturePaths=['benchmarks/*/*/head/**','testdata/**'];
  const policyRevision='a'.repeat(64);
  Object.assign(state.system,{runtime:'file-only',fixturePaths:true});
  Object.assign(state.projects[0],{fixturePaths,policyRevision});
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:revision(call.data.number,
      {policyRevision,restricted:call.data.number===41,fixturePaths:call.data.number===41?fixturePaths:[]})};
  }});
  const dialog=page.getByRole('dialog',{name:'Confirm review'});
  async function preview(number) {
    await role(page,'Run review').click();
    await page.getByLabel('Pull request number').fill(String(number));
    await role(page,'Preview revision').click();
    await dialog.waitFor();
  }
  await preview(40);
  assert.equal(await dialog.getByText(/fixture pattern/).count(),0);
  await role(dialog,'Cancel').click();
  await dialog.waitFor({state:'hidden'});
  await preview(41);
  await dialog.getByText(/Excluded from model coverage.*2 fixture patterns/).waitFor();
  for (const path of fixturePaths) await dialog.getByText(path,{exact:true}).waitFor();
  await dialog.getByText(/every change.*project rules.*GitHub reports omit/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await role(dialog,'Start review').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(calls.filter(c=>c.method==='POST').map(c=>c.data),[
    {number:40},{number:41},{number:41,permit:revision(41).permit}
  ]);
});

test('signed commands are separate from automatic reviews and share a validated daily start cap', async t => {
  const {page,dialog,edit,calls} = await setup(t,{}, {webhook:true,bot:'reviewer'});
  await edit();
  assert.equal(await commands(dialog).isChecked(),false);
  assert.equal(await dailyLimit(dialog).count(),0);
  await dialog.getByText('Allow @reviewer review commands').click();
  await dialog.getByText(/including drafts.*signed comment deliveries/).waitFor();
  const limit = dailyLimit(dialog);
  assert.equal(await limit.inputValue(),'4');
  await dialog.getByText(/Resets at 00:00 UTC.*even if it fails.*Manual console reviews and maps are excluded/i).waitFor();
  assert.doesNotMatch(await dialog.innerText(),/evaluations?/i);
  await dialog.getByText(/Signed commands can use your provider plan.*publish on GitHub/).waitFor();
  assert.equal(await role(dialog,'Save settings').getAttribute('aria-describedby'),'review-activation');
  for (const value of ['0','101','1.5','']) {
    await limit.fill(value);
    assert.equal(await limit.evaluate(el=>el.checkValidity()),false);
    await role(dialog,'Save settings').click();
  }
  assert.deepEqual(calls,[]);
  await limit.fill('1');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({dailyLimit:1,allowCommands:true})]);
  await page.getByText('@reviewer review',{exact:true}).waitFor();
  assert.equal(await page.getByText('Delivery off',{exact:true}).count(),0);
  await edit();
  assert.equal(await commands(dialog).isChecked(),true);
  assert.equal(await limit.inputValue(),'1');
  await option(dialog,automatic).check();
  await dialog.getByText(/Automatic reviews and signed commands can use/).waitFor();
  await commands(dialog).uncheck();
  await limit.fill('100');
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({automatic:true,polling:true,dailyLimit:100,allowCommands:false}));
  await edit();
  await limit.fill('4');
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({automatic:true,polling:true,dailyLimit:4}));
});

test('daily map checks work with manual reviews and paused models on either live runtime', async t => {
  const {page,dialog,edit,calls,state} = await setup(t,{}, {
    engine:false,heimdallm:false,modelPause:{paused:true,persisted:true,revision:'paused'}
  });
  for (const runtime of ['file-only','docker']) {
    state.system.runtime = runtime;
    await poll(page);
    await edit();
    await mapCheck(dialog).check();
    await dialog.getByText(/default branch.*memory evidence.*without model calls.*never extend/).waitFor();
    assert.equal(await option(dialog,manual).isChecked(),true);
    assert.equal(await role(dialog,'Save settings').getAttribute('aria-describedby'),null);
    assert.equal(await dailyLimit(dialog).count(),0);
    await submit(page,'Save settings');
    assert.deepEqual(calls.at(-1),saved({mapRefresh:true}));
    await page.getByRole('region',{name:'Daily code map'}).getByText('Waiting',{exact:true}).waitFor();
    await edit();
    await mapCheck(dialog).uncheck();
    await submit(page,'Save settings');
    assert.deepEqual(calls.at(-1),saved({mapRefresh:false}));
  }
  assert.equal(calls.length,4);
});

test('ineligible map checks and public commands stay off, including when GitHub disconnects mid-edit', async t => {
  const {page,dialog,edit,calls,state} = await setup(t);
  await edit();
  await mapCheck(dialog).check();
  state.system.github = false;
  await poll(page);
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/Daily map checks require/}).waitFor();
  await discardPolicy(page);
  for (const [privateRepo,github,offline] of [[true,false,false],[true,true,true],[false,true,false]]) {
    Object.assign(state.system,{github,offline});
    state.projects[0].private = privateRepo;
    await poll(page);
    await edit();
    assert.equal(await mapCheck(dialog).isDisabled(),true);
    assert.equal(await commands(dialog).isDisabled(),!privateRepo);
    await submit(page,'Cancel');
  }
  Object.assign(state.projects[0],{private:true,mapRefresh:true});
  state.system.github = false;
  await poll(page);
  await edit();
  assert.equal(await mapCheck(dialog).isChecked(),true);
  await dialog.getByText(/Clear this unavailable option/).waitFor();
  await mapCheck(dialog).uncheck();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({mapRefresh:false})]);
});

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
  await discardPolicy(page);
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
  await discardPolicy(page);
  await edit();
  assert.equal(await option(dialog,automatic).isDisabled(),true);
  await option(dialog,signed).check();
  await dialog.getByText(/handler is inactive/).waitFor();
  await discardPolicy(page);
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

test('large Heimdallm teams share a total and switching to Astra never silently resizes it', async t => {
  const models=['heimdallm/synthetic/a','heimdallm/synthetic/b','heimdallm/synthetic/c'];
  const {page,dialog,edit,calls}=await setup(t,{},{heimdallm:true});
  const team=dialog.getByRole('spinbutton',{name:'Concurrent reviewers',exact:true});
  const provider=dialog.getByLabel('Review provider');
  const panel=dialog.getByRole('checkbox',{name:/Independent reviewer sessions/});
  const save=role(dialog,'Save settings');
  await edit();
  assert.equal(await team.count(),0);
  await dialog.getByText(/8 reviewers per pass/).waitFor();
  await panel.check();
  await provider.selectOption('heimdallm');
  assert.equal(await panel.isDisabled(),true);
  assert.equal(await team.inputValue(),'8');
  await dialog.getByText(/Up to 8 reviewers per file at a time/).waitFor();
  assert.equal(await team.getAttribute('max'),'256');
  assert.equal(await team.getAttribute('min'),'8');
  const ids=dialog.getByLabel('Heimdallm model ID');
  await ids.first().fill(models[0]);
  await team.fill('256');
  await dialog.getByText('256 slots',{exact:true}).waitFor();
  for (const model of models.slice(1)) {
    await role(dialog,'Add model').click();
    await ids.last().fill(model);
  }
  await dialog.getByText('256 slots across 3 models',{exact:true}).waitFor();
  await dialog.getByText(/All models share one timeout and one budget/).waitFor();
  assert.equal(await dialog.getByText('86 slots',{exact:true}).count(),1);
  assert.equal(await dialog.getByText('85 slots',{exact:true}).count(),2);
  for (const invalid of ['7','257','8.5']) {
    await team.fill(invalid);
    await save.click();
    assert.equal(await team.getAttribute('aria-invalid'),'true');
    assert.deepEqual(calls,[]);
  }
  await team.fill('256');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({models,team:256})]);
  assert.equal(await page.getByText('3 on a one-pass PR',{exact:true}).count(),2);
  assert.equal(await page.getByText('2 on a one-pass PR',{exact:true}).count(),1);
  await edit();
  assert.equal(await team.inputValue(),'256');
  assert.equal(await team.getAttribute('max'),'256');
  await provider.selectOption('astra');
  await dialog.getByText(/Saving with Astra replaces the 256 limit with 8/).waitFor();
  assert.equal(await team.count(),0);
  assert.equal(calls.length,1);
  await provider.selectOption('heimdallm');
  assert.equal(await team.inputValue(),'256');
  assert.equal(await team.evaluate(input=>input.validity.valid),true);
  assert.deepEqual(await ids.evaluateAll(fields=>fields.map(field=>field.value)),models);
  await provider.selectOption('astra');
  await panel.check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({models,team:256}),saved({team:8,panel:true})]);
});

test('a disconnected provider permits pausing with saved models but cannot accept a new model', async t => {
  const models = ['heimdallm/synthetic/one'];
  const {page,dialog,edit,calls} = await setup(t,{models,allowCommands:true,dailyLimit:6},{heimdallm:false});
  await edit();
  await dialog.getByLabel(/Enable project/).uncheck();
  await dialog.getByLabel('Heimdallm model ID').fill('heimdallm/synthetic/new');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/Review providers in Settings/}).waitFor();
  assert.deepEqual(calls,[]);
  await dialog.getByLabel('Heimdallm model ID').fill(models[0]);
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({enabled:false,models,allowCommands:true,dailyLimit:6})]);
});

test('a background policy change keeps the original edit revision and requires refresh on conflict', async t => {
  const state = fixture();
  const before = 'a'.repeat(64), after = 'b'.repeat(64);
  state.projects[0].policyRevision = before;
  const {page,calls} = await session(t,{state,respond:call=>{
    if (call.data.policyRevision !== after) return {status:409,json:{
      error:'Project settings changed. Refresh and check the latest settings before saving.'
    }};
  }});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog',{name:'Review settings'});
  await commands(dialog).check();
  Object.assign(state.projects[0],{enabled:false,policyRevision:after});
  await poll(page);
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').filter({hasText:/settings changed.*refresh.*before saving/i}).waitFor();
  assert.equal(await commands(dialog).isChecked(),true);
  assert.deepEqual(calls,[saved({allowCommands:true,policyRevision:before})]);
  await discardPolicy(page);
  await role(page,'Edit settings').click();
  assert.equal(await dialog.getByLabel(/Enable project/).isChecked(),false);
  await submit(page,'Save settings');
  assert.deepEqual(calls.at(-1),saved({enabled:false,policyRevision:after}));
});

test('daily usage separates started, pending and blocked jobs, and hides incomplete windows', async t => {
  const {page,calls,state} = await setup(t,{allowCommands:true,automaticUsage:usage()});
  const quota = page.getByRole('region',{name:'Daily review starts'});
  await quota.getByText('1 of 4').waitFor();
  await quota.getByText('1 pending').waitFor();
  await quota.getByText(/2027-01-02 at 00:00 UTC.*Pending/).waitFor();
  assert.equal(await quota.locator('.badge').count(),0);
  for (const [counts,label,widths] of [
    [{used:2,pending:2,blocked:true},'Fully reserved',['2','2']],
    [{used:1,pending:0,blocked:true},'Starts blocked',['1','0']],
    [{used:6,pending:2,blocked:true},'Limit reached',['4','0']]
  ]) {
    state.projects[0].automaticUsage = usage(counts);
    await poll(page);
    await quota.getByText(label,{exact:true}).waitFor();
    await quota.getByText(counts.used + ' of 4').waitFor();
    await quota.getByText(counts.pending + ' pending',{exact:true}).waitFor();
    assert.deepEqual(await quota.locator('rect').evaluateAll(nodes=>nodes.map(n=>n.getAttribute('width'))),widths);
  }
  for (const invalid of [null,{},usage({used:-1}),usage({used:101}),usage({pending:1.5}),usage({limit:101}),usage({blocked:'yes'}),
    usage({resetAt:'0001-01-01T00:00:00Z'}),
    usage({resetAt:undefined}),usage({resetAt:'2027-01-02T15:25:00Z'}),usage({resetAt:'2027-02-31T00:00:00Z'})]) {
    state.projects[0].automaticUsage = invalid;
    await poll(page);
    assert.equal(await quota.count(),0);
  }
  Object.assign(state.projects[0],{allowCommands:false,automaticUsage:usage()});
  await poll(page);
  assert.equal(await quota.count(),0);
  state.projects[0].automatic = true;
  await poll(page);
  await quota.waitFor();
  assert.deepEqual(calls,[]);
});

test('daily map status reports check history independently of model availability and review mode', async t => {
  const {page,calls,state} = await setup(t,{mapRefresh:true,mapCheck:daily()},{engine:false});
  const map = page.getByRole('region',{name:'Daily code map'});
  await map.getByText('Current',{exact:true}).waitFor();
  for (const [reason,label] of [['refreshed','Refreshed'],['busy','Busy'],['queued','Queued'],['unavailable','Unavailable'],
    ['incomplete','Incomplete'],['storage','Save failed'],['unrecognized','Unknown'],['','Waiting']]) {
    state.projects[0].mapCheck = daily({reason});
    await poll(page);
    await map.getByText(label,{exact:true}).waitFor();
  }
  state.projects[0].mapCheck = daily({reason:'canceled',lastCheck:'2027-01-01T12:02:00Z',nextDue:'2027-01-02T12:02:00Z'});
  await poll(page);
  await map.getByText('Canceled',{exact:true}).waitFor();
  await map.getByText(/24 hours after cancellation/).waitFor();
  await map.getByText('Check history').click();
  assert.notEqual(await map.locator('dd').first().textContent(),await map.locator('dd').nth(1).textContent());
  await map.getByText('Check history').click();
  state.projects[0].mapCheck = daily({reason:'incomplete',failures:3});
  await poll(page);
  await map.getByText('Check history').click();
  const dates = await page.evaluate(data=>[data.lastCheck,data.lastSuccess,data.nextDue].map(iso=>
    new Date(iso).toLocaleString(undefined,{dateStyle:'medium',timeStyle:'short'})),daily());
  assert.deepEqual(await map.locator('dd').allTextContents(),[dates[0],dates[1],'3']);
  await map.getByText('Next check · ' + dates[2]).waitFor();
  await map.getByText(/never extend memory expiration dates/).waitFor();
  state.projects[0].enabled = false;
  await poll(page);
  await map.getByText('Paused',{exact:true}).waitFor();
  await map.getByText('Next check · —').waitFor();
  Object.assign(state.projects[0],{enabled:true,allowCommands:true,automaticUsage:usage()});
  await poll(page);
  await page.getByText('Delivery off',{exact:true}).waitFor();
  await navigate(page,'projects');
  const row = page.getByRole('row').filter({hasText:'Lyra/merchant'});
  await row.getByText('Daily · Incomplete').waitFor();
  await row.getByText('Commands · Delivery off').waitFor();
  state.system.webhook = true;
  await poll(page);
  await row.getByText('Commands allowed').waitFor();
  await row.getByText('1/4 starts · 1 pending').waitFor();
  assert.deepEqual(calls,[]);
});

test('an exhausted daily cap pauses checks and explains the fresh baseline after reset', async t => {
  const {page,calls,state,watch} = await setup(t,{automatic:true,polling:true,watchStatus:status(),
    automaticUsage:usage({used:2,pending:2,blocked:true})});
  await watch.getByText('Fully reserved').waitFor();
  await watch.getByText(/Pending reviews reserve all remaining starts/).waitFor();
  assert.notEqual(await watch.locator('dd').nth(2).textContent(),'Paused');
  state.projects[0].automaticUsage = usage({used:4,pending:0,blocked:true});
  await poll(page);
  await watch.getByText('Limit reached').waitFor();
  await watch.getByText(/Checks pause.*baseline skips.*manually/).waitFor();
  assert.equal(await watch.locator('dd').nth(2).textContent(),'Paused');
  state.projects[0].automaticUsage = usage({used:0,pending:0,blocked:true});
  await poll(page);
  await watch.getByText('Starts blocked').waitFor();
  await watch.getByText(/Check service status/).waitFor();
  state.projects[0].automaticUsage = usage({used:0,pending:0});
  state.projects[0].watchStatus = status({reason:'',baseline:false});
  await poll(page);
  await watch.getByText('Baseline pending').waitFor();
  assert.deepEqual(calls,[]);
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
  await dialog.getByText('Saved check status').click();
  await dialog.getByText('Consecutive failures',{exact:true}).waitFor();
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
    allowCommands:true,automaticUsage:usage({used:2,pending:2,blocked:true}),mapRefresh:true,mapCheck:daily(),
    watchStatus:status({reason:'limited',seen:1005,failures:11}),repo:'o'.repeat(39)+'/'+'r'.repeat(100),
    githubReports:true,gate:'all'},{githubReports:true,githubThreads:true});
  await page.evaluate(axe.source);
  async function audit(view) {
    for (const [width,height] of [[320,640],[390,805],[740,360],[820,740],[1360,920]]) {
      await page.setViewportSize({width,height});
      assert.deepEqual(await auditLayout(page),[],view+' '+width);
    }
  }
  await watch.getByText('How automatic checks work').click();
  await page.getByText('Check history').click();
  await audit('detail');
  await edit();
  await audit('settings');
  await role(dialog,'Models').click();
  assert.equal(await dialog.getByLabel('Review provider').evaluate(el=>el===document.activeElement),true);
  await role(dialog,'GitHub').click();
  assert.equal(await dialog.getByLabel('GitHub merge check').evaluate(el=>el===document.activeElement),true);
  await page.setViewportSize({width:320,height:640});
  await checkReportLayout(dialog);
  const reports=postSummary(dialog);
  await reports.focus();
  await page.keyboard.press('Space');
  assert.equal(await reports.isChecked(),false);
  assert.equal(await mergeCheck(dialog).inputValue(),'all');
  assert.equal(await option(dialog,automatic).isChecked(),true);
  await role(dialog,'Save settings').focus();
  const warning = dialog.locator('#review-activation');
  assert.equal(await warning.evaluate(el=>{
    const rect = el.getBoundingClientRect();
    return rect.top > 0 && rect.bottom < window.innerHeight &&
      el.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
  }),true);
  await discardPolicy(page);
  await navigate(page,'projects');
  await audit('list');
  assert.deepEqual(calls,[]);
});

test('project summaries open the matching section and keep the chosen example across refreshes', async t=>{
  const {page,state,dialog,calls}=await setup(t,{automatic:true,polling:true},{githubReports:true,githubThreads:true});
  const preview=page.locator('.saved-preview');
  const example=preview.getByLabel('Example with saved settings');
  await example.selectOption('restricted');
  await preview.getByText('No automatic PR comments').waitFor();
  state.projects[0].githubReports=true;
  await poll(page);
  await preview.getByText(/eligible inline discussions/).waitFor();
  assert.equal(await example.inputValue(),'restricted');
  for (const [label,selector] of [
    ['Edit triggers','input[name=enabled]'],['Edit models','select[name=provider]'],
    ['Edit GitHub settings','select[name=gate]'],['Edit rules','.rule-header button']
  ]) {
    await role(page,label).click();
    await dialog.waitFor();
    assert.equal(await dialog.locator(selector).evaluate(el=>document.activeElement===el),true);
    assert.equal(await dialog.getByLabel('Example pull request').inputValue(),'restricted');
    await dialog.getByLabel('Example pull request').selectOption('ready');
    await submit(page,'Cancel');
    assert.equal(await example.inputValue(),'restricted');
  }
  assert.deepEqual(calls,[]);
});

test('the Rules shortcut at the rule limit focuses the first editable name',async t=>{
  const rules=Array.from({length:16},(_,i)=>({name:'Module '+i,when:'modules/'+i+'/**',require:''}));
  const {page,dialog,calls}=await setup(t,{rules});
  await role(page,'Edit rules').click();
  assert.equal(await role(dialog,'Add rule').isDisabled(),true);
  assert.equal(await dialog.getByLabel('Rule name').first().evaluate(el=>el===document.activeElement),true);
  await role(dialog,'Remove').first().click();
  await role(dialog,'Triggers').click();
  await role(dialog,'Rules').click();
  assert.equal(await role(dialog,'Add rule').evaluate(el=>el===document.activeElement),true);
  await discardPolicy(page);
  assert.deepEqual(calls,[]);
});

test('edited sections track unsaved inputs and protect against accidental dismissal', async t=>{
  const {page,dialog,edit,calls}=await setup(t,{}, {rulePreview:true});
  await edit();
  const edits=dialog.locator('.policy-sections [data-edited]');
  const prompt=page.getByRole('dialog',{name:'Discard changes?'});
  await dialog.getByLabel('Example pull request').selectOption('draft');
  await dialog.getByLabel('Rule template').selectOption('docs');
  assert.equal(await edits.count(),0);
  await role(dialog,'Add rule').click();
  await mergeCheck(dialog).selectOption('all');
  assert.deepEqual(await edits.allTextContents(),['GitHub','Rules']);
  await dialog.getByText('Unsaved',{exact:true}).waitFor();
  await page.keyboard.press('Escape');
  await prompt.getByText('GitHub, Rules',{exact:true}).waitFor();
  assert.equal(await role(prompt,'Keep editing').evaluate(el=>document.activeElement===el),true);
  await page.keyboard.press('Escape');
  await prompt.waitFor({state:'hidden'});
  assert.equal(await dialog.getByLabel('Rule name').inputValue(),'Document API changes');
  await role(dialog,'Close dialog').click();
  await role(prompt,'Keep editing').click();
  await role(dialog,'Remove').click();
  await mergeCheck(dialog).selectOption('off');
  assert.equal(await edits.count(),0);
  await submit(page,'Cancel');
  await edit();
  await page.setViewportSize({width:320,height:640});
  await dialog.getByLabel('Timeout (minutes)').fill('16');
  assert.deepEqual(await edits.allTextContents(),['Models']);
  await discardPolicy(page);
  await edit();
  assert.equal(await dialog.getByLabel('Timeout (minutes)').inputValue(),'90');
  assert.deepEqual(calls,[]);
});

test('policy preview explains triggers, approval and publication separately without a request', async t=>{
  const {page,dialog,edit,calls}=await setup(t,{}, {webhook:true,githubReports:true,githubThreads:true});
  await edit();
  const preview=dialog.locator('.policy-preview');
  const scenario=preview.getByLabel('Example pull request');
  await preview.getByText('Approval needed').waitFor();
  await preview.getByText('GitHub comments').waitFor();
  await option(dialog,automatic).check();
  await preview.getByText('Automatic review eligible').waitFor();
  await dailyLimit(dialog).fill('2');
  await preview.getByText(/2 starts per UTC day/).waitFor();
  await scenario.selectOption('existing');
  await preview.getByText(/first scan records existing PRs/).waitFor();
  await scenario.selectOption('draft');
  await preview.getByText(/Drafts skip automatic/).waitFor();
  await scenario.selectOption('command');
  await preview.getByText(/Signed commands are off/).waitFor();
  await commands(dialog).check();
  await preview.getByText('Command eligible').waitFor();
  await scenario.selectOption('restricted');
  await preview.getByText(/excludes project memory/).waitFor();
  await preview.getByText('No automatic PR comments').waitFor();
  await postSummary(dialog).check();
  await preview.getByText(/eligible inline discussions/).waitFor();
  await mergeCheck(dialog).selectOption('high');
  await preview.getByText(/Confirmed high and critical findings.*Unconfirmed concerns are advisory/).waitFor();
  await dialog.getByRole('checkbox',{name:/Also block on unconfirmed concerns/}).check();
  await preview.getByText(/Unconfirmed concerns at that threshold also block/).waitFor();
  await dialog.getByLabel(/Enable project/).uncheck();
  await preview.getByText('Project paused').waitFor();
  await discardPolicy(page);
  assert.deepEqual(calls,[]);
});

test('depth, budget and provider feedback track unsaved choices without changing the stored budget',async t=>{
  const {page,dialog,edit,calls}=await setup(t,{budget:4.5},{heimdallm:true});
  await edit();
  const money=dialog.getByLabel('Heimdallm budget (USD)');
  const provider=dialog.getByLabel('Review provider');
  const preview=dialog.locator('.policy-preview');
  assert.equal(await money.isVisible(),false);
  await dialog.getByLabel('Review depth').selectOption('deep');
  await dialog.getByText(/three confirmations/).waitFor();
  await preview.getByText(/Deep · 8 workers/).waitFor();
  await provider.selectOption('heimdallm');
  await money.fill('8.75');
  await dialog.getByLabel('Heimdallm model ID').fill('Not a model');
  await preview.getByText('Check the models').waitFor();
  await dialog.getByLabel('Heimdallm model ID').fill('heimdallm/example/demo');
  await preview.getByText(/\$8.75 budget/).waitFor();
  await money.fill('');
  await preview.getByText('Check the settings').waitFor();
  await provider.selectOption('astra');
  await preview.getByText(/Uses your ChatGPT plan/).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({depth:'deep',budget:4.5})]);
});

test('the public project preview is restricted, responsive and capability-aware',async t=>{
  const {page,dialog,edit,calls,state}=await setup(t,{private:false},{githubReports:true});
  await page.setViewportSize({width:320,height:640});
  await edit();
  const preview=dialog.locator('.policy-preview');
  await role(dialog,'Preview').click();
  await preview.getByText('Public pull request').waitFor();
  await preview.getByText('Approval needed').waitFor();
  await preview.getByText('No automatic PR comments').waitFor();
  await postSummary(dialog).check();
  await preview.getByText('Approval allows a summary on GitHub.').waitFor();
  await page.evaluate(axe.source);
  for (const [width,height] of [[320,640],[390,812],[1000,712],[1440,940]]) {
    await page.setViewportSize({width,height});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await discardPolicy(page);
  state.system.runtime='docker';
  await poll(page);
  await edit();
  await preview.getByText('File-only worker needed').waitFor();
  assert.deepEqual(calls,[]);
});

test('unavailable delivery and reserved starts are visible in a scheduling example',async t=>{
  const {dialog,edit,calls}=await setup(t,{automatic:true,polling:true,automaticUsage:usage({used:3,blocked:true})});
  await edit();
  const preview=dialog.locator('.policy-preview');
  await preview.getByText('No free starts at last check').waitFor();
  await option(dialog,signed).check();
  await preview.getByText('Delivery inactive').waitFor();
  await option(dialog,manual).check();
  await preview.getByText('Approval needed').waitFor();
  assert.deepEqual(calls,[]);
});

test('rule templates use editable pairs and a late test response cannot describe new paths',async t=>{
  const state=fixture();
  state.system.rulePreview=true;
  let release;
  const response=new Promise(resolve=>{release=resolve;});
  const {page,calls}=await session(t,{state,respond:call=>call.target==='/api/rules/preview'?response:undefined});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog=page.getByRole('dialog',{name:'Review settings'});
  await role(dialog,'Rules').click();
  await dialog.getByLabel('Rule template').selectOption('tests');
  await role(dialog,'Add rule').click();
  assert.equal(await dialog.getByLabel('When this changes').inputValue(),'src/**');
  assert.equal(await dialog.getByLabel('Require a separate change').inputValue(),'tests/**');
  await dialog.getByText('Test these rules on sample paths').click();
  const changed=dialog.getByLabel('Added or modified paths');
  await role(dialog,'Test paths').click();
  await dialog.getByText('Enter 1–64 sample paths.').waitFor();
  assert.deepEqual(calls,[]);
  await changed.fill('src/cart.ts');
  const result=page.waitForResponse(r=>r.url().endsWith('/rules/preview'));
  await role(dialog,'Test paths').click();
  await changed.fill('other.ts');
  release({json:{results:['missing']}});
  await (await result).finished();
  assert.equal(await dialog.getByText('Companion missing').count(),0);
  await page.evaluate(axe.source);
  await page.setViewportSize({width:320,height:670});
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Save settings');
  const rules=[{name:'Include tests for source changes',when:'src/**',require:'tests/**'}];
  assert.deepEqual(calls,[{method:'POST',target:'/api/rules/preview',data:{rules,changed:['src/cart.ts'],removed:[]}},saved({rules})]);
});
});
