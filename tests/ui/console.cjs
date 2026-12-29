// This browser harness intercepts every request. It never reads a token,
// uses an installation, sends a webhook, or starts a model.
const assert = require('node:assert/strict');
const {test, before, after} = require('node:test');
const path = require('node:path');
const {chromium,firefox,webkit} = require('playwright');
const engine = {chromium,firefox,webkit}[process.env.ARGUS_UI_BROWSER || 'chromium'];
const axe = require('axe-core');

const web = path.resolve(__dirname, '../../internal/console/web');
const origin = 'http://127.0.0.1:40331';
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'";
const role = (page, name) => page.getByRole('button', {name, exact:true});
const link = (page, name) => page.getByRole('link', {name, exact:true});
const heading = (page, name) => page.getByRole('heading', {name, exact:true});
const last = calls => calls.at(-1);
const project = (repo, id) => ({
  repo, id, branch:'main', installation:42, repositoryId:100, private:true, enabled:true,
  automatic:false, depth:'standard', team:8, budget:4, timeoutMinutes:90, memoryDays:30,
  gate:'off', rules:[], models:[], memories:[], map:null, mapAt:null
});
const fixture = () => ({
  projects:[project('Lyra/merchant','p1'),project('Atlas/client','p2')],
  system:{version:'test', workers:2, waiting:0, active:0, github:true, engine:true, heimdallm:false,
    model:'Example model', effort:'medium', appName:'Test installation', bot:'argus', webhook:true, offline:false},
  runs:[], evaluations:null
});

let browser;
before(async () => { browser = await engine.launch(); });
after(async () => { await browser?.close(); });

async function session(t, {state = fixture(), signedIn = true, respond, respondState, width = 1360} = {}) {
  const page = await browser.newPage({viewport:{width, height:920}, serviceWorkers:'block'});
  const errors = [], calls = [];
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  page.setDefaultTimeout(10000);
  page.on('pageerror', err => errors.push(err.message));
  page.on('console', msg => {
    if (msg.type() === 'error' && !msg.text().includes('Failed to load resource')) errors.push(msg.text());
  });
  await page.route('**/*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) {
      errors.push('Unexpected network destination');
      return route.abort();
    }
    if (url.pathname.startsWith('/api/')) {
      const target = url.pathname + url.search;
      if (req.method() === 'POST') {
        if (req.headers()['x-argus'] !== '1' || req.headers()['content-type'] !== 'application/json' ||
            req.headers().origin !== origin) errors.push('Missing same-origin JSON headers');
      }
      if (target === '/api/login') {
        signedIn = req.postDataJSON().token === 'synthetic-token';
        return route.fulfill({status:signedIn ? 200 : 401, json:signedIn ? {ok:true} : {error:'Access denied'}});
      }
      if (!signedIn) return route.fulfill({status:401, json:{error:'Authentication required'}});
      if (target === '/api/state') return route.fulfill(respondState?.(req.headers()) || {json:state});
      if (target === '/api/logout') {
        signedIn = false;
        return route.fulfill({json:{ok:true}});
      }
      const call = {target, method:req.method(), data:req.postDataJSON()};
      calls.push(call);
      return route.fulfill(respond?.(call) || {json:{ok:true}});
    }
    const file = url.pathname.slice(1) || 'index.html';
    if (!/^[a-z0-9.-]+$/.test(file) || file.startsWith('.')) {
      errors.push('Unexpected asset');
      return route.abort();
    }
    return route.fulfill({path:path.join(web, file),headers:{'Content-Security-Policy':csp}});
  });
  await page.goto(origin);
  await page.locator('h1').waitFor();
  return {page, calls, state, expire:() => {signedIn = false;}};
}

async function navigate(page, target) {
  await page.evaluate(target => {location.hash = '/' + target;}, target);
  await page.waitForFunction(target => (
    document.querySelector('nav a[aria-current]')?.getAttribute('href') === '#/' + target.split('/')[0]
  ), target);
}

async function submit(page, label) {
  const dialog = page.getByRole('dialog');
  await role(dialog, label).click();
  await dialog.waitFor({state:'hidden'});
}

test('same-origin login, failed attempt, session expiry and sign out leave no browser storage', async t => {
  const {page, expire} = await session(t, {signedIn:false});
  const password = page.getByLabel('Console access token');
  await password.fill('wrong');
  await role(page,'Sign in').click();
  await page.getByRole('alert').waitFor();
  assert.equal(await password.inputValue(), '');
  await password.fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
  assert.equal(page.url().includes('token'), false);
  await navigate(page,'projects');
  await role(page,'Edit').first().click();
  expire();
  await role(page,'Save settings').click();
  await password.waitFor();
  assert.equal(await page.getByRole('dialog').count(), 0);
  assert.equal((await page.locator('body').innerText()).includes('Lyra'), false);
  await password.fill('synthetic-token');
  await role(page,'Sign in').click();
  await role(page,'Sign out').click();
  await password.waitFor();
});

test('offline setup only sends explicitly submitted credentials and never tries discovery', async t => {
  const state = fixture();
  state.system = {...state.system, offline:true, engine:false, github:false, webhook:false};
  state.projects = state.runs = null;
  const {page, calls} = await session(t, {state});
  await role(page,'Connect GitHub').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Numeric App ID/).fill('42');
  await dialog.getByLabel(/Private key/).setInputFiles({name:'example.pem',mimeType:'text/plain',
    buffer:Buffer.from('-----BEGIN PRIVATE KEY-----\nexample\n-----END PRIVATE KEY-----')});
  await dialog.getByLabel(/Webhook secret/).fill('example'.repeat(5));
  await submit(page,'Save credentials');
  assert.equal(calls.length, 1);
  assert.equal(last(calls).target, '/api/setup');
  assert.equal(last(calls).data.appId,42);
  assert.equal((await page.content()).includes('-----BEGIN'), false);
  await heading(page,'Settings').waitFor();
  assert.equal(await role(page,'Add project').count(),0);
});

test('sample data is opt-in, scoped, keyboard-searchable and read-only', async t => {
  const state = fixture();
  state.projects = [];
  const {page, calls} = await session(t, {state});
  await role(page.locator('main'),'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas-Studio');
  assert.equal((await page.locator('main').innerText()).includes('Lyra-Works'),false);
  await page.keyboard.press('Control+k');
  await page.getByLabel('Search console').fill('Atlas-Studio/relay');
  await page.keyboard.press('Enter');
  await heading(page, 'Atlas-Studio/relay').waitFor();
  assert.equal(await role(page,'Edit settings').count(),0);
  for (const target of ['reviews','projects','memory','map','evaluations','settings']) {
    await navigate(page,target);
    assert.equal(await page.locator('main').getByRole('button', {name:/Run review|Add memory|Build code map|Start evaluation|Edit settings|Replace credentials/}).count(),0);
  }
  assert.equal(calls.length,0);
  await role(page,'Exit preview').click();
  await page.locator('.intro').waitFor();
});

test('discovery presents only unregistered repositories and registers the selected installation', async t => {
  const state = fixture();
  const {page,calls} = await session(t,{state,respond: call => call.target === '/api/discover' ?
    {json:{projects:[...state.projects,project('Lyra/new-project','p3')]}} : null});
  await navigate(page,'projects');
  await role(page,'Add project').click();
  const dialog = page.getByRole('dialog');
  const list = dialog.getByLabel(/GitHub repositories/);
  await list.waitFor();
  assert.equal(await list.locator('option').count(),1);
  await list.selectOption({index:0});
  await submit(page,'Add project');
  assert.deepEqual(last(calls), {target:'/api/projects', method:'POST', data:{installation:42,repo:'Lyra/new-project'}});
});

test('project review settings validate duplicate rules, preserve models and send explicit gate', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('GitHub merge check').selectOption('high');
  await dialog.getByLabel('Workers per review').fill('12');
  await dialog.getByLabel('Review depth').selectOption('deep');
  await dialog.getByLabel(/Automatic PR reviews/).check();
  for (const name of ['Tests','tests']) {
    await role(dialog,'Add rule').click();
    await dialog.getByLabel('Rule name').last().fill(name);
    await dialog.getByLabel('When this changes').last().fill('service/**');
    await dialog.getByLabel('Require a separate change').last().fill('tests/**');
  }
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await role(dialog,'Remove').last().click();
  await submit(page,'Save settings');
  assert.deepEqual(last(calls), {target:'/api/projects/p1/settings', method:'POST', data:{
    enabled:true,automatic:true,depth:'deep',team:12,budget:4,timeoutMinutes:90,memoryDays:30,
    gate:'high',rules:[{name:'Tests',when:'service/**',require:'tests/**'}],models:[]
  }});
});

test('reviews and baseline maps are distinct jobs and failures remain visible', async t => {
  const state = fixture();
  state.runs = [{id:'r1',projectId:'p1',repo:'Lyra/merchant',number:44,status:'running',createdAt:new Date().toISOString(),
    gateConclusion:'failure',message:'<i data-plain>example</i>',policyFailures:[{name:'Service tests',path:'service/one.go',reason:'Tests needed'}]}];
  const {page,calls} = await session(t,{state});
  await role(page,'Run review').click();
  await page.getByLabel('Pull request number').fill('44');
  await submit(page,'Start review');
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',data:{number:44}});
  await link(page,'Lyra/merchant #44').click();
  await heading(page,'Safeguard failures').waitFor();
  assert.equal(await page.locator('[data-plain]').count(),0);
  assert.ok((await page.locator('main').innerText()).includes('<i data-plain>'));
  await role(page,'Cancel run').click();
  await submit(page,'Cancel run');
  assert.equal(last(calls).target,'/api/runs/r1/cancel');
  await navigate(page,'map/p1');
  await role(page,'Build code map').click();
  await submit(page,'Start indexing');
  assert.deepEqual(last(calls),{target:'/api/projects/p1/run',method:'POST',data:{number:0}});
});

test('project memories require distinct files, organization policies send no project evidence', async t => {
  const state = fixture();
  state.projects[0].memories = [{id:'m1',status:'stale',text:'Check service',paths:['src/x.go'],changedPaths:['src/x.go'],ttlDays:30}];
  const {page,calls} = await session(t,{state});
  await navigate(page,'memory/p1');
  await role(page,'Add memory').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Review note/).fill('Audit events');
  await dialog.getByLabel(/Evidence files/).fill('src/x.go\nsrc/x.go');
  await role(dialog,'Save memory').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await dialog.getByLabel(/Evidence files/).fill('src/x.go\nsrc/y.go');
  await submit(page,'Save memory');
  assert.deepEqual(last(calls).data,{text:'Audit events',org:false,paths:['src/x.go','src/y.go'],ttlDays:30});
  await role(page,'Add memory').click();
  await dialog.getByLabel(/Review note/).fill('Test changes');
  await dialog.getByLabel(/Evidence files/).fill('src/x.go');
  await dialog.getByLabel('Scope').selectOption('org');
  await submit(page,'Save memory');
  assert.deepEqual(last(calls).data,{text:'Test changes',org:true,paths:[],ttlDays:30});
  await role(page,'Reconfirm').click();
  await dialog.getByRole('checkbox').check();
  await submit(page,'Reconfirm memory');
  assert.equal(last(calls).target,'/api/projects/p1/memory/m1/reconfirm');
  await role(page,'Revoke').click();
  await submit(page,'Revoke memory');
  assert.equal(last(calls).target,'/api/projects/p1/memory/m1/revoke');
});

test('full index search checks the base, uses exact cached links and handles null arrays',async t => {
  const state = fixture();
  state.projects[0].map = {base:'abc',paths:['src/a.go'],links:null};
  const {page,calls} = await session(t,{state, respond:call => ({json:{
    base:call.target.includes('stale')?'def':'abc',focus:'extra/b.go',matches:['extra/b.go'],total:1,
    incoming:[{from:'extra/route.go',to:'extra/b.go',kind:'uses'}],outgoing:null}})});
  await navigate(page,'map/p1');
  await page.getByLabel('Find file').fill('extra/b.go');
  await role(page,'Search full index').click();
  await heading(page,'extra/b.go').waitFor();
  assert.equal(last(calls).target,'/api/projects/p1/map?q=extra%2Fb.go');
  assert.equal(last(calls).method,'GET');
  assert.equal(await page.getByRole('button',{name:'Inspect extra/route.go'}).count(),1);
  await page.getByLabel('Find file').fill('stale');
  await page.getByLabel('Find file').press('Enter');
  await page.getByText(/The map changed/).waitFor();
  await page.getByLabel('Find file').fill('');
  await heading(page,'src/a.go').waitFor();
});

test('evaluation start defaults to A/B/C and a small development split; missing scores stay blank',async t => {
  const state = fixture();
  state.system.benchmark = true;
  state.evaluations = {model:'Example model',planned:4,completed:0,failed:1,configs:[
    {id:'A',team:8,depth:'survey',planned:4,completed:0,f1:null,precision:null,recall:null}],
    comparisons:null,breakdown:null};
  const {page,calls} = await session(t,{state, respond:call => {state.system.benchmarkRunning = call.target.endsWith('/run');}});
  await navigate(page,'evaluations');
  assert.equal((await page.locator('.score').innerText()).trim(),'—');
  await role(page,'Start evaluation').click();
  await submit(page,'Start evaluation');
  assert.deepEqual(last(calls),{target:'/api/evaluations/run',method:'POST',data:{configs:'A,B,C',split:'dev',limit:2}});
  await role(page,'Cancel evaluation').click();
  await submit(page,'Cancel evaluation');
  assert.equal(last(calls).target,'/api/evaluations/cancel');
});

test('sample screens remain usable at narrow widths and are free of serious accessibility errors',async t => {
  const {page} = await session(t);
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.evaluate(axe.source);
  const issues = new Set();
  for (const target of ['overview','reviews','projects','memory','map','evaluations','settings','reviews/run-2','map/run%3Arun-2']) {
    await navigate(page,target);
    await page.locator('.banner.sample').waitFor();
    for (const width of [320,390,768,1024,1440]) {
      await page.setViewportSize({width,height:880});
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      assert.equal(overflow,0,target + ' overflow at width ' + width);
    }
    const text = await page.locator('main').innerText();
    assert.doesNotMatch(text,/(^|\n)(false|null|undefined|NaN)(\n|$)/);
    const failures = await page.evaluate(async () => {
      const result = await window.axe.run(document);
      return result.violations.filter(v => ['serious','critical'].includes(v.impact)).map(v => v.id + ' ' + v.nodes[0].target);
    });
    failures.forEach(failure => issues.add(target + ' ' + failure));
  }
  assert.deepEqual([...issues],[]);
});

test('a missing Heimdallm configuration cannot be silently activated or used', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  await dialog.getByLabel('Heimdallm model ID').fill('heimdallm/example/test-model');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await dialog.getByLabel('Review provider').selectOption('astra');
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,[]);
});

test('provider selection validates model IDs, shows the split and scopes readiness per project', async t => {
  const state = fixture();
  state.system.engine = false;
  state.system.heimdallm = true;
  const {page,calls} = await session(t,{state,respond: call => {
    if (call.target.endsWith('/settings')) Object.assign(state.projects[0],call.data);
  }});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  const models = dialog.getByLabel('Heimdallm model ID');
  await models.first().fill('heimdallm/example/alpha-1');
  await role(dialog,'Add model').click();
  await models.last().fill('heimdallm/example/alpha-1');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await models.last().fill('heimdallm/example/.bad');
  await role(dialog,'Save settings').click();
  await dialog.getByRole('alert').waitFor();
  assert.equal(calls.length,0);
  await models.last().fill('heimdallm/example/beta');
  await dialog.getByLabel('Workers per review').fill('9');
  await dialog.getByText('5 workers',{exact:true}).waitFor();
  await dialog.getByText('4 workers',{exact:true}).waitFor();
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,['heimdallm/example/alpha-1','heimdallm/example/beta']);
  await role(page,'Run review').click();
  assert.equal(await dialog.locator('option').count(),1);
  assert.match(await dialog.innerText(),/Heimdallm/);
  await role(dialog,'Cancel').click();
  await role(page,'Edit settings').click();
  assert.equal(await models.count(),2);
  await dialog.getByLabel('Review provider').selectOption('astra');
  await submit(page,'Save settings');
  assert.deepEqual(last(calls).data.models,[]);
  assert.equal(await role(page,'Run review').isDisabled(),true);
});

test('organization changes and invalid project routes never apply writes to the first project', async t => {
  const {page,calls} = await session(t);
  await navigate(page,'memory/p1');
  await page.getByLabel('Project',{exact:true}).selectOption('p2');
  await page.waitForURL('**/#/memory/p2');
  await page.reload();
  await role(page,'Add memory').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Review note/).fill('Checked');
  await dialog.getByLabel(/Evidence files/).fill('one.go');
  await submit(page,'Save memory');
  assert.equal(last(calls).target, '/api/projects/p2/memory');
  await navigate(page,'memory/unknown');
  await heading(page,'Project unavailable').waitFor();
  assert.equal(await role(page,'Add memory').count(),0);
  await navigate(page,'map/unknown');
  await heading(page,'Project unavailable').waitFor();
  assert.equal(await role(page,'Build code map').count(),0);
});

test('a rejected write displays the server reason and preserves non-secret inputs', async t => {
  const {page,calls} = await session(t,{respond:() => ({status:409,json:{error:'Project settings unavailable'}})});
  await navigate(page,'projects/p1');
  await role(page,'Edit settings').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Workers per review').fill('13');
  await role(dialog,'Save settings').click();
  await dialog.getByText('Project settings unavailable').waitFor();
  assert.equal(await dialog.getByLabel('Workers per review').inputValue(),'13');
  assert.equal(await role(dialog,'Save settings').isEnabled(),true);
  assert.equal(calls.length,1);
});


test('removing a project requires the exact full name, a confirmation and no active jobs',async t => {
  const state = fixture();
  state.runs = [{id:'r2',projectId:'p2',repo:'Atlas/client',number:50,status:'queued',createdAt:new Date().toISOString()}];
  const {page,calls} = await session(t,{state});
  await navigate(page,'projects/p2');
  await heading(page,'Atlas/client').waitFor();
  assert.equal(await role(page,'Remove project').isDisabled(),true);
  await navigate(page,'projects/p1');
  await heading(page,'Lyra/merchant').waitFor();
  await role(page,'Remove project').click();
  const dialog = page.getByRole('dialog');
  const submitButton = role(dialog,'Remove project');
  const input = dialog.getByLabel(/Type Lyra\/merchant to confirm/);
  await input.fill('lyra/merchant');
  assert.equal(await submitButton.isDisabled(),true);
  await input.fill('Lyra/merchant');
  assert.equal(await submitButton.isEnabled(),true);
  await role(dialog,'Cancel').click();
  assert.equal(calls.length,0);
  await role(page,'Remove project').click();
  await input.fill('Lyra/merchant');
  await submit(page,'Remove project');
  assert.deepEqual(last(calls),{target:'/api/projects/p1/remove',method:'POST',data:{repo:'Lyra/merchant',confirm:true}});
});

test('current-check alerts ignore superseded results and filters retain older safeguard failures', async t => {
  const state = fixture();
  state.runs = [
    {id:'latest',number:29,gateConclusion:'success'},
    {id:'old',number:29,gateConclusion:'failure',policyFailures:[{name:'Service tests',path:'service/a.go'}]},
    {id:'recent',number:31,gateConclusion:'action_required'}
  ].map((r,i)=>({...r,status:'completed',createdAt:new Date(Date.now()-i*60000).toISOString(),projectId:'p1',repo:'Lyra/merchant'}));
  const {page} = await session(t,{state});
  await link(page,'1 PR needs a merge check or safeguard review').click();
  await page.getByLabel('Outcome').waitFor();
  assert.equal(await page.locator('tbody tr').count(),1);
  assert.equal(await link(page,'Lyra/merchant #31').count(),1);
  await page.getByLabel('Outcome').selectOption('rules');
  assert.equal(await link(page,'Lyra/merchant #29').count(),1);
  await page.getByLabel('Search runs').fill('service/a.go');
  assert.equal(await page.locator('tbody tr').count(),1);
});

test('configuration comparison preserves null rates and distinguishes unknown token usage', async t => {
  const state = fixture();
  state.evaluations = {model:'Example model',planned:4,completed:1,failed:1,configs:[
    {id:'A',team:8,depth:'survey',planned:2,completed:1,attempts:1,missing_usage:0,input_tokens:987,f1:0.5},
    {id:'B',team:8,depth:'standard',planned:2,completed:0,attempts:1,missing_usage:1,input_tokens:0,f1:null}]};
  const {page} = await session(t,{state});
  await navigate(page,'evaluations');
  const rows = page.locator('.compare-row');
  assert.equal(await rows.first().locator('strong').last().innerText(),'50%');
  assert.equal(await rows.last().locator('strong').last().innerText(),'—');
  await page.getByLabel('Compare metric').selectOption('input_tokens');
  assert.equal(await rows.first().locator('strong').last().innerText(),'987');
  assert.equal(await rows.last().locator('strong').last().innerText(),'—');
});

test('conditional polling sends a previous ETag and clears it across sessions', async t => {
  const state = fixture();
  const tags = [];
  const {page} = await session(t,{state,respondState: headers => {
    const tag = headers['if-none-match'];
    tags.push(tag);
    return {json:state,headers:{ETag:'"one"'}};
  }});
  const updated = page.waitForResponse(r => r.url().endsWith('/api/state'));
  await role(page,'Refresh state').click();
  await updated;
  await heading(page,'Security overview').waitFor();
  await role(page,'Sign out').click();
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Security overview').waitFor();
  assert.deepEqual(tags,[undefined,'"one"',undefined]);
});

test('run usage distinguishes response tokens and provider costs from subscription billing', async t => {
  const state = fixture();
  state.runs = [{id:'r1',models:[],costUsd:0},{id:'r2',models:['heimdallm/example/one'],costUsd:0.875}].map((r,i)=>({
    ...r,team:8,status:'completed',number:7,createdAt:new Date(Date.now()-i*60000).toISOString(),projectId:'p1',repo:'Lyra/merchant',outputTokens:1634
  }));
  const {page} = await session(t,{state});
  await navigate(page,'reviews/r1');
  await page.getByText('Subscription · no estimate').waitFor();
  await page.getByText('1,634').waitFor();
  await navigate(page,'reviews/r2');
  await page.getByText('$0.8750').waitFor();
});

test('narrow project settings and modal forms keep long identifiers usable', async t => {
  const state = fixture();
  const project = state.projects[0];
  project.repo = 'o'.repeat(38) + '/' + 'p'.repeat(100);
  project.enabled = false;
  project.rules = [{name:'A'.repeat(80),when:'service/**',require:'tests/**'}];
  const {page} = await session(t,{state,width:320});
  await navigate(page,'projects/p1');
  await page.evaluate(axe.source);
  const problems = new Set();
  async function audit(label) {
    await page.evaluate(() => document.fonts.ready);
    const result = await page.evaluate(async () => {
      const violations = (await window.axe.run(document)).violations
        .filter(v=>['serious','critical'].includes(v.impact)).map(v=>v.id + ' ' + v.nodes[0].target);
      for (const node of [document.documentElement,...document.querySelectorAll('dialog[open]')]) {
        if (node.scrollWidth > node.clientWidth+1) violations.push(node.tagName + ' overflow');
      }
      return violations;
    });
    result.forEach(issue => problems.add(label + ' ' + issue));
  }
  await audit('Project');
  await role(page,'Edit settings').click();
  await audit('Settings');
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Review provider').selectOption('heimdallm');
  await audit('Models');
  await role(dialog,'Cancel').click();
  await role(page,'Remove project').click();
  await audit('Removal');
  await role(dialog,'Cancel').click();
  await navigate(page,'memory/p1');
  await role(page,'Add memory').click();
  await audit('Memory');
  await role(dialog,'Cancel').click();
  await role(page,'Open navigation').click();
  await audit('Drawer');
  assert.deepEqual([...problems],[]);
});
