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
const allChecks = ['full_diff',...categories.flatMap(([, ,ids]) => ids)];
const dependencyChecks = allChecks.slice(0,3);
const rows = categories.map(([name,path]) => ({name,path,reason:'Example review category'}));
const approve = dialog => dialog.getByLabel(/I approve reviewing PR/);
const group = dialog => dialog.getByRole('group',{name:'Independent verification'});
const checks = dialog => group(dialog).getByRole('checkbox');
const start = dialog => role(dialog,'Start review');

function supply(list=rows) {
  const state = fixture();
  const ids = ['full_diff',...categories.filter(([name]) => list.some(row => row.name === name)).flatMap(([, ,ids]) => ids)];
  const preview = revision(83,{supplyRun:'prior',supplyChecks:ids});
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

async function selectChecks(dialog) {
  for (const box of (await checks(dialog).all()).reverse()) await box.check();
}

// Each case has its own browser context and intercepted responses.
suite('Supply verification',{concurrency:2},()=>{
test('partial confirmation blocks start, reset permits an ordinary review and full confirmation submits only canonical answers', async t => {
  const {state,preview} = supply([...rows].reverse());
  const {page,calls} = await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  let dialog = await openPreview(page);
  assert.deepEqual(await checks(dialog).evaluateAll(nodes => nodes.map(el=>el.value)),allChecks);
  assert.equal(await group(dialog).locator(':checked').count(),0);
  await role(dialog,'View checks').click();
  assert.equal(await checks(dialog).first().evaluate(el=>document.activeElement===el),true);
  assert.equal(await group(dialog).locator(':checked').count(),0);
  await approve(dialog).check();
  assert.equal(await start(dialog).isEnabled(),true);
  await checks(dialog).last().check();
  assert.equal(await start(dialog).isDisabled(),true);
  await dialog.getByText(/Complete all checks or reset/).waitFor();
  await start(dialog).evaluate(el=>{el.disabled=false;el.click();});
  assert.deepEqual(calls.map(c=>c.target),['/api/projects/p1/pulls','/api/projects/p1/preview']);
  await role(dialog,'Reset checks').click();
  assert.equal(await group(dialog).locator(':checked').count(),0);
  assert.equal(await approve(dialog).isChecked(),true);
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
  dialog = await openPreview(page);
  await selectChecks(dialog);
  assert.equal(await start(dialog).isDisabled(),true);
  await approve(dialog).check();
  await checks(dialog).nth(2).uncheck();
  assert.equal(await start(dialog).isDisabled(),true);
  await checks(dialog).nth(2).check();
  await dialog.getByText('7 of 7 checks confirmed').waitFor();
  await page.evaluate(axe.source);
  for (const [width,height] of [[320,536],[360,776],[720,830],[1360,900]]) {
    await page.setViewportSize({width,height});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',
    data:{number:83,permit:preview.permit,supplyRun:'prior',supplyChecks:allChecks}});
});

test('all 31 category combinations require the right ordered checklist and every individual answer', async t => {
  const {page,calls} = await session(t);
  const exercised = await page.evaluate(async source => {
    const {verificationChecklist} = await import('/supplyverify.js');
    let count = 0;
    for (let mask=1; mask < 1<<source.length; mask++) {
      const active = source.filter((_,i) => mask & 1<<i);
      const prior = {supplyChain:active.map(([name,path]) => ({name,path,reason:'Example'})).reverse()};
      const ids = ['full_diff',...active.flatMap(([, ,checks])=>checks)];
      const ui = verificationChecklist(prior,ids,()=>{});
      if (!ui) throw new Error('Unsupported valid checklist '+mask);
      document.body.append(ui.fields,ui.summary);
      ui.update();
      const boxes = [...ui.fields.querySelectorAll('input')];
      if (boxes.length !== ids.length) throw new Error('Wrong category count');
      for (let subset=0;subset<1<<ids.length;subset++) {
        boxes.forEach((el,i)=>el.checked=Boolean(subset & 1<<i));
        const expected = subset === 0 ? [] : subset === (1<<ids.length)-1 ? ids : null;
        if (JSON.stringify(ui.selection()) !== JSON.stringify(expected)) throw new Error('Partial checklist accepted');
        count++;
      }
      boxes[0].hidden=true;
      if (ui.selection() !== null) throw new Error('Hidden confirmation accepted');
      ui.discard();
      if (ui.selection() !== null || boxes.some(box => box.checked || !box.disabled)) throw new Error('Stale confirmation retained');
    }
    return count;
  },categories);
  assert.equal(exercised,808);
  assert.equal(calls.length,0);
});

test('missing, incomplete, reordered, duplicate and unknown checklists never offer verification', async t => {
  const {state,preview} = supply([rows[0]]);
  const attempts = [
    {supplyChecks:undefined},{supplyChecks:null},{supplyChecks:[]},{supplyChecks:'full_diff'},
    {supplyChecks:['full_diff']},{supplyChecks:['publishers','versions_integrity']},
    {supplyChecks:['full_diff','versions_integrity','publishers']},
    {supplyChecks:['full_diff','publishers','publishers']},
    {supplyChecks:[...dependencyChecks,'registries']},{supplyChecks:['full_diff','publishers','unknown']},
    {supplyChecks:['full_diff','publishers',false]}, {supplyRun:undefined},{supplyRun:'absent'}
  ];
  let i=0;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:{...preview,...attempts[i++]}};
  }});
  for (let n=0;n<attempts.length;n++) {
    const dialog=await openPreview(page);
    assert.equal(await group(dialog).count(),0);
    assert.equal(await dialog.getByRole('checkbox').count(),1);
    await dialog.getByText(/prior supply-chain report is unavailable/).waitFor();
    if (n+1 === attempts.length) {
      await approve(dialog).check();
      await start(dialog).click();
    } else await role(dialog,'Cancel').click();
    await dialog.waitFor({state:'hidden'});
  }
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
});

test('previous reports must be unique, finished and match every requested category and revision field', async t => {
  const {state,preview,previous}=supply([rows[0]]);
  state.runs = [
    {supplyChain:[rows[0],rows[0]]},{supplyChain:[{...rows[0],name:'Unrecognized'}]},
    {supplyChain:[]},{supplyChain:[rows[1]]},{head:'c'.repeat(40)},{status:'partial'},
    {status:'partial',supplyInventory:false},{status:'partial',supplyInventory:'true'},
    {status:'partial',supplyInventory:true,base:'c'.repeat(40)},{status:'failed',supplyInventory:true},
    {pullState:'closed'},{pullState:'merged'},{pullState:'outdated'},
    {finishedAt:null},{finishedAt:1},{projectId:'p2'},{repo:'Lyra/other'},{number:84},{supplyReviewed:'older'},
    {restricted:'false'},{supplyChecks:dependencyChecks},{supplyChain:[{...rows[0],path:17}]},
    {id:'duplicate'},{id:'duplicate'}
  ].map((patch,i)=>({...previous,id:'prior-'+i,...patch}));
  let i=0;
  const {page,calls}=await session(t,{state,respond:call=>call.target.endsWith('/preview') ?
    {json:{...preview,supplyRun:state.runs[i++].id}} : undefined});
  for (const row of state.runs) {
    const dialog=await openPreview(page);
    assert.equal(await group(dialog).count(),0,row.id);
    await role(dialog,'Cancel').click();
  }
  assert.deepEqual(calls.map(c=>c.target),state.runs.flatMap(()=>['/api/projects/p1/pulls','/api/projects/p1/preview']));
});

test('a partial run with a confirmed inventory offers the exact build checks on a fresh preview',async t=>{
  const {state,previous,preview}=supply([{...rows[2],path:'package.json'}]);
  Object.assign(previous,{status:'partial',supplyInventory:true,scriptOnlyCount:2,
    dependencies:{total:0,changes:[],partial:false}});
  const {page,calls}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText(/Run again.*fresh preview.*coverage remains partial/).waitFor();
  const scripts=/Only npm scripts changed in 2 package.json files.*build automation.*No dependency version changes were parsed/;
  await panel.getByText(scripts).waitFor();
  assert.equal(await panel.getByText(/0 parsed|Dependency changes/).count(),0);
  await navigate(page,'reviews');
  const dialog=await openPreview(page);
  await dialog.getByText(/inventory is complete.*Coverage remains partial.*Other checks still apply/).waitFor();
  await dialog.getByText(scripts).waitFor();
  assert.equal(await dialog.locator(':checked').count(),0);
  assert.deepEqual(await checks(dialog).evaluateAll(nodes=>nodes.map(el=>el.value)),['full_diff','build_sources']);
  await selectChecks(dialog);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit,supplyRun:'prior',supplyChecks:['full_diff','build_sources']});
});

test('removing references to deleted tests is informational even on an unrestricted review',async t=>{
  const {state,previous}=supply([]);
  Object.assign(previous,{removedTestCount:2,dependencies:{total:0,changes:[],partial:false}});
  state.runs.push({...previous,id:'past',pullState:'merged'},{...previous,id:'none',removedTestCount:0},
    {...previous,id:'invalid',removedTestCount:'2'});
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText(/npm test script changed only to remove references to 2 deleted JavaScript test files.*Review the lost test coverage/).waitFor();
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
    assert.equal(await heading(page,'Review safeguards').count(),0);
  }
  assert.deepEqual(calls,[]);
});

test('deleted tests never replace or add to checks for other npm script edits',async t=>{
  const {state,previous,preview}=supply([{...rows[2],path:'tools/package.json'}]);
  Object.assign(previous,{removedTestCount:1,scriptOnlyCount:2,dependencies:{total:0,changes:[],partial:false}});
  const {page,calls}=await session(t,{state,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  const checkNotes=async container=>{
    await container.getByText(/1 deleted JavaScript test file[.] Review the lost test coverage/).waitFor();
    await container.getByText(/Other npm script edits in 2 package.json files count as build automation/).waitFor();
    assert.doesNotMatch(await container.innerText(),/0 parsed|No dependency version changes/i);
  };
  await checkNotes(panel);
  await panel.getByText('Verify 1 supply-chain category').waitFor();
  assert.equal(await link(panel,'Compare commits').count(),1);
  await navigate(page,'reviews');
  const dialog=await openPreview(page);
  await checkNotes(dialog);
  assert.deepEqual(await checks(dialog).evaluateAll(nodes=>nodes.map(el=>el.value)),['full_diff','build_sources']);
  assert.equal(await group(dialog).locator(':checked').count(),0);
  await selectChecks(dialog);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit,supplyRun:'prior',supplyChecks:['full_diff','build_sources']});
});

test('a newer test-removal report retires the old checklist and preserves the original evidence',async t=>{
  const {state,previous,preview}=supply([{...rows[2],path:'package.json'}]);
  previous.scriptOnlyCount=1;
  const completed={...previous,id:'first',finishedAt:'2026-01-01T01:15:00Z',
    supplyChain:[],scriptOnlyCount:0,removedTestCount:1};
  const latest={...completed,id:'latest',finishedAt:'2026-01-01T01:20:00Z',
    status:'partial',supplyInventory:false,supplyChain:undefined};
  state.runs=[latest,previous,completed];
  const {page,calls}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText('Historical · Checklist retired').waitFor();
  assert.equal(await role(page,'Verify changes').count(),0);
  const newer=link(panel,'View newer review');
  assert.equal(await newer.getAttribute('href'),'#/reviews/latest');
  await panel.getByText('Original categories and examples').click();
  await panel.getByText('Build and release automation').waitFor();
  await panel.getByText('package.json',{exact:true}).waitFor();
  assert.doesNotMatch(await panel.innerText(),/Manual verification|Run again|Verify 1 supply|Verification recorded|operator recorded/i);
  assert.equal(await link(panel,'Compare commits').count(),0);
  await newer.click();
  await panel.getByText(/1 deleted JavaScript test file/).waitFor();
  assert.deepEqual(calls,[]);
  await navigate(page,'reviews');
  const dialog=await openPreview(page);
  await dialog.getByText(/earlier checklist has been retired/).waitFor();
  assert.equal(await group(dialog).count(),0);
  assert.equal(await approve(dialog).isChecked(),false);
  assert.equal(await start(dialog).isDisabled(),true);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
});

test('only a later matching test-removal report without remaining checks can retire a checklist',async t=>{
  const {state,previous}=supply([{...rows[2],path:'package.json'}]);
  const proof={...previous,supplyChain:[],removedTestCount:1};
  const unrelated=[
    {finishedAt:previous.finishedAt},{finishedAt:'2026-01-01T01:05:00Z'},{finishedAt:null},
    {head:'c'.repeat(40)},{base:'d'.repeat(40)},{baseRef:'release'},{restricted:true},{restricted:'false'},
    {repo:'Lyra/other'},{projectId:'p2'},{number:84},{status:'failed'},{status:'running'}
  ];
  state.runs.push(...unrelated.map((patch,i)=>({...proof,id:'other-'+i,finishedAt:'2026-01-01T01:'+(20+i)+':00Z',...patch})));
  const {page,calls}=await session(t,{state});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText('Manual verification').waitFor();
  assert.equal(await link(panel,'View newer review').count(),0);
  const next={...proof,id:'newer',finishedAt:'2026-01-01T02:00:00Z'};
  state.runs.push(next);
  await role(page,'Refresh state').click();
  await link(panel,'View newer review').waitFor();
  state.runs.push({...next,id:'latest',finishedAt:'2026-01-01T02:10:00Z',supplyChain:[rows[2]],scriptOnlyCount:1});
  await role(page,'Refresh state').click();
  await panel.getByText('Manual verification').waitFor();
  assert.equal(await link(panel,'View newer review').count(),0);
  assert.deepEqual(calls,[]);
});

test('coverage gaps stay separate from supply checks and only screened labels and fixed reasons appear',async t=>{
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
  await page.getByText(/partial review has no confirmed file inventory/).waitFor();
  const summary=page.getByText('Paths without verified coverage · 4 of 6 shown',{exact:true});
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await summary.waitFor();
  assert.equal(await list.count(),0);
  await summary.click();
  await summary.focus();
  await page.keyboard.press('Tab');
  assert.equal(await list.evaluate(el=>document.activeElement===el),true);
  await page.getByText(/Supply-chain verification cannot fill these coverage gaps/).waitFor();
  assert.deepEqual(await list.locator('code').allTextContents(),omissions.slice(0,4).map(row=>row.path));
  assert.deepEqual(await list.locator('span').allTextContents(),['Binary or non-UTF-8 file','Content withheld from the model',
    'Incomplete change evidence','Review did not verify this path']);
  assert.doesNotMatch(await page.content(),/private detail|private diagnostic|example\.invalid\/private/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/plain');
  await summary.waitFor();
  assert.equal(await heading(page,'Review safeguards').count(),0);
  assert.equal(await page.getByText(/Supply-chain verification cannot fill/).count(),0);
  assert.deepEqual(calls,[]);
});

test('closed, merged and superseded revisions keep historical categories without a verification prompt',async t=>{
  const {state,previous}=supply([rows[2]]);
  const labels={merged:'PR merged',closed:'PR closed',outdated:'Earlier revision'};
  state.runs=Object.keys(labels).map(pullState=>({...previous,id:pullState,pullState}));
  const {page,calls}=await session(t,{state});
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  for (const [id,label] of Object.entries(labels)) {
    await navigate(page,'reviews/'+id);
    await panel.getByText('Historical · '+label).waitFor();
    assert.equal(await panel.getByText(/Manual verification|Run again|Verify 1 supply/).count(),0);
    assert.equal(await link(panel,'Compare commits').count(),0);
    await panel.getByText('Original categories and examples').click();
    await panel.getByText('Build and release automation').waitFor();
  }
  assert.deepEqual(calls,[]);
});

test('failure and stale preview replacement retire every selection before an ordinary retry', async t => {
  const {state,preview} = supply([rows[0]]);
  let attempt=0;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:{...preview,permit:'synthetic-'+(++attempt)}};
    if (attempt===1) return {status:409,json:{error:'Preview no longer current.'}};
  }});
  const dialog=await openPreview(page);
  await selectChecks(dialog);
  await approve(dialog).check();
  const old=await start(dialog).elementHandle();
  await start(dialog).click();
  await dialog.getByText(/Preview no longer current/).waitFor();
  assert.equal(await group(dialog).count(),0);
  assert.equal(await role(dialog,'Reset checks').count(),0);
  await role(dialog,'Refresh preview').click();
  await group(dialog).waitFor();
  assert.equal(await dialog.locator(':checked').count(),0);
  await old.evaluate(el=>{el.disabled=false;el.click();});
  assert.deepEqual(calls.map(c=>c.target.split('/').at(-1)),['pulls','preview','run','preview']);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(calls.filter(c=>c.target.endsWith('/run')).map(c=>c.data),[
    {number:83,permit:'synthetic-1',supplyRun:'prior',supplyChecks:dependencyChecks},
    {number:83,permit:'synthetic-2'}
  ]);
});

test('an expired permit drops the checklist even if the next preview has no eligible prior run', async t => {
  const {state,preview}=supply([rows[4]]);
  let n=0;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:++n===1 ? preview : revision(83,{permit:'fresh'})};
  }});
  await page.clock.install();
  const dialog=await openPreview(page);
  assert.equal(await checks(dialog).count(),2);
  await selectChecks(dialog);
  await approve(dialog).check();
  await page.clock.fastForward(301000);
  await dialog.getByText(/This preview expired/).waitFor();
  assert.equal(await group(dialog).count(),0);
  await role(dialog,'Refresh preview').click();
  await start(dialog).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  await approve(dialog).check();
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:'fresh'});
});

test('verified reviews retain category labels and legacy reports stay readable without inferring answers', async t => {
  const {state,previous}=supply();
  const reviewed = {...previous,id:'reviewed',supplyReviewed:'prior',supplyChecks:allChecks};
  state.runs.push(reviewed,{...reviewed,id:'legacy',supplyChecks:undefined},{...reviewed,id:'invalid',supplyChecks:['unrecognized']});
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/reviewed');
  await heading(page,'Review safeguards').waitFor();
  const recorded = page.getByRole('list',{name:'Recorded verification checks'});
  assert.equal(await recorded.getByRole('listitem').count(),7);
  await recorded.getByText('Registry configuration').waitFor();
  await link(page,'View prior review').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/legacy');
  await page.getByText(/no per-check details/).waitFor();
  assert.equal(await recorded.count(),0);
  await link(page,'View prior review').waitFor();
  await navigate(page,'reviews/invalid');
  await page.getByText(/could not be matched/).waitFor();
  assert.equal(await recorded.count(),0);
});

test('parsed Python requirements and image metadata never create extra policy categories', async t => {
  const {state,preview,previous}=supply([rows[0],{...rows[2],path:'Dockerfile.release'}]);
  previous.dependencies={total:4,partial:true,changes:[
    {path:'requirements.txt',package:'sample-lib',section:'requirements',before:'1.2.0',after:'1.2.1',count:1},
    {path:'Dockerfile',package:'example/base',section:'FROM',before:'sha256',after:'sha256',
      checksumChanged:true,registryChanged:true,count:1}]};
  const {page}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  const dialog=await openPreview(page);
  await dialog.getByText(/npm, Go and Python requirements/).waitFor();
  await dialog.getByText(/File labels are sanitized/).waitFor();
  await dialog.getByText(/Digest-only images show/).waitFor();
  assert.equal(await dialog.locator('.delta-table').getByText('sha256',{exact:true}).count(),2);
  await dialog.getByText('2 of 4 shown').waitFor();
  await dialog.getByText('Checksum changed').waitFor();
  await dialog.getByText('Registry changed').waitFor();
  await dialog.getByText(/Partial list/).waitFor();
  await group(dialog).getByText(/registry sources/).waitFor();
  assert.deepEqual(await checks(dialog).evaluateAll(nodes=>nodes.map(el=>el.value)),[...dependencyChecks,'build_sources']);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('action reference changes are distinct from verified checksums and keep the build checklist', async t => {
  const {state,preview,previous}=supply([{...rows[2],path:'.github/workflows/build.yml'}]);
  previous.dependencies={total:1,partial:false,changes:[
    {path:'workflow.yml',package:'example/prepare',section:'uses',before:'commit',after:'commit',
      checksumChanged:true,count:1}]};
  const {page}=await session(t,{state,width:320,respond:call=>call.target.endsWith('/preview') ? {json:preview} : undefined});
  const dialog=await openPreview(page);
  await dialog.getByText(/does not verify the publisher/).waitFor();
  await dialog.getByText('Commit reference changed').waitFor();
  assert.equal(await dialog.getByText('Checksum changed').count(),0);
  assert.equal(await dialog.locator('.delta-table').getByText('commit',{exact:true}).count(),2);
  assert.deepEqual(await checks(dialog).evaluateAll(nodes=>nodes.map(el=>el.value)),['full_diff','build_sources']);
  assert.equal(await group(dialog).locator(':checked').count(),0);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('restricted approval explains the GitHub report without selecting supply checks or changing the review request', async t => {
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
  assert.equal(await checks(dialog).count(),3);
  assert.equal(await dialog.locator(':checked').count(),0);
  await approve(dialog).check();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await start(dialog).click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls).data,{number:83,permit:preview.permit});
});

test('approval discloses public inline discussions from the preview, independently of supply verification', async t => {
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

test('a failed restricted review separates manual verification from isolation and keeps flagged changes in view', async t => {
  const {state,previous}=supply([rows[0],rows[2]]);
  Object.assign(previous,{
    status:'failed',restricted:true,
    supplyChain:previous.supplyChain.map(row=>({...row,reason:'Human review required. Review '+row.path+'.'})),
    dependencies:{total:9,partial:true,changes:Array.from({length:7},(_,i)=>({
      package:'example-'+i,path:'package.json',section:'dependencies',before:'1',after:'2',
      registryChanged:i===6,checksumChanged:i===5,count:1
    }))}
  });
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText('Verify 2 supply-chain categories').waitFor();
  await panel.getByText(/The checklist requires a completed review/).waitFor();
  assert.equal(await panel.getByRole('listitem').count(),2);
  assert.equal(await panel.getByText(/Human review required/).count(),0);
  assert.equal(await panel.locator('.revision-mode .amber').count(),0);
  assert.equal(await link(panel,'Compare commits').getAttribute('href'),
    'https://github.com/'+previous.repo+'/compare/'+previous.base+'...'+previous.head);
  await panel.getByText('1 registry change').waitFor();
  await panel.getByText('1 checksum change').waitFor();
  await panel.getByText(/Partial list/).waitFor();
  assert.equal(await panel.getByRole('table').count(),0);
  await role(panel,'Show changes').click();
  await panel.getByRole('table').waitFor();
  assert.match(await panel.locator('tbody tr').first().innerText(),/example-6/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(panel,'Hide changes').click();
  assert.equal(await panel.getByRole('table').count(),0);
  assert.deepEqual(calls,[]);
});

test('routine file-only protection does not ask for verification or use a warning badge',async t=>{
  const {state,previous}=supply([]);
  previous.restricted=true;
  const {page}=await session(t,{state});
  await navigate(page,'reviews/prior');
  const panel=page.locator('section.panel').filter({has:heading(page,'Review safeguards')});
  await panel.getByText('Restricted review').waitFor();
  await panel.getByText(/Findings stay local/).waitFor();
  assert.equal(await panel.locator('.amber,.red').count(),0);
  assert.equal(await link(panel,'Compare commits').count(),0);
});
});
