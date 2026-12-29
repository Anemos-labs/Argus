const assert = require('node:assert/strict');
const {test} = require('node:test');
const {fixture,role,session,navigate} = require('./browser.cjs');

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
