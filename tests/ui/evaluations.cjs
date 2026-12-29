// The browser fixture intercepts every request and serves synthetic reports.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,heading,fixture,session,navigate,auditLayout} = require('./browser.cjs');
const tab = (page,name) => page.getByRole('tab',{name,exact:true});
const historyURL = '/api/evaluations/history';
const item = (id,fields = {}) => ({
  id:id.repeat(64),source:'archive',retained:true,generated_at:'2026-03-01T08:00:00Z',
  splits:['dev'],corpus:'c'.repeat(64),plan_id:'d'.repeat(64),assessment:'assessment',protocol:'protocol',
  model:'Fixture reviewer',effort:'medium',runtime:'docker',sleipnir_version:'fixture',
  planned:2,completed:2,failed:0,retries:0,
  configs:[{id:'A',depth:'survey',team:8,impact:false,planned:2,planned_labels:1,attempts:2,completed:2,
    failed:0,retries:0,f1:0.8,precision:0.8,recall:0.8,median_seconds:60,clean_false_alarm_rate:0,
    missing_usage:0,input_tokens:250,output_tokens:50,failures:{}}],
  ...fields
});
const history = items => call => ({json:call.target === historyURL ? {items,limit:24} :
  items.find(row => call.target === historyURL + '/' + row.id)});

async function viewportChecks(page,widths) {
  for (const width of widths) {
    await page.setViewportSize({width,height:740});
    assert.deepEqual(await auditLayout(page),[],'layout at ' + width);
  }
}

test('report tabs support keyboard navigation, keep filter changes, and count earlier failed attempts separately',async t => {
  const state = fixture();
  const a = item('a').configs[0];
  const b = {...a,id:'B',completed:1,failed:1,f1:null,depth:'standard',failures:{timeout:1}};
  state.evaluations = item('a',{planned:4,completed:3,failed:1,retries:1,
    configs:[{...a,attempts:3,retries:1,failures:{interrupted:1}},b],
    breakdown:[{...a,split:'dev',suite:'policy',language:'go'},{...b,split:'dev',suite:'context',language:'python'}],
    comparisons:[{left:'A',right:'B',pairs:1,excluded:1,clusters:1,wins:0,ties:1,losses:0}]});
  const {page,calls} = await session(t,{state});
  await navigate(page,'evaluations');
  const selected = name => tab(page,name).evaluate(el =>
    document.activeElement === el && el.tabIndex === 0 && el.getAttribute('aria-selected') === 'true');
  await page.getByText(/Optional benchmarks/).waitFor();
  await page.getByText('1 failed',{exact:true}).waitFor();
  assert.equal(await page.locator('.paired-table, .cost-table').count(),0);
  await tab(page,'Review quality').focus();
  await page.keyboard.press('ArrowRight');
  assert.equal(await selected('Failed attempts'),true);
  assert.match(await tab(page,'Failed attempts').innerText(),/2/);
  const current = page.getByRole('tabpanel');
  assert.equal(await current.count(),1);
  await current.getByText('Trial timed out').waitFor();
  await current.getByText('Work interrupted').waitFor();
  await page.evaluate(axe.source);
  await viewportChecks(page,[320,390,768,1400]);
  await page.keyboard.press('End');
  assert.equal(await selected('Run details'),true);
  await current.getByText(state.evaluations.plan_id,{exact:true}).waitFor();
  await viewportChecks(page,[320]);
  await page.keyboard.press('ArrowRight');
  assert.equal(await selected('Review quality'),true);
  await page.keyboard.press('ArrowLeft');
  assert.equal(await selected('Run details'),true);
  await page.keyboard.press('Home');
  assert.equal(await selected('Review quality'),true);
  await current.locator('.evaluation-counts summary').press('Enter');
  await current.locator('.evaluation-counts').getByText('Twin pass rate',{exact:true}).waitFor({state:'attached'});
  assert.equal(await current.locator('.evaluation-counts').evaluate(node => node.open),true);
  await tab(page,'By benchmark').click();
  await current.getByLabel('Suite').selectOption('context');
  assert.equal(await tab(page,'By benchmark').getAttribute('aria-selected'),'true');
  assert.equal(await current.locator('tbody tr').count(),1);
  await tab(page,'Usage and cost').click();
  await current.locator('.cost-table').waitFor();
  await viewportChecks(page,[320,960]);
  await tab(page,'By benchmark').click();
  assert.equal(await current.getByLabel('Suite').inputValue(),'context');
  assert.deepEqual(calls,[]);
});

test('saved reports recover the latest receipt across reload, independently of generation order',async t => {
  const generated = item('a',{source:'import',savedAt:'2026-03-02T04:00:00Z'});
  const received = item('b',{source:'import',generated_at:'2026-02-03T04:00:00Z',savedAt:'2026-04-02T04:00:00Z'});
  generated.retries = 1;
  Object.assign(generated.configs[0],{retries:1,attempts:3,failures:{timeout:1}});
  const failed = item('c',{completed:1,failed:1});
  const {page,calls} = await session(t,{respond:history([generated,received,failed])});
  await navigate(page,'evaluations/history');
  await role(page,'Open latest import').waitFor();
  await page.reload();
  await role(page,'Open latest import').click();
  await heading(page,'Saved evaluation').waitFor();
  assert.equal(calls.at(-1).target,historyURL + '/' + received.id);
  await page.getByText(/origin and execution are unverified/).waitFor();
  await role(page,'Compare this run').click();
  assert.equal(await tab(page,'Compare reports').getAttribute('aria-selected'),'true');
  assert.equal(await page.getByLabel('Candidate evaluation').inputValue(),received.id);
  await tab(page,'Saved reports').click();
  await page.getByLabel('Report source').selectOption('import');
  assert.equal(await page.locator('.history-table tbody tr').count(),2);
  await page.getByLabel('Report status').selectOption('failures');
  await page.getByText('Earlier attempts failed',{exact:true}).waitFor();
  assert.equal(await page.locator('.history-table tbody tr').count(),1);
  await page.getByLabel('Report status').selectOption('incomplete');
  await page.getByText('No matching reports').waitFor();
  await role(page,'Clear filters').click();
  assert.equal(await page.locator('.history-table tbody tr').count(),3);
  assert.equal(await page.getByLabel('Report source').evaluate(el=>el === document.activeElement),true);
  await page.evaluate(axe.source);
  await viewportChecks(page,[320,390,760,1280]);
  assert.ok(calls.every(call => call.method === 'GET'));
});

test('swapping comparisons reverses observed trade-offs, suppressing unavailable and incompatible measurements',async t => {
  const candidate = item('a');
  const reference = item('b');
  Object.assign(candidate.configs[0],{f1:.9,clean_false_alarm_rate:.25,median_seconds:180,missing_usage:1});
  const stale = item('c',{corpus:'x'.repeat(64)});
  const {page,calls} = await session(t,{respond:history([candidate,reference,stale])});
  await navigate(page,'evaluations/history');
  assert.equal(await page.locator('.comparison-result').count(),0);
  await tab(page,'Compare reports').click();
  const assessment = page.locator('.evaluation-tradeoffs');
  assert.match(await assessment.innerText(),/higher F1.*higher false alarm rate.*longer median time/);
  assert.doesNotMatch(await assessment.innerText(),/tokens/);
  assert.equal(await page.locator('.comparison-table td').last().innerText(),'—');
  await role(page,'Swap reports').click();
  assert.equal(await page.getByLabel('Candidate evaluation').inputValue(),reference.id);
  assert.match(await assessment.innerText(),/lower false alarm rate.*shorter median time.*lower F1/);
  await page.evaluate(axe.source);
  await viewportChecks(page,[320,390,850,1400]);
  await page.getByLabel('Reference evaluation').selectOption(stale.id);
  await page.getByText(/hidden because.*corpus/).waitFor();
  assert.equal(await assessment.count(),0);
  assert.equal(await page.locator('.comparison-table').count(),0);
  assert.deepEqual(calls.map(c=>[c.method,c.target]),[['GET',historyURL]]);
});
