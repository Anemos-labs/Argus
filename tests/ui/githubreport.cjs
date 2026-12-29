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
