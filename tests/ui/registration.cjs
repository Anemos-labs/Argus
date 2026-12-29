const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role, fixture, session, navigate, auditLayout, submit} = require('./browser.cjs');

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

test('organization registration is opt-in and defaults to minimal review permissions', async t => {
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

test('Checks write access is an explicit permission and changing the organization resets it', async t => {
  const {page,calls,opened} = await setup(t,{width:320});
  await role(page,'Register App').click();
  const dialog = page.getByRole('dialog');
  const owner = dialog.getByLabel('GitHub organization',{exact:true});
  const checks = dialog.getByLabel(/Request Checks write access/);
  const next = role(dialog,'Continue to credentials');
  const open = role(dialog,'Open GitHub');
  await dialog.getByText(/manual reviews and optional outbound PR checks.*owning organization/).waitFor();
  assert.equal(await checks.isChecked(),false);
  await owner.fill('Example-77');
  await open.click();
  await next.waitFor();
  await checks.check();
  assert.equal(await next.count(),0);
  assert.equal((await opened()).length,1);
  await open.click();
  await next.waitFor();
  const [original,added] = await opened();
  const expected = new URL(original[0]);
  expected.searchParams.set('checks','write');
  assert.deepEqual(added,[expected.href,'_blank','noopener,noreferrer']);
  await owner.fill('Another-Org');
  assert.equal(await checks.isChecked(),false);
  assert.equal(await next.count(),0);
  await open.click();
  assert.equal(new URL((await opened())[2][0]).searchParams.has('checks'),false);
  assert.deepEqual(calls,[]);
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
  await dialog.waitFor({state:'hidden'});
  await page.locator('dialog').waitFor({state:'detached'});
  assert.equal((await page.content()).includes('Example-Name'), false);
  await role(page, 'Register App').click();
  assert.equal(await dialog.getByLabel('GitHub organization',{exact:true}).inputValue(),'');
  assert.equal(await role(dialog,'Open GitHub').isDisabled(),true);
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

// Inert file envelopes exercise only the browser handoff. No actual keys or
// provider logins are generated, imported from disk or sent over a network.
const keyText = '-----BEGIN RSA PRIVATE KEY-----\nU3ludGhldGlj\n-----END RSA PRIVATE KEY-----\n';
const synthetic = 'example-only-for-browser-tests-00000';
const input = (dialog, name) => dialog.locator('input[name=' + name + ']');

async function fillApp(dialog, {key=keyText,secret=synthetic}={}) {
  await input(dialog,'signedWebhooks').check();
  await input(dialog,'appId').fill('42');
  await input(dialog,'key').setInputFiles({name:'example.pem',mimeType:'text/plain',buffer:Buffer.from(key)});
  // Firefox drops DEL during simulated typing. Supply this input exactly
  // to exercise the same local byte validation on all three engines.
  if (secret.includes('\u007f')) await input(dialog,'secret').evaluate((el,value)=>{el.value=value;},secret);
  else await input(dialog,'secret').fill(secret);
}

async function blank(dialog) {
  assert.equal(await input(dialog,'appId').inputValue(),'');
  assert.equal(await input(dialog,'key').evaluate(el=>el.files.length),0);
  assert.equal(await input(dialog,'secret').inputValue(),'');
  assert.equal(await dialog.evaluate(el=>el.innerHTML.includes('-----BEGIN')),false);
}

async function checkState(page) {
  const loaded = page.waitForResponse(res=>res.url().endsWith('/api/state'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await (await loaded).finished();
  await page.waitForFunction(() => !document.querySelector('#refresh')?.hasAttribute('aria-busy'));
}

test('new App registration leads to a blank, file-only credential form with manual review guidance', async t => {
  const {page,calls,opened} = await setup(t,{width:320});
  await navigate(page,'overview');
  await role(page,'Register App').click();
  const registration = page.getByRole('dialog',{name:'Register a GitHub App'});
  const owner = registration.getByLabel('GitHub organization',{exact:true});
  const next = role(registration,'Continue to credentials');
  assert.equal(await next.count(),0);
  await owner.fill('Test-Organization');
  await role(registration,'Open GitHub').click();
  await next.waitFor();
  await owner.fill('Another-Organization');
  assert.equal(await next.count(),0);
  await role(registration,'Open GitHub').click();
  await next.click();
  const dialog = page.getByRole('dialog',{name:'Connect GitHub App'});
  await blank(dialog);
  assert.equal(await dialog.locator('textarea').count(),0);
  assert.equal(await input(dialog,'key').getAttribute('type'),'file');
  assert.equal(await input(dialog,'secret').getAttribute('type'),'password');
  assert.equal(await input(dialog,'secret').getAttribute('autocomplete'),'new-password');
  assert.equal(await dialog.getByRole('button',{name:/reveal|show secret/i}).count(),0);
  assert.equal(await input(dialog,'signedWebhooks').isChecked(),false);
  await dialog.getByText(/No webhook URL or secret needed/).waitFor();
  assert.equal(await input(dialog,'secret').isVisible(),false);
  await dialog.getByText(/private, unencrypted file/).waitFor();
  await fillApp(dialog);
  await page.evaluate(axe.source);
  for (const width of [320,390,780,1300]) {
    await page.setViewportSize({width,height:710});
    assert.deepEqual(await auditLayout(page),[]);
  }
  assert.equal(await page.evaluate(value=>document.body.innerHTML.includes(value),synthetic),false);
  assert.equal((await opened()).length,2);
  assert.equal(calls.length,0);
  await submit(page,'Save credentials');
  assert.deepEqual(calls,[{target:'/api/setup',method:'POST',data:{appId:42,privateKey:keyText,webhookSecret:synthetic}}]);
  assert.deepEqual(await page.evaluate(value=>[location.href.includes(value),document.body.innerHTML.includes(value),
    localStorage.length,sessionStorage.length],synthetic),[false,false,0,0]);
  assert.equal((await opened()).length,2);
});

test('invalid webhook and PEM inputs are discarded locally without any setup request', async t => {
  const {page,calls} = await setup(t);
  await role(page,'Connect GitHub').click();
  const dialog = page.getByRole('dialog');
  for (const [data,reason] of [
    [{secret:'x'.repeat(31)},/32–512 bytes/],
    [{secret:'é'.repeat(257)},/32–512 bytes/],
    [{secret:synthetic + ' '},/32–512 bytes/],
    [{secret:synthetic + '\u007f'},/32–512 bytes/],
    [{key:'x'.repeat(16385)},/16 KiB/],
    [{key:'No PEM document'},/one unencrypted RSA/],
    [{key:keyText+keyText},/one unencrypted RSA/],
    [{key:keyText.replaceAll('RSA PRIVATE KEY','ENCRYPTED PRIVATE KEY')},/one unencrypted RSA/]
  ]) {
    await fillApp(dialog,data);
    await role(dialog,'Save credentials').click();
    await dialog.getByRole('alert').filter({hasText:reason}).waitFor();
    await blank(dialog);
    assert.equal(calls.length,0);
  }
});

test('replacement needs fresh confirmation after failure and never echoes submitted data or server detail', async t => {
  const {page,calls} = await setup(t,{state:unconfigured({github:true}),respond:call=>({
    status:422,json:{error:'Unexpected detail ' + call.data.webhookSecret + ' ' + call.data.privateKey}
  })});
  await role(page,'Replace credentials').click();
  const dialog = page.getByRole('dialog');
  const confirm = dialog.getByLabel(/Replace the stored credentials/);
  await fillApp(dialog);
  await role(dialog,'Replace credentials').click();
  assert.equal(calls.length,0);
  await confirm.check();
  await role(dialog,'Replace credentials').click();
  await dialog.getByRole('alert').filter({hasText:/GitHub could not verify/}).waitFor();
  await blank(dialog);
  assert.equal(await confirm.isChecked(),false);
  assert.equal(await page.evaluate(value=>document.body.innerHTML.includes(value),synthetic),false);
  assert.equal((await page.content()).includes('Unexpected detail'),false);
  await fillApp(dialog);
  await role(dialog,'Replace credentials').click();
  assert.equal(calls.length,1);
  await submit(page,'Cancel');
  await role(page,'Replace credentials').click();
  await blank(dialog);
  assert.equal(await confirm.isChecked(),false);
});

test('setup changes during an open dialog block registration and cannot turn a connection into a replacement', async t => {
  const state = unconfigured();
  const {page,calls,opened} = await setup(t,{state});
  await role(page,'Register App').click();
  const dialog = page.getByRole('dialog');
  const owner = dialog.getByLabel('GitHub organization',{exact:true});
  await owner.fill('Sample-Org');
  state.system.setupLocked = true;
  await checkState(page);
  await role(dialog,'Open GitHub').click();
  await dialog.getByText(/Setup changed/).waitFor();
  assert.equal(await owner.inputValue(),'');
  assert.equal(await role(dialog,'Open GitHub').isDisabled(),true);
  assert.deepEqual(await opened(),[]);
  await submit(page,'Close');
  state.system.setupLocked = false;
  await role(page,'Refresh state').click();
  await role(page,'Connect GitHub').click();
  await fillApp(dialog);
  state.system.github = true;
  await checkState(page);
  await role(dialog,'Save credentials').click();
  await dialog.getByRole('alert').filter({hasText:/Setup changed/}).waitFor();
  await blank(dialog);
  assert.deepEqual(calls,[]);
  await submit(page,'Cancel');
  await role(page,'Replace credentials').waitFor();
});

test('navigation and session expiry during a file read do not submit a stale request', async t => {
  const {page,calls,expire} = await setup(t);
  await page.evaluate(() => {
    const read = File.prototype.text;
    File.prototype.text = async function () {
      await new Promise(resolve=>{window.finishReading = resolve;});
      return read.call(this);
    };
  });
  for (const lost of [false,true]) {
    await role(page,'Connect GitHub').click();
    const dialog = page.getByRole('dialog');
    await fillApp(dialog);
    await role(dialog,'Save credentials').click();
    await role(dialog,'Working…').waitFor();
    await blank(dialog);
    if (lost) {
      expire();
      await checkState(page);
      await page.getByLabel('Console access token').waitFor();
    } else await navigate(page,'overview');
    await page.evaluate(() => { window.finishReading(); delete window.finishReading; });
    await page.locator('dialog').waitFor({state:'detached'});
    if (lost) {
      await page.getByLabel('Console access token').fill('synthetic-token');
      await role(page,'Sign in').click();
      await page.locator('.intro').waitFor();
    }
    assert.deepEqual(calls,[]);
    assert.equal(await page.evaluate(value=>document.body.innerHTML.includes(value),synthetic),false);
  }
});

test('inactive webhooks can use a server-generated secret without ever submitting a typed value', async t => {
  const {page,calls,opened} = await setup(t,{width:320});
  await role(page,'Connect GitHub').click();
  const dialog = page.getByRole('dialog');
  const signed = dialog.getByLabel(/Use signed webhooks/);
  const secret = input(dialog,'secret');
  assert.equal(await signed.isChecked(),false);
  await fillApp(dialog);
  await signed.uncheck();
  await dialog.getByText(/No webhook URL or secret needed/).waitFor();
  assert.equal(await secret.isDisabled(),true);
  assert.equal(await secret.isVisible(),false);
  assert.equal(await secret.inputValue(),'');
  await signed.check();
  assert.equal(await secret.isEnabled(),true);
  assert.equal(await secret.inputValue(),'');
  assert.equal(await secret.getAttribute('type'),'password');
  await role(dialog,'Save credentials').click();
  assert.equal(calls.length,0);
  await signed.uncheck();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Save credentials');
  assert.deepEqual(calls,[{method:'POST',target:'/api/setup',data:{
    appId:42,privateKey:keyText,generateWebhookSecret:true}}]);
  assert.deepEqual(await opened(),[]);
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length),0);
});

test('server generation still requires replacement approval and is cleared after rejection', async t => {
  const {page,calls} = await setup(t,{state:unconfigured({github:true,webhook:true}),respond:call=>
    call.data.generateWebhookSecret ? {status:409,json:{error:'Untrusted response detail'}} : undefined});
  await role(page,'Replace credentials').click();
  const dialog = page.getByRole('dialog');
  const signed = input(dialog,'signedWebhooks');
  const confirm = dialog.getByLabel(/Replace the stored credentials/);
  assert.equal(await signed.isChecked(),true);
  await fillApp(dialog,{secret:''});
  await signed.uncheck();
  await dialog.getByText(/stops signed deliveries and commands/).waitFor();
  await role(dialog,'Replace credentials').click();
  assert.deepEqual(calls,[]);
  await confirm.check();
  await role(dialog,'Replace credentials').click();
  await dialog.getByRole('alert').filter({hasText:/Refresh Settings/}).waitFor();
  assert.equal(await dialog.getByText(/Untrusted response detail/).count(),0);
  await blank(dialog);
  assert.equal(await signed.isChecked(),true);
  assert.equal(await confirm.isChecked(),false);
  assert.equal(await input(dialog,'secret').isEnabled(),true);
  assert.deepEqual(calls,[{method:'POST',target:'/api/setup',data:{
    appId:42,privateKey:keyText,generateWebhookSecret:true}}]);
  await fillApp(dialog);
  await confirm.check();
  await submit(page,'Replace credentials');
  assert.deepEqual(calls[1],{method:'POST',target:'/api/setup',data:{
    appId:42,privateKey:keyText,webhookSecret:synthetic}});
  assert.equal(calls.length,2);
});
