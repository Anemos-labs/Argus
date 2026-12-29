// browser.cjs intercepts every request. The fixtures and answers here are
// synthetic and never reach a worker, provider, GitHub or an Argus service.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,session,role,heading,navigate,auditLayout} = require('./browser.cjs');

const open = () => ({paused:false,persisted:true,revision:''});
const paused = (revision = 'synthetic.Pause_03-A',persisted = true) => ({paused:true,persisted,revision});
const stateWith = value => {
  const state = fixture();
  state.system.modelPause = value;
  return state;
};
const card = page => page.getByRole('region',{name:'Emergency pause'});
const ack = page => card(page).getByRole('checkbox',{name:/all organizations and providers/});
const pause = page => role(card(page),'Pause model work');
const resume = page => role(card(page),'Resume model work');
const pauseRequest = {method:'POST',target:'/api/model/pause',data:{}};
const resumeRequest = revision => ({method:'POST',target:'/api/model/resume',data:{revision}});
const refresh = page => role(page,'Refresh state').click();

test('pause is immediate for every organization without a configured provider and stays pending across navigation', async t => {
  const state = stateWith(open());
  Object.assign(state.system,{engine:false,heimdallm:false,github:false,benchmark:false});
  let release;
  const waiting = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state,respond:async () => {
    await waiting;
    state.system.modelPause = paused();
  }});
  await navigate(page,'settings');
  await page.getByLabel('Organization',{exact:true}).selectOption('Lyra');
  await card(page).getByText(/every project across all organizations and providers/).waitFor();
  await card(page).getByText(/Requests already sent to a provider may still finish/).waitFor();
  assert.equal(await pause(page).isEnabled(),true);
  const request = page.waitForRequest(req => req.url().endsWith('/api/model/pause'));
  await pause(page).evaluate(el => { el.click(); el.click(); });
  await request;
  assert.equal(await page.getByRole('dialog').count(),0);
  assert.equal(await role(card(page),'Pausing…').isDisabled(),true);
  await navigate(page,'projects');
  await navigate(page,'settings');
  assert.equal(await role(card(page),'Pausing…').getAttribute('aria-busy'),'true');
  release();
  await ack(page).waitFor();
  assert.equal(await resume(page).isDisabled(),true);
  await card(page).getByText(/Canceled work will not restart automatically/).waitFor();
  assert.deepEqual(calls,[pauseRequest]);
});

test('resuming needs explicit scope acknowledgment and sends the exact paused revision once', async t => {
  const state = stateWith(paused());
  const revision = state.system.modelPause.revision;
  let release;
  const waiting = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state,respond:async () => {
    await waiting;
    state.system.modelPause = open();
  }});
  await navigate(page,'settings');
  assert.equal(await heading(page,'Test a manual review').count(),0);
  assert.equal(await resume(page).isDisabled(),true);
  await ack(page).focus();
  await page.keyboard.press('Space');
  assert.equal(await resume(page).isEnabled(),true);
  await ack(page).uncheck();
  assert.equal(await resume(page).isDisabled(),true);
  await ack(page).check();
  await navigate(page,'projects');
  await navigate(page,'settings');
  assert.equal(await ack(page).isChecked(),false);
  assert.equal(await resume(page).isDisabled(),true);
  assert.deepEqual(calls,[]);
  await ack(page).check();
  const request = page.waitForRequest(req => req.url().endsWith('/api/model/resume'));
  await resume(page).evaluate(el => { el.click(); el.click(); });
  await request;
  assert.equal(await role(card(page),'Resuming…').isDisabled(),true);
  assert.equal(await ack(page).count(),0);
  release();
  await pause(page).waitFor();
  assert.deepEqual(calls,[resumeRequest(revision)]);
});

test('a failed durable save refreshes the real gate, warns about restart and offers only a manual retry', async t => {
  const state = stateWith(open());
  let attempts = 0;
  const {page,calls} = await session(t,{state,respond:() => {
    if (++attempts === 1) {
      state.system.modelPause = paused('unsaved',false);
      return {status:503,json:{error:'Save failed.'}};
    }
    state.system.modelPause = paused('saved');
  }});
  await navigate(page,'settings');
  await pause(page).click();
  await card(page).getByRole('alert').filter({hasText:/restart may allow model work again/}).waitFor();
  assert.equal(await resume(page).count(),0);
  assert.equal(await ack(page).count(),0);
  assert.deepEqual(calls,[pauseRequest]);
  await role(card(page),'Retry pause').click();
  await ack(page).waitFor();
  assert.equal(await card(page).getByRole('alert').count(),0);
  assert.equal(await resume(page).isDisabled(),true);
  assert.deepEqual(calls,[pauseRequest,pauseRequest]);
});

test('a conflicting pause revision discards the old acknowledgment and never retries automatically', async t => {
  const state = stateWith(paused('first'));
  const {page,calls} = await session(t,{state,respond:call => {
    if (call.data.revision === 'first') {
      state.system.modelPause = paused('Replacement.2');
      return {status:409,json:{error:'Review the new pause.'}};
    }
    state.system.modelPause = open();
  }});
  await navigate(page,'settings');
  await ack(page).check();
  await resume(page).click();
  await card(page).getByRole('alert').filter({hasText:/pause changed/}).waitFor();
  assert.equal(await ack(page).isChecked(),false);
  assert.equal(await resume(page).isDisabled(),true);
  assert.deepEqual(calls,[resumeRequest('first')]);
  await ack(page).check();
  await resume(page).click();
  await pause(page).waitFor();
  assert.deepEqual(calls,[resumeRequest('first'),resumeRequest('Replacement.2')]);
});

test('a late response cannot carry a pending pause or an error into a new session', async t => {
  let release;
  const waiting = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state:stateWith(open()),respond:async () => {
    await waiting;
    return {status:503,json:{error:'Earlier operator error.'}};
  }});
  await navigate(page,'settings');
  const sent = page.waitForRequest(req => req.url().endsWith('/api/model/pause'));
  await pause(page).click();
  await sent;
  await role(page,'Sign out').click();
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
  await navigate(page,'settings');
  assert.equal(await pause(page).isEnabled(),true);
  const reply = page.waitForResponse(res => res.url().endsWith('/api/model/pause'));
  release();
  await (await reply).finished();
  await refresh(page);
  assert.equal(await pause(page).isEnabled(),true);
  assert.equal(await card(page).getByRole('alert').count(),0);
  assert.deepEqual(calls,[pauseRequest]);
});

test('a keyboard pause returns focus to the outcome before the new acknowledgment', async t => {
  const state = stateWith(open());
  const {page,calls} = await session(t,{state,respond:() => {state.system.modelPause = paused();}});
  await navigate(page,'settings');
  await pause(page).focus();
  await page.keyboard.press('Enter');
  await ack(page).waitFor();
  assert.equal(await card(page).evaluate(el => el === document.activeElement),true);
  await page.keyboard.press('Tab');
  assert.equal(await ack(page).evaluate(el => el === document.activeElement),true);
  assert.deepEqual(calls,[pauseRequest]);
});

test('a background change while the checkbox has focus invalidates the visible decision before sending', async t => {
  const state = stateWith(paused('old'));
  const {page,calls} = await session(t,{state});
  await navigate(page,'settings');
  await ack(page).check();
  await ack(page).focus();
  state.system.modelPause = paused('new');
  const refreshed = page.waitForResponse(res => res.url().endsWith('/api/state'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await (await refreshed).finished();
  await page.waitForFunction(() => !document.querySelector('#refresh').hasAttribute('aria-busy'));
  await resume(page).click();
  await card(page).getByRole('alert').filter({hasText:/pause changed/}).waitFor();
  assert.equal(await resume(page).isDisabled(),true);
  assert.equal(await ack(page).isChecked(),false);
  assert.deepEqual(calls,[]);
});

test('offline workers can be paused, but sample mode, lost state and missing revisions block decisions', async t => {
  const state = stateWith(open());
  Object.assign(state.system,{runtime:'offline',offline:true,engine:false,heimdallm:false});
  let unavailable = false;
  const {page,calls} = await session(t,{state,respondState:() => unavailable ?
    {status:503,json:{error:'Unavailable'}} : undefined,respond:() => {
      state.system.modelPause = paused('current');
      unavailable = true;
    }});
  await navigate(page,'settings');
  assert.equal(await pause(page).isEnabled(),true);
  await role(page,'Explore sample data').click();
  await navigate(page,'settings');
  assert.equal(await card(page).count(),0);
  await role(page,'Exit preview').click();
  await navigate(page,'settings');
  await pause(page).click();
  await role(page,'Retry').waitFor();
  assert.equal(await pause(page).isDisabled(),true);
  unavailable = false;
  await role(page,'Retry').click();
  await ack(page).check();
  unavailable = true;
  await refresh(page);
  await role(page,'Retry').waitFor();
  assert.equal(await resume(page).isDisabled(),true);
  assert.equal(await ack(page).count(),0);
  unavailable = false;
  state.system.modelPause = paused('');
  await role(page,'Retry').click();
  await card(page).getByText(/pause revision is unavailable/).waitFor();
  assert.equal(await resume(page).isDisabled(),true);
  assert.equal(await ack(page).count(),0);
  assert.deepEqual(calls,[pauseRequest]);
});

test('controls fit mobile and desktop settings with a visible pause, resume or save warning', async t => {
  const state = stateWith(open());
  const {page,calls} = await session(t,{state});
  await navigate(page,'settings');
  await page.evaluate(axe.source);
  for (const [value,action] of [[open(),'Pause model work'],[paused(),'Resume model work'],[paused('local',false),'Retry pause']]) {
    state.system.modelPause = value;
    await refresh(page);
    await role(card(page),action).waitFor();
    for (const width of [320,740,1380]) {
      await page.setViewportSize({width,height:840});
      assert.deepEqual(await auditLayout(page),[],action + ' at ' + width);
    }
  }
  assert.deepEqual(calls,[]);
});
