// Only synthetic aggregate reports and intercepted requests. No corpus or
// trial data is read by these checks.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,heading,fixture,session,navigate,submit,auditLayout,launchSingle} = require('./browser.cjs');

const names = {E:'Independent panel', F:'Explicit guidance', G:'Balanced map', H:'Guidance + balanced map'};
const arm = (dialog,id) => dialog.locator('input[name="arm"][value="' + id + '"]');

function report(token,selection,overrides={}) {
  const ids = [...selection];
  const configs = ids.map(id => ({
    id,depth:id === 'A' ? 'survey' : id === 'C' ? 'deep' : 'standard',impact:'DEFGH'.includes(id),team:8,
    completed:2,attempts:2,planned:2,planned_labels:1,failed:0,retries:0,worker_min:8,precision:1,recall:1,f1:1,
    input_tokens:1000,output_tokens:200,missing_usage:0,median_seconds:130,clean_false_alarm_rate:0
  }));
  const comparisons = ids.flatMap((left,i) => ids.slice(i+1).map(right => ({left,right,pairs:2,excluded:0,clusters:1,
    wins:0,ties:2,losses:0,delta_f1:0,low_95:0,high_95:0,delta_seconds:0})));
  return {id:token.repeat(64),source:'archive',retained:true,model:'astra6.3',effort:'medium',runtime:'file-only',
    corpus:'synthetic',splits:['dev'],protocol:'argus-bench/v1',assessment:'argus-readonly/v2',plan_id:'test',
    generated_at:'2026-01-05T00:00:00Z',planned:2*ids.length,completed:2*ids.length,failed:0,retries:0,configs,comparisons,...overrides};
}

test('additional panel experiments are optional and keep their selections visible when collapsed', async t => {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',benchmark:true,corpora:['fixtures','continuity']});
  const {page,calls} = await session(t,{state,width:320});
  await navigate(page,'evaluations');
  await role(page,'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  const disclosure = dialog.locator('.panel-experiments summary');
  assert.equal(await arm(dialog,'E').isVisible(),true);
  assert.equal(await arm(dialog,'F').isVisible(),false);
  await disclosure.focus();
  await page.keyboard.press('Enter');
  for (const id of 'FGH') {
    assert.equal(await arm(dialog,id).isChecked(),false);
    await dialog.getByText(id + ' · ' + names[id],{exact:true}).waitFor();
  }
  for (const id of 'HGFED') await arm(dialog,id).check();
  await dialog.getByText('16 planned trials, one at a time.').waitFor();
  await dialog.getByText(/12 KiB impact map.*4 KiB of extra source/).waitFor();
  await dialog.getByLabel('Evidence-only review').check();
  await dialog.getByText(/Panels can receive paired merge-base and HEAD excerpts/).waitFor();
  assert.equal(await dialog.getByText(/4 KiB of extra/).count(),0);
  await dialog.getByLabel('Corpus').selectOption('continuity');
  await dialog.getByText('128 planned trials, one at a time.').waitFor();
  await page.evaluate(axe.source);
  for (const width of [320,390,630,1440]) {
    await page.setViewportSize({width,height:760});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await disclosure.click();
  await dialog.getByText('F, G, H selected').waitFor();
  assert.equal(await arm(dialog,'H').isVisible(),false);
  assert.equal(calls.length,0);
  await launchSingle(page,calls,{configs:'A,B,C,D,E,F,G,H',split:'holdout',limit:0,maxNewTrials:1,
    corpus:'continuity',restricted:true});
});

test('each F–H experiment can run alone without implicitly adding E or changing later defaults', async t => {
  const state = fixture();
  state.system.benchmark = true;
  const {page,calls} = await session(t,{state});
  await navigate(page,'evaluations');
  const dialog = page.getByRole('dialog');
  for (const id of 'FGH') {
    await role(page,'Start evaluation').click();
    assert.deepEqual(await dialog.locator('input[name=arm]:checked').evaluateAll(nodes=>nodes.map(el=>el.value)),['A','B','C']);
    for (const defaultID of 'ABC') await arm(dialog,defaultID).uncheck();
    await dialog.locator('.panel-experiments summary').click();
    await arm(dialog,id).check();
    await dialog.getByText('2 planned trials, one at a time.').waitFor();
    await dialog.getByText(/All nine sessions share/).waitFor();
    await launchSingle(page,calls,{configs:id,split:'dev',limit:2,maxNewTrials:1});
  }
});

test('all eight configurations retain labels and paired trial orientation through filtering and metric changes', async t => {
  const state = fixture();
  state.evaluations = report('a','ABCDEFGH');
  const {page,calls} = await session(t,{state,width:320});
  await navigate(page,'evaluations');
  const chart = page.locator('.compare-row');
  assert.equal(await chart.count(),8);
  for (const [id,name] of Object.entries(names)) {
    const row = chart.filter({has:page.getByText(id,{exact:true})});
    assert.match(await row.innerText(),/Experimental/);
    assert.ok((await row.innerText()).includes(name));
  }
  const rows = page.locator('.paired-table tbody tr');
  const filter = page.getByLabel('Filter paired trials');
  await page.getByRole('tab',{name:'Paired trials'}).click();
  assert.equal(await rows.count(),28);
  await filter.selectOption('G');
  assert.deepEqual(await rows.locator('td:first-child').allTextContents(),
    ['A vs G','B vs G','C vs G','D vs G','E vs G','F vs G','G vs H']);
  await page.getByRole('tab',{name:'Review quality'}).click();
  await page.getByLabel('Compare metric').selectOption('median_seconds');
  await page.getByRole('tab',{name:'Paired trials'}).click();
  assert.equal(await filter.inputValue(),'G');
  assert.equal(await rows.count(),7);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await filter.selectOption('');
  assert.equal(await rows.count(),28);
  assert.equal(calls.length,0);
});

test('history pairs only identical panel IDs and keeps explicit choices across incompatible reports', async t => {
  const items = [report('a','FH'),report('b','EG'),report('c','FH'),report('d','H',{runtime:'evidence-only'})];
  const {page} = await session(t,{respond:()=>({json:{items,limit:24}})});
  await navigate(page,'evaluations/history');
  await page.getByRole('tab',{name:'Compare reports'}).click();
  const reference = page.getByLabel('Reference evaluation');
  const comparison = page.locator('.comparison-result').first();
  await comparison.getByText('F · Explicit guidance').waitFor();
  await comparison.getByText('H · Guidance + balanced map').waitFor();
  assert.equal(await reference.inputValue(),items[2].id);
  assert.equal(await page.locator('.history-table').getByText('F, H · Experimental panels').count(),2);
  await reference.selectOption(items[1].id);
  await comparison.getByText(/No shared configuration/).waitFor();
  await reference.selectOption(items[3].id);
  await comparison.getByText(/hidden because.*runtime/).waitFor();
  assert.equal(await comparison.locator('.comparison-table').count(),0);
});

test('imported evidence-only reports preserve all panel labels and avoid ordinary source caveats', async t => {
  const item = report('a','ABCDEFGH',{source:'import',runtime:'evidence-only'});
  const legacy = report('b','ABCDE');
  let saved = false;
  const {page,calls} = await session(t,{respond:call => {
    if (call.method === 'POST') {saved=true; return {json:{id:item.id}};}
    return call.target.endsWith('/history') ? {json:{items:saved ? [item,legacy] : [legacy],limit:24}} : {json:item};
  }});
  await navigate(page,'evaluations/history');
  await page.getByText('E · Experimental panel',{exact:true}).waitFor();
  await role(page,'Import report').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Report file').setInputFiles({name:'summary.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(item))});
  await submit(page,'Import report');
  await heading(page,'Saved evaluation').waitFor();
  await page.getByText(/origin and execution are unverified/).waitFor();
  await page.getByText('Evidence-only runtime').waitFor();
  await page.getByRole('tab',{name:'Run details'}).click();
  await page.locator('.panel-method').getByText('G · Balanced map').waitFor();
  assert.equal(await page.getByText(/4 KiB of extra/).count(),0);
  await page.getByRole('tab',{name:'Paired trials'}).click();
  assert.equal(await page.locator('.paired-table tbody tr').count(),28);
  assert.deepEqual(calls.filter(c=>c.method==='POST').map(c=>c.data.configs.map(arm=>arm.id)),[[...'ABCDEFGH']]);
});
