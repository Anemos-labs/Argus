const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,project,role,link,heading,revision,session,navigate,auditLayout} = require('./browser.cjs');

function statuses() {
  const state=fixture();
  state.system.pullStatus=true;
  const createdAt=new Date().toISOString();
  state.runs=[4,5,6,7].map(number=>({
    number,id:'r'+number,projectId:'p1',repo:state.projects[0].repo,depth:'deep',team:8,status:'partial',
    createdAt,startedAt:createdAt,finishedAt:createdAt,head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',
    findings:[],gateConclusion:'action_required'
  }));
  return state;
}

test('GitHub pull status independently updates an unchanged dashboard and its history filters',async t=>{
  const state=statuses();
  const {page,calls}=await session(t,{state,respond:call=>{
    assert.equal(call.target,'/api/projects/p1/pull-status');
    assert.equal(call.method,'GET');
    return {json:{pulls:state.runs.map(({number,base,head,baseRef})=>({
      number,base,baseRef,head:number===6?'c'.repeat(40):head,
      state:({4:'merged',5:'closed'})[number]||'open'
    }))}};
  }});
  const queue=page.getByRole('region',{name:'Review queue'});
  await queue.getByText('Lyra/merchant #4',{exact:true}).waitFor({state:'hidden'});
  await page.locator('.runs-table .pr-state').filter({hasText:'PR open'}).first().waitFor();
  assert.equal(await queue.locator('a.triage-report').count(),1);
  await navigate(page,'reviews');
  const rows=page.locator('.runs-table tbody tr');
  await rows.first().waitFor();
  assert.equal(await rows.count(),1);
  await role(page,'Closed & merged').click();
  assert.equal(await rows.count(),2);
  await page.getByText('PR merged',{exact:true}).waitFor();
  await page.getByText('PR closed',{exact:true}).waitFor();
  await role(page,'All history').click();
  assert.equal(await rows.count(),4);
  await page.getByText('Outdated revision',{exact:true}).waitFor();
  assert.equal(calls.length,1);
});

test('a failed status read preserves actionable runs and never makes a review decision',async t=>{
  const state=statuses();
  const {page,calls}=await session(t,{state,respond:()=>({status:502,json:{error:'Unavailable'}})});
  const queue=page.getByRole('region',{name:'Review queue'});
  await queue.getByText('PR status unknown',{exact:true}).first().waitFor();
  assert.equal(await queue.locator('a.triage-report').count(),4);
  assert.equal(calls.filter(call=>call.method==='POST').length,0);
});

test('a slow GitHub read and an older clean result never create tasks in the queue',async t=>{
  const state=statuses();
  const base={...state.runs[0],status:'completed',gateConclusion:'success'};
  state.runs=Array.from({length:53},(_,i)=>({...base,id:'pr'+i,number:i+13}));
  state.runs[45].gateConclusion='failure';
  let finish;
  const {page,calls}=await session(t,{state,width:320,respond:()=>new Promise(resolve=>{finish=resolve;})});
  const queue=page.getByRole('region',{name:'Review queue'});
  await queue.getByText('Checking GitHub…').waitFor();
  assert.equal(await queue.locator('a.triage-report').count(),0);
  assert.doesNotMatch(await queue.innerText(),/unknown|No queue entries/);
  finish({json:{pulls:state.runs.slice(1).map(({number,base,head,baseRef})=>({
    number,base,head,baseRef,state:number===58?'open':'merged'
  }))}});
  await queue.getByText('Lyra/merchant #58').waitFor();
  await queue.getByText(/GitHub status unavailable for 1 PR/).waitFor();
  assert.equal(await queue.locator('a.triage-report').count(),1);
  await navigate(page,'reviews');
  await role(page,'Closed & merged').click();
  await page.getByText('PR merged',{exact:true}).first().waitFor();
  assert.equal(calls.length,1);
});

test('unknown status alone leaves one notice and a link to the saved reviews',async t=>{
  const state=statuses();
  for(const r of state.runs) Object.assign(r,{status:'completed',gateConclusion:'success'});
  const {page}=await session(t,{state,respond:()=>({status:502,json:{error:'Unavailable'}})});
  const queue=page.getByRole('region',{name:'Review queue'});
  await queue.getByText(/GitHub status unavailable for 4 PRs/).waitFor();
  assert.equal(await queue.locator('a.triage-report').count(),0);
  assert.equal(await link(queue,'Review history').getAttribute('href'),'#/reviews?scope=all');
  assert.doesNotMatch(await queue.innerText(),/No queue entries|No current PR/);
});

function openPull(number,changes={}) {
  return {number,head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',draft:false,
    title:'Update delivery estimates',updatedAt:'2026-01-12T18:00:00Z',...changes};
}
const openRow=(page,ref)=>page.locator('.pull-queue-row').filter({hasText:ref});
const lists=calls=>calls.filter(c=>c.target.endsWith('/pulls')).map(c=>c.target);

function watched(p,watch={}) {
  return {...p,automatic:true,polling:true,watchStatus:{reason:'current',baseline:true,
    lastSuccess:new Date().toISOString(),nextDue:new Date(Date.now()+180000).toISOString(),...watch}};
}

test('Open PRs explains the next check, draft and seen heads without starting a review',async t=>{
  const state=fixture();
  state.system.runtime='file-only';
  state.projects[0]=watched(state.projects[0]);
  const pulls=[openPull(31),openPull(32,{draft:true}),openPull(33,{draft:true,reviewStart:'recorded'}),
    openPull(34,{reviewStart:'preview'}),openPull(35,{reviewStart:'started'}),
    openPull(36,{reviewStart:'recorded'}),openPull(37,{reviewStart:'recorded'})];
  state.runs=[{...statuses().runs[0],number:36,status:'completed',gateConclusion:'success'},
    {...statuses().runs[1],number:37,status:'running',finishedAt:null}];
  const {page,calls}=await session(t,{state,width:360,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:revision(33,{draft:true,head:'d'.repeat(40)})};
    return {json:{partial:false,pulls}};
  }});
  await link(page,'Open PRs').click();
  const row=n=>openRow(page,'Lyra/merchant #'+n);
  await row(31).getByText('Watching').waitFor();
  await row(31).getByText(/Next check around/).waitFor();
  await row(33).getByText('Manual start').waitFor();
  await row(32).getByText(/Ready for review/).waitFor();
  await row(33).getByText(/already saw this commit/).waitFor();
  await row(34).getByText(/confirm automatic access/).waitFor();
  await row(35).getByText(/already started/).waitFor();
  await row(36).getByText('Check passed').waitFor();
  await row(37).getByText('Running').waitFor();
  for (const n of [36,37]) assert.doesNotMatch(await row(n).innerText(),/already saw|manual/i);
  await openRow(page,'Atlas/client #32').getByText('Automatic reviews are off.').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.length,2);
  await role(row(33),'Preview review').click();
  const confirm=page.getByRole('dialog',{name:'Confirm review'});
  await confirm.getByText(/Ready for review/).waitFor();
  assert.doesNotMatch(await confirm.innerText(),/already saw/);
  assert.equal(await role(confirm,'Start review').isDisabled(),true);
  assert.deepEqual(calls.slice(2),[{method:'POST',target:'/api/projects/p1/preview',data:{number:33}}]);
});

test('Check locally works without a provider and follows the visible list until refresh',async t=>{
  const state=fixture();
  state.projects=state.projects.slice(0,1);
  state.system.engine=false;
  let head='c'.repeat(40);
  const {page,calls}=await session(t,{state,width:320,respond:()=>({json:{partial:false,pulls:[
    openPull(42,{head,draft:true,title:'Choice of currency',baseRef:'release.example'}),
    openPull(7,{head:'0'.repeat(40)})]}})});
  await link(page,'Open PRs').click();
  const row=openRow(page,'Lyra/merchant #42');
  const local=role(row,'Check locally');
  const dialog=page.getByRole('dialog',{name:'Check locally'});
  await local.waitFor();
  assert.equal(await role(row,'Preview review').count(),0);
  assert.equal(await role(openRow(page,'Lyra/merchant #7'),'Check locally').count(),0);
  head='d'.repeat(40);
  await local.press('Enter');
  const command='argus check --base '+'b'.repeat(40)+' --head ';
  await dialog.getByText('Lyra/merchant #42').waitFor();
  assert.equal(await dialog.locator('.local-command code').textContent(),command+'c'.repeat(40));
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  assert.ok(await local.evaluate(el=>el===document.activeElement));
  assert.equal(calls.length,1);
  await role(page,'Refresh list').click();
  await row.getByText('dddddddd').waitFor();
  await local.click();
  assert.equal(await dialog.locator('.local-command code').textContent(),command+head);
  assert.deepEqual(calls.map(c=>[c.method,c.target]),Array(2).fill(['GET','/api/projects/p1/pulls']));
});

test('Open PRs distinguishes the first check, daily allowance, incomplete checks and GitHub events',async t=>{
  const state=fixture();
  state.system.runtime='file-only';
  state.projects=[watched(state.projects[0],{baseline:false}),watched(state.projects[1],{reason:'incomplete'}),
    {...watched(project('Atlas/ops','p3')),automaticUsage:{used:4,pending:0,limit:4,blocked:true,resetAt:'2027-01-04T00:00:00Z'}},
    {...project('Lyra/site','p4'),automatic:true},{...project('Lyra/public','p5'),private:false}];
  const {page,calls}=await session(t,{state,respond:()=>({json:{partial:false,pulls:[openPull(21),openPull(22,{draft:true})]}})});
  await link(page,'Open PRs').click();
  await openRow(page,'Lyra/merchant #21').getByText(/first check skips existing/).waitFor();
  await openRow(page,'Lyra/merchant #22').getByText(/Wait for the first check/).waitFor();
  await openRow(page,'Atlas/client #21').getByText(/missed some PRs/).waitFor();
  await openRow(page,'Atlas/ops #21').getByText('Daily limit reached',{exact:true}).waitFor();
  await openRow(page,'Atlas/ops #21').getByText(/00:00 UTC/).waitFor();
  assert.equal(await role(openRow(page,'Atlas/ops #21'),'Preview review').isDisabled(),false);
  await openRow(page,'Lyra/site #21').getByText(/A new push/).waitFor();
  await openRow(page,'Lyra/public #22').getByText(/Public PRs need your approval/).waitFor();
  assert.equal(lists(calls).length,5);
  assert.equal(calls.length,5);
});

test('Run review explains waiting before approval and never treats a list hint as a permit',async t=>{
  const state=fixture();
  state.system.runtime='file-only';
  state.projects=[watched(state.projects[0])];
  const {page,calls}=await session(t,{state,respond:()=>({json:{partial:false,pulls:[
    openPull(33,{reviewStart:'recorded'}),openPull(34,{draft:true})]}})});
  await role(page,'Run review').click();
  const dialog=page.getByRole('dialog',{name:'Run review'});
  await dialog.getByText(/already saw this commit/).waitFor();
  await dialog.getByText(/Ready for review/).waitFor();
  await dialog.getByRole('button',{name:/#33/}).click();
  assert.equal(calls.length,1);
  assert.equal(calls[0].method,'GET');
});

test('Open PRs discovers work across enabled projects and previews the latest revision only on demand',async t=>{
  const state=fixture();
  state.projects.push({...project('Elsewhere/disabled','p3'),enabled:false});
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target.endsWith('/preview')) return {json:revision(80,{head:'c'.repeat(40)})};
    if (call.target.endsWith('/run')) {
      state.runs=[{...statuses().runs[0],number:80,status:'queued',head:'c'.repeat(40),gateConclusion:''}];
    }
    if (call.target.endsWith('/pulls')) return {json:{partial:false,pulls:[
      openPull(80,{title:call.target.includes('/p1/')?'<b>Change order</b>':'New invoice view'})]}};
  }});
  await navigate(page,'reviews');
  await link(page,'Open PRs').waitFor();
  assert.deepEqual(lists(calls),[]);
  await link(page,'Open PRs').click();
  const row=openRow(page,'Lyra/merchant #80');
  await row.getByText('<b>Change order</b>').waitFor();
  await openRow(page,'Atlas/client #80').waitFor();
  assert.equal(await row.locator('b').count(),0);
  assert.deepEqual(lists(calls).sort(),['/api/projects/p1/pulls','/api/projects/p2/pulls']);
  assert.equal(await row.locator('a[target=_blank]').getAttribute('href'),'https://github.com/Lyra/merchant/pull/80');
  await page.getByLabel('Search open PRs').fill('https://github.com/Lyra/merchant/pull/80/files');
  assert.equal(await page.locator('.pull-queue-row').count(),1);
  assert.equal(page.url().endsWith('#/reviews?view=open'),true);
  assert.equal(calls.length,2);
  await role(row,'Preview review').click();
  const confirm=page.getByRole('dialog',{name:'Confirm review'});
  await confirm.getByText(/changed since your last view/).waitFor();
  assert.equal(await role(confirm,'Start review').isDisabled(),true);
  assert.deepEqual(calls.slice(2),[{method:'POST',target:'/api/projects/p1/preview',data:{number:80}}]);
  await confirm.getByLabel(/I approve reviewing PR/).check();
  await role(confirm,'Start review').click();
  await confirm.waitFor({state:'hidden'});
  await link(row,'View queued job').waitFor();
  await row.getByText('Different revision').waitFor();
  assert.equal(await page.getByLabel('Search open PRs').inputValue(),'https://github.com/Lyra/merchant/pull/80/files');
  await page.waitForFunction(()=>document.activeElement.textContent==='View queued job');
  assert.deepEqual(calls.slice(3),[{method:'POST',target:'/api/projects/p1/run',data:{number:80,permit:'synthetic-approval-80'}}]);
});

test('Open PRs distinguishes exact revisions, new commits, target changes and existing PR jobs',async t=>{
  const state=fixture();
  const pulls=[openPull(1),openPull(2,{baseRef:'trunk'}),openPull(3,{head:'c'.repeat(40)}),
    openPull(4,{base:'d'.repeat(40)}),openPull(5),openPull(6),openPull(7,{draft:true}),openPull(8),openPull(9),openPull(10)];
  const run=(number,fields={})=>({...statuses().runs[0],number,id:'review-'+number,status:'completed',gateConclusion:'success',...fields});
  state.runs=[run(1),run(2),run(3),run(4),run(5,{status:'running',head:'',base:'',gateConclusion:''}),
    run(6,{gateConclusion:'failure'}),run(7),run(8,{status:'partial',gateConclusion:'action_required'}),
    run(9,{repo:'Lyra/retired'}),run(10,{supplyChain:[{name:'Build'}],gateConclusion:'success'})];
  const {page,calls}=await session(t,{state,respond:({target})=>({json:{partial:false,pulls:target.includes('/p1/')?pulls:[openPull(1)]}})});
  await link(page,'Open PRs').click();
  const row=n=>page.locator('.pull-queue-row').filter({has:page.getByText('Lyra/merchant #'+n,{exact:true})});
  await openRow(page,'Atlas/client #1').getByText('No saved review').waitFor();
  for (const [i,label] of ['Check passed','Target branch changed','Head changed','Base changed','Running',
    'Check failed','Draft','Partial coverage','No saved review','Check passed'].entries()) {
    await row(i+1).getByText(label,{exact:true}).waitFor();
  }
  for (const n of [2,3,4,9]) assert.equal(await row(n).getByText('Check passed').count(),0);
  assert.equal(await role(row(5),'Preview review').count(),0);
  await page.getByRole('button',{name:/^Needs review/}).click();
  assert.equal(await page.locator('.pull-queue-row').count(),5);
  const search=page.getByLabel('Search open PRs');
  await search.fill('merchant #2');
  await link(row(2),'Earlier report').click();
  await link(page,'Open PRs').click();
  assert.equal(await search.inputValue(),'merchant #2');
  assert.equal(await page.locator('.pull-queue-row').count(),1);
  assert.equal(await link(row(2),'Earlier report').evaluate(node=>node===document.activeElement),true);
  assert.equal(calls.length,2);
});

test('Open PRs is serial and bounded, keeps successes on failure and loads a chosen project directly',async t=>{
  const state=fixture();
  state.projects=Array.from({length:8},(_,i)=>project('Atlas/project'+i,'p'+i));
  let pass=false,active=0,peak=0;
  const {page,calls}=await session(t,{state,respond:async ({target})=>{
    if (!target.endsWith('/pulls')) return;
    peak=Math.max(peak,++active);
    await new Promise(resolve=>setTimeout(resolve,25));
    active--;
    if (!pass && target.includes('/p1/')) return {status:502,json:{error:'Unavailable.'}};
    const partial=target.includes('/p2/');
    return {json:{partial,pulls:partial?[]:[openPull(3)]}};
  }});
  await link(page,'Open PRs').click();
  const more=role(page,'Load 3 more projects');
  await more.waitFor();
  assert.equal(peak,1);
  assert.equal(lists(calls).length,5);
  assert.equal(await page.locator('.pull-queue-row').count(),3);
  await page.getByText(/Atlas\/project2.*partial/i).waitFor();
  pass=true;
  await role(page,'Retry Atlas/project1').click();
  await openRow(page,'Atlas/project1 #3').waitFor();
  assert.equal(lists(calls).length,6);
  const selection=page.getByLabel('Filter open PRs by project');
  await selection.selectOption('p7');
  await role(page,'Load project').click();
  await openRow(page,'Atlas/project7 #3').waitFor();
  assert.deepEqual(lists(calls).slice(6),['/api/projects/p7/pulls']);
  await selection.selectOption('');
  await role(page,'Load 2 more projects').click();
  await openRow(page,'Atlas/project6 #3').waitFor();
  assert.equal(await page.locator('.pull-queue-row').count(),7);
  assert.equal(lists(calls).length,9);
  assert.equal(peak,1);
});

test('Open PRs never calls a failed, truncated, stopped or throttled list empty',async t=>{
  const state=fixture();
  let mode='throttled',release;
  const {page,calls}=await session(t,{state,respond:async ({target})=>{
    if (!target.endsWith('/pulls')) return;
    if (mode==='throttled') return {status:429,headers:{'Retry-After':'34'},json:{}};
    if (mode==='hold') return new Promise(resolve=>{release=()=>resolve({json:{partial:false,pulls:[openPull(17)]}})});
    if (mode==='malformed') return {json:{pulls:[openPull(1,{head:'cafe'})],partial:false}};
    return {json:{partial:mode==='partial',pulls:[]}};
  }});
  await link(page,'Open PRs').click();
  const none=heading(page,'No open PRs');
  await page.getByText(/Try again in 34 seconds/).waitFor();
  assert.equal(lists(calls).length,1);
  assert.equal(await none.count(),0);
  mode='partial';
  await role(page,'Refresh list').click();
  await page.getByText(/Atlas\/client.*partial/i).waitFor();
  assert.equal(await none.count(),0);
  mode='malformed';
  await role(page,'Refresh list').click();
  await role(page,'Retry Atlas/client').waitFor();
  assert.equal(await none.count(),0);
  mode='hold';
  await Promise.all([page.waitForRequest(/\/pulls$/),role(page,'Refresh list').click()]);
  await role(page,'Stop loading').click();
  await page.getByText(/Loading stopped/).waitFor();
  assert.equal(await none.count(),0);
  const count=lists(calls).length;
  mode='empty';
  release();
  await role(page,'Refresh list').click();
  await none.waitFor();
  assert.equal(lists(calls).length,count+2);
  assert.equal(await openRow(page,'#17').count(),0);
});

test('Open PRs keeps a read-only sample and useful keyboard navigation on a narrow screen',async t=>{
  const {page,calls}=await session(t,{width:320,signedIn:false});
  await role(page,'Explore sample data').click();
  await page.getByText('Sample data · Read-only').waitFor();
  await link(page,'Open PRs').click();
  await heading(page,'Open PRs').waitFor();
  await page.getByText('No saved review',{exact:true}).first().waitFor();
  assert.equal(await role(page,'Preview review').count(),0);
  assert.equal(await page.locator('main a[target=_blank]').count(),0);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.getByRole('button',{name:/^Drafts/}).press('Enter');
  await page.getByText('Draft',{exact:true}).first().waitFor();
  assert.deepEqual(calls,[]);
});

test('Open PRs drops in-flight titles on organization or policy changes without refreshing in the background',async t=>{
  let release;
  const state=fixture();
  const {page,calls}=await session(t,{state,respond:async ({target})=>{
    if (target==='/api/projects/p1/pulls') return new Promise(resolve=>{
      release=()=>resolve({json:{partial:false,pulls:[openPull(15,{title:'Other organization'})]}});
    });
    if (target.endsWith('/pulls')) return {json:{partial:false,pulls:[openPull(90)]}};
  }});
  await Promise.all([page.waitForRequest(/p1\/pulls$/),link(page,'Open PRs').click()]);
  await page.getByLabel('Search open PRs').fill('other');
  await page.getByLabel('Organization').selectOption('Atlas');
  await openRow(page,'Atlas/client #90').waitFor();
  release();
  assert.equal(await page.getByLabel('Search open PRs').inputValue(),'');
  await page.locator('#refresh').click();
  await page.waitForFunction(()=>!document.querySelector('#refresh').hasAttribute('aria-busy'));
  await openRow(page,'Atlas/client #90').waitFor();
  assert.equal(await page.getByText('Other organization').count(),0);
  assert.equal(lists(calls).length,2);
  state.projects[1].policyRevision='updated';
  await page.locator('#refresh').click();
  await page.getByText(/Project access changed/).waitFor();
  assert.equal(await openRow(page,'Atlas/client #90').count(),0);
  assert.equal(lists(calls).length,2);
  await role(page,'Refresh list').click();
  await openRow(page,'Atlas/client #90').waitFor();
  assert.equal(lists(calls).length,3);
});

test('Open PRs keeps approval manual, survives back while loading and cannot reopen a dismissed preview',async t=>{
  let release,finish;
  const state=fixture();
  state.projects[0].private=false;
  state.system.runtime='file-only';
  const {page,calls}=await session(t,{state,respond:async ({target})=>{
    if (target.endsWith('/preview')) return new Promise(resolve=>{
      finish=()=>resolve({json:revision(13,{private:false,restricted:true})});
    });
    if (target==='/api/projects/p2/pulls') return new Promise(resolve=>{
      release=()=>resolve({json:{partial:false,pulls:[openPull(14)]}});
    });
    if (target.endsWith('/pulls')) return {json:{partial:false,pulls:[openPull(13)]}};
  }});
  await link(page,'Open PRs').click();
  const row=openRow(page,'Lyra/merchant #13');
  await row.getByText(/Public.*approval/i).waitFor();
  await Promise.all([page.waitForRequest(/\/preview$/),role(row,'Preview review').click()]);
  await page.getByRole('dialog',{name:'Checking revision'}).waitFor();
  await page.keyboard.press('Escape');
  await page.getByRole('dialog').waitFor({state:'hidden'});
  finish();
  await page.goBack();
  await heading(page,'Review overview').waitFor();
  release();
  await page.locator('#refresh').click();
  assert.equal(await page.getByRole('dialog').count(),0);
  assert.equal(calls.filter(c=>c.method==='POST').length,1);
  assert.equal(await page.locator('.pull-queue-row').count(),0);
});

test('Open PRs keeps earlier discussions in view, excludes archived results and explains blocked actions',async t=>{
  const state=fixture();
  state.system.engine=false;
  const latest={...statuses().runs[0],status:'completed',gateConclusion:'success',id:'latest'};
  state.runs=[latest,{...latest,id:'archived',number:5,pullState:'outdated'},
    {...latest,id:'older',head:'c'.repeat(40),createdAt:'2026-01-01T12:00:00Z',
      githubReport:{syncedAt:'2026-01-02T12:00:00Z',threads:[{resolved:false}]}}];
  const {page,calls}=await session(t,{state,respond:()=>({json:{partial:false,pulls:[openPull(4),openPull(5)]}})});
  await link(page,'Open PRs').click();
  const row=openRow(page,'Lyra/merchant #4');
  assert.equal(await link(row,'Earlier discussions').getAttribute('href'),'#/reviews/older');
  await row.getByText(/1 open/).waitFor();
  await openRow(page,'Lyra/merchant #5').getByText('Recheck revision').waitFor();
  await openRow(page,'Atlas/client #4').getByText(/unavailable/i).waitFor();
  assert.equal(await page.getByText('Check passed',{exact:true}).count(),0);
  assert.equal(await role(page,'Preview review').count(),0);
  assert.equal(lists(calls).length,2);
});

test('Open PRs handles long refs, keeps local filtering and pages over 100 rows without another request',async t=>{
  const state=fixture();
  state.projects[0].repo='Lyra/'+'repository'.repeat(10);
  const {page,calls}=await session(t,{state,width:320,respond:({target})=>({json:{partial:false,
    pulls:Array.from({length:100},(_,i)=>openPull(100-i,{title:'f'.repeat(1024),baseRef:'a'.repeat(230),
      updatedAt:new Date(1700000000000-i*60000).toISOString()}))}})});
  await link(page,'Open PRs').click();
  await page.getByText('200 PRs',{exact:true}).waitFor();
  assert.equal(await page.locator('.pull-queue-row').count(),15);
  await role(page,'Next').click();
  await page.getByText('Page 2 of 14').waitFor();
  await role(page,'Filters').click();
  await page.getByLabel('Sort open PRs').selectOption('old');
  await page.locator('.pull-queue-row').first().getByText('Atlas/client #1').waitFor();
  await page.getByLabel('Search open PRs').fill('#1');
  assert.equal(await page.locator('.pull-queue-row').count(),2);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(lists(calls).length,2);
});

test('Open PRs is keyboard discoverable, keeps focus between projects and ignores an older passing match',async t=>{
  let finish;
  const state=fixture();
  const earlier={...statuses().runs[0],status:'completed',gateConclusion:'success',createdAt:'2026-01-02T00:00:00Z'};
  state.runs=[earlier,{...earlier,id:'changed',head:'d'.repeat(40),createdAt:'2026-01-02T01:00:00Z'}];
  const {page,calls}=await session(t,{state,respond:async ({target})=>{
    if (target==='/api/projects/p2/pulls') return new Promise(resolve=>{
      finish=()=>resolve({json:{partial:false,pulls:[openPull(14)]}});
    });
    if (target.endsWith('/pulls')) return {json:{partial:false,pulls:[openPull(4)]}};
  }});
  await page.keyboard.press('Control+k');
  const query=page.getByLabel('Search console');
  await query.fill('open pull requests');
  await page.locator('dialog .result').getByText('Open PRs').waitFor();
  assert.deepEqual(lists(calls),[]);
  await query.press('Enter');
  const row=openRow(page,'Lyra/merchant #4');
  await row.getByText('Head changed').waitFor();
  assert.equal(await row.getByText('Check passed').count(),0);
  const earlierLink=link(row,'Earlier report');
  assert.equal(await earlierLink.getAttribute('href'),'#/reviews/changed');
  await earlierLink.focus();
  finish();
  await openRow(page,'Atlas/client #14').waitFor();
  assert.equal(await earlierLink.evaluate(el=>el===document.activeElement),true);
  assert.equal(lists(calls).length,2);
});

test('Open PRs stops on session expiry without displaying partial results to a new operator',async t=>{
  const state=fixture();
  state.projects.push(project('Atlas/tools','p3'));
  const {page,calls}=await session(t,{state,respond:({target})=>{
    if (target==='/api/projects/p2/pulls') return {status:401,json:{}};
    if (target.endsWith('/pulls')) return {json:{partial:false,pulls:[openPull(1)]}};
  }});
  await link(page,'Open PRs').click();
  await page.getByText(/Session expired/).waitFor();
  assert.equal(await page.getByText('Update delivery estimates').count(),0);
  assert.equal(lists(calls).length,2);
  assert.equal(page.url().includes('reviews?view=open'),false);
  await role(page,'Explore sample data').click();
  await page.getByText('Sample data · Read-only').waitFor();
  await link(page,'Open PRs').click();
  await heading(page,'Open PRs').waitFor();
  assert.equal(await page.getByText('Update delivery estimates').count(),0);
  assert.equal(lists(calls).length,2);
});

test('Open PRs clears filters and reports when project or GitHub access becomes unavailable',async t=>{
  const state=fixture();
  const {page,calls}=await session(t,{state,respond:()=>({json:{partial:false,pulls:[openPull(9)]}})});
  await link(page,'Open PRs').click();
  await page.getByText('2 PRs',{exact:true}).waitFor();
  const search=page.getByLabel('Search open PRs');
  await search.fill('missing');
  await heading(page,'No matching PRs').waitFor();
  await role(page,'Clear filters').click();
  assert.equal(await search.inputValue(),'');
  assert.equal(await search.evaluate(node=>node===document.activeElement),true);
  assert.equal(await page.locator('.pull-queue-row').count(),2);
  for (const p of state.projects) p.enabled=false;
  await page.locator('#refresh').click();
  await heading(page,'No enabled projects').waitFor();
  state.system.github=false;
  await page.locator('#refresh').click();
  await heading(page,'GitHub unavailable').waitFor();
  assert.equal(await page.locator('.pull-queue-row').count(),0);
  assert.equal(lists(calls).length,2);
});

test('Open PRs discards a late response when a background refresh defers drawing new project settings',async t=>{
  let release;
  const state=fixture();
  const {page,calls}=await session(t,{state,respond:({target})=>{
    if (target.endsWith('/pulls')) return new Promise(resolve=>{
      release=()=>resolve({json:{partial:false,pulls:[openPull(70)]}});
    });
  }});
  await Promise.all([page.waitForRequest(/p1\/pulls$/),link(page,'Open PRs').click()]);
  await page.getByLabel('Search open PRs').fill('delivery');
  state.projects[0].policyRevision='new-settings';
  await Promise.all([page.waitForResponse(/\/api\/state$/),
    page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')))]);
  await page.waitForFunction(()=>!document.querySelector('#refresh').hasAttribute('aria-busy'));
  release();
  await page.getByText(/Project access changed/).waitFor();
  assert.equal(await page.locator('.pull-queue-row').count(),0);
  assert.equal(lists(calls).length,1);
});
