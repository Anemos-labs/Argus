const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,fixture,session,revision,auditLayout,navigate} = require('./browser.cjs');

async function confirmReview(page) {
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('31');
  await role(page,'Preview revision').click();
  const dialog = page.getByRole('dialog',{name:'Confirm review'});
  await dialog.waitFor();
  return dialog;
}

const posts = calls => calls.filter(c => c.method === 'POST').map(c => [c.target,c.data]);
const preview = '/api/projects/p1/preview';
const run = '/api/projects/p1/run';

function previousReview(state,changes={}) {
  const {head,base,baseRef}=revision(31);
  return {id:'previous',number:31,projectId:'p1',repo:state.projects[0].repo,head,base,baseRef,
    status:'completed',createdAt:new Date().toISOString(),finishedAt:new Date().toISOString(),depth:'standard',
    team:8,gateConclusion:'success',...changes};
}

test('approval explains the saved history policy without adding a per-review choice',async t=>{
  const state=fixture();
  state.projects[0].earlierCode=true;
  state.projects[0].discussionContext=true;
  const {page,calls}=await session(t,{state,width:375,respond:call=>{
    if (call.target===preview) return {json:revision(31,{earlierCode:true,discussionContext:true})};
  }});
  const dialog=await confirmReview(page);
  await dialog.getByText(/Source history is on.*deleted code/).waitFor();
  await dialog.getByText(/Discussion context is on.*short maintainer replies/).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('discussion context cannot change between opening and confirming a review',async t=>{
  const {page,calls}=await session(t,{state:fixture(),respond:call=>{
    if (call.target===preview) return {json:revision(31,{discussionContext:true})};
  }});
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('31');
  await role(page,'Preview revision').click();
  await page.getByText(/Project settings changed/).first().waitFor();
  assert.equal(await page.getByRole('dialog',{name:'Confirm review'}).count(),0);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('supporting context counts stay separate from path coverage and never infer use from a map',async t=>{
  const state=fixture();
  const coverage={paths:1,verified:1,parallel:true,started:1,planned:1,completed:1};
  const sources={searchable:12000,changed:2,source:8,tests:3,docs:1,limited:true,clipped:true,searchPlans:3,searchUnavailable:1,lookups:4,matched:2,
    earlierEnabled:true,earlier:1,earlierLimited:true,skippedLookups:1,searchIssue:'format',
    discussionEnabled:true,decisions:2,discussionLimited:true};
  const run=previousReview(state,{coverage,findings:[],sources,map:{files:5400}});
  state.runs=[run,{...run,id:'prior',sources:undefined},{...run,id:'none',sources:{searchable:0,earlierEnabled:true,discussionEnabled:true}},
    {...run,id:'bad',sources:{searchable:42,docs:-7}},
    {...run,id:'fallback',sources:{searchable:12,source:3,searchPlans:1,searchUnavailable:1,searchIssue:'synthetic-prose',
      discussionEnabled:true,discussionUnavailable:true}},
    {...run,id:'invalid',sources:{searchable:12,searchPlans:1,lookups:1,matched:2}}];
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const context=page.getByRole('region',{name:'Supporting context'});
  await role(page,'Supporting context').click();
  assert.ok(await context.evaluate(el=>document.activeElement===el));
  await context.getByText(/14 excerpts prepared/).waitFor();
  assert.match(await context.innerText(),/12,000 searchable files/);
  assert.match(await context.innerText(),/2 of 4 lookups.*No usable search response for 1 pass/);
  assert.match(await context.innerText(),/required format or size.*skipped 1 unsupported request/);
  assert.match(await context.innerText(),/Source history added 1 earlier excerpt\. The history search reached its limit/);
  assert.match(await context.innerText(),/2 maintainer replies.*Some replies exceeded the context limit/);
  assert.match(await context.innerText(),/exceeded search limits.*selection fit/);
  assert.deepEqual(await context.locator('dd').allTextContents(),['2','8','3','1']);
  await page.getByRole('region',{name:'Review coverage'}).getByText('1 / 1').first().waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const [id,expected] of [['prior',0],['none',1],['bad',0]]) {
    await navigate(page,'reviews/'+id);
    assert.equal(await context.count(),expected);
    if (expected) {
      await context.getByText(/no extra excerpts from the PR revision/).waitFor();
      await context.getByText(/No earlier excerpts were included/).waitFor();
      await context.getByText(/No replies were included/).waitFor();
    }
  }
  await navigate(page,'reviews/fallback');
  await context.getByText(/automatic selection alone/).waitFor();
  await context.getByText(/review continued without them/).waitFor();
  assert.doesNotMatch(await context.innerText(),/synthetic-prose/);
  await navigate(page,'reviews/invalid');
  assert.doesNotMatch(await context.innerText(),/lookup|search response/);
});

test('partial coverage explains persistent omissions on this report and before repeating the same commits',async t=>{
  const state=fixture();
  const coverage={paths:4,verified:3,started:1,planned:1,completed:1,excluded:1,
    omissions:[{path:'changes/file.go',reason:'withheld',detail:'synthetic detail'}]};
  state.runs=[previousReview(state,{status:'partial',gateConclusion:'action_required',coverage,findings:[]})];
  const {page,calls}=await session(t,{state,width:360});
  const dialog=await confirmReview(page);
  await dialog.getByText(/same gaps/i).waitFor();
  assert.doesNotMatch(await dialog.innerText(),/changes\/file.go|synthetic detail/);
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await dialog.getByRole('link',{name:'Open report'}).click();
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await outcome.getByText(/withheld.*model/i).waitFor();
  await outcome.getByRole('button',{name:/3 of 4 paths verified.*View gaps/}).click();
  await page.getByRole('list',{name:'Paths without verified coverage'}).getByText('changes/file.go').waitFor();
  assert.doesNotMatch(await page.content(),/synthetic detail/);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('review reports show recorded assignments per model, independent of the project limit',async t=>{
  const state=fixture();
  const models=['heimdallm/example/one','heimdallm/example/two','heimdallm/example/three'];
  const run=previousReview(state,{team:128,models,coverage:{parallel:true,paths:1,verified:1,planned:1,started:1,completed:1},
    teams:models.map((model,i)=>({model,requested:i===2?2:3,responded:i===2?2:3})),findings:[]});
  state.runs=[run,{...run,id:'unknown',teams:[]}];
  const {page}=await session(t,{state,width:360});
  await navigate(page,'reviews/previous');
  const list=page.locator('.model-list');
  const details=page.locator('.settings-list');
  assert.equal(await details.getByText('Reviewer assignments',{exact:true}).locator('..').locator('dd').innerText(),'8');
  assert.equal(await details.getByText('Concurrent slots',{exact:true}).locator('..').locator('dd').innerText(),'128');
  assert.deepEqual(await list.locator('.muted').allTextContents(),['3 assignments','3 assignments','2 assignments']);
  await navigate(page,'reviews/unknown');
  assert.equal(await details.getByText('Reviewer assignments',{exact:true}).count(),0);
  assert.equal(await list.locator('li').count(),3);
  assert.doesNotMatch(await list.innerText(),/slots|assignments/);
});

test('coverage advice distinguishes binary changes, missing evidence and an interrupted pass',async t=>{
  const state=fixture();
  state.runs=['binary','incomplete','interrupted'].map((id,i)=>previousReview(state,{id,number:31+i,
    status:'partial',coverage:{paths:2,verified:1,binary:i===0?1:0,excluded:i===1?1:0,started:1,planned:2}}));
  const {page,calls}=await session(t,{state});
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await navigate(page,'reviews/binary');
  await outcome.getByText(/binary or non-UTF-8/i).waitFor();
  await navigate(page,'reviews/incomplete');
  await outcome.getByText(/supplied in full/i).waitFor();
  await navigate(page,'reviews/interrupted');
  await outcome.getByText(/Check the reported coverage/).waitFor();
  assert.equal(await outcome.getByRole('button',{name:/View gaps/}).count(),0);
  assert.deepEqual(calls,[]);
});

test('a matching review can be opened from approval without spending another review or reusing consent',async t=>{
  const state=fixture();
  Object.assign(state.system,{heimdallm:true,runtime:'file-only'});
  Object.assign(state.projects[0],{models:['heimdallm/lyra/slot-1'],budget:7.25,timeoutMinutes:65,team:128});
  const older=previousReview(state,{id:'older',createdAt:new Date(Date.now()-60000).toISOString()});
  state.runs=[older,previousReview(state,{gateConclusion:'action_required'})];
  const {page,calls}=await session(t,{state,width:360,respond:call=>{
    if (call.target.endsWith('/pulls')) return {json:{pulls:[{number:31,title:'Matching revision',
      head:older.head,base:older.base,baseRef:older.baseRef}]}};
  }});
  await role(page,'Run review').click();
  await page.getByRole('button',{name:/Matching revision.*Same commits.*Action required/}).click();
  assert.deepEqual(posts(calls),[]);
  await role(page,'Preview revision').click();
  const dialog=page.getByRole('dialog',{name:'Confirm review'});
  await dialog.getByText(/Heimdallm · \$7.25 budget · 65 min limit/).waitFor();
  await dialog.getByText(/8 reviewers and 1 final check.*128 concurrent reviewers, at most 8 per file/).waitFor();
  await dialog.getByText(/Another review can incur new charges/).waitFor();
  await dialog.getByText(/Requests in flight can exceed it/).waitFor();
  await dialog.getByText('Action required',{exact:true}).waitFor();
  const stamp=dialog.locator('.revision-footer time');
  const expires=Date.parse(await stamp.getAttribute('datetime'));
  const remaining=expires-await page.evaluate(()=>Date.now());
  assert.ok(remaining>0 && remaining<=300000);
  await page.evaluate(async()=>{(await import('/ui.js')).tick();});
  assert.equal(await stamp.innerText(),await page.evaluate(ms=>new Date(ms).toLocaleTimeString(),expires));
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await dialog.getByRole('link',{name:'Open report'}).click();
  await dialog.waitFor({state:'hidden'});
  await page.waitForURL('**/#/reviews/previous');
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('history needs matching project, PR, branch and both commits and never transfers from the picker',async t=>{
  const state=fixture();
  const last=previousReview(state,{status:'partial',gateConclusion:'action_required'});
  const base='c'.repeat(40);
  state.runs=[last,...[{number:37},{repo:'Other/repo'},{projectId:'p2'},{baseRef:'release'},
    {head:'d'.repeat(40)},{head:undefined}].map((changes,i)=>previousReview(state,{base,id:'other-'+i,...changes}))];
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/pulls')) return {json:{pulls:[{number:31,title:'Moved target',
      head:last.head,base:last.base,baseRef:last.baseRef}]}};
    if (call.target===preview) return {json:revision(31,{base})};
  }});
  await role(page,'Run review').click();
  await page.getByRole('button',{name:/Moved target.*Same commits.*Partial coverage/}).click();
  await role(page,'Preview revision').click();
  const dialog=page.getByRole('dialog',{name:'Confirm review'});
  await dialog.getByText(/target branch or commits changed/).waitFor();
  assert.equal(await dialog.getByText(/Same commits/).count(),0);
  assert.equal(await dialog.getByRole('link').count(),0);
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('navigating away or hiding a page retires the active approval even during refresh',async t=>{
  const state=fixture();
  const active={base:undefined,baseRef:undefined,finishedAt:undefined,gateConclusion:undefined};
  state.runs=[previousReview(state,{...active,status:'running'}),
    previousReview(state,{...active,id:'waiting',status:'queued'})];
  let complete;
  const waiting=new Promise(resolve=>{complete=resolve;});
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===preview && call.data.passes) return waiting;
  }});
  const dialog=await confirmReview(page);
  await dialog.getByRole('link',{name:'View progress'}).waitFor();
  await dialog.getByText(/replaces any waiting review/).waitFor();
  assert.equal(await dialog.getByRole('link',{name:'View queued job'}).getAttribute('href'),'#/reviews/waiting');
  assert.equal(await dialog.getByText(/Same commits/).count(),0);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await navigate(page,'projects');
  await dialog.waitFor({state:'hidden'});
  await navigate(page,'overview');
  await confirmReview(page);
  assert.equal(await dialog.getByLabel(/I approve reviewing PR/).isChecked(),false);
  await dialog.getByRole('spinbutton').fill('5');
  const requested=page.waitForRequest(req=>req.url().endsWith(preview));
  await role(dialog,'Refresh preview').click();
  await requested;
  await page.evaluate(()=>window.dispatchEvent(new Event('pagehide')));
  await dialog.waitFor({state:'hidden'});
  const finished=page.waitForResponse(res=>res.url().endsWith(preview));
  complete({json:revision(31,{passes:5})});
  await finished;
  await confirmReview(page);
  assert.equal(await dialog.getByRole('spinbutton').inputValue(),'1');
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  assert.deepEqual(posts(calls),[[preview,{number:31}],[preview,{number:31}],[preview,{number:31,passes:5}],[preview,{number:31}]]);
});

test('an open Astra picker cannot approve a newer paid provider profile', async t => {
  const state = fixture();
  const project = state.projects[0];
  project.policyRevision = 'displayed-astra';
  state.system.heimdallm = true;
  const {page,calls} = await session(t,{state,respond:call => {
    if (call.target === preview) return {json:revision(31,{policyRevision:project.policyRevision})};
  }});
  await role(page,'Run review').click();
  const picker = page.getByRole('dialog',{name:'Run review'});
  await picker.getByText(/ChatGPT subscription/).first().waitFor();
  await picker.getByLabel('Pull request number').fill('31');
  // Simulate another editor saving before the preview request. The PR and
  // both commits remain unchanged, but the displayed cost no longer applies.
  Object.assign(project,{models:['heimdallm/lyra/slot-1'],budget:7.25,policyRevision:'paid-profile'});
  await role(picker,'Preview revision').click();
  await picker.getByRole('alert').filter({hasText:/Project settings changed/}).waitFor();
  assert.equal(await page.getByRole('dialog',{name:'Confirm review'}).count(),0);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);

  await role(picker,'Cancel').click();
  await page.reload();
  const dialog = await confirmReview(page);
  await dialog.getByText(/Heimdallm automatically runs as many passes as needed/).waitFor();
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  assert.deepEqual(posts(calls),[[preview,{number:31}],[preview,{number:31}]]);
});

test('a refreshed preview must still match the displayed project settings', async t => {
  const state = fixture();
  const project = state.projects[0];
  project.policyRevision = 'displayed-team';
  const {page,calls} = await session(t,{state,respond:call => {
    if (call.target === preview) return {json:revision(31,{policyRevision:project.policyRevision,passes:call.data.passes})};
  }});
  const dialog = await confirmReview(page);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await dialog.getByRole('spinbutton',{name:'Maximum review passes'}).fill('3');
  Object.assign(project,{team:16,policyRevision:'larger-team'});
  await role(dialog,'Refresh preview').click();
  await dialog.getByRole('alert').filter({hasText:/Project settings changed/}).waitFor();
  assert.equal(await role(dialog,'Start review').count(),0);
  assert.equal(await dialog.getByLabel(/I approve reviewing PR/).isChecked(),false);
  assert.deepEqual(posts(calls),[[preview,{number:31}],[preview,{number:31,passes:3}]]);
});

test('editing Astra passes retires the approval and checklist until a matching preview', async t => {
  const state = fixture();
  const prior = revision(31,{supplyRun:'prior',supplyChecks:['full_diff','publishers','versions_integrity']});
  state.runs = [{id:'prior',number:31,projectId:'p1',repo:state.projects[0].repo,status:'completed',
    createdAt:new Date().toISOString(),finishedAt:new Date().toISOString(),depth:'standard',team:8,
    head:prior.head,base:prior.base,baseRef:prior.baseRef,
    supplyChain:[{name:'Dependency manifests and locks',path:'package-lock.json',reason:'Verify the publisher.'}]}];
  const {page,calls} = await session(t,{state,width:360,respond:call => {
    if (call.target !== preview) return;
    const {passes} = call.data;
    return {json:passes ? {...prior,passes,permit:'updated-approval'} : prior};
  }});
  const dialog = await confirmReview(page);
  const limit = dialog.getByRole('spinbutton',{name:'Maximum review passes'});
  const approval = dialog.getByLabel(/I approve reviewing PR/);
  const checks = dialog.getByRole('group',{name:'Independent verification'}).getByRole('checkbox');
  const start = role(dialog,'Start review');
  const refresh = role(dialog,'Refresh preview');
  assert.equal(await limit.inputValue(),'1');
  assert.equal(await checks.count(),3);
  for (const box of await checks.all()) await box.check();
  await approval.check();
  assert.equal(await start.isEnabled(),true);
  for (const invalid of ['','0','1.5','1001']) {
    await limit.fill(invalid);
    assert.equal(await refresh.isDisabled(),true);
    assert.equal(await start.count(),0);
  }
  await limit.fill('1');
  assert.equal(await refresh.isEnabled(),true);
  assert.equal(await start.count(),0);
  await limit.fill('1000');
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
  await refresh.click();
  await start.waitFor();
  assert.equal(await limit.inputValue(),'1000');
  assert.equal(await start.isDisabled(),true);
  assert.equal(await approval.isChecked(),false);
  assert.deepEqual(await checks.evaluateAll(boxes => boxes.map(b => b.checked)),[false,false,false]);
  await approval.check();
  await start.click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(posts(calls),[[preview,{number:31}],[preview,{number:31,passes:1000}],
    [run,{number:31,permit:'updated-approval'}]]);
});

test('a preview omitting a requested Astra pass count cannot start a review', async t => {
  const {page,calls} = await session(t);
  const dialog = await confirmReview(page);
  const limit = dialog.getByRole('spinbutton',{name:'Maximum review passes'});
  await limit.fill('3');
  await role(dialog,'Refresh preview').click();
  await dialog.getByText(/could not confirm this revision/).waitFor();
  assert.equal(await role(dialog,'Start review').count(),0);
  assert.equal(await limit.isEnabled(),true);
  assert.deepEqual(posts(calls),[[preview,{number:31}],[preview,{number:31,passes:3}]]);
});

test('Heimdallm manages passes automatically within a single project budget', async t => {
  const state = fixture();
  state.system.heimdallm = true;
  state.projects[0].models = ['heimdallm/lyra/slot-1'];
  const {page,calls} = await session(t,{state});
  const dialog = await confirmReview(page);
  await dialog.getByText(/Heimdallm automatically runs as many passes as needed/).waitFor();
  assert.equal(await dialog.getByRole('spinbutton').count(),0);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await role(dialog,'Start review').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(posts(calls),[[preview,{number:31}],[run,{number:31,permit:revision(31).permit}]]);
});

test('a withheld assignment links only a verified line on the reviewed commit',async t=>{
  const state=fixture();
  const name='sample/part #2/'+'a'.repeat(130)+'.ts';
  const omissions=[
    {path:name,reason:'withheld',line:23},
    {path:'other.go',reason:'withheld',line:-1},
    {path:'image.png',reason:'binary',line:21},
    {path:'x/../old.js',reason:'withheld',line:18}
  ];
  const coverage={paths:5,verified:1,started:1,planned:1,completed:1,excluded:3,binary:1,omissions};
  const run=previousReview(state,{status:'partial',gateConclusion:'action_required',coverage,findings:[]});
  state.runs=[run,{...run,id:'invalid',head:'main'}];
  const {page,calls}=await session(t,{state,width:320});
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await navigate(page,'reviews/previous');
  await page.getByRole('button',{name:/1 of 5 paths verified.*View gaps/}).click();
  await page.getByText(/possible credential.*Inspect the diff locally/).waitFor();
  assert.equal(await list.getByRole('link').count(),1);
  assert.equal(await list.getByRole('link').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+run.head+'/sample/part%20%232/'+'a'.repeat(130)+'.ts#L23');
  assert.deepEqual(await list.locator('code').allTextContents(),[name+':23','other.go','image.png']);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/invalid');
  await page.getByRole('button',{name:/1 of 5 paths verified.*View gaps/}).click();
  assert.equal(await list.getByRole('link').count(),0);
  assert.deepEqual(posts(calls),[]);
});
