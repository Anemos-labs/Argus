const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role, fixture, session, navigate, auditLayout} = require('./browser.cjs');

// Network time is deliberately independent of the browser clock. Rows one
// nanosecond either side of a boundary must agree with the server counts.
const at = (day, offset = 0) => '2027-' + day + 'T12:00:00.' + (123456789 + offset) + 'Z';
const observed = at('01-31');
const windows = (withinDay, oneToSevenDays, sevenToThirtyDays, overThirtyDays, unknown = 0) =>
  ({withinDay, oneToSevenDays, sevenToThirtyDays, overThirtyDays, unknown});
function example() {
  const state = fixture();
  const row = (id, status, confirmedAt, expiresAt, verifiedAt, org = false) => ({
    id, text:'Note ' + id, org, status, confirmedAt, expiresAt, verifiedAt, ttlDays:30,
    paths:org ? [] : ['src/' + id + '.go']
  });
  Object.assign(state.projects[0], {
    memoryHealth:{verificationDue:1, expiringSoon:2, evidencePaths:5, shared:2},
    memories:[
      row('A','active', at('01-01'), at('02-01'), at('01-24')),
      row('B','active', at('01-24'), at('02-07',-1), at('01-24',1)),
      row('C','active', at('01-30'), at('02-07',1), at('01-30')),
      row('D','active', at('01-31',1), at('03-02',1), observed),
      row('E','stale', at('01-24',-1), at('02-28')),
      row('F','stale', at('01-01',-1), at('02-28'), at('01-02')),
      row('G','expired', at('01-01'), observed),
      row('H','pending', at('01-30',-1), at('02-28')),
      row('I','active', at('01-01'), at('02-07'), undefined, true),
      row('J','active', observed, at('03-02'), undefined, true)
    ],
    memoryBreakdown:{
      project:{active:4,pending:1,stale:2,expired:1, confirmationAge:windows(1,2,3,1,1), activeExpiry:windows(1,1,1,1)},
      policies:{active:2,pending:0,stale:0,expired:0, confirmationAge:windows(1,0,1,0), activeExpiry:windows(0,1,1,0)},
      staleReasons:{unavailableAtFirstCheck:1,changedOrUnavailableAfterPin:1}
    }
  });
  return state;
}

async function start(t, width, state = example()) {
  const api = await session(t, {state, width, respondState:() => ({json:state, headers:{'X-Argus-Observed-At':observed}})});
  await navigate(api.page, 'memory/p1');
  const panel = api.page.getByRole('region', {name:'Memory health'});
  await panel.waitFor();
  return {...api, panel, choose:label => role(panel, label).click()};
}

async function checkRows(page, ids) {
  assert.deepEqual(await page.locator('.memory-entry p').allTextContents(), [...ids].map(id => 'Note ' + id));
  assert.equal(await page.locator('.memory-health [role=status]').innerText(), 'Showing ' + ids.length + ' of 10');
}

test('time windows use server precision and separate confirmation age from active expiry', async t => {
  const {page, calls, panel, choose} = await start(t);
  const labels = ['Within 24 h','1–7 days','7–30 days','Over 30 days','Unknown'];
  async function checkRanges(groups) {
    for (const [index, ids] of groups.entries()) {
      const label = labels[index] + ' ' + ids.length;
      await choose(label);
      assert.equal(await role(panel,label).getAttribute('aria-pressed'),'true');
      await checkRows(page,ids);
    }
  }
  await checkRanges(['A','BI','CJ','D']);
  await choose('Confirmation age');
  await checkRows(page,'ABCDEFGHIJ');
  await checkRanges(['CJ','BH','AEGI','F','D']);
  assert.match(await panel.innerText(), /missing or later than this snapshot/);
  await choose('Unknown 1');
  await checkRows(page,'ABCDEFGHIJ');
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  assert.deepEqual(calls,[]);
});

test('attention deduplicates overlapping reminders and preserves the two evidence explanations', async t => {
  const {page, calls, panel, choose} = await start(t,320);
  const attention = role(panel, 'Needs attention 5');
  await attention.press('Enter');
  await checkRows(page,'AEFGI');
  await choose('Evidence check due 1');
  await checkRows(page,'A');
  await choose('Expiring soon 2');
  await checkRows(page,'AI');
  assert.match(await panel.innerText(), /final quarter.*up to 7 days/);
  await choose('Expired 1');
  await checkRows(page,'G');
  await choose('Stale · evidence unavailable at first check 1');
  await checkRows(page,'E');
  await choose('Stale · evidence changed or unavailable after verification 1');
  await checkRows(page,'F');
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(panel,'Go to list').press('Space');
  assert.equal(await page.locator('.memory-entry summary:focus').count(),1);
  assert.deepEqual(calls,[]);
});

test('scope, status and text filters compose, clear together and stay within one project', async t => {
  const {page, calls, panel, choose} = await start(t);
  const scope = panel.getByLabel('Memory scope');
  await scope.selectOption('policies');
  await checkRows(page,'IJ');
  assert.equal(await panel.getByRole('button',{name:/Stale|Evidence check/}).count(),0);
  assert.equal(await role(panel,'Within 24 h 0').isDisabled(),true);
  await choose('Needs attention 1');
  await checkRows(page,'I');
  await scope.selectOption('project');
  await checkRows(page,'ABCDEFGH');
  await choose('Needs attention 4');
  await page.getByLabel('Memory status').selectOption('stale');
  await checkRows(page,'EF');
  await page.getByLabel('Search memory').fill('src/E');
  await checkRows(page,'E');
  await page.getByLabel('Search memory').fill('no matches');
  await checkRows(page,'');
  assert.equal(await role(panel,'Go to list').isDisabled(),true);
  await choose('Clear filters');
  await checkRows(page,'ABCDEFGHIJ');
  assert.equal(await scope.inputValue(),'all');
  await choose('Within 24 h 1');
  await navigate(page,'memory/p2');
  await page.getByText('No memories yet').waitFor();
  assert.equal(await panel.count(),0);
  await navigate(page,'memory/p1');
  await panel.waitFor();
  await checkRows(page,'ABCDEFGHIJ');
  assert.deepEqual(calls,[]);
});

test('refresh releases resolved reminders and retains the selected scope', async t => {
  const {page, panel, state, choose} = await start(t);
  await panel.getByLabel('Memory scope').selectOption('project');
  await choose('Evidence check due 1');
  await checkRows(page,'A');
  state.projects[0].memories[0].verifiedAt = observed;
  state.projects[0].memoryHealth.verificationDue = 0;
  await role(page,'Refresh state').click();
  await role(panel,'Evidence check due 1').waitFor({state:'detached'});
  await checkRows(page,'ABCDEFGH');
  await panel.getByLabel('Memory scope').selectOption('policies');
  await choose('Needs attention 1');
  await checkRows(page,'I');
  state.projects[0].memories[8].expiresAt = at('02-28');
  state.projects[0].memoryBreakdown.policies.activeExpiry = windows(0,0,2,0);
  state.projects[0].memoryHealth.expiringSoon = 1;
  await role(page,'Refresh state').click();
  await role(panel,'Needs attention 0').waitFor();
  assert.equal(await role(panel,'Needs attention 0').isDisabled(),true);
  await checkRows(page,'IJ');
});

test('state without the observation header still offers the existing list and search', async t => {
  const {page} = await session(t, {state:example()});
  await navigate(page,'memory/p1');
  assert.equal(await page.locator('.memory-health').count(),0);
  await page.getByLabel('Search memory').fill('src/A');
  assert.deepEqual(await page.locator('.memory-entry p').allTextContents(),['Note A']);
});
