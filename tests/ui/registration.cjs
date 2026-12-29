const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role, fixture, session, navigate, auditLayout} = require('./browser.cjs');

function unconfigured(overrides = {}) {
  const state = fixture();
  Object.assign(state.system, {github:false, webhook:false, engine:false, setupLocked:false, ...overrides});
  state.projects = [];
  return state;
}

// Stub navigation itself. Block any popup requests separately since a
// Playwright route installed on the original tab cannot intercept a new tab.
async function setup(t, options = {}) {
  const {page, calls, expire} = await session(t, {state:unconfigured(), ...options});
  const unexpected = [];
  await page.context().route('**/*', route => {
    unexpected.push(route.request().resourceType());
    return route.abort();
  });
  t.after(() => assert.deepEqual(unexpected, []));
  await page.evaluate(() => {
    window.opened = [];
    window.open = (...args) => { window.opened.push(args); return null; };
  });
  await navigate(page, 'settings');
  return {page, calls, expire, opened:() => page.evaluate(() => window.opened)};
}

test('organization registration is opt-in and only prefills manual review permissions', async t => {
  const {page, calls, opened} = await setup(t);
  await role(page, 'Register App').click();
  const dialog = page.getByRole('dialog', {name:'Register a GitHub App'});
  const owner = dialog.getByLabel('GitHub organization', {exact:true});
  const open = role(dialog, 'Open GitHub');
  assert.equal(await open.isDisabled(), true);
  assert.equal(await dialog.locator('a[href], form').count(), 0);
  assert.equal(await owner.inputValue(), '');
  await owner.fill('Example-77');
  await owner.press('Enter');
  assert.deepEqual(await opened(), []);
  await open.evaluate(el => el.click());
  assert.deepEqual(await opened(), []);
  await open.click();
  const requests = await opened();
  assert.equal(requests.length, 1);
  const [[href,target,features]] = requests;
  assert.equal(target, '_blank');
  assert.equal(features, 'noopener,noreferrer');
  const url = new URL(href);
  assert.equal(url.origin, 'https://github.com');
  assert.equal(url.pathname, '/organizations/Example-77/settings/apps/new');
  assert.equal(url.hash + url.username + url.password, '');
  assert.deepEqual([...url.searchParams].sort(), Object.entries({
    url:'https://github.com/Example-77', public:'false', webhook_active:'false',
    request_oauth_on_install:'false', contents:'read', pull_requests:'write'
  }).sort());
  assert.deepEqual(calls, []);
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
  await role(dialog, 'Close').click();
  await role(page, 'Register App').click();
  assert.equal(await owner.inputValue(), '');
  assert.equal(await open.isDisabled(), true);
});

test('registration validates the organization again at click and fits a narrow screen', async t => {
  const {page, calls, opened} = await setup(t, {state:unconfigured({runtime:'file-only'}), width:320});
  await role(page, 'Register App').click();
  const dialog = page.getByRole('dialog');
  const owner = dialog.getByLabel('GitHub organization', {exact:true});
  const open = role(dialog, 'Open GitHub');
  for (const name of ['@team', 'org/repo', 'org?events[]=push', 'two words', 'team ', '-team', 'team-',
    'two--parts', 'münchen', 'https://example.invalid', '127.0.0.1', 'localhost', 'x'.repeat(40)]) {
    await owner.fill(name);
    assert.equal(await open.isDisabled(), true);
    assert.equal(await owner.getAttribute('aria-invalid'), 'true');
  }
  await owner.fill('A'.repeat(39));
  assert.equal(await open.isEnabled(), true);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page), []);
  await owner.evaluate(el => { el.value = 'org/repo'; });
  await open.click();
  assert.deepEqual(await opened(), []);
  assert.deepEqual(calls, []);
});

test('registration stays out of offline, locked, existing and demo installations', async t => {
  for (const overrides of [{offline:true}, {runtime:'offline'}, {runtime:'unknown'}, {setupLocked:true}, {github:true}]) {
    const {page} = await setup(t, {state:unconfigured(overrides)});
    assert.equal(await role(page, 'Register App').count(), 0);
  }
  const {page} = await setup(t);
  await navigate(page, 'overview');
  await role(page.locator('main'), 'Explore sample data').click();
  await navigate(page, 'settings');
  assert.equal(await role(page, 'Register App').count(), 0);
});

test('registration is unavailable before sign-in and after leaving setup', async t => {
  const anonymous = await session(t, {state:unconfigured(), signedIn:false});
  await anonymous.page.getByLabel('Console access token').waitFor();
  assert.equal(await role(anonymous.page, 'Register App').count(), 0);
  const {page, opened} = await setup(t);
  await role(page, 'Register App').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('GitHub organization', {exact:true}).fill('Example-Name');
  await navigate(page, 'overview');
  await role(dialog, 'Open GitHub').click();
  assert.equal(await role(dialog, 'Open GitHub').isDisabled(), true);
  assert.deepEqual(await opened(), []);
});

test('expired sessions discard unsubmitted organization names', async t => {
  const {page, expire, opened} = await setup(t);
  await role(page, 'Register App').click();
  await page.getByLabel('GitHub organization', {exact:true}).fill('Example-Name');
  expire();
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.getByLabel('Console access token').waitFor();
  // A native dialog becomes hidden before its close event removes the DOM.
  await page.locator('dialog').waitFor({state:'detached'});
  assert.equal((await page.content()).includes('Example-Name'), false);
  assert.deepEqual(await opened(), []);
});
