// Synthetic console snapshots only. The browser harness intercepts every
// request. Saving a mode here cannot check GitHub or schedule a review.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,project,fixture,revision,session,navigate,submit,auditLayout} = require('./browser.cjs');

const automatic = 'Check GitHub automatically';
const signed = 'Signed webhooks';
const manual = 'Manual';
const option = (dialog,name) => dialog.getByRole('radio',{name,exact:true});
const status = (changes={}) => ({
  baseline:true,reason:'current',inFlight:false,seen:81,limit:1024,failures:0,
  lastCheck:'2026-01-10T14:05:00Z',lastSuccess:'2026-01-10T14:02:00Z',nextDue:'2026-01-10T14:08:00Z',...changes
});
const usage = (changes={}) => ({
  used:1,pending:1,limit:4,resetAt:'2027-01-02T00:00:00Z',blocked:false,...changes
});
const daily = (changes={}) => ({
  reason:'current',failures:0,lastCheck:'2027-01-01T10:02:00Z',
  lastSuccess:'2027-01-01T10:02:00Z',nextDue:'2027-01-02T10:02:00Z',...changes
});
const dailyLimit = dialog => dialog.getByRole('spinbutton',{name:'Daily start limit'});
const commands = dialog => dialog.getByRole('checkbox',{name:/Allow @.* review commands/});
const mapCheck = dialog => dialog.getByRole('checkbox',{name:/Check the code map daily/});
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

test('adding a project takes the operator to its manual settings without starting reviews', async t => {
  const state = fixture();
  const added = project('Other/alpha','p3');
  const {page,calls} = await session(t,{state,respond:call=>{
    if (call.target === '/api/discover') return {json:{projects:[added]}};
    if (call.target === '/api/projects') state.projects.push(added);
  }});
  await navigate(page,'projects');
  await page.getByLabel('Organization').selectOption('Lyra');
  await role(page,'Add project').click();
  const add = page.getByRole('dialog',{name:'Add project'});
  await add.getByText(/Manual mode.*Edit settings/).waitFor();
  await add.getByLabel(/GitHub repositories/).selectOption({index:0});
  await submit(page,'Add project');
  await page.getByRole('heading',{name:'Other/alpha',exact:true}).waitFor();
  assert.equal(new URL(page.url()).hash,'#/projects/p3');
  assert.equal(await page.getByLabel('Organization').inputValue(),'Other');
  await role(page,'Edit settings').click();
  assert.equal(await option(page,manual).isChecked(),true);
  assert.equal(await commands(page).isChecked(),false);
  assert.equal(await mapCheck(page).isChecked(),false);
  assert.deepEqual(calls.map(call=>call.target),['/api/discover','/api/projects']);
});

test('registration explains private App scope and multi-organization setup before leaving Argus',async t=>{
  const state=fixture();
  state.projects=[];
  state.system.github=false;
  const {page,calls}=await session(t,{state});
  await navigate(page,'projects');
  await role(page,'Register App').click();
  const registration=page.getByRole('dialog',{name:'Register a GitHub App'});
  await registration.getByText(/Only the owning organization can install/).waitFor();
  await registration.getByText(/one App ID.*multiple organizations.*selected repositories.*Add project/).waitFor();
  await submit(page,'Close');
  await role(page,'Connect GitHub').click();
  await page.getByRole('dialog',{name:'Connect GitHub App'}).getByText(/one App ID.*multiple organizations/).waitFor();
  assert.deepEqual(calls,[]);
});

const discovery={method:'POST',target:'/api/discover',data:{}};
const refreshTarget='/api/projects/p1/refresh';
const refreshLabel='Refresh from GitHub';
const refreshDialog=page=>page.getByRole('dialog',{name:refreshLabel,exact:true});

test('a paused project can preview a new branch and refresh without sending project settings',async t=>{
  const state=fixture();
  const savedProject=state.projects[0];
  Object.assign(savedProject,{enabled:false,policyRevision:'first',team:11,gate:'high'});
  const branch='release/next';
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...project(savedProject.repo,'p1'),branch}]}};
    if (call.target===refreshTarget) Object.assign(savedProject,{branch,policyRevision:'second'});
  }});
  await navigate(page,'projects/p1');
  assert.deepEqual(calls,[]);
  await role(page,refreshLabel).click();
  const dialog=refreshDialog(page);
  await dialog.getByText('main',{exact:true}).waitFor();
  await dialog.getByText(branch,{exact:true}).waitFor();
  await dialog.getByText(/clears the saved code map/).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),0);
  assert.deepEqual(calls,[discovery]);
  await submit(page,'Apply changes');
  assert.deepEqual(calls,[discovery,{method:'POST',target:refreshTarget,data:{branch,private:true,policyRevision:'first'}}]);
  await page.locator('#main').getByText(branch,{exact:true}).waitFor();
  await role(page,'Edit settings').click();
  assert.equal(await page.getByLabel(/Enable project/).isChecked(),false);
  assert.equal(await page.getByLabel('GitHub merge check').inputValue(),'high');
});

test('each visibility transition requires fresh confirmation and describes the settings reset',async t=>{
  const state=fixture();
  const p=state.projects[0];
  Object.assign(state.system,{runtime:'file-only',githubReports:true});
  Object.assign(p,{policyRevision:'first',automatic:true,allowCommands:true,mapRefresh:true,githubReports:true});
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...p,private:!p.private}]}};
    if (call.target===refreshTarget) Object.assign(p,{private:call.data.private,policyRevision:'second',
      automatic:false,allowCommands:false,mapRefresh:false,githubReports:false});
  }});
  await navigate(page,'projects/p1');
  await page.evaluate(axe.source);
  const dialog=refreshDialog(page);
  const apply=role(dialog,'Apply changes');
  const confirm=dialog.getByRole('checkbox',{name:/confirm the visibility change from Private to Public/});
  await role(page,refreshLabel).click();
  await dialog.getByText(/Restricted GitHub reports.*Automatic reviews.*signed review commands.*daily map checks/).waitFor();
  assert.equal(await apply.isDisabled(),true);
  await confirm.check();
  assert.equal(await apply.isEnabled(),true);
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Cancel');
  assert.deepEqual(calls,[discovery]);
  await role(page,refreshLabel).click();
  assert.equal(await confirm.isChecked(),false);
  assert.equal(await apply.isDisabled(),true);
  await confirm.check();
  await submit(page,'Apply changes');
  assert.deepEqual(calls,[discovery,discovery,{method:'POST',target:refreshTarget,
    data:{branch:'main',private:false,policyRevision:'first'}}]);
  await page.getByText('Local findings',{exact:true}).waitFor();
  await role(page,refreshLabel).click();
  await dialog.getByRole('checkbox',{name:/confirm the visibility change from Public to Private/}).waitFor();
  assert.equal(await apply.isDisabled(),true);
  await submit(page,'Cancel');
  assert.equal(calls.filter(call=>call.target===refreshTarget).length,1);
});

test('missing installation, replaced identity, unavailable inventory and unchanged metadata never submit an update',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  let response;
  const {page,calls}=await session(t,{state,respond:call=>call.target===discovery.target ? response : undefined});
  await navigate(page,'projects/p1');
  const dialog=refreshDialog(page);
  for (const projects of [[],[{...p,installation:43}],[{...p,repositoryId:999}],[{...p,repo:'Other/renamed'}],
    [{...p,private:undefined}],[p,p]]) {
    response={json:{projects}};
    await role(page,refreshLabel).click();
    await dialog.getByRole('alert').filter({hasText:/saved installation.*Check GitHub App access/}).waitFor();
    assert.equal(await role(dialog,'Apply changes').count(),0);
    assert.doesNotMatch(await dialog.innerText(),/Other\/renamed/);
    await submit(page,'Close');
  }
  response={status:502,json:{error:'unavailable'}};
  await role(page,refreshLabel).click();
  await dialog.getByRole('alert').filter({hasText:/Could not read the GitHub App installations/}).waitFor();
  await submit(page,'Close');
  response={json:{projects:[p]}};
  await role(page,refreshLabel).click();
  await dialog.getByText(/No changes needed/).waitFor();
  assert.equal(await role(dialog,'Apply changes').count(),0);
  assert.deepEqual(calls,Array(8).fill(discovery));
});

test('a repository or settings change after preview retires the metadata update',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  let response;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...p,branch:'next'}]}};
    if (call.target===refreshTarget) return response;
  }});
  await navigate(page,'projects/p1');
  const dialog=refreshDialog(page);
  for (const [status,message] of [[409,/settings changed/],[403,/saved installation/]]) {
    response={status,json:{error:'unavailable'}};
    await role(page,refreshLabel).click();
    await role(dialog,'Apply changes').click();
    await dialog.getByRole('alert').filter({hasText:message}).waitFor();
    assert.equal(await role(dialog,'Apply changes').count(),0);
    await submit(page,'Close');
  }
  await role(page,refreshLabel).click();
  await role(dialog,'Apply changes').waitFor();
  state.system.github=false;
  await poll(page);
  await role(dialog,'Apply changes').click();
  await dialog.getByRole('alert').filter({hasText:/settings changed/}).waitFor();
  await submit(page,'Close');
  await role(page,refreshLabel).waitFor({state:'hidden'});
  assert.deepEqual(calls.map(call=>call.target),[discovery.target,refreshTarget,discovery.target,refreshTarget,discovery.target]);
});

test('metadata refresh waits for project jobs and ignores discovery completed after Cancel',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  state.runs=[{id:'queued-map',projectId:p.id,repo:p.repo,number:0,status:'queued',
    createdAt:new Date().toISOString(),depth:'index',team:0,findings:[]}];
  let finish;
  const inventory=new Promise(resolve=>{finish=resolve;});
  const {page,calls}=await session(t,{state,respond:call=>call.target===discovery.target ? inventory : undefined});
  await navigate(page,'projects/p1');
  assert.equal(await role(page,refreshLabel).isDisabled(),true);
  assert.deepEqual(calls,[]);
  state.runs=[];
  await poll(page);
  const response=page.waitForResponse(res=>res.url().endsWith(discovery.target));
  await role(page,refreshLabel).click();
  await refreshDialog(page).getByRole('status').filter({hasText:/Checking GitHub App access/}).waitFor();
  await submit(page,'Cancel');
  finish({json:{projects:[{...p,private:false}]}});
  await (await response).finished();
  await poll(page);
  assert.equal(await refreshDialog(page).count(),0);
  assert.deepEqual(calls,[discovery]);
});

test('restricted GitHub reports require a supported, per-project opt-in independent of automatic reviews', async t => {
  const {page,dialog,edit,calls,state} = await setup(t,{private:false});
  const reports = dialog.getByRole('checkbox',{name:'Publish restricted review reports on GitHub',exact:true});
  await edit();
  assert.equal(await reports.count(),0);
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved()]);
  state.system.githubReports = true;
  await poll(page);
  await edit();
  assert.equal(await reports.isChecked(),false);
  await dialog.getByText(/manual approval.*screened finding titles and file links.*partial coverage.*public PRs/).waitFor();
  await reports.check();
  assert.equal(await option(dialog,manual).isChecked(),true);
  assert.equal(await commands(dialog).isChecked(),false);
  assert.equal(await dailyLimit(dialog).count(),0);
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
  await dialog.getByText(/one PR summary.*one GitHub review.*screened finding.*discussion on the diff.*without reopening/).waitFor();
  const reports=dialog.getByRole('checkbox',{name:'Publish restricted review reports on GitHub',exact:true});
  assert.equal(await reports.isChecked(),false);
  await reports.check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({githubReports:true})]);
  await page.getByText('Summary and inline discussions',{exact:true}).waitFor();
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
  await dialog.getByText(/intentional examples.*manually approved restricted reviews.*project rules and supply-chain checks/).waitFor();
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
  await dialog.getByText(/every change.*project rules and supply-chain checks.*GitHub reports omit/).waitFor();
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
  await submit(page,'Cancel');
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

test('large Heimdallm teams share a total and switching to Astra never silently resizes it', async t => {
  const models=['heimdallm/synthetic/a','heimdallm/synthetic/b','heimdallm/synthetic/c'];
  const {page,dialog,edit,calls}=await setup(t,{},{heimdallm:true});
  const team=dialog.getByRole('spinbutton',{name:'Workers per review',exact:true});
  const provider=dialog.getByLabel('Review provider');
  const panel=dialog.getByRole('checkbox',{name:/Independent reviewer sessions/});
  const save=role(dialog,'Save settings');
  await edit();
  assert.equal(await team.getAttribute('max'),'32');
  await panel.check();
  await team.fill('33');
  await save.click();
  assert.deepEqual(calls,[]);
  assert.equal(await team.getAttribute('aria-invalid'),'true');
  await provider.selectOption('heimdallm');
  assert.equal(await panel.isDisabled(),true);
  assert.equal(await team.inputValue(),'33');
  assert.equal(await team.getAttribute('max'),'256');
  assert.equal(await team.getAttribute('min'),'8');
  const ids=dialog.getByLabel('Heimdallm model ID');
  await ids.first().fill(models[0]);
  await team.fill('256');
  await dialog.getByText('256 workers',{exact:true}).waitFor();
  for (const model of models.slice(1)) {
    await role(dialog,'Add model').click();
    await ids.last().fill(model);
  }
  await dialog.getByText('256 workers across 3 models',{exact:true}).waitFor();
  await dialog.getByText(/All models share one timeout and one budget/).waitFor();
  assert.equal(await dialog.getByText('86 workers',{exact:true}).count(),1);
  assert.equal(await dialog.getByText('85 workers',{exact:true}).count(),2);
  for (const invalid of ['7','257','8.5']) {
    await team.fill(invalid);
    await save.click();
    assert.equal(await team.getAttribute('aria-invalid'),'true');
    assert.deepEqual(calls,[]);
  }
  await team.fill('256');
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({models,team:256})]);
  await edit();
  assert.equal(await team.inputValue(),'256');
  assert.equal(await team.getAttribute('max'),'256');
  await provider.selectOption('astra');
  await dialog.getByText(/Astra supports 8–32 workers/).waitFor();
  assert.equal(await team.getAttribute('max'),'32');
  assert.equal(await team.inputValue(),'256');
  await save.click();
  assert.equal(calls.length,1);
  await provider.selectOption('heimdallm');
  assert.equal(await team.inputValue(),'256');
  assert.equal(await team.evaluate(input=>input.validity.valid),true);
  assert.deepEqual(await ids.evaluateAll(fields=>fields.map(field=>field.value)),models);
  await provider.selectOption('astra');
  await team.fill('32');
  await panel.check();
  await submit(page,'Save settings');
  assert.deepEqual(calls,[saved({models,team:256}),saved({team:32,panel:true})]);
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
  await submit(page,'Cancel');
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
    watchStatus:status({reason:'limited',seen:1005,failures:11}),repo:'o'.repeat(39)+'/'+'r'.repeat(100)});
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
