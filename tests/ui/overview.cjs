// No live calls. The dashboard is derived from the authenticated snapshot.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,session,role,link,heading,navigate,auditLayout} = require('./browser.cjs');

test('fresh setup keeps account actions accessible without starting work',async t=>{
  const state=fixture();
  Object.assign(state.system,{github:false,webhook:false,runtime:'file-only',engine:false,
    providerSetup:{managed:true,busy:false,revision:'fixture',phase:'idle',chatgpt:false,heimdallm:false}});
  state.projects=[];
  const {page,calls}=await session(t,{state});
  await heading(page,'Set up Argus').waitFor();
  const setup=page.getByRole('region',{name:'Set up reviews'});
  assert.equal(await setup.getByRole('progressbar').getAttribute('value'),'0');
  assert.equal(await role(setup,'Connect GitHub').isVisible(),true);
  assert.equal(await role(setup,'Register App').isVisible(),true);
  assert.equal(await link(setup,'Connect provider').getAttribute('href'),'#/settings/providers');
  assert.equal(await role(setup,'Add project').count(),0);
  await page.evaluate(axe.source);
  for (const width of [320,420,768,1001,1360]) {
    await page.setViewportSize({width,height:760});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await link(setup,'Connect provider').click();
  await page.waitForFunction(()=>document.activeElement?.id==='providers');
  await role(page,'Sign in with ChatGPT').waitFor();
  await role(page,'Add API key').waitFor();
  state.system.github=state.system.engine=true;
  state.system.providerSetup.chatgpt=true;
  await role(page,'Refresh state').click();
  await role(page,'Replace login').waitFor();
  await navigate(page,'overview');
  assert.equal(await setup.getByRole('progressbar').getAttribute('value'),'2');
  assert.equal(await role(setup,'Add project').isEnabled(),true);
  assert.deepEqual(calls,[]);
});

test('dashboard shows rollout status per organization and treats unreported usage as unknown',async t=>{
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only'});
  const recent=new Date().toISOString();
  const [one,two]=state.projects;
  Object.assign(one,{automatic:true,polling:true,watchStatus:{reason:'current',lastSuccess:recent}});
  Object.assign(two,{automatic:true,polling:true,watchStatus:{reason:'incomplete',lastSuccess:recent}});
  state.runs=[one,two].map((p,i)=>({repo:p.repo,projectId:p.id,id:'r'+i,number:i+20,createdAt:recent,status:'completed',
    startedAt:new Date(Date.now()-2000).toISOString(),finishedAt:recent,findings:[],depth:'standard',
    ...(i===0?{inputTokens:980,outputTokens:20,models:['heimdallm/synthetic/a'],costUsd:0.24}:{})}));
  const {page,calls}=await session(t,{state});
  const section=page.getByRole('region',{name:'Automatic reviews'});
  const metrics=page.getByRole('region',{name:'Review metrics'});
  await section.getByText('Watching').waitFor();
  await section.getByText('Check failed').waitFor();
  await metrics.getByText('$0.24 from 1 paid run').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.equal(await section.getByText('Watching').count(),0);
  await metrics.getByText('No usage reported').waitFor();
  assert.doesNotMatch(await section.innerText(),/merchant/);
  await page.getByLabel('Organization').selectOption('Lyra');
  assert.match(await section.innerText(),/merchant/);
  await section.getByRole('link').filter({hasText:one.repo}).click();
  await heading(page,one.repo).waitFor();
  assert.deepEqual(calls,[]);
});

test('activity bars align at every range and width, including dates without labels',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.evaluate(axe.source);
  for(const [width,range] of [[1300,7],[1001,14],[770,30],[390,14],[320,30]]) {
    await page.setViewportSize({width,height:730});
    await page.getByLabel('Date range').selectOption(String(range));
    await page.evaluate(()=>document.fonts.ready);
    const points=await page.locator('.bar svg').evaluateAll(items=>items.map(item=>item.getBoundingClientRect().bottom));
    assert.equal(points.length,range);
    const baseline=await page.locator('.grid-lines>div').last().evaluate(n=>n.getBoundingClientRect().top);
    assert.ok(points.every(point=>Math.abs(point-baseline)<=1),'chart must use a shared zero line');
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Open navigation').click();
  await page.getByRole('dialog').getByLabel('Organization').selectOption('Atlas-Studio');
  await page.getByRole('dialog').waitFor({state:'hidden'});
  assert.doesNotMatch(await page.locator('#main').innerText(),/Lyra-Works/);
  assert.deepEqual(calls,[]);
});
