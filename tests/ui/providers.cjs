// Isolated browser state only. Every request, including the simulated sign-in
// popup, is fulfilled locally. Never visit the external key-management page.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,role,link,heading,session,navigate,last,origin,auditLayout} = require('./browser.cjs');

const syntheticKey = 'sk-hd-v1-synthetic-example';
const email = 'reviewer@example.invalid';
const revision = 'synthetic-credential-revision';
const flowId = 'synthetic-internal-flow';
const region = page => page.getByRole('region',{name:'Review providers'});
const dialog = page => page.getByRole('dialog');
const openKey = page => role(region(page),'Add API key').click();
const saveKey = page => role(dialog(page),'Save key');
const approve = page => dialog(page).getByRole('checkbox');
const keyInput = page => dialog(page).getByLabel('Heimdallm API key',{exact:true});
const accountInput = page => dialog(page).getByLabel('Account email',{exact:true});
const request = (path,data) => ({target:'/api/providers/'+path,method:'POST',data});
const flow = (phase,overrides={}) => ({
  phase,flowId,busy:true,expiresAt:new Date(Date.now()+280000).toISOString(),...overrides
});

function managed(changes={}) {
  const state = fixture();
  Object.assign(state.system,{runtime:'file-only',engine:false,model:'astra6.3',
    providerSetup:{managed:true,chatgpt:false,heimdallm:false,busy:false,phase:'idle',revision,...changes},
    modelPause:{paused:false,persisted:true,revision:'sample-pause'}});
  return state;
}

async function setup(t,options={}) {
  const result = await session(t,{state:managed(),...options});
  await navigate(result.page,'settings');
  await region(result.page).waitFor();
  return result;
}

async function privateState(page,...values) {
  const storage = await page.evaluate(()=>[localStorage.length,sessionStorage.length]);
  assert.deepEqual(storage,[0,0]);
  const content = await page.content();
  for (const value of values) {
    assert.ok(!content.includes(value),'An opaque or secret field appeared in page markup');
    assert.ok(!page.url().includes(value),'An opaque or secret field appeared in the URL');
  }
}

async function refresh(page) {
  const response = page.waitForResponse(r=>r.url()===origin+'/api/state');
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await (await response).finished();
  await page.waitForFunction(()=>!document.getElementById('refresh')?.hasAttribute('aria-busy'));
}

test('native ChatGPT sign-in waits for deliberate handoff and masked account confirmation',async t=>{
  const state=managed();
  const cfg=state.system.providerSetup;
  const {page,calls}=await setup(t,{state,respond:call=>{
    if (call.target.endsWith('/start')) Object.assign(cfg,flow('starting'),{revision:'staged'});
    if (call.target.endsWith('/confirm')) cfg.phase='saving';
  }});
  const panel=region(page);
  assert.equal(calls.length,0);
  assert.equal(await panel.getByRole('link',{name:'Open ChatGPT'}).count(),0);
  await role(panel,'Sign in with ChatGPT').click();
  await panel.getByText('Preparing sign-in').waitFor();
  assert.deepEqual(calls,[request('chatgpt/start',{revision})]);
  assert.equal(await role(panel,'Add API key').isDisabled(),true);
  assert.equal(await role(panel,'Cancel sign-in').isEnabled(),true);
  cfg.phase='authorize';
  await refresh(page);
  const open=link(panel,'Open ChatGPT');
  await open.waitFor();
  assert.equal(await open.getAttribute('href'),'/api/providers/chatgpt/open');
  assert.equal(await open.getAttribute('rel'),'noopener noreferrer');
  assert.equal(await open.getAttribute('referrerpolicy'),'no-referrer');
  assert.equal(await open.getAttribute('target'),'_blank');
  await privateState(page,revision,flowId);
  const opened=[];
  await page.context().route('**/*',route=>{
    const req=route.request();
    opened.push([req.url(),req.method(),req.headers().referer]);
    return route.fulfill({contentType:'text/plain',body:'Simulated browser handoff'});
  });
  const popupPromise=page.context().waitForEvent('page');
  await open.click();
  const popup=await popupPromise;
  await popup.getByText('Simulated browser handoff').waitFor();
  assert.equal(await popup.evaluate(()=>window.opener===null),true);
  await popup.close();
  await page.bringToFront();
  await page.context().unroute('**/*');
  assert.deepEqual(opened,[[origin+'/api/providers/chatgpt/open','GET',undefined]]);
  cfg.phase='exchanging';
  await refresh(page);
  await panel.getByText('Waiting for ChatGPT').waitFor();
  assert.equal(await open.count(),0);
  cfg.phase='confirm';
  await refresh(page);
  await role(panel,'Confirm email').click();
  const input=accountInput(page);
  assert.equal(await input.getAttribute('type'),'password');
  assert.equal(await input.getAttribute('autocomplete'),'off');
  assert.equal(await input.inputValue(),'');
  for (const invalid of ['invalid','user@invalid@again','a b@example.invalid','a'.repeat(254)+'@example.invalid','é@example.invalid']) {
    await input.fill(invalid);
    assert.equal(await role(dialog(page),'Confirm account').isDisabled(),true);
  }
  await input.fill(email);
  await privateState(page,email,flowId,revision);
  assert.equal(calls.length,1);
  await role(dialog(page),'Confirm account').click();
  await dialog(page).waitFor({state:'hidden'});
  await panel.getByText('Saving the login').waitFor();
  assert.equal(await role(panel,'Cancel sign-in').count(),0);
  assert.deepEqual(calls[1],request('chatgpt/confirm',{flowId,email}));
  Object.assign(cfg,{phase:'complete',chatgpt:true,busy:false,flowId:undefined,expiresAt:undefined,revision:'finished'});
  state.system.engine=true;
  await refresh(page);
  await role(panel,'Replace login').waitFor();
  await panel.getByText('Login saved').waitFor();
  assert.equal(await role(panel,'Confirm email').count(),0);
  assert.equal(calls.length,2);
  await privateState(page,email,flowId,'finished');
});

test('active sign-ins can be canceled despite busy status until saving starts',async t=>{
  const state=managed(flow('starting'));
  const cfg=state.system.providerSetup;
  const {page,calls}=await setup(t,{state,respond:()=>{
    Object.assign(cfg,{phase:'idle',flowId:undefined,busy:false,expiresAt:undefined});
  }});
  for (const phase of ['starting','authorize','exchanging','confirm']) {
    const id='sample-'+phase;
    Object.assign(cfg,flow(phase,{flowId:id}));
    await refresh(page);
    await role(region(page),'Cancel sign-in').click();
    await role(region(page),'Sign in with ChatGPT').waitFor();
    assert.deepEqual(last(calls),request('chatgpt/cancel',{flowId:id}));
  }
  assert.equal(calls.length,4);
  Object.assign(cfg,flow('saving'));
  await refresh(page);
  assert.equal(await role(region(page),'Cancel sign-in').count(),0);
  assert.equal(await role(region(page),'Add API key').isDisabled(),true);
  Object.assign(cfg,{phase:'failed',busy:false,flowId:undefined});
  await refresh(page);
  await page.getByText(/The sign-in did not finish/).waitFor();
  assert.equal(await role(region(page),'Sign in with ChatGPT').isEnabled(),true);
  assert.equal(calls.length,4);
});

test('Heimdallm keys are write-only, validated and explicitly approved for paid external use',async t=>{
  const state=managed();
  let release;
  const wait=new Promise(resolve=>{release=resolve;});
  const {page,calls}=await setup(t,{state,respond:async()=>{
    await wait;
    state.system.heimdallm=true;
    Object.assign(state.system.providerSetup,{heimdallm:true,revision:'saved-key'});
    return {json:{ok:true,identity:email,key:syntheticKey}};
  }});
  await openKey(page);
  const input=keyInput(page);
  const inputHandle=await input.elementHandle();
  const external=link(dialog(page),'Manage Heimdallm keys');
  assert.equal(await external.getAttribute('href'),'https://staging.heimdallm.com/account?tab=keys');
  assert.equal(await external.getAttribute('rel'),'noopener noreferrer');
  await dialog(page).getByText(/Argus sends it to Heimdallm over HTTPS for validation/).waitFor();
  await dialog(page).getByText(/paid external processing/).waitFor();
  assert.equal(await input.getAttribute('type'),'password');
  assert.equal(await input.getAttribute('autocomplete'),'off');
  assert.equal(await dialog(page).getByRole('button',{name:/reveal|show|copy/i}).count(),0);
  assert.equal(await approve(page).isChecked(),false);
  await input.fill(syntheticKey);
  assert.equal(await saveKey(page).isDisabled(),true);
  await approve(page).check();
  for (const value of ['','no-prefix','sk-hd-v1-abcde','sk-hd-v1-a b c d','sk-hd-v1-abcdefé',
    ' '+syntheticKey,syntheticKey+' ','sk-hd-v1-'+'z'.repeat(4088)]) {
    await input.fill(value);
    assert.equal(await saveKey(page).isDisabled(),true);
  }
  for (const value of ['sk-hd-v1-abcdef','sk-hd-v1-'+'z'.repeat(4087),syntheticKey]) {
    await input.fill(value);
    assert.equal(await saveKey(page).isEnabled(),true);
  }
  await privateState(page,syntheticKey,email,revision);
  assert.deepEqual(calls,[]);
  const sent=page.waitForRequest(req=>req.url().endsWith('/api/providers/heimdallm/save'));
  await saveKey(page).click();
  await sent;
  assert.equal(await inputHandle.evaluate(node=>node.value),'');
  assert.equal(await approve(page).isChecked(),false);
  assert.equal(await role(dialog(page),'Working…').isDisabled(),true);
  await privateState(page,syntheticKey);
  release();
  await dialog(page).waitFor({state:'hidden'});
  await region(page).getByText('Key saved').waitFor();
  assert.deepEqual(calls,[request('heimdallm/save',{revision,key:syntheticKey})]);
  await privateState(page,syntheticKey,email,'saved-key');
  await role(region(page),'Replace API key').click();
  assert.equal(await input.inputValue(),'');
  assert.equal(await approve(page).isChecked(),false);
  await input.fill(syntheticKey);
  await role(dialog(page),'Cancel').click();
  await dialog(page).waitFor({state:'hidden'});
  assert.equal(calls.length,1);
});

test('replacement, approval and local disconnect remain separate while model work is paused',async t=>{
  const state=managed({chatgpt:true,heimdallm:true});
  state.system.modelPause.paused=true;
  const cfg=state.system.providerSetup;
  const {page,calls}=await setup(t,{state,respond:call=>{
    if(call.target.endsWith('/disconnect')) {
      const provider=call.target.split('/').at(-2);
      cfg[provider]=false;
      cfg.revision='removed-'+provider;
    }
  }});
  const panel=region(page);
  await panel.getByText('Login saved').waitFor();
  await panel.getByText('Key saved').waitFor();
  assert.equal(await panel.getByText('Recheck runtime',{exact:true}).count(),2);
  await role(panel,'Replace login').click();
  const replacement=role(dialog(page),'Start replacement');
  assert.equal(await replacement.isDisabled(),true);
  await role(dialog(page),'Cancel').click();
  assert.equal(calls.length,0);
  await role(panel,'Replace login').click();
  await approve(page).check();
  await replacement.click();
  await dialog(page).waitFor({state:'hidden'});
  assert.deepEqual(calls,[request('chatgpt/start',{revision})]);
  await role(panel,'Replace API key').click();
  await keyInput(page).fill(syntheticKey);
  assert.equal(await role(dialog(page),'Replace key').isDisabled(),true);
  await approve(page).check();
  await role(dialog(page),'Replace key').click();
  await dialog(page).waitFor({state:'hidden'});
  assert.deepEqual(last(calls),request('heimdallm/save',{revision,key:syntheticKey}));
  for(const name of ['ChatGPT','Heimdallm']) {
    const disconnect=role(panel,'Disconnect '+name);
    const before=calls.length;
    await disconnect.click();
    await dialog(page).getByText(/only disconnects Argus/).waitFor();
    await role(dialog(page),'Cancel').click();
    assert.equal(calls.length,before);
    const seen=cfg.revision;
    await disconnect.click();
    await role(dialog(page),'Disconnect locally').click();
    await dialog(page).waitFor({state:'hidden'});
    assert.deepEqual(last(calls),request(name.toLowerCase()+'/disconnect',{revision:seen}));
    assert.equal(await disconnect.count(),0);
  }
  assert.equal(calls.length,4);
  assert.equal(await role(panel,'Sign in with ChatGPT').isEnabled(),true);
  assert.equal(await role(panel,'Add API key').isEnabled(),true);
  await privateState(page,syntheticKey,revision);
});

test('stale key and account dialogs cannot reuse prior decisions after a poll',async t=>{
  const state=managed();
  const cfg=state.system.providerSetup;
  const {page,calls}=await setup(t,{state});
  await openKey(page);
  await keyInput(page).fill(syntheticKey);
  await approve(page).check();
  cfg.revision='rotated-by-another-session';
  await refresh(page);
  await saveKey(page).click();
  await dialog(page).waitFor({state:'hidden'});
  await region(page).getByRole('alert').getByText(/Provider setup changed/).waitFor();
  assert.equal(calls.length,0);
  await openKey(page);
  assert.equal(await keyInput(page).inputValue(),'');
  assert.equal(await approve(page).isChecked(),false);
  await role(dialog(page),'Cancel').click();
  Object.assign(cfg,flow('confirm'));
  await refresh(page);
  await role(region(page),'Confirm email').click();
  await accountInput(page).fill(email);
  cfg.flowId='different-flow';
  await refresh(page);
  await role(dialog(page),'Confirm account').click();
  await dialog(page).waitFor({state:'hidden'});
  await role(region(page),'Confirm email').click();
  assert.equal(await accountInput(page).inputValue(),'');
  await accountInput(page).fill(email);
  cfg.expiresAt=new Date(Date.now()-1000).toISOString();
  await refresh(page);
  await role(dialog(page),'Confirm account').click();
  await dialog(page).waitFor({state:'hidden'});
  await region(page).getByText('Sign-in unavailable').waitFor();
  assert.equal(await role(region(page),'Confirm email').count(),0);
  assert.equal(await role(region(page),'Cancel sign-in').isEnabled(),true);
  await privateState(page,email,syntheticKey,flowId,'different-flow');
  assert.deepEqual(calls,[]);
});

test('key failures use fixed messages, discard secrets and refresh the revision without retrying',async t=>{
  const state=managed();
  const statuses=[[400,/key format was not accepted/],[409,/Provider setup changed/],[422,/could not validate this key/],
    [503,/temporarily unavailable/],[500,/could not confirm the change/]];
  let count=0;
  const {page,calls}=await setup(t,{state,respond:()=>{
    state.system.providerSetup.revision='renewed-'+count;
    return {status:statuses[count++][0],json:{error:syntheticKey+' '+email}};
  }});
  for(const [i,[,message]] of statuses.entries()) {
    await openKey(page);
    assert.equal(await keyInput(page).inputValue(),'');
    assert.equal(await approve(page).isChecked(),false);
    await approve(page).check();
    await keyInput(page).fill(syntheticKey);
    await saveKey(page).click();
    await dialog(page).waitFor({state:'hidden'});
    await region(page).getByRole('alert').filter({hasText:message}).waitFor();
    assert.equal(calls.length,i+1);
    assert.deepEqual(last(calls),request('heimdallm/save',{revision:i?'renewed-'+(i-1):revision,key:syntheticKey}));
    await privateState(page,email,syntheticKey,'renewed-');
  }
});

test('session expiry discards a typed key, and a delayed failure cannot affect the next operator',async t=>{
  const state=managed();
  let release;
  const wait=new Promise(resolve=>{release=resolve;});
  const {page,calls,expire}=await setup(t,{state,respond:async()=>{
    await wait;
    return {status:401,json:{error:'obsolete-response'}};
  }});
  await openKey(page);
  await keyInput(page).fill(syntheticKey);
  const detached=await keyInput(page).elementHandle();
  expire();
  await refresh(page);
  const signIn=async()=>{
    await page.getByLabel('Console access token').fill('synthetic-token');
    await role(page,'Sign in').click();
    await heading(page,'Security overview').waitFor();
    await navigate(page,'settings');
  };
  await signIn();
  assert.equal(await detached.evaluate(el=>el.value),'');
  assert.equal(calls.length,0);
  const started=page.waitForRequest(req=>req.url().endsWith('/providers/chatgpt/start'));
  await role(region(page),'Sign in with ChatGPT').click();
  await started;
  await role(page,'Sign out').click();
  await signIn();
  const response=page.waitForResponse(r=>r.url().endsWith('/providers/chatgpt/start'));
  release();
  await (await response).finished();
  await openKey(page);
  assert.equal(await keyInput(page).inputValue(),'');
  assert.equal(await approve(page).isChecked(),false);
  await privateState(page,syntheticKey,'obsolete-response');
  assert.deepEqual(calls,[request('chatgpt/start',{revision})]);
});

test('credentials are editable only for a managed live file-only installation',async t=>{
  const state=managed();
  delete state.system.providerSetup;
  const {page,calls}=await setup(t,{state});
  const panel=region(page);
  for (const flags of [null,{offline:true},{runtime:'offline'},{runtime:'docker'},{runtime:'unknown'},
    {providerSetup:{...managed().system.providerSetup,managed:false}},
    {providerSetup:{...managed().system.providerSetup,phase:'unknown'}},
    {providerSetup:{...managed().system.providerSetup,revision:''}}]) {
    if (flags) {
      Object.assign(state.system,managed().system,flags);
      await refresh(page);
    }
    assert.equal(await panel.getByRole('button').count(),0);
    assert.equal(await panel.getByRole('link').count(),0);
    assert.equal(await panel.locator('input').count(),0);
  }
  Object.assign(state.system,managed().system);
  await refresh(page);
  const start=role(panel,'Sign in with ChatGPT');
  assert.equal(await start.isEnabled(),true);
  await role(page,'Explore sample data').click();
  await navigate(page,'settings');
  assert.equal(await panel.getByRole('button').count(),0);
  assert.equal(await panel.getByRole('link').count(),0);
  assert.deepEqual(calls,[]);
});

test('another session or active work blocks credential changes without leaking a handoff',async t=>{
  const state=managed({busy:true,phase:'busy'});
  const cfg=state.system.providerSetup;
  const {page,calls}=await setup(t,{state});
  const panel=region(page);
  await panel.getByText(/Wait for active work/).waitFor();
  assert.equal(await role(panel,'Sign in with ChatGPT').isDisabled(),true);
  assert.equal(await role(panel,'Add API key').isDisabled(),true);
  assert.equal(await link(panel,'Open ChatGPT').count(),0);
  Object.assign(cfg,{phase:'idle',chatgpt:true,heimdallm:true});
  await refresh(page);
  for (const label of ['Replace login','Replace API key','Disconnect ChatGPT','Disconnect Heimdallm']) {
    assert.equal(await role(panel,label).isDisabled(),true);
  }
  Object.assign(cfg,flow('authorize',{flowId:undefined}));
  await refresh(page);
  await panel.getByText('Sign-in unavailable').waitFor();
  assert.equal(await link(panel,'Open ChatGPT').count(),0);
  assert.equal(await role(panel,'Cancel sign-in').isDisabled(),true);
  assert.deepEqual(calls,[]);
});

test('a different browser origin gets a local address hint and no ChatGPT sign-in handoff',async t=>{
  const {page,calls}=await setup(t);
  const path=require('node:path');
  const alternatives=['http://localhost:40331','http://127.0.0.1:900','https://127.0.0.1:40331'];
  // A minimal, fully intercepted document exercises location semantics without
  // changing production origin checks or contacting a real listener.
  for (const alternate of alternatives) await page.route(alternate+'/**',route=>{
    const target=new URL(route.request().url()).pathname.slice(1);
    if (!target) return route.fulfill({contentType:'text/html',body:'<!doctype html><title>Test</title><main></main>'});
    if (!['providers.js','ui.js'].includes(target)) return route.abort();
    return route.fulfill({path:path.resolve(__dirname,'../../internal/console/web',target)});
  });
  for (const alternate of alternatives) {
    await page.goto(alternate);
    for (const config of [managed(),managed(flow('authorize'))]) {
      const action=await page.evaluate(async system=>{
        const {reviewProviders,providerAction}=await import('/providers.js');
        const ctx={system,view:{},currentSystem:()=>system,currentProviderSetup:()=>system.providerSetup};
        document.querySelector('main').replaceChildren(reviewProviders(ctx,()=>null));
        return providerAction(ctx,'astra');
      },config.system);
      assert.equal(action,'');
      await region(page).getByText('http://127.0.0.1:PORT',{exact:true}).waitFor();
      assert.equal(await role(region(page),'Sign in with ChatGPT').count(),0);
      assert.equal(await link(region(page),'Open ChatGPT').count(),0);
    }
  }
  assert.equal(calls.length,0);
});

test('credential dialogs are discarded when leaving Settings',async t=>{
  const {page,calls}=await setup(t);
  await openKey(page);
  const input=await keyInput(page).elementHandle();
  await input.fill(syntheticKey);
  await approve(page).check();
  const old=await saveKey(page).elementHandle();
  await navigate(page,'projects');
  await dialog(page).waitFor({state:'hidden'});
  assert.equal(await input.evaluate(el=>el.value),'');
  await navigate(page,'settings');
  await old.evaluate(el=>el.click());
  await openKey(page);
  assert.equal(await keyInput(page).inputValue(),'');
  assert.equal(await approve(page).isChecked(),false);
  assert.deepEqual(calls,[]);
});

test('provider controls, active sign-in and masked approval dialogs fit narrow and desktop screens',async t=>{
  const state=managed();
  const {page,calls}=await setup(t,{state,width:320});
  await page.evaluate(axe.source);
  async function audit(width,height) {
    await page.setViewportSize({width,height});
    assert.deepEqual(await auditLayout(page),[],width+' × '+height);
    const overflow=await page.evaluate(()=>[...document.querySelectorAll('#providers *,dialog *, .console-stats *')]
      .filter(el=>el.clientWidth && el.scrollWidth>el.clientWidth+1 && el.tagName!=='INPUT').map(el=>el.className));
    assert.deepEqual(overflow,[],'provider overflow at '+width);
  }
  for(const width of [320,390,760,930,1080,1360]) await audit(width,790);
  await openKey(page);
  await audit(320,545);
  await audit(1360,900);
  await role(dialog(page),'Cancel').click();
  const cfg=state.system.providerSetup;
  Object.assign(cfg,flow('authorize'));
  await refresh(page);
  await audit(320,625);
  await audit(1100,825);
  Object.assign(cfg,flow('confirm'));
  await refresh(page);
  await role(region(page),'Confirm email').click();
  await audit(320,535);
  await role(dialog(page),'Cancel').click();
  Object.assign(cfg,{phase:'complete',busy:false,chatgpt:true,heimdallm:true,flowId:undefined});
  await refresh(page);
  await audit(320,635);
  await role(region(page),'Disconnect ChatGPT').click();
  await audit(320,535);
  assert.deepEqual(calls,[]);
});
