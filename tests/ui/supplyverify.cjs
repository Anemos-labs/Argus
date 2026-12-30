// Intercepted previews only. All identities, changes and responses are synthetic.
const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {fixture,revision,role,link,heading,session,navigate,last,auditLayout} = require('./browser.cjs');

const categories = [
  ['Dependency manifests and locks','requirements.txt',['publishers','versions_integrity']],
  ['Package registry configuration','.npmrc',['registries']],
  ['Build and release automation','Makefile',['build_sources']],
  ['Vendored code and submodules','vendor/example',['imported_code']],
  ['Invalid changed path','',['path_list']]
];
const earlierChecks = ['full_diff',...categories.flatMap(([, ,ids]) => ids)];
const rows = categories.map(([name,path]) => ({name,path,reason:'Human review required. Verify these files.'}));
const approve = dialog => dialog.getByLabel(/I approve reviewing PR/);
const start = dialog => role(dialog,'Start review');

function supply(list=rows) {
  const state = fixture();
  const preview = revision(83);
  const previous = {id:'prior',number:83,projectId:'p1',repo:state.projects[0].repo,status:'completed',
    createdAt:'2026-01-01T01:00:00Z',finishedAt:'2026-01-01T01:10:00Z',depth:'standard',team:8,
    head:preview.head,base:preview.base,baseRef:preview.baseRef,restricted:false,findings:[],supplyChain:list};
  state.runs=[previous];
  return {state,preview,previous};
}

async function openPreview(page) {
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('83');
  await role(page,'Preview revision').click();
  const dialog = page.getByRole('dialog',{name:'Confirm review'});
  await dialog.waitFor();
  return dialog;
}

suite('Automatic review for dependency and build files',{concurrency:2},()=>{
test('all categories stay informational with and without a GitHub check',async t=>{
  const {state,previous}=supply();
  state.runs = ['', 'success'].map((gateConclusion,i)=>({...previous,number:83+i,id:'review-'+i,gateConclusion}));
  const {page,calls}=await session(t,{state,width:320});
  const queue=page.getByRole('region',{name:'Review queue'});
  await queue.getByText(/No queue entries/).waitFor();
  assert.equal(await queue.locator('#triage-supply').count(),0);
  await page.evaluate(axe.source);
  for (const i of [0,1]) {
    await navigate(page,'reviews/review-'+i);
    const panel=page.locator('section.panel').filter({has:heading(page,'Dependencies and builds')});
    await panel.getByText(/One example per category/).waitFor();
    const list=panel.getByRole('list',{name:'Dependency and build files'});
    assert.deepEqual(await list.locator('strong').allTextContents(),rows.map(r=>r.name));
    assert.deepEqual(await list.locator('code').allTextContents(),rows.filter(r=>r.path).map(r=>r.path));
    assert.doesNotMatch(await page.locator('main').innerText(),/Human review required|[Ss]upply verification|Confirm the checklist/);
    assert.equal(await panel.locator('input,.amber,.red').count(),0);
    assert.deepEqual(await auditLayout(page),[]);
  }
  assert.deepEqual(calls,[]);
});

test('an old blocked check stays blocked until a new review runs',async t=>{
  const {state,previous}=supply([rows[2]]);
  Object.assign(previous,{gateConclusion:'action_required',supplyInventory:true,
    message:'Independent supply chain verification is required. Findings remain in Argus.'});
  const {page,calls}=await session(t,{state});
  await page.getByText('Earlier check').waitFor();
  await navigate(page,'reviews/prior');
  const result=page.getByRole('region',{name:'Review outcome'});
  await result.getByText('Merge check needs action').waitFor();
  await result.getByText(/Run the review again.*automatically/).waitFor();
  assert.equal(await page.getByText(/Independent supply chain verification/).count(),0);
  await role(page,'Run again').click();
  await role(page,'Preview revision').click();
  const dialog=page.getByRole('dialog',{name:'Confirm review'});
  await approve(dialog).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:revision(83).permit});
});

test('a strict check keeps its own reason when build files changed',async t=>{
  const {state,previous}=supply([rows[2]]);
  Object.assign(previous,{gateConclusion:'action_required',unresolved:1});
  const {page}=await session(t,{state});
  await page.getByText(/1 unconfirmed/).first().waitFor();
  await navigate(page,'reviews/prior');
  await page.getByRole('region',{name:'Review outcome'}).getByText(/Inspect the unconfirmed concerns/).waitFor();
  assert.equal(await page.getByText(/Argus now checks/).count(),0);
});

test('historical decisions are read-only and unrecognized answers are never displayed',async t=>{
  const {state,previous}=supply();
  state.runs=[earlierChecks,undefined,['unknown-answer']].map((supplyChecks,i)=>({...previous,
    number:i+83,id:'legacy-'+i,supplyReviewed:'earlier',supplyChecks}));
  const {page,calls}=await session(t,{state});
  for (const i of [0,1,2]) {
    await navigate(page,'reviews/legacy-'+i);
    await page.getByText('Earlier manual verification').click();
    if (i===0) assert.equal(await page.locator('.supply-record li').count(),7);
    else await page.getByText('Details are unavailable for this record.').waitFor();
    assert.equal(await page.getByText(/unknown-answer/).count(),0);
    assert.equal(await page.locator('.supply-record input').count(),0);
  }
  assert.deepEqual(calls,[]);
});

test('removing references to deleted tests is informational even on an unrestricted review',async t=>{
  const {state,previous}=supply([]);
  Object.assign(previous,{removedTestCount:2,dependencies:{total:0,changes:[],partial:false}});
  state.runs.push({...previous,id:'past',pullState:'merged'},{...previous,id:'none',removedTestCount:0},
    {...previous,id:'invalid',removedTestCount:'2'});
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Dependencies and builds')});
  await panel.getByText(/npm test script changed only to remove references to 2 deleted JavaScript test files.*Check whether other tests cover the same behavior/).waitFor();
  assert.equal(await link(panel,'Compare commits').getAttribute('href'),
    'https://github.com/'+previous.repo+'/compare/'+previous.base+'...'+previous.head);
  assert.doesNotMatch(await panel.innerText(),/verification|publisher|Docker|build automation|parsed|dependency|Run again/i);
  assert.equal(await panel.locator('.amber,.red,input').count(),0);
  await navigate(page,'reviews/past');
  await panel.getByText(/2 deleted JavaScript test files/).waitFor();
  assert.equal(await link(panel,'Compare commits').count(),0);
  assert.equal(await panel.getByText(/Review the lost/).count(),0);
  for (const id of ['none','invalid']) {
    await navigate(page,'reviews/'+id);
    assert.equal(await heading(page,'Dependencies and builds').count(),0);
  }
  assert.deepEqual(calls,[]);
});

test('coverage gaps stay separate from dependency changes and only screened labels and fixed reasons appear',async t=>{
  const {state,previous}=supply([rows[0]]);
  const omissions=[
    {path:'assets/font.woff2',reason:'binary'},
    {path:'config/local.txt',reason:'withheld',detail:'private detail'},
    {path:'docs/'+ 'long'.repeat(25)+'.md',reason:'incomplete'},
    {path:'app/index.js',reason:'unverified'},
    {path:'internal.txt',reason:'private diagnostic'},
    {path:'https://example.invalid/private',reason:'withheld'}
  ];
  Object.assign(previous,{status:'partial',coverage:{paths:9,verified:3,omissions}});
  state.runs.push({...previous,id:'plain',supplyChain:[]});
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  await heading(page,'Dependencies and builds').waitFor();
  const summary=page.getByText('Paths without verified coverage · 4 of 6 shown',{exact:true});
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await summary.waitFor();
  assert.equal(await list.count(),0);
  await summary.click();
  await summary.focus();
  await page.keyboard.press('Tab');
  assert.equal(await list.evaluate(el=>document.activeElement===el),true);
  assert.deepEqual(await list.locator('code').allTextContents(),omissions.slice(0,4).map(row=>row.path));
  assert.deepEqual(await list.locator('span').allTextContents(),['Binary or non-UTF-8 file','Withheld by the privacy filter',
    'Incomplete change evidence','Review did not verify this path']);
  assert.doesNotMatch(await page.content(),/private detail|private diagnostic|example\.invalid\/private/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/plain');
  await summary.waitFor();
  assert.equal(await heading(page,'Dependencies and builds').count(),0);
  assert.deepEqual(calls,[]);
});

test('closed, merged and superseded revisions keep historical categories without a verification prompt',async t=>{
  const {state,previous}=supply([rows[2]]);
  const labels={merged:'PR merged',closed:'PR closed',outdated:'Earlier revision'};
  state.runs=Object.keys(labels).map(pullState=>({...previous,id:pullState,pullState}));
  const {page,calls}=await session(t,{state});
  const panel=page.locator('section.panel').filter({has:heading(page,'Dependencies and builds')});
  for (const [id,label] of Object.entries(labels)) {
    await navigate(page,'reviews/'+id);
    await panel.getByText('Historical · '+label).waitFor();
    assert.equal(await panel.getByText(/Manual verification|Run again|Verify 1 supply/).count(),0);
    assert.equal(await link(panel,'Compare commits').count(),0);
    await panel.getByText('Build and release automation').waitFor();
  }
  assert.deepEqual(calls,[]);
});

test('parsed Python requirements and image metadata never create extra policy categories', async t => {
  const {state,previous}=supply([rows[0],{...rows[2],path:'Dockerfile.release'}]);
  previous.dependencies={total:4,partial:true,changes:[
    {path:'requirements.txt',package:'sample-lib',section:'requirements',before:'1.2.0',after:'1.2.1',count:1},
    {path:'Dockerfile',package:'example/base',section:'FROM',before:'sha256',after:'sha256',
      checksumChanged:true,registryChanged:true,count:1}]};
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  const dialog=page.locator('.revision-changes');
  await dialog.getByText(/npm, Go and Python requirements/).waitFor();
  await dialog.getByText(/File labels may differ/).waitFor();
  await dialog.getByText(/Digest-only images show/).waitFor();
  assert.equal(await dialog.locator('.delta-table').getByText('sha256',{exact:true}).count(),2);
  await dialog.getByText('2 of 4 parsed').waitFor();
  await dialog.getByText('Checksum changed').waitFor();
  await dialog.getByText('Registry changed').waitFor();
  await dialog.getByText(/Partial list/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('action reference changes are distinct from verified checksums in the build summary', async t => {
  const {state,previous}=supply([{...rows[2],path:'.github/workflows/build.yml'}]);
  previous.dependencies={total:1,partial:false,changes:[
    {path:'workflow.yml',package:'example/prepare',section:'uses',before:'commit',after:'commit',
      checksumChanged:true,count:1}]};
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  const dialog=page.locator('.revision-changes');
  await dialog.getByText(/does not verify the publisher/).waitFor();
  await dialog.getByText('Commit reference changed').waitFor();
  assert.equal(await dialog.getByText('Checksum changed').count(),0);
  assert.equal(await dialog.locator('.delta-table').getByText('commit',{exact:true}).count(),2);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('restricted approval explains the GitHub report and submits only the review request', async t => {
  const {state,preview,previous}=supply([rows[0]]);
  Object.assign(state.system,{runtime:'file-only',githubReports:true});
  Object.assign(state.projects[0],{githubReports:true,private:false});
  Object.assign(preview,{restricted:true,private:false,githubReports:true});
  previous.restricted=true;
  const {page,calls}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  const dialog=await openPreview(page);
  await dialog.getByText(/Project memory is excluded/).waitFor();
  await dialog.getByText(/one report.*screened finding titles and file links.*partial coverage.*source code and raw model responses/).waitFor();
  await dialog.getByText(/Anyone can read the GitHub report/).waitFor();
  assert.equal(await dialog.getByText(/Findings stay local/).count(),0);
  assert.equal(await start(dialog).isDisabled(),true);
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  assert.equal(await dialog.locator(':checked').count(),0);
  await approve(dialog).check();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
});

test('approval discloses public inline discussions from the preview', async t => {
  const {state,preview,previous}=supply([rows[0]]);
  Object.assign(state.system,{runtime:'file-only',githubReports:true,githubThreads:true});
  state.projects[0].private=false;
  Object.assign(preview,{restricted:true,private:false,githubReports:true,githubThreads:true});
  previous.restricted=true;
  const {page,calls}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  const dialog=await openPreview(page);
  await dialog.getByText(/one PR summary.*screened finding.*discussion on the diff.*without reopening/).waitFor();
  await dialog.getByText(/Anyone can read the GitHub summary and inline discussions/).waitFor();
  assert.equal(await dialog.locator(':checked').count(),0);
  assert.equal(await start(dialog).isDisabled(),true);
  await approve(dialog).check();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
});

test('a restricted approval uses the current preview policy even when the project snapshot is stale', async t => {
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only',githubReports:true});
  state.projects[0].githubReports=true;
  const {page}=await session(t,{state,respond:call=>call.target.endsWith('/preview') ?
    {json:revision(83,{restricted:true,githubReports:false})} : undefined});
  const dialog=await openPreview(page);
  await dialog.getByText(/Findings stay local/).waitFor();
  assert.equal(await dialog.getByText(/GitHub report|screened finding titles/).count(),0);
  await role(dialog,'Cancel').click();
});

test('ordinary private approvals keep their existing publication and memory policy', async t => {
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only',githubReports:true});
  state.projects[0].githubReports=true;
  const {page}=await session(t,{state});
  const dialog=await openPreview(page);
  await dialog.getByText(/can publish comments on GitHub.*project memories may be included/).waitFor();
  assert.equal(await dialog.getByText(/GitHub report|screened finding titles/).count(),0);
  await role(dialog,'Cancel').click();
});

test('restricted safeguards reflect recorded publication even after settings change', async t => {
  const {state,previous}=supply([]);
  const reports=[
    [{mode:'findings',shown:1,withheld:2},/shared screened finding titles and file links/],
    [{mode:'summary',shown:0,withheld:3},/counts only.*existing GitHub discussions/],
    [{mode:'findings',shown:0,withheld:3},/no finding titles.*existing GitHub discussions/],
    [{mode:'threads',shown:1,withheld:2},/screened titles and file links.*does not verify a fix/],
    [{mode:'threads',shown:0,withheld:3},/summary without new inline discussions/],
    [{mode:'threads',shown:1,withheld:2,threadFailure:true},/could not confirm all inline discussions/],
    [{mode:'findings',shown:1,withheld:2,failed:true},/could not confirm delivery/]
  ];
  state.runs=reports.map(([githubReport],index)=>({...previous,restricted:true,id:'report-'+index,
    githubReport:{...githubReport,url:'https://github.com/'+previous.repo+'/pull/83#issuecomment-9'}}));
  const {page}=await session(t,{state});
  for (const [index,[,expected]] of reports.entries()) {
    await navigate(page,'reviews/report-'+index);
    const mode=page.locator('.revision-mode');
    await mode.getByText(expected).waitFor();
    assert.equal(await mode.getByText(/Findings stay local/).count(),0);
  }
});

test('routine file-only protection does not ask for verification or use a warning badge',async t=>{
  const {state,previous}=supply([]);
  previous.restricted=true;
  const {page}=await session(t,{state});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review scope')});
  await panel.getByText('Manual approval').waitFor();
  await panel.getByText(/Findings stay local/).waitFor();
  assert.equal(await panel.locator('.amber,.red').count(),0);
  assert.equal(await link(panel,'Compare commits').count(),0);
});
});
