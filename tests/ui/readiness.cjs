const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {role,link,heading,last,fixture,session,navigate,auditLayout} = require('./browser.cjs');

function freshSetup() {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',engine:false,engineStatus:'No local Astra login.',
    appName:'',github:false,webhook:false,benchmark:false,corpora:[],planCorpora:['fixtures']});
  state.projects = [];
  return state;
}
const refreshCall = {method:'POST',target:'/api/engine/refresh',data:{}};

test('first install distinguishes the App, provider login, worker mode and webhook delivery at narrow and wide widths', async t => {
  const {page,calls} = await session(t,{state:freshSetup()});
  await heading(page,'Connect your GitHub App').waitFor();
  await page.getByText('Webhook handler').waitFor();
  await link(page,'View setup').click();
  await heading(page,'Settings').waitFor();
  await page.getByText('No local Astra login.').waitFor();
  await page.getByText(/Login validity, quota and model access remain unverified/).waitFor();
  await page.getByText(/Delivery is unverified here/).waitFor();
  await role(page,'Setup guide').click();
  await page.getByText(/A GitHub admin creates an App/).waitFor();
  for (const id of ['provider','key','isolation','webhook']) await page.locator('#' + id + '-guide summary').click();
  await page.getByText(/Keep passwords, session files and login codes out of Argus/).waitFor();
  await page.getByText(/Provider credentials are read-only in this console/).waitFor();
  assert.doesNotMatch(await page.locator('main').innerText(),/host admin|sleipnir login|SLEIPNIR_HOME|ARGUS_HOME|HEIMDALLM_API_KEY_FILE|chmod/i);
  await page.getByText(/signed ping/).waitFor();
  assert.equal(await page.locator('.setup-panels input,.setup-panels textarea').count(),0);
  assert.equal(calls.length,0);
  await page.evaluate(axe.source);
  for (const width of [320,390,740,930,1380]) {
    await page.setViewportSize({width,height:840});
    assert.deepEqual(await auditLayout(page),[], 'expanded setup at ' + width);
  }
  await role(page,'Connect GitHub').click();
  await page.getByRole('dialog').getByText(/private, unencrypted file/).waitFor();
  await role(page,'Cancel').click();
  assert.equal(calls.length,0);
});

test('runtime recheck is explicit and single-flight, retains guides and reloads the latest Astra availability', async t => {
  const state = freshSetup();
  let release;
  const wait = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state,width:360,respond:async call => {
    if (call.target === refreshCall.target) await wait;
  }});
  await navigate(page,'settings');
  await page.locator('#provider-guide summary').click();
  assert.equal(calls.length,0);
  await role(page,'Recheck runtime').click();
  await page.getByText(/up to 35 seconds/).waitFor();
  assert.equal(await role(page,'Checking runtime…').isDisabled(),true);
  await navigate(page,'evaluations');
  assert.equal(await role(page,'Start evaluation').count(),0);
  await role(page,'Preview plan').waitFor();
  await navigate(page,'settings');
  assert.equal(await role(page,'Checking runtime…').isDisabled(),true);
  await page.locator('#provider-guide summary').click();
  Object.assign(state.system,{engine:true,engineStatus:'Astra login files meet local requirements.',benchmark:true,corpora:['fixtures']});
  release();
  await page.getByText('Astra login files meet local requirements.').waitFor();
  await page.getByText(/Local check completed/).waitFor();
  await page.getByText('Local checks passed',{exact:true}).waitFor();
  await page.getByText(/Keep passwords, session files and login codes out of Argus/).waitFor();
  assert.equal(await role(page,'Recheck runtime').isEnabled(),true);
  await link(page,'Open evaluations').click();
  await role(page,'Start evaluation').waitFor();
  assert.equal(await role(page,'Preview plan').count(),0);
  assert.deepEqual(calls,[refreshCall]);
});

test('a completed local check can leave both providers unavailable or enable only a Heimdallm team', async t => {
  const state = freshSetup();
  Object.assign(state.system,{github:true,appName:'Sample App',webhook:true,setupLocked:true});
  const {page,calls} = await session(t,{state});
  await navigate(page,'settings');
  await page.getByText(/App credentials are read-only in this console/).waitFor();
  assert.equal(await role(page,'Replace credentials').count(),0);
  await role(page,'Add project').waitFor();
  await role(page,'Recheck runtime').click();
  await page.getByText(/No provider passed local checks/).waitFor();
  assert.equal(await link(page,'Open evaluations').count(),0);
  state.system.heimdallm = true;
  await role(page,'Recheck runtime').click();
  await page.locator('.setting').filter({hasText:'Heimdallm key'}).getByText('Local checks passed').waitFor();
  assert.equal(await link(page,'Open evaluations').count(),0);
  assert.deepEqual(calls,[refreshCall,refreshCall]);
});

test('runtime conflicts recover, and a failed worker recheck disables stale review and benchmark controls', async t => {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',engine:true,heimdallm:true,benchmark:true,corpora:['fixtures']});
  let attempts = 0;
  let stateRequests = 0;
  const {page,calls} = await session(t,{state,respondState:() => {stateRequests++;},respond:() => {
    if (++attempts === 1) return {status:409,json:{error:'untrusted-provider-message'}};
    Object.assign(state.system,{engine:false,heimdallm:false,benchmark:false,corpora:[],
      engineStatus:'File-only isolation checks failed.'});
    return {status:503,json:{error:'untrusted-provider-message'}};
  }});
  await navigate(page,'settings');
  await role(page,'Recheck runtime').click();
  await page.getByRole('alert').getByText(/already running/).waitFor();
  assert.ok(stateRequests >= 2);
  await role(page,'Recheck runtime').click();
  await page.getByRole('alert').getByText(/Runtime requirements failed/).waitFor();
  assert.ok(!(await page.content()).includes('untrusted-provider-message'));
  await page.getByText('File-only isolation checks failed.').waitFor();
  assert.equal(await link(page,'Open evaluations').count(),0);
  await navigate(page,'reviews');
  assert.equal(await role(page,'Run review').isDisabled(),true);
  await navigate(page,'evaluations');
  assert.equal(await role(page,'Start evaluation').count(),0);
  assert.deepEqual(calls,[refreshCall,refreshCall]);
});

test('failed state reload never presents cached provider access as a successful recheck', async t => {
  const state = fixture();
  let disconnected = false;
  const {page,calls} = await session(t,{state,respond:() => {disconnected = true;},
    respondState:()=>disconnected ? {status:503,json:{error:'Unavailable'}} : undefined});
  await navigate(page,'settings');
  await role(page,'Recheck runtime').click();
  await page.getByText(/updated state is unavailable/).waitFor();
  assert.equal(await role(page,'Recheck runtime').isDisabled(),true);
  disconnected = false;
  await role(page,'Retry').click();
  await page.getByText(/Local check completed/).waitFor();
  assert.deepEqual(last(calls),refreshCall);
});

test('runtime checks are unavailable offline, in the sample workspace and across sessions', async t => {
  const state = freshSetup();
  Object.assign(state.system,{offline:true,runtime:'offline'});
  const {page,calls} = await session(t,{state,respond:()=>({status:401,json:{error:'Session ended'}})});
  await navigate(page,'settings');
  await heading(page,'This deployment is offline').waitFor();
  assert.equal(await role(page,'Recheck runtime').count(),0);
  await role(page,'Explore sample data').click();
  await navigate(page,'settings');
  assert.equal(await role(page,'Recheck runtime').count(),0);
  assert.equal(calls.length,0);
  Object.assign(state.system,{offline:false,runtime:'docker'});
  await role(page,'Exit preview').click();
  await navigate(page,'settings');
  await role(page,'Recheck runtime').click();
  const access = page.getByLabel('Console access token');
  await access.fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
  await navigate(page,'settings');
  assert.equal(await page.getByText(/Local check completed|Session ended|Checking runtime/).count(),0);
  assert.equal(await role(page,'Recheck runtime').isEnabled(),true);
  assert.deepEqual(calls,[refreshCall]);
});

test('a delayed 401 from a prior session cannot sign out the current operator', async t => {
  let release;
  const pending = new Promise(resolve => {release = resolve;});
  const {page} = await session(t,{state:freshSetup(),respond:async call => {
    assert.deepEqual(call,refreshCall);
    await pending;
    return {status:401,json:{error:'Prior session ended'}};
  }});
  const request = page.waitForRequest(req => req.url().endsWith('/api/engine/refresh'));
  await navigate(page,'settings');
  await role(page,'Recheck runtime').click();
  await request;
  await role(page,'Sign out').click();
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
  await navigate(page,'settings');
  const reply = page.waitForResponse(res => res.url().endsWith('/api/engine/refresh'));
  release();
  const response = await reply;
  await response.finished();
  // Interact in the new session after delivery to catch a late sign-in reset.
  await navigate(page,'evaluations');
  await navigate(page,'settings');
  assert.equal(await role(page,'Recheck runtime').isEnabled(),true);
  assert.equal(await page.getByText(/Prior session ended|Session expired|Checking runtime/).count(),0);
});
