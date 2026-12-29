// The browser fixture intercepts every request. No GitHub comments are sent.
const {test}=require('node:test');
const assert=require('node:assert/strict');
const axe=require('axe-core');
const {fixture,session,navigate,last,role,link,auditLayout}=require('./browser.cjs');

function setup() {
  const state=fixture(), project=state.projects[0];
  project.private=false;
  state.system.githubReports=true;
  const run={id:'saved',repo:project.repo,projectId:project.id,number:4,reason:'manual',restricted:true,
    status:'partial',coverage:{paths:2,verified:1},findings:[],team:8,depth:'standard',head:'a'.repeat(40),base:'b'.repeat(40),
    createdAt:'2031-05-02T12:00:00Z',finishedAt:'2031-05-02T12:03:11Z'};
  state.runs=[run];
  const preview={head:run.head,base:run.base,repo:run.repo,number:run.number,shown:1,withheld:2,
    mode:'findings',body:'<b data-plain>Example</b>',permit:'synthetic-findings'};
  return {state,run,preview};
}

const path='/api/runs/saved/report';

test('saved report previews are plain text and changes in disclosure require fresh approval',async t=>{
  const {state,run,preview}=setup();
  const summary={...preview,mode:'summary',shown:0,withheld:3,body:'Three results',permit:'synthetic-counts'};
  const url='https://github.com/'+run.repo+'/pull/4#issuecomment-34';
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if(call.target===path+'/preview') return {json:call.data.mode==='summary'?summary:preview};
    if(call.target===path) run.githubReport={url,mode:'summary',shown:0,withheld:3};
  }});
  await navigate(page,'reviews/saved');
  await page.getByText('Local only',{exact:true}).waitFor();
  await role(page,'Preview GitHub report').click();
  const dialog=page.getByRole('dialog',{name:'Preview GitHub report'});
  await dialog.getByText(/publicly visible/).waitFor();
  await dialog.getByText(preview.body).waitFor();
  assert.equal(await dialog.locator('[data-plain]').count(),0);
  assert.equal((await page.content()).includes(preview.permit),false);
  const confirm=dialog.getByRole('checkbox');
  const submit=role(dialog,'Post to GitHub');
  assert.equal(await submit.isDisabled(),true);
  await confirm.check();
  assert.equal(await submit.isEnabled(),true);
  await dialog.getByLabel('Report contents').selectOption('summary');
  await dialog.getByText(summary.body).waitFor();
  assert.equal(await confirm.isChecked(),false);
  assert.equal(await submit.isDisabled(),true);
  assert.deepEqual(calls.map(c=>[c.target,c.data.mode]),[[path+'/preview','findings'],[path+'/preview','summary']]);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await confirm.check();
  await submit.click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls),{method:'POST',target:path,data:{mode:'summary',permit:summary.permit}});
  assert.equal(await link(page,'View GitHub comment').getAttribute('href'),url);
});

test('a mismatched revision cannot be posted and a different PR cannot be linked',async t=>{
  const {state,run,preview}=setup();
  run.githubReport={url:'https://github.com/'+run.repo+'/pull/45#issuecomment-9',shown:1,withheld:2,mode:'findings'};
  const {page,calls}=await session(t,{state,respond:()=>({json:{...preview,head:'c'.repeat(40)}})});
  await navigate(page,'reviews/saved');
  assert.equal(await link(page,'View GitHub comment').count(),0);
  await role(page,'Preview GitHub report').click();
  const dialog=page.getByRole('dialog');
  await dialog.getByRole('alert').waitFor();
  assert.equal(await dialog.getByRole('checkbox').isDisabled(),true);
  assert.equal(await role(dialog,'Post to GitHub').isDisabled(),true);
  assert.equal(await dialog.getByText(preview.body).count(),0);
  assert.equal(calls.length,1);
});

function inlineSetup() {
  const {state,run,preview}=setup();
  state.system.githubThreads=true;
  run.findings=[
    {path:'pkg/low.go',line:4,title:'Small change',severity:'low',confirms:2},
    {path:'pkg/high.go',line:9,title:'Important change',severity:'high',confirms:3}
  ];
  const threads=[1,0].map(index=>{
    const {path,line}=run.findings[index];
    return {index,path,line,body:'<i data-plain>Comment '+index+'</i>'};
  });
  const inline={...preview,mode:'threads',shown:2,withheld:0,threads,permit:'synthetic-inline',
    reviewBody:'<b data-plain>Introduction</b>'};
  const url='https://github.com/'+run.repo+'/pull/4#discussion_r';
  return {state,run,preview,inline,url};
}

test('inline preview shows the PR comment, review and individual drafts as plain text',async t=>{
  const {state,preview,inline}=inlineSetup();
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if(call.target===path+'/preview') return {json:call.data.mode==='threads'?inline:preview};
  }});
  await navigate(page,'reviews/saved');
  await role(page,'Preview GitHub report').click();
  const dialog=page.getByRole('dialog');
  await dialog.getByText(inline.reviewBody).waitFor();
  const mode=dialog.getByLabel('Report contents');
  assert.equal(await mode.inputValue(),'threads');
  assert.deepEqual(await dialog.locator('pre').allTextContents(),[inline.body,inline.reviewBody,...inline.threads.map(t=>t.body)]);
  await dialog.getByText('pkg/high.go:9').waitFor();
  await dialog.getByText(/placeholders once GitHub/).waitFor();
  assert.equal(await dialog.locator('[data-plain]').count(),0);
  assert.equal((await page.content()).includes(inline.permit),false);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await dialog.getByRole('checkbox').check();
  await mode.selectOption('findings');
  await dialog.getByText(/1 finding shown/).waitFor();
  assert.equal(await dialog.locator('pre').count(),1);
  await mode.selectOption('threads');
  await dialog.getByText(inline.reviewBody).waitFor();
  assert.equal(await role(dialog,'Post to GitHub').isDisabled(),true);
  await dialog.getByRole('checkbox').check();
  await role(dialog,'Post to GitHub').click();
  await dialog.waitFor({state:'hidden'});
  assert.deepEqual(last(calls),{method:'POST',target:path,data:{mode:'threads',permit:inline.permit}});
});

test('discussion status follows the original finding through sorting and requires an explicit sync',async t=>{
  const {state,run,url}=inlineSetup();
  const threads=[{index:0,url:url+'10'},{index:1,url:url+'22'}];
  run.githubReport={mode:'threads',shown:2,withheld:0,threads};
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if(call.target===path+'/sync') {
      run.githubReport.syncedAt='2031-05-02T12:30:00Z';
      Object.assign(threads[0],{replies:2,outdated:true,resolved:true});
      threads[1].replies=1;
    }
  }});
  await navigate(page,'reviews/saved');
  const delivery=page.getByRole('region',{name:'GitHub delivery'});
  await delivery.getByText('Unsynced').waitFor();
  const rows=page.locator('ol.findings>li');
  assert.equal(await link(rows.first(),'Open discussion').getAttribute('href'),url+'22');
  assert.equal(await link(rows.last(),'Open discussion').getAttribute('href'),url+'10');
  assert.equal(await rows.getByText('Open',{exact:true}).count(),0);
  assert.equal(calls.length,0);
  await role(delivery,'Sync discussions').click();
  await delivery.getByText('1 open').waitFor();
  await delivery.getByText('1 resolved').waitFor();
  await delivery.getByText('1 outdated').waitFor();
  await rows.first().getByText('1 reply').waitFor();
  await rows.last().getByText('2 replies').waitFor();
  await rows.last().getByText('Resolved',{exact:true}).waitFor();
  await role(delivery,'View open findings').click();
  const filter=page.getByRole('combobox',{name:'Filter findings by GitHub discussion'});
  assert.equal(await filter.inputValue(),'open');
  assert.equal(await filter.evaluate(element=>document.activeElement===element),true);
  assert.equal(await rows.first().isVisible(),true);
  assert.equal(await rows.last().isVisible(),false);
  for(const value of ['resolved','outdated']) {
    await filter.selectOption(value);
    assert.equal(await rows.first().isVisible(),false);
    assert.equal(await rows.last().isVisible(),true);
  }
  await filter.selectOption('all');
  assert.equal(await rows.first().isVisible(),true);
  assert.equal(await rows.last().isVisible(),true);
  assert.deepEqual(calls,[{method:'POST',target:path+'/sync',data:{}}]);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
});

test('partially delivered reports retain valid discussions and reject mismatched drafts',async t=>{
  const {state,run,inline,url}=inlineSetup();
  run.githubReport={mode:'threads',shown:2,withheld:0,threadFailure:true,threads:[
    {index:0,url:url.replace('/4#','/5#')+'23'},{index:0,url:url.replace('github.com','example.org')+'42'},
    {index:0,url:url.replace('discussion_r','issuecomment-')+'19'},{index:1,url:url+'88'}]};
  inline.threads[0].line++;
  const {page}=await session(t,{state,respond:()=>({json:inline})});
  await navigate(page,'reviews/saved');
  await page.getByText('Check discussions').waitFor();
  assert.equal(await link(page,'Open discussion').count(),1);
  assert.equal(await link(page,'Open discussion').getAttribute('href'),url+'88');
  await role(page,'Preview GitHub report').click();
  const dialog=page.getByRole('dialog');
  await dialog.getByRole('alert').waitFor();
  assert.equal(await dialog.locator('pre').count(),0);
  assert.equal(await role(dialog,'Post to GitHub').isDisabled(),true);
});

test('comparison and discussion filters work together and can be cleared independently',async t=>{
  const {state,run,url}=inlineSetup();
  state.runs.push({...run,id:'earlier',head:'c'.repeat(40),findings:[run.findings[0]]});
  run.githubReport={mode:'threads',shown:2,withheld:0,syncedAt:'2031-05-02T12:30:00Z',threads:[
    {index:0,url:url+'10',resolved:true},{index:1,url:url+'22'}]};
  const {page}=await session(t,{state,respond:call=>{
    if(call.target==='/api/runs/saved/comparison') return {json:{state:'available',priorRunId:'earlier',
      current:[{index:0,state:'same_anchor',priorIndex:0},{index:1,state:'new'}],priorOnly:[],recheckPrior:[]}};
  }});
  await navigate(page,'reviews/saved');
  await role(page,'View open findings').click();
  await role(page,'Compare revisions').click();
  await page.getByRole('button',{name:/Same anchor/}).click();
  await page.getByText(/No findings match both filters/).waitFor();
  await page.getByLabel('Filter findings by GitHub discussions').selectOption('all');
  await page.getByText('Small change',{exact:true}).waitFor();
  assert.equal(await link(page,'Open discussion').count(),1);
  await role(page,'Hide comparison').click();
  assert.equal(await link(page,'Open discussion').count(),2);
});

test('a visit to an inline thread syncs once on return and reflects a reopened discussion',async t=>{
  const {state,run,url}=inlineSetup();
  const root={index:1,url:url+'12',resolved:true,replies:1};
  run.githubReport={mode:'threads',shown:1,threads:[root],syncedAt:new Date().toISOString()};
  const {page,calls}=await session(t,{state,respond:call=>{
    if(call.target===path+'/sync') Object.assign(root,{resolved:false,outdated:true,replies:2});
  }});
  await navigate(page,'reviews/saved');
  const destination=link(page,'Open discussion');
  await destination.waitFor();
  // Stay inside the synthetic fixture rather than visiting GitHub.
  await destination.evaluate(a=>{
    a.addEventListener('click',event=>event.preventDefault(),{once:true});
    a.click();
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.getByText('2 replies',{exact:true}).waitFor();
  await page.getByText('1 open',{exact:true}).waitFor();
  await page.getByText('1 outdated',{exact:true}).waitFor();
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await navigate(page,'overview');
  assert.deepEqual(calls,[{method:'POST',target:path+'/sync',data:{}}]);
});
