const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,fixture,session,navigate,submit,auditLayout,launchSingle} = require('./browser.cjs');

async function open(t) {
  const state = fixture();
  Object.assign(state.system, {benchmark:true, runtime:'file-only', corpora:['fixtures','ledger','continuity']});
  const {page,calls} = await session(t,{state});
  await navigate(page,'evaluations');
  await role(page,'Start evaluation').click();
  const dialog=page.getByRole('dialog');
  return {page,calls,dialog,cap:dialog.getByLabel('Maximum new trials'),
    consent:dialog.getByLabel(/I authorize multiple/), corpus:dialog.getByLabel('Corpus')};
}

test('large plans default to one new trial, including full-only corpora', async t => {
  const {page,calls,dialog,cap,consent,corpus} = await open(t);
  await corpus.selectOption('continuity');
  await dialog.getByText('48 planned trials, one at a time.').waitFor();
  assert.equal(await cap.inputValue(),'1');
  assert.equal(await consent.isVisible(),false);
  await dialog.getByText('Up to 1 new trial · 8 requested workers and 1 coordinator').waitFor();
  await launchSingle(page,calls,{configs:'A,B,C',corpus:'continuity',split:'holdout',limit:0,maxNewTrials:1});
});

test('multi-trial consent resets after a plan change and does not survive another run', async t => {
  const {page,calls,dialog,cap,consent,corpus} = await open(t);
  await cap.selectOption('4');
  await dialog.getByText('Up to 4 new trials · 32 requested workers and 4 coordinators').waitFor();
  assert.equal(await consent.isVisible(),false);
  assert.equal(calls.length,0);
  const launch = role(dialog,'Launch evaluation');
  for (const action of [() => dialog.getByLabel('Split').selectOption('holdout'),
    () => dialog.getByLabel('Cases per configuration').selectOption('4'),
    () => dialog.getByLabel('Evidence-only review').check(),
    () => dialog.locator('input[value=E]').check(),
    () => corpus.selectOption('ledger'),
    () => cap.selectOption('6')]) {
    await role(dialog,'Preview plan').click();
    await consent.waitFor();
    assert.equal(await consent.isChecked(),false);
    assert.equal(await launch.isDisabled(),true);
    await consent.check();
    assert.equal(await launch.isEnabled(),true);
    await role(dialog,'Edit selection').click();
    assert.equal(await consent.count(),0);
    await action();
    assert.equal(await launch.count(),0);
  }
  assert.equal(await dialog.getByLabel('Split').isDisabled(),true);
  await dialog.getByLabel('Cases per configuration').selectOption('16');
  await dialog.getByText('64 planned trials, one at a time.').waitFor();
  const selection = {configs:'A,B,C,E',corpus:'ledger',split:'holdout',limit:16,restricted:true,maxNewTrials:6};
  await role(dialog,'Preview plan').click();
  await consent.waitFor();
  assert.equal(await consent.isChecked(),false);
  assert.equal(calls.length,7);
  assert.ok(calls.every(call => call.target === '/api/evaluations/preview'));
  assert.deepEqual(calls.at(-1).data,selection);
  await consent.check();
  await page.evaluate(axe.source);
  for (const width of [320,390,760,1320]) {
    await page.setViewportSize({width,height:740});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await submit(page,'Launch evaluation');
  assert.deepEqual(calls.at(-1),{target:'/api/evaluations/run',method:'POST',data:{...selection,previewId:'b'.repeat(64)}});
  await role(page,'Start evaluation').click();
  assert.equal(await cap.inputValue(),'1');
  assert.equal(await consent.isVisible(),false);
});

test('worker estimates cannot exceed the selected number of trials', async t => {
  const {dialog,cap,consent,calls} = await open(t);
  await cap.selectOption('128');
  await dialog.getByText('Up to 6 new trials · 48 requested workers and 6 coordinators').waitFor();
  assert.equal(await consent.count(),0);
  await dialog.getByLabel('Cases per configuration').selectOption('0');
  await dialog.getByText('Up to 48 new trials · 384 requested workers and 48 coordinators').waitFor();
  await dialog.getByLabel('Split').selectOption('holdout');
  await dialog.getByText('Up to 24 new trials · 192 requested workers and 24 coordinators').waitFor();
  await role(dialog,'Preview plan').click();
  await dialog.getByText('24 trials selected').waitFor();
  assert.equal(await consent.isChecked(),false);
  assert.equal(calls.length,1);
});

test('restore defaults clears advanced selections and edits without making a request', async t => {
  const {dialog,cap,corpus,calls} = await open(t);
  const variants = dialog.locator('.panel-experiments');
  await corpus.selectOption('continuity');
  await cap.selectOption('128');
  await variants.locator('summary').click();
  await dialog.locator('input[value=H]').check();
  await dialog.locator('input[value=A]').uncheck();
  await dialog.getByLabel('Evidence-only review').check();
  await role(dialog,'Restore defaults').click();
  assert.equal(await corpus.inputValue(),'fixtures');
  assert.equal(await dialog.getByLabel('Split').inputValue(),'dev');
  assert.equal(await dialog.getByLabel('Cases per configuration').inputValue(),'2');
  assert.equal(await cap.inputValue(),'1');
  assert.equal(await dialog.getByLabel('Evidence-only review').isChecked(),false);
  assert.equal(await variants.evaluate(el => el.open),false);
  assert.deepEqual(await dialog.locator('input[name=arm]:checked').evaluateAll(rows=>rows.map(el=>el.value)),['A','B','C']);
  assert.deepEqual(calls,[]);
  await role(dialog,'Preview plan').click();
  await dialog.getByText('1 trial selected',{exact:true}).waitFor();
  assert.deepEqual(calls.map(({target,data})=>[target,data]),[
    ['/api/evaluations/preview',{configs:'A,B,C',split:'dev',limit:2,maxNewTrials:1}]
  ]);
});
