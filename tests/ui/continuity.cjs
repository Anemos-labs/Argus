const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role, fixture, session, navigate, submit, auditLayout} = require('./browser.cjs');

async function openMatrix(t, corpora, runtime) {
  const state = fixture();
  Object.assign(state.system, {benchmark:true, runtime, corpora});
  const {page, calls} = await session(t, {state});
  await navigate(page, 'evaluations');
  await role(page, 'Start evaluation').click();
  const dialog = page.getByRole('dialog');
  return {page, calls, dialog, corpus:dialog.getByLabel('Corpus'), split:dialog.getByLabel('Split'),
    limit:dialog.getByLabel('Cases per configuration')};
}

test('project continuity keeps all opposing-project blocks together across corpus changes', async t => {
  const {page, calls, dialog, corpus, split, limit} = await openMatrix(t,
    ['fixtures','challenge','selfreview','constraints','continuity'], 'file-only');
  for (const [source, size] of [['fixtures','2'], ['challenge','12'], ['selfreview','0'], ['constraints','8']]) {
    await corpus.selectOption(source);
    await limit.selectOption(size);
    await corpus.selectOption('continuity');
    assert.equal(await split.isDisabled(), true);
    assert.equal(await split.inputValue(), 'holdout');
    assert.equal(await limit.isDisabled(), true);
    assert.equal(await limit.inputValue(), '0');
    assert.deepEqual(await limit.locator('option').allTextContents(), ['All 16 cases']);
    await dialog.getByText('48 planned trials, one at a time.').waitFor();
    await corpus.selectOption(source);
    assert.equal(await limit.isEnabled(), true);
    assert.equal(await limit.inputValue(), '2');
    assert.equal(await split.inputValue(), source === 'fixtures' ? 'dev' : 'holdout');
  }
  await corpus.selectOption('continuity');
  await dialog.getByText(/16 cases · Holdout only.*Identical patches.*opposite contracts.*labels are withheld/).waitFor();
  await dialog.getByRole('checkbox',{name:/Standard with impact map/}).check();
  await dialog.getByRole('checkbox',{name:/Independent panel/}).check();
  await dialog.getByLabel('Evidence-only review').check();
  await dialog.getByText('80 planned trials, one at a time.').waitFor();
  await page.evaluate(axe.source);
  for (const width of [320, 1360]) {
    await page.setViewportSize({width,height:900});
    assert.deepEqual(await auditLayout(page), []);
  }
  assert.equal(calls.length, 0);
  await submit(page, 'Start evaluation');
  assert.deepEqual(calls, [{target:'/api/evaluations/run',method:'POST',
    data:{configs:'A,B,C,D,E',corpus:'continuity',split:'holdout',limit:0,maxNewTrials:1,restricted:true}}]);
});

test('a continuity-only deployment starts with a complete holdout and no extra options', async t => {
  const {page, calls, dialog, corpus, limit} = await openMatrix(t, ['continuity'], 'docker');
  assert.equal(await corpus.isDisabled(), true);
  assert.equal(await corpus.inputValue(), 'continuity');
  assert.equal(await limit.isDisabled(), true);
  assert.equal(await limit.inputValue(), '0');
  assert.equal(await dialog.getByLabel('Evidence-only review').count(), 0);
  await dialog.getByText('48 planned trials, one at a time.').waitFor();
  await submit(page, 'Start evaluation');
  assert.deepEqual(calls, [{target:'/api/evaluations/run',method:'POST',
    data:{configs:'A,B,C',corpus:'continuity',split:'holdout',limit:0,maxNewTrials:1}}]);
});
