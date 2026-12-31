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

test('a local check copies the displayed pair without approval, paths, extra requests or model calls',async t=>{
  const state=fixture();
  const base='b'.repeat(40),head='a'.repeat(40);
  const run=previousReview(state,{base,head,status:'partial',gateConclusion:'neutral',baseRef:'topic.$example',
    findings:[],coverage:{paths:2,verified:1,started:1,planned:1}});
  state.runs=[run];
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if (call.target===preview) return {json:revision(31,{head:'C'.repeat(40),baseRef:'feature.example'})};
  }});
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
    writeText:async text=>{window.copied=text;}
  }}));
  await navigate(page,'reviews/previous');
  const local=page.locator('.commit-report');
  await local.getByText('Check these commits locally').press('Enter');
  await role(local,'Copy local check').click();
  await local.getByText('Command copied.').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --base '+base+' --head '+head);
  await role(local,'Agent task').press('Space');
  await role(local,'Copy task command').click();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --base '+base+' --head '+head+' --task');
  assert.equal(await local.locator('.local-command').count(),1);
  assert.deepEqual(calls,[]);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(page,'Run again').click();
  await role(page,'Preview revision').click();
  const dialog=page.getByRole('dialog',{name:'Confirm review'});
  await dialog.getByText('Check these commits locally').click();
  await role(dialog,'Copy local check').click();
  await dialog.getByText('Command copied.').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),'argus check --base '+base+' --head '+'c'.repeat(40));
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined}));
  await role(dialog,'Copy local check').click();
  await dialog.getByText(/Command selected/).waitFor();
  assert.equal(await page.evaluate(()=>window.getSelection().toString()),'argus check --base '+base+' --head '+'c'.repeat(40));
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('local commands require two complete commit IDs of the same format',async t=>{
  const state=fixture(), base='a'.repeat(40);
  state.runs=['',base.slice(0,8),base.slice(0,39)+'\n',base+' extra','0'.repeat(40),'d'.repeat(64)]
    .map((head,i)=>previousReview(state,{id:'invalid-'+i,number:i+1,status:'failed',findings:[],base,head}));
  state.runs.push(previousReview(state,{id:'valid',number:42,findings:[],base:'b'.repeat(64),head:'c'.repeat(64)}));
  const {page,calls}=await session(t,{state});
  for (let i=0;i<6;i++) {
    await navigate(page,'reviews/invalid-'+i);
    assert.equal(await page.locator('.commit-report').count(),0);
  }
  await navigate(page,'reviews/valid');
  assert.equal(await page.locator('.commit-report .local-command code').textContent(),
    'argus check --base '+'b'.repeat(64)+' --head '+'c'.repeat(64));
  assert.deepEqual(calls,[]);
});

test('approval explains the saved history policy without adding a per-review choice',async t=>{
  const state=fixture();
  state.projects[0].earlierCode=true;
  state.projects[0].discussionContext=true;
  state.projects[0].mergedDiscussions=true;
  const {page,calls}=await session(t,{state,width:375,respond:call=>{
    if (call.target===preview) return {json:revision(31,{earlierCode:true,discussionContext:true,mergedDiscussions:true})};
  }});
  const dialog=await confirmReview(page);
  await dialog.getByText(/Source history is on.*deleted code/).waitFor();
  await dialog.getByText(/Discussion context is on.*short maintainer replies.*matching lines in merged PRs/).waitFor();
  await dialog.getByText(/follow unchanged code to a new line number/).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),1);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

for (const on of [false,true]) test('discussion context cannot expand after opening the picker, starting '+(on?'on this PR':'off'),async t=>{
  const state=fixture();
  state.projects[0].discussionContext=on;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===preview) return {json:revision(31,{discussionContext:true,mergedDiscussions:on})};
  }});
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('31');
  await role(page,'Preview revision').click();
  await page.getByText(/Project settings changed/).first().waitFor();
  assert.equal(await page.getByRole('dialog',{name:'Confirm review'}).count(),0);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
});

test('merged discussion counts distinguish no match, a successful lookup and a failed read',async t=>{
  const state=fixture();
  state.runs=[
    ['valid',{priorPRsChecked:3,mergedDecisions:1,priorPRLimit:true,shiftedDecisions:1}],
    ['shifted',{priorPRsChecked:2,mergedDecisions:3,shiftedDecisions:2,shiftLimited:true}],
    ['inconsistent',{priorPRsChecked:1,mergedDecisions:1,shiftedDecisions:2}],
    ['none',{}],
    ['unstable',{priorPRsChecked:1,mergedUnavailable:true}],
    ['bad',{priorPRsChecked:-1,mergedDecisions:7}],
    ['ineligible',{priorPRsChecked:1,mergedDecisions:7,discussionUnavailable:true}]
  ].map(([id,values])=>previousReview(state,{id,findings:[],sources:{
    searchable:10,discussionEnabled:true,mergedEnabled:true,...values
  }}));
  const {page,calls}=await session(t,{state,width:320});
  const context=page.getByRole('region',{name:'Supporting context'});
  await navigate(page,'reviews/valid');
  assert.match(await context.innerText(),/No replies from this PR were included/);
  assert.match(await context.innerText(),/checked 3 earlier PRs.*1 reply from a merged PR was included.*reached its limit/);
  assert.match(await context.innerText(),/One reply matched after the line number changed/);
  await navigate(page,'reviews/shifted');
  assert.match(await context.innerText(),/3 replies from merged PRs were included.*2 replies matched after line numbers changed.*couldn’t check every line shift/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/inconsistent');
  assert.doesNotMatch(await context.innerText(),/line number/);
  await navigate(page,'reviews/none');
  await context.getByText(/No earlier PRs were checked/).waitFor();
  await navigate(page,'reviews/unstable');
  await context.getByText(/couldn’t verify older discussions/).waitFor();
  for (const id of ['bad','ineligible']){
    await navigate(page,'reviews/'+id);
    assert.doesNotMatch(await context.innerText(),/7 replies|merged PR/);
  }
  assert.equal(calls.length,0);
});

test('review outcome distinguishes files outside the PR, excerpts, and search requests',async t=>{
  const state=fixture();
  const coverage={paths:2,verified:2,parallel:true,started:2,planned:2,completed:2};
  const sources={searchable:710,changed:3,source:8,tests:2,testRoutes:2,docs:1,guidance:1,clipped:true,
    searchPlans:2,lookups:3,matched:2,includedLookups:1,earlierEnabled:true,earlier:4,
    suggestedLocations:8,chosenLocations:2,includedLocations:1,
    citations:{edits:9,source:2,tests:1,docs:1},
    files:{edited:2,source:3,tests:1,docs:2,lookupOnly:2,linkedEdits:2}};
  const run=previousReview(state,{findings:[],coverage,sources});
  state.runs=[run,
    {...run,id:'single',sources:{searchable:2,tests:2,testRoutes:1,searchPlans:1,lookups:1,matched:1,
      citations:{edits:1,source:0,tests:1,docs:0},
      files:{edited:0,source:0,tests:1,docs:0,lookupOnly:1}}},
    {...run,id:'edits',sources:{searchable:2100,changed:1,source:1,testRoutes:-1,searchPlans:1,searchUnavailable:1,
      files:{edited:1,source:0,tests:0,docs:0,linkedEdits:5}}},
    {...run,id:'empty',sources:{searchable:0,limited:true,files:{edited:0,source:0,tests:0,docs:0}}}];
  const {page,calls}=await session(t,{state,width:320});
  const context=page.getByRole('region',{name:'Supporting context'});
  const counts=context.locator('dl[aria-label="Files outside this PR"]');
  await navigate(page,'reviews/previous');
  await role(page,'2 of 2 paths verified').waitFor();
  await role(page,'Context from 6 other files').press('Enter');
  assert.ok(await context.evaluate(el=>document.activeElement===el));
  assert.match(await context.innerText(),/6 files outside this PR.*AI follow-up searches found 2/);
  assert.match(await context.innerText(),/extra lines from 2 edited files/);
  assert.match(await context.innerText(),/shared changes from 2 files across review groups/);
  assert.match(await context.innerText(),/4 earlier excerpts/);
  assert.match(await context.innerText(),/Reviewers cited 4 of 6 outside files in predictions about 9 edited lines\. Argus checked the references without running tests/);
  assert.deepEqual(await counts.locator('dd').allTextContents(),['3','1','2']);
  assert.equal(await context.getByText(/15 excerpts prepared/).isVisible(),false);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await context.getByText('15 excerpts and search details').press('Enter');
  await context.getByText(/15 excerpts prepared/).waitFor();
  await context.getByText(/traced 2 paths from tests to edits.*didn’t run the tests/).waitFor();
  await context.getByText(/suggested 8 locations outside this PR.*requested 2 by file and line.*included code for 1/).waitFor();
  await context.getByText(/2 of 3 lookups/).click();
  await context.getByText('Already included').waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  state.runs[0].sources.searchable=711;
  await role(page,'Refresh state').click();
  await context.getByText('711 searchable files').waitFor();
  await context.getByText('Already included').waitFor();
  await navigate(page,'reviews/single');
  await role(page,'Context from 1 other file').click();
  assert.match(await context.innerText(),/1 file outside this PR.*An AI follow-up search found it/);
  assert.match(await context.innerText(),/Reviewers cited 1 of 1 outside file in predictions about 1 edited line\./);
  assert.equal(await context.getByText(/2 excerpts prepared/).isVisible(),false);
  await context.getByText('2 excerpts and search details').click();
  await context.getByText(/traced 1 path from a test to an edit/).waitFor();
  await navigate(page,'reviews/edits');
  await role(page,'Context from edited files only').click();
  assert.equal(await counts.count(),0);
  await context.getByText(/All extra lines came from 1 edited file/).waitFor();
  assert.doesNotMatch(await context.innerText(),/shared changes|Argus traced/);
  await context.getByText(/No usable search response/).waitFor();
  await navigate(page,'reviews/empty');
  await role(page,'No extra files').click();
  assert.equal(await counts.count(),0);
  await context.getByText(/no extra excerpts.*exceeded search limits/).waitFor();
  assert.equal(calls.length,0);
});

test('outside files are never treated as cited without consistent counts',async t=>{
  const state=fixture();
  const files={edited:1,source:1,tests:1,docs:0};
  const cited={edits:1,source:1,tests:0,docs:0};
  const cases=[undefined,{},...[
    {edits:-1},{edits:'1'},{edits:1.5},{edits:1_000_001},{edits:0},{source:0},{tests:2},{docs:1},{source:-1}
  ].map(values=>({...cited,...values}))];
  state.runs=cases.map((citations,index)=>previousReview(state,{
    id:'refs'+index,findings:[],sources:{searchable:4,changed:2,source:1,tests:1,files,citations}
  }));
  const {page}=await session(t,{state});
  const context=page.getByRole('region',{name:'Supporting context'});
  for (const r of state.runs) {
    await navigate(page,'reviews/'+r.id);
    await role(page,'Context from 2 other files').click();
    await context.getByText(/2 files outside this PR/).waitFor();
    assert.doesNotMatch(await context.innerText(),/Reviewers cited/);
  }
});

test('an inconsistent file count falls back to the old excerpt summary',async t=>{
  const state=fixture();
  const files={edited:1,source:1,tests:0,docs:0};
  state.runs=[{source:0,tests:1},{edited:-1},{source:9},{edited:0},{lookupOnly:1},{docs:'1'},
    {source:3,lookupOnly:5}].map((values,index)=>previousReview(state,{
    id:'bad'+index,findings:[],sources:{searchable:4,changed:2,source:3,files:{...files,...values}}
  }));
  const {page}=await session(t,{state});
  const context=page.getByRole('region',{name:'Supporting context'});
  for (const r of state.runs) {
    await navigate(page,'reviews/'+r.id);
    await role(page,'Supporting context').waitFor();
    await context.getByText(/5 excerpts prepared/).waitFor();
    assert.doesNotMatch(await context.innerText(),/outside this PR|follow-up searches/);
  }
});

test('supporting context counts stay separate from path coverage and never infer use from a map',async t=>{
  const state=fixture();
  const coverage={paths:1,verified:1,parallel:true,started:1,planned:1,completed:1};
  const sources={searchable:12000,changed:2,source:8,tests:3,docs:1,guidance:2,limited:true,clipped:true,searchPlans:3,searchUnavailable:1,lookups:4,matched:2,
    earlierEnabled:true,earlier:1,earlierLimited:true,skippedLookups:1,searchIssue:'format',
    discussionEnabled:true,decisions:2,discussionLimited:true};
  const run=previousReview(state,{coverage,findings:[],sources,map:{files:5400}});
  state.runs=[run,{...run,id:'prior',sources:undefined},{...run,id:'none',sources:{searchable:0,earlierEnabled:true,discussionEnabled:true}},
    {...run,id:'bad',sources:{searchable:42,docs:-7}},
    {...run,id:'bad-guide',sources:{searchable:42,guidance:-1}},
    {...run,id:'fallback',sources:{searchable:12,source:3,searchPlans:1,searchUnavailable:1,searchIssue:'synthetic-prose',
      discussionEnabled:true,discussionUnavailable:true}},
    {...run,id:'invalid',sources:{searchable:12,searchPlans:1,lookups:1,matched:2}}];
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const context=page.getByRole('region',{name:'Supporting context'});
  await role(page,'Supporting context').click();
  assert.ok(await context.evaluate(el=>document.activeElement===el));
  await context.getByText(/16 excerpts prepared/).waitFor();
  assert.match(await context.innerText(),/2 excerpts from project guidance near the edits.*cannot change the merge rules/);
  assert.match(await context.innerText(),/12,000 searchable files/);
  assert.match(await context.innerText(),/2 of 4 lookups.*No usable search response for 1 pass/);
  assert.match(await context.innerText(),/required format or size.*skipped 1 unsupported request/);
  assert.match(await context.innerText(),/Source history added 1 earlier excerpt\. The history search reached its limit/);
  assert.match(await context.innerText(),/2 maintainer replies.*Some replies exceeded the context limit/);
  assert.match(await context.innerText(),/exceeded search limits.*selection fit/);
  assert.deepEqual(await context.locator('dd').allTextContents(),['2','8','3','3']);
  await page.getByRole('region',{name:'Review coverage'}).getByText('1 / 1').first().waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const [id,expected] of [['prior',0],['none',1],['bad',0],['bad-guide',0]]) {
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

test('timeout reports count verified passes and explain that another review starts over',async t=>{
  const state=fixture();
  const coverage={paths:3,verified:2,started:2,completed:1,planned:2,stop:'Argus reached the review time limit.',
    omissions:[{path:'docs/last.md',reason:'unverified'}]};
  state.runs=[previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]})];
  const {page,calls}=await session(t,{state,width:360});
  const dialog=await confirmReview(page);
  await dialog.getByText(/ran out of time.*starts over/).waitFor();
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await dialog.getByRole('link',{name:'Open report'}).click();
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await outcome.getByText(/Time limit reached.*couldn’t verify 1 file.*No rerun is required/).waitFor();
  await outcome.getByRole('button',{name:/2 of 3 paths verified.*View gaps/}).click();
  await page.getByRole('list',{name:'Paths without verified coverage'}).getByText('docs/last.md').waitFor();
  assert.match(await page.getByText('Passes verified',{exact:true}).locator('..').innerText(),/1 of 2/);
  assert.deepEqual(posts(calls),[[preview,{number:31}]]);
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

test('editing Astra passes retires the approval until a matching preview', async t => {
  const state = fixture();
  const prior = revision(31);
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
  const checks = dialog.getByRole('checkbox');
  const start = role(dialog,'Start review');
  const refresh = role(dialog,'Refresh preview');
  assert.equal(await limit.inputValue(),'1');
  assert.equal(await checks.count(),1);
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
  assert.deepEqual(await checks.evaluateAll(boxes => boxes.map(b => b.checked)),[false]);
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

test('privacy gaps explain which rule stopped the review without echoing input',async t=>{
  const state=fixture();
  const cases=[
    ['private_path','private/module.ts',/at this path/],
    ['file_type','schema.sql',/this file type/],
    ['boundary','src/widgets.ts',/where a private value ended/],
    ['additional_match','src/items.ts',/Other text still matched/],
    ['example','guide.md',/new Markdown files/],
  ];
  const omissions=cases.map(([cause,path])=>({path,cause,reason:'withheld',line:3,detail:'do not render'}));
  const coverage={paths:6,verified:1,started:1,planned:1,completed:1,excluded:5,withheld:5,omissions};
  state.runs=[previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]})];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  await page.getByRole('button',{name:/1 of 6 paths verified.*View gaps/}).click();
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  for (const [,path,message] of cases) {
    const item=list.getByRole('listitem').filter({hasText:path});
    await item.getByText(message).waitFor();
  }
  await page.getByText(/Retrying the same change won’t reveal hidden text/).waitFor();
  assert.doesNotMatch(await list.innerText(),/do not render/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(posts(calls),[]);
});

test('a withheld assignment links only a verified line on the reviewed commit',async t=>{
  const state=fixture();
  const name='sample/part #2/'+'a'.repeat(130)+'.ts';
  const omissions=[
    {path:name,reason:'withheld',line:23,cause:'assignment'},
    {path:'other.go',reason:'withheld',line:-1,cause:'do not render'},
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
  await page.getByText(/could read the file.*possible credential.*Check the diff locally.*Retrying/).waitFor();
  await list.getByText(/field appeared to set a password or token.*AI skipped this file/).waitFor();
  await list.getByText('Withheld by the privacy filter').waitFor();
  assert.doesNotMatch(await list.innerText(),/do not render/);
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

function usageState() {
  const state=fixture(),project=state.projects[0];
  Object.assign(state.system,{heimdallm:true,runtime:'file-only'});
  Object.assign(project,{models:['heimdallm/lyra/slot-1'],budget:7.25,timeoutMinutes:65,team:128});
  const past=(number,ago,seconds,options={})=>{
    const time=delta=>new Date(Date.now()-(ago*60+delta)*1000).toISOString();
    return {id:'r'+ago,projectId:project.id,repo:project.repo,number,models:project.models,
      createdAt:time(seconds+10),startedAt:time(seconds),finishedAt:time(0),status:'completed',
      head:number.toString(16).padEnd(40,'a'),base:'b'.repeat(40),baseRef:'main',team:128,depth:'standard',
      coverage:{parallel:true,paths:1,verified:1,planned:1,started:1,completed:1,binary:0,excluded:0},
      inputTokens:10000,outputTokens:550,costUsd:0.0000065,providerTurns:10,workers:8,
      findings:[],reason:'manual',...options};
  };
  const first=past(34,10,30);
  state.runs=[first,past(34,20,900),past(32,30,54,{costUsd:0.000002,providerTurns:12}),
    past(33,40,35,{costUsd:0.000004,inputTokens:15000})];
  return {state,past};
}

const size={files:1,commits:3,additions:37,deletions:0};
const previewSize=call=>call.target===preview ? {json:revision(31,{size})} : undefined;

test('approval shows GitHub size, audience and matched recent evidence before spending credits',async t=>{
  const {state,past}=usageState();
  const invalid=[
    {repo:'Atlas/client'},{projectId:'p2'},{models:[]},{models:['heimdallm/lyra/slot-3']},
    {team:8},{depth:'deep'},{panel:true},{discussionContext:true},{mergedDiscussions:true},{earlierCode:true},{restricted:true},
    {status:'partial'},{status:'failed'},{base:'broken'},{head:'0'.repeat(40)},{finishedAt:null},
    {coverage:{paths:1,verified:0,started:1}},{coverage:{paths:2,verified:2,started:1}},
    {number:31,head:'d'.repeat(40)},{number:0},{startedAt:null}
  ];
  state.runs.push(...invalid.map((extra,index)=>past(100+index,50+index,700,extra)));
  const {page,calls}=await session(t,{state,respond:previewSize});
  await page.evaluate(axe.source);
  const dialog=await confirmReview(page);
  const scope=dialog.getByRole('group',{name:'GitHub change size'});
  assert.match(await scope.innerText(),/1 changed file\s*3 commits\s*\+37\s*−0/);
  await dialog.getByText(/One pass uses 8 reviewers and 1 final check/).waitFor();
  assert.equal(await dialog.getByText(/groups related edits/).count(),0);
  await dialog.getByText('3 similar PRs · 35s median active time').click();
  const evidence=dialog.locator('.workload-evidence');
  assert.deepEqual(await evidence.locator('dd').allTextContents(),['1','10','10,550','$0.000004']);
  assert.match(await evidence.innerText(),/#34, #32, #33/);
  assert.doesNotMatch(await evidence.innerText(),/#31|#10\d/);
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  for (const width of [1300,320]) {
    await page.setViewportSize({width,height:760});
    await dialog.evaluate(el=>el.scrollTo(0,0));
    assert.deepEqual(await auditLayout(page),[]);
    const audience=await dialog.getByText('GitHub comments',{exact:true}).boundingBox();
    const footer=await dialog.locator('.revision-footer').boundingBox();
    assert.ok(audience.y+audience.height<footer.y);
  }
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await role(dialog,'Start review').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(posts(calls),[[preview,{number:31}],['/api/projects/p1/run',{permit:'synthetic-approval-31',number:31}]]);
});

test('approval can show one observation without implying a quote or a complete bill',async t=>{
  const {state,past}=usageState();
  state.runs=[past(99,2,1,{providerTurns:undefined,inputTokens:0,outputTokens:0,costUsd:0}),
    past(31,1,20,{head:'a'.repeat(40)})];
  const {page}=await session(t,{state,respond:previewSize});
  const dialog=await confirmReview(page);
  await dialog.getByText('1 similar PR · 1s active time').click();
  assert.deepEqual(await dialog.locator('.workload-evidence dt').allTextContents(),['Passes started']);
  const text=await dialog.locator('.attempt-usage').innerText();
  assert.match(text,/20s active.*1 pass.*10 provider turns.*\$0.000007 reported/);
  assert.doesNotMatch(text,/median|estimate/);
});

test('missing, zero or malformed file counts never imply planned coverage or price',async t=>{
  const {state}=usageState();
  const sizes=[undefined,{files:-1},{files:'1'},{files:0,commits:2},{files:2,commits:-1,additions:9}];
  const {page,calls}=await session(t,{state,respond:call=>call.target===preview ?
    {json:revision(31,{size:sizes.shift(),restricted:true,private:false,githubReports:true,githubThreads:true})}:undefined});
  for(let i=0;i<5;i++) {
    const dialog=await confirmReview(page);
    assert.equal(await dialog.locator('.workload-history').count(),0);
    assert.equal(await dialog.locator('.line-balance').count(),0);
    assert.equal(await dialog.locator('.change-size').count(),i<3?0:1);
    if(i===3) assert.match(await dialog.locator('.change-size').innerText(),/0 changed files/);
    assert.equal(await dialog.getByText(/groups related edits.*can add one pass/).count(),i===4?1:0);
    await dialog.getByText('Publicly visible',{exact:true}).waitFor();
    await role(dialog,'Cancel').click();
    await dialog.waitFor({state:'hidden'});
  }
  assert.equal(posts(calls).length,5);
});

test('change history shows prior edit counts apart from current excerpts on the matching review',async t=>{
  const state=fixture();
  const r=previousReview(state,{findings:[],sources:{searchable:42,changed:1,tests:2,together:1}});
  const source={path:'src/checkout.ts',edits:7},neighbor={path:'tests/ui/visit the shop.cjs',test:true,edits:5};
  r.map={head:r.head,base:r.base,files:5,patterns:{compared:12,broad:1,together:[{file:source,other:neighbor,shared:4}]}};
  state.runs=[r,{...r,id:'older',map:{...r.map,head:'c'.repeat(40)}},
    {...r,id:'wrong-count',sources:{...r.sources,together:12},map:{...r.map,patterns:{...r.map.patterns,broad:11}}}];
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const section=page.getByRole('region',{name:'Supporting context'});
  await section.getByText('Often changed together · 1').click();
  assert.match(await section.innerText(),/1 excerpt from files often edited/);
  assert.match(await section.innerText(),/4 of 7 edits/);
  assert.equal(await section.getByRole('link',{name:neighbor.path}).getAttribute('href'),
    'https://github.com/'+r.repo+'/blob/'+r.head+'/tests/ui/visit%20the%20shop.cjs');
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const id of ['older','wrong-count']) {
    await navigate(page,'reviews/'+id);
    await section.waitFor();
    assert.equal(await section.locator('.review-patterns').count(),0);
  }
  assert.doesNotMatch(await section.innerText(),/12 excerpts from files often edited/);
});

test('lookup reasons explain new excerpts without guessing about older or inconsistent runs',async t=>{
  const state=fixture();
  const data={searchable:521,source:11,tests:7,docs:3,changed:4,earlierEnabled:true,earlier:4,
    searchPlans:4,lookups:12,matched:6,includedLookups:3,repeatedLookups:1,unavailableLookups:1,limitedLookups:1,
    searchUnavailable:1,searchIssue:'format'};
  const legacy={searchable:18,source:1,searchPlans:2,lookups:4,matched:1};
  state.runs=[
    ['measured',data],['legacy',legacy],['bad',{...legacy,includedLookups:-1,unavailableLookups:4}],
    ['total',{...legacy,limitedLookups:4}],['text',{...legacy,includedLookups:'model-text'}],
    ['one',{searchable:1,searchPlans:1,lookups:1,includedLookups:1}],
    ['later',{...legacy,searchPlans:1,lookups:7,matched:6,readerLookups:3,readerMatches:2,repeatedLookups:1}],
    ['invented',{...legacy,readerLookups:2,readerMatches:2}],
    ['tooMany',{...legacy,searchPlans:1,readerLookups:5,lookups:8}],
    ['complete',{...legacy,matched:4}],
    ['more',{...legacy,suggestedLocations:2,chosenLocations:3}],
    ['over',{...legacy,suggestedLocations:25}],
    ['odd',{...legacy,suggestedLocations:1,chosenLocations:1,includedLocations:2}],
    ['none',{...legacy,suggestedLocations:1}]
  ].map(([id,sources])=>previousReview(state,{id,findings:[],sources}));
  const {page,calls}=await session(t,{state,width:320});
  const context=page.getByRole('region',{name:'Supporting context'});
  const list=context.getByRole('list',{name:'Lookups without new excerpts'});
  await navigate(page,'reviews/measured');
  const summary=context.getByText('6 of 12 lookups added new excerpts');
  await summary.waitFor();
  await context.getByText(/No usable search response for 1 pass/).waitFor();
  assert.equal(await list.isVisible(),false);
  await summary.press('Enter');
  await list.waitFor();
  assert.deepEqual(await list.locator('li strong').allTextContents(),['3','1','1','1']);
  assert.deepEqual(await list.locator('li b').allTextContents(),
    ['Already included','Repeated request','No eligible match','No room']);
  await context.getByText(/without the requested names/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await summary.press('Space');
  assert.equal(await list.isVisible(),false);
  await navigate(page,'reviews/later');
  await context.getByText('6 of 7 lookups added new excerpts').waitFor();
  await context.getByText(/Reviewers asked for 3 follow-up lookups\. 2 added code for the next round/).waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  for (const id of ['invented','tooMany']){
    await navigate(page,'reviews/'+id);
    assert.doesNotMatch(await context.textContent(),/lookups added|follow-up lookups/);
  }
  await navigate(page,'reviews/none');
  await context.getByText(/suggested 1 location outside this PR.*None were requested/).waitFor();
  for (const id of ['legacy','bad','total','text','complete','more','over','odd']){
    await navigate(page,'reviews/'+id);
    await context.getByText(/of 4 lookups added new excerpts/).waitFor();
    assert.equal(await context.locator('details.lookup-summary').count(),0);
    assert.doesNotMatch(await context.textContent(),/Already included|model-text|No room|suggested|file and line/);
  }
  await navigate(page,'reviews/one');
  await context.getByText('One lookup added no new context').click();
  assert.equal(await list.getByRole('listitem').count(),1);
  assert.equal(calls.length,0);
});

test('partial groups put the missed files and fixed reasons beside the decision',async t=>{
  const state=fixture();
  const {head}=revision(31),fork='5'.repeat(40);
  const omissions=[
    {path:'lib/set #1/limit.go',reason:'unverified',cause:'readers',source:head},
    {path:'src/removed.go',reason:'unverified',cause:'lead',source:fork},
    {path:'lib/'+'x'.repeat(120)+'.go',reason:'unverified',cause:'line',source:head}
  ];
  const coverage={parallel:true,paths:12,verified:9,planned:2,started:2,partialPasses:1,rejected:1,ballots:{valid:8},omissions};
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]});
  const full={...coverage,verified:12,rejected:0,completed:1,omissions:[]};
  state.runs=[run,{...run,id:'full',number:32,status:'completed',gateConclusion:'success',coverage:full}];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const result=page.getByRole('region',{name:'Review outcome'});
  const list=result.getByRole('list',{name:'Paths without verified coverage'});
  await list.waitFor();
  assert.deepEqual(await list.locator('span').allTextContents(),[
    'Too few independent reviewers checked this file','The final reviewer didn’t confirm this file','Argus couldn’t verify a cited line']);
  assert.equal(await list.getByRole('link').first().getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+head+'/lib/set%20%231/limit.go');
  assert.equal(await list.getByTitle('Open file before deletion').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+fork+'/src/removed.go');
  const report=page.getByRole('region',{name:'Review coverage'});
  assert.match(await report.getByText('Passes with results').locator('..').innerText(),/1 \/ 2/);
  await report.getByText('Kept verified results from 1 partial pass.').waitFor();
  assert.equal(await page.getByText('Passes verified',{exact:true}).count(),0);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/full');
  assert.equal(await list.count(),0);
  assert.match(await report.getByText('Passes with results').locator('..').innerText(),/2 \/ 2/);
  assert.match(await report.innerText(),/12 \/ 12/);
  assert.deepEqual(posts(calls),[]);
});

test('a failed final answer stays distinct from missing Git content',async t=>{
  const state=fixture();
  const coverage={parallel:true,paths:4,verified:1,planned:4,started:4,completed:1,rejected:3,
    finalFailures:1,finalRetries:2,finalRecovered:1,ballots:{valid:16},omissions:[
      {path:'src/cart.go',reason:'unverified',cause:'final',source:revision(31).head},
      {path:'src/price.go',reason:'unverified',cause:'wrong_path',source:revision(31).head},
      {path:'src/tax.go',reason:'unverified',cause:'panel',source:revision(31).head}]};
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]});
  state.runs=[run];
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const result=page.getByRole('region',{name:'Review outcome'});
  await result.getByText('Reviewers returned answers, but the final check failed',{exact:true}).waitFor();
  await result.getByText('Too few valid independent reviews to run the final check').waitFor();
  await result.getByText('The final reviewer named a different file. A new review can try again.').waitFor();
  const report=page.getByRole('region',{name:'Review coverage'});
  await report.getByText('Retried 2 final checks. 1 returned a complete answer.').waitFor();
  assert.match(await report.innerText(),/2 passes below requirements · 1 failed final check/);
  assert.doesNotMatch(await page.locator('body').innerText(),/Git couldn’t return|fetch the missing code/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

for (const [cause,message] of [
  ['search','The review stopped while looking for supporting code'],
  ['review','The independent review stopped before Argus could verify the answers'],
  ['outside_edit','Argus read the change, but a reviewer cited a line outside the reviewed edits.'],
  ['blank_quote','Argus read the change, but a reviewer cited a blank line.'],
  ['long_quote','Argus read the change, but a reviewer cited a line too long to quote.']
]) test('review gaps distinguish interruptions and citation errors · '+cause,async t=>{
  const state=fixture();
  const coverage={parallel:true,paths:2,verified:1,planned:2,started:2,completed:1,
    stop:'No further work was started.',
    omissions:[{path:'src/items.go',reason:'unverified',cause,source:revision(31).head}]};
  state.runs=[previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]})];
  const {page}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const result=page.getByRole('region',{name:'Review outcome'});
  await result.getByText(message,{exact:true}).waitFor();
  assert.doesNotMatch(await result.innerText(),/Git couldn’t return|fetch the missing code/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('gaps with missing labels or unknown diagnostics never invent a source link or a cause',async t=>{
  const state=fixture();
  const coverage={paths:5,verified:2,planned:1,started:1,partialPasses:1,omissions:[
    {path:'src/changed.go',reason:'unverified',source:'main',cause:'private error'},
    {path:'../outside',reason:'unverified',source:revision(31).head,cause:'line'}
  ]};
  state.runs=[previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]})];
  const {page,calls}=await session(t,{state,width:360});
  await navigate(page,'reviews/previous');
  await page.getByRole('button',{name:/2 of 5 paths verified.*View gaps/}).click();
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await list.getByText('Review did not verify this path').waitFor();
  assert.equal(await list.getByRole('link').count(),0);
  assert.doesNotMatch(await page.content(),/private error|outside\b.*unverified/);
  assert.deepEqual(posts(calls),[]);
});

function testLoss(state,changes={}) {
  return previousReview(state,{id:'routes',head:'7'.repeat(40),base:'4'.repeat(40),findings:[],
    checkDecision:{mode:'all',reason:'passed'},coverage:{paths:2,verified:2,planned:1,completed:1,started:1},
    lostTests:{base:'3'.repeat(40),files:2,outside:1,examples:[
      {path:'lib/price #1.ts',outside:true,route:['checks/cart.test.ts','cart.ts','lib/price #1.ts']},
      {path:'checkout.ts',route:['old/test.ts','cart.ts']}
    ]},...changes});
}

test('lost test links separate PR files from earlier paths on a phone',async t=>{
  const state=fixture();
  const current=testLoss(state);
  state.runs=[current];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/routes');
  const result=page.getByRole('region',{name:'Review outcome'});
  const card=result.locator('.lost-tests');
  const summary=card.locator(':scope > summary');
  await summary.press('Enter');
  assert.match(await summary.innerText(),/Lost test links.*2 files · 1 outside the diff/s);
  assert.match(await result.innerText(),/Merge check passed/);
  assert.doesNotMatch(await card.innerText(),/not tested|uncovered|coverage dropped|blocking/i);
  const prefix='https://github.com/'+current.repo+'/blob/';
  const base=prefix+current.lostTests.base+'/';
  const head=prefix+current.head+'/';
  assert.deepEqual(await card.getByRole('link').evaluateAll(links=>links.map(a=>a.href)),
    [head+'lib/price%20%231.ts',base+'checks/cart.test.ts',base+'cart.ts',base+'lib/price%20%231.ts',
      head+'checkout.ts',base+'old/test.ts',base+'cart.ts']);
  assert.equal(await card.getByRole('link',{name:'old/test.ts before this PR'}).count(),1);
  assert.equal(await role(card,'Copy scan command').count(),0);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('lost test links offer the exact full scan on a limited sample',async t=>{
  const state=fixture();
  const current=testLoss(state,{status:'partial',gateConclusion:'neutral'});
  current.lostTests.files=18;
  current.lostTests.examples[0].route[0]='test/'+'very-long-name'.repeat(14)+'.test.ts';
  state.runs=[current];
  const {page,calls}=await session(t,{state,width:320});
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined}));
  await navigate(page,'reviews/routes');
  const card=page.locator('.lost-tests');
  await card.locator(':scope > summary').click();
  await card.getByText('Showing 2 of 18 files.').waitFor();
  await role(card,'Copy scan command').click();
  const expected='argus scan --base '+current.lostTests.base+' --head '+current.head+' --html test-links-77777777.html';
  assert.equal(await card.locator('.command-source code').innerText(),expected);
  assert.equal(await page.evaluate(()=>window.getSelection().toString()),expected);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('lost test links reject malformed counts and unsafe or mismatched routes',async t=>{
  const state=fixture();
  const {lostTests,head}=testLoss(state);
  const [one]=lostTests.examples;
  state.runs=[{base:head},{base:'main'},{base:'3'.repeat(64)},{base:'0'.repeat(40)},
    {files:0},{files:1},{outside:3},{outside:0},{files:0.1},{examples:[null]},
    {examples:[one,one]},{examples:[{...one,path:'../up'}]},{examples:[{...one,route:['test.ts']}]},
    {examples:[{...one,route:['x.ts','../source.ts']}]},{examples:[{...one,route:['x.ts','x.ts']}]}]
    .map((bad,i)=>testLoss(state,{id:'bad'+i,number:i+1,lostTests:{...lostTests,...bad}}));
  const ok=testLoss(state,{id:'totals',lostTests:{...lostTests,examples:undefined}});
  state.runs.push(ok);
  const {page,calls}=await session(t,{state});
  for (const run of state.runs) {
    await navigate(page,'reviews/'+run.id);
    await page.getByRole('heading',{name:run.repo+' #'+run.number,exact:true}).waitFor();
    assert.equal(await page.locator('.lost-tests').count(),run===ok?1:0,run.id);
  }
  assert.deepEqual(calls,[]);
});

test('the sample follow-up shows a lost test path without requesting or publishing anything',async t=>{
  const {page,calls}=await session(t,{state:fixture(),width:350});
  await role(page,'Open navigation').click();
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.getByText('What changed after a push?',{exact:true}).click();
  await page.getByRole('link',{name:'Compare the two reviews'}).click();
  const result=page.getByRole('region',{name:'Review outcome'});
  await result.locator('.lost-tests > summary').press('Space');
  const route=result.locator('.lost-tests');
  assert.deepEqual(await route.locator('code').allTextContents(),[
    'src/orders/pricing.go','src/orders/service_test.go','src/orders/service.go','src/orders/pricing.go'
  ]);
  await result.locator('.review-update > summary').click();
  assert.equal(await result.locator('.review-update li').innerText(),'src/orders/service.go');
  assert.equal(await result.locator('.review-comparison a[href^="http"],.review-comparison button').count(),0);
  await result.getByRole('link',{name:'Previous report'}).click();
  await page.waitForURL(/#\/reviews\/run-40$/);
  await page.locator('.lost-tests').waitFor({state:'detached'});
  assert.deepEqual(calls,[]);
});

test('large or unsupported files explain the skipped part next to the outcome with links at the right commit',async t=>{
  const state=fixture();
  const fork='e'.repeat(40);
  const omissions=[
    {path:'removed/older.ts',reason:'size',source:fork},
    {path:'src/new file.ts',reason:'lines'},
    {path:'assets/shortcut',reason:'unsupported'}
  ];
  const coverage={paths:4,verified:1,started:1,planned:1,completed:1,overLimit:2,unsupported:1,excluded:3,omissions};
  const run=previousReview(state,{status:'partial',coverage,gateConclusion:'neutral',findings:[]});
  state.runs=[run,{...run,id:'diff',number:33,coverage:{...coverage,paths:2,overLimit:1,unsupported:0,excluded:1,
    omissions:[{path:'generated.ts',reason:'diff'}]}}];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const result=page.getByRole('region',{name:'Review outcome'});
  const list=result.getByRole('list',{name:'Paths without verified coverage'});
  await list.waitFor();
  assert.deepEqual(await list.locator('span').allTextContents(),[
    'File or PR exceeded the byte limit','Change exceeded the line limit','Unsupported file type, such as a symbolic link']);
  assert.equal(await list.getByTitle('Open file before deletion').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+fork+'/removed/older.ts');
  assert.equal(await list.getByTitle('Open file in the reviewed revision').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+run.head+'/src/new%20file.ts');
  assert.equal(await list.getByRole('link').count(),2);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/diff');
  await list.getByText('Git diff exceeded the review limit').waitFor();
  assert.deepEqual(posts(calls),[]);
});

test('a partially reviewed file links to the gap without implying it failed to load',async t=>{
  const state=fixture();
  const coverage={paths:1,verified:0,excluded:1,redacted:1,reviewedInPart:1,started:1,planned:1,completed:1,
    parallel:true,omissions:[{path:'lib/sample.ts',reason:'redacted',line:21,detail:'do not render'}]};
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]});
  const scoped=(id,cause)=>({...run,id,coverage:{...coverage,omissions:[{...coverage.omissions[0],cause}]}});
  state.runs=[run,{...run,id:'early',coverage:{...coverage,reviewedInPart:0}},scoped('tail','tail'),scoped('rows','rows'),scoped('blocks','blocks')];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await outcome.getByText(/Argus reviewed 1 file in part.*privacy filter/).waitFor();
  await outcome.getByRole('button',{name:/1 file reviewed in part.*View gaps/}).click();
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await list.getByText(/Possible credential hidden.*rest of the file locally/).waitFor();
  assert.equal(await list.getByRole('link').getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+run.head+'/lib/sample.ts#L21');
  assert.doesNotMatch(await page.locator('body').innerText(),/do not render|couldn’t verify 1 file|1 file unverified/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  for (const [id,message] of [['tail',/hid this line and everything after it/],['rows',/still see other edits/],['blocks',/whole declaration or code example starting here/]]) {
    await navigate(page,'reviews/'+id);
    await outcome.getByRole('button',{name:/1 file reviewed in part.*View gaps/}).click();
    await list.getByText(message).waitFor();
    assert.doesNotMatch(await list.innerText(),/do not render/);
    assert.deepEqual(await auditLayout(page),[]);
  }
  await navigate(page,'reviews/early');
  await outcome.getByRole('button',{name:/1 file unverified.*View gaps/}).waitFor();
  assert.doesNotMatch(await page.locator('body').innerText(),/reviewed 1 file in part/);
  assert.deepEqual(posts(calls),[]);
});

test('search includes on demand files and distinguishes oversized supporting code from review gaps',async t=>{
  const state=fixture();
  const coverage={paths:1,verified:1,parallel:true,started:1,completed:1,planned:1};
  const sources={searchable:12503,onDemand:1859,partlySearchable:2,source:3,limited:true,oversized:1,missingObjects:2};
  const run=previousReview(state,{coverage,findings:[],sources});
  state.runs=[run,{...run,id:'untrusted',sources:{...sources,onDemand:25000,partlySearchable:13000,oversized:'hidden text',missingObjects:-1}}];
  const {page}=await session(t,{state,width:320});
  const context=page.getByRole('region',{name:'Supporting context'});
  await navigate(page,'reviews/previous');
  await context.getByText('12,503 searchable files').waitFor();
  assert.match(await context.innerText(),/1,859 files Argus can read on demand/);
  assert.match(await context.innerText(),/hid potentially sensitive lines in 2 files outside the changes/);
  assert.match(await context.innerText(),/skipped 1 file over 8 MiB/);
  assert.match(await context.innerText(),/Git couldn’t supply 2 files for the search/);
  await page.getByRole('region',{name:'Review coverage'}).getByText('1 / 1').first().waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/untrusted');
  await context.getByText(/Some files exceeded search limits/).waitFor();
  assert.doesNotMatch(await context.innerText(),/on demand|hidden text|sensitive lines/);
});

test('a missing Git object can be retried and an oversized line explains the limit',async t=>{
  const state=fixture();
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',findings:[]});
  const gap={paths:2,verified:1,excluded:1,started:1,planned:1,completed:1,parallel:true};
  const path='lib/total.ts';
  state.runs=[{...run,coverage:{...gap,missing:1,omissions:[{path,reason:'missing'}]}},
    {...run,number:32,id:'long',coverage:{...gap,overLimit:1,omissions:[{path,reason:'wide'}]}}];
  const {page,calls}=await session(t,{state,width:320});
  await navigate(page,'reviews/previous');
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await outcome.getByText(/retry the review to fetch the missing code/).waitFor();
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await list.getByText(/Git listed this file/).first().waitFor();
  assert.equal(await list.getByRole('link').first().getAttribute('href'),'https://github.com/Lyra/merchant/blob/'+run.head+'/'+path);
  await navigate(page,'reviews/long');
  await list.getByText(/One required line is too long/).first().waitFor();
  assert.doesNotMatch(await outcome.innerText(),/fetch the missing code/);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(posts(calls),[]);
});

test('images and PDFs point to the preview and never hide a second kind of gap',async t=>{
  const state=fixture();
  const {head}=revision(31);
  const coverage={paths:3,verified:1,started:1,completed:1,planned:1,binary:2,excluded:0,previewFiles:2,
    omissions:[{path:'ui/banner.PNG',reason:'binary',cause:'image',source:head},{path:'guide.PDF',reason:'binary',cause:'pdf',source:head}]};
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]});
  state.runs=[run,{...run,id:'mixed',number:32,...revision(32),coverage:{...coverage,paths:4,excluded:1,missing:1}}];
  const {page,calls}=await session(t,{state,width:320});
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await navigate(page,'reviews/previous');
  await outcome.getByText(/skipped 2 binary files.*previews in Files changed/).first().waitFor();
  assert.doesNotMatch(await outcome.innerText(),/couldn’t verify|fetch the missing code/);
  const list=outcome.getByRole('list',{name:'Paths without verified coverage'});
  await list.getByText(/cropping and color/).waitFor();
  await list.getByText(/page count and layout/).waitFor();
  assert.equal(await list.getByRole('link').first().getAttribute('href'),'https://github.com/Lyra/merchant/blob/'+head+'/ui/banner.PNG');
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/mixed');
  await outcome.getByText(/couldn’t verify 3 files/).waitFor();
  assert.doesNotMatch(await outcome.innerText(),/names suggest images or PDFs/);
  assert.deepEqual(posts(calls),[]);
});

test('desktop metadata is explained without hiding other gaps or implying a Git failure',async t=>{
  const state=fixture();
  const coverage={paths:9,verified:2,started:1,completed:1,planned:1,binary:7,excluded:0,desktopFiles:7,
    omissions:[{path:'assets/.DS_Store',reason:'binary',cause:'finder'},{path:'Thumbs.db',reason:'binary',cause:'thumbnails'}]};
  const run=previousReview(state,{status:'partial',gateConclusion:'neutral',coverage,findings:[]});
  state.runs=[run,{...run,id:'mixed',number:32,...revision(32),coverage:{...coverage,desktopFiles:6}}];
  const {page,calls}=await session(t,{state,width:320});
  const outcome=page.getByRole('region',{name:'Review outcome'});
  await navigate(page,'reviews/previous');
  await outcome.getByText(/skipped 7 binary files.*desktop metadata.*belong/).first().waitFor();
  assert.doesNotMatch(await outcome.innerText(),/couldn’t verify|fetch the missing code/);
  await outcome.getByRole('button',{name:/View gaps/}).click();
  const list=page.getByRole('list',{name:'Paths without verified coverage'});
  await list.getByText(/macOS folder settings/).waitFor();
  await list.getByText(/Windows thumbnail cache/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await navigate(page,'reviews/mixed');
  await outcome.getByText(/couldn’t verify 7 files/).waitFor();
  assert.doesNotMatch(await outcome.innerText(),/desktop metadata/);
  assert.deepEqual(posts(calls),[]);
});

for (const partial of [false,true]) {
  test('a verified test sample offers one full PR command with '+(partial?'gaps':'the test list')+' first',async t=>{
    const state=fixture();
    const base='b'.repeat(40),head='a'.repeat(40);
    const testFocus={base,head,tests:3,edits:2,outside:1};
    state.runs=[previousReview(state,{base,head,findings:[],testFocus,
      coverage:{paths:5,verified:partial?4:5,withheld:partial?1:0,started:1,planned:1},
      ...(partial?{status:'partial',gateConclusion:'neutral'}:{})})];
    const {page,calls}=await session(t,{state,width:partial?320:1240});
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
      writeText:async text=>{window.copied=text;}
    }}));
    await navigate(page,'reviews/previous');
    const local=page.locator('.outcome .linked-tests');
    await local.getByText('Tests for this PR').press('Enter');
    assert.match(await local.textContent(),/3 test files linked to 2 edited files/);
    assert.match(await local.textContent(),/1 test file is outside this PR/);
    assert.equal(await page.locator('.commit-report').count(),0);
    const command='argus check --base '+base+' --head '+head;
    await role(local,partial?'Copy local check':'Copy test command').click();
    assert.equal(await page.evaluate(()=>window.copied),command+(partial?'':' --tests=first'));
    await role(local,partial?'Test list':'Summary').press('Space');
    await role(local,partial?'Copy test command':'Copy local check').click();
    assert.equal(await page.evaluate(()=>window.copied),command+(partial?' --tests=first':''));
    assert.equal(await local.locator('.local-command').count(),1);
    assert.deepEqual(calls,[]);
    await page.evaluate(axe.source);
    assert.deepEqual(await auditLayout(page),[]);
  });
}

test('stale and impossible test samples leave the original local check available',async t=>{
  const state=fixture();
  const base='b'.repeat(40),head='a'.repeat(40);
  state.runs=[{head:base},{tests:5},{edits:0},{outside:-1}].map((delta,i)=>
    previousReview(state,{id:'review'+i,base,head,findings:[],number:31+i,
      coverage:{paths:3,verified:3},testFocus:{base,head,tests:1,edits:2,outside:0,...delta}}));
  const {page}=await session(t,{state});
  for (const r of state.runs) {
    await navigate(page,'reviews/'+r.id);
    assert.equal(await page.locator('.linked-tests').count(),0);
    assert.equal(await page.locator('.commit-report').count(),1);
  }
});
