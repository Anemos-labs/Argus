// This browser harness intercepts every request. It never reads a token,
// uses an installation, sends a webhook, or starts a model.
const assert = require('node:assert/strict');
const {before, after} = require('node:test');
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
const revision = (number,changes = {}) => ({
  number,head:'a'.repeat(40),base:'b'.repeat(40),baseRef:'main',private:true,restricted:false,draft:false,
  allowed:true,permit:'synthetic-approval-' + number,...changes
});
const project = (repo, id) => ({
  repo, id, branch:'main', installation:42, repositoryId:100, private:true, enabled:true,
  automatic:false, depth:'standard', team:8, budget:4, timeoutMinutes:90, memoryDays:30,
  gate:'off', rules:[], models:[], memories:[], map:null, mapAt:null
});
const fixture = () => ({
  projects:[project('Lyra/merchant','p1'),project('Atlas/client','p2')],
  system:{version:'test', workers:2, waiting:0, active:0, github:true, engine:true, heimdallm:false,
    model:'Example model', effort:'medium', runtime:'docker', appName:'Test installation', bot:'argus', webhook:true, offline:false},
  runs:[], evaluations:null
});

function evaluationPreview(selection, overrides = {}) {
  const full = {challenge:12,selfreview:12,constraints:8,ledger:16,continuity:16};
  const size = selection.limit || full[selection.corpus] || (selection.split === 'holdout' ? 8 : 16);
  const planned = selection.configs.split(',').length * size;
  return {
    planId:'a'.repeat(64),previewId:overrides.launchable === false ? '' : 'b'.repeat(64),
    launchable:true,mode:'new',planned,completed:0,retryable:0,exhausted:0,unattempted:planned,eligible:planned,
    selected:Math.min(selection.maxNewTrials,planned),selectedRetries:0,trialSeconds:1200,wallSeconds:7200,
    runtime:selection.restricted ? 'evidence-only' : 'docker',...overrides
  };
}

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
      const custom = await respond?.(call);
      if (custom) return route.fulfill(custom);
      if (call.method === 'GET' && target.endsWith('/pulls')) return route.fulfill({json:{pulls:[],partial:false}});
      if (target === '/api/evaluations/preview') {
        const {system} = state;
        const runtime = call.data.restricted ? 'evidence-only' : system.runtime === 'file-only' ? 'file-only' : 'docker';
        const launchable = Boolean(system.benchmark && system.engine && !system.offline && !system.modelPause?.paused &&
          (!system.corpora || system.corpora.includes(call.data.corpus || 'fixtures')));
        return route.fulfill({json:evaluationPreview(call.data,{runtime,launchable})});
      }
      return route.fulfill({json:target.endsWith('/preview') ? revision(call.data.number) : {ok:true}});
    }
    const file = url.pathname.slice(1) || 'index.html';
    if (!/^[a-z0-9.-]+$/.test(file) || file.startsWith('.')) {
      errors.push('Unexpected asset');
      return route.abort();
    }
    return route.fulfill({path:path.join(web, file),headers:{'Content-Security-Policy':csp}});
  });
  // A cold browser process can take longer on a busy shared runner. Keep
  // the shorter interaction timeout for controls once the shell is ready.
  await page.goto(origin,{timeout:30000});
  await page.locator('h1').waitFor({timeout:20000});
  return {page, calls, state, expire:() => {signedIn = false;}};
}

async function navigate(page, target) {
  await page.evaluate(target => {
    if (location.hash === '#/' + target) return;
    return new Promise(resolve => {
      window.addEventListener('hashchange', () => resolve(), {once:true});
      location.hash = '/' + target;
    });
  }, target);
  await page.waitForFunction(target => (
    document.querySelector('nav a[aria-current]')?.getAttribute('href') === '#/' + target.split('?')[0].split('/')[0]
  ), target);
}

async function submit(page, label) {
  const dialog = page.getByRole('dialog');
  await role(dialog, label).click();
  await dialog.waitFor({state:'hidden'});
}

// Default single-trial path. Assert both requests independently so old
// matrix tests still pin the selection and cannot skip the preview.
async function launchSingle(page, calls, selection) {
  const start = calls.length;
  assert.equal(selection.maxNewTrials,1);
  const dialog = page.getByRole('dialog');
  assert.equal(await role(dialog,'Launch evaluation').count(),0);
  await role(dialog,'Preview plan').click();
  await heading(dialog,'Plan preview').waitFor();
  assert.deepEqual(calls.slice(start),[{target:'/api/evaluations/preview',method:'POST',data:selection}]);
  await submit(page,'Launch evaluation');
  assert.deepEqual(calls.slice(start+1),[{target:'/api/evaluations/run',method:'POST',
    data:{...selection,previewId:'b'.repeat(64)}}]);
}

async function approveReview(page) {
  await role(page,'Preview revision').click();
  const dialog = page.getByRole('dialog',{name:'Confirm review'});
  assert.equal(await role(dialog,'Start review').isDisabled(),true);
  await dialog.getByLabel(/I approve reviewing PR/).check();
  await role(dialog,'Start review').click();
  await dialog.waitFor({state:'hidden'});
}

async function auditLayout(page) {
  await page.evaluate(() => document.fonts.ready);
  return page.evaluate(async () => {
    const violations = (await window.axe.run(document)).violations
      .filter(v=>['serious','critical'].includes(v.impact)).map(v=>v.id + ' ' + v.nodes[0].target);
    for (const node of [document.documentElement,...document.querySelectorAll('dialog[open]')]) {
      if (node.scrollWidth > node.clientWidth+1) violations.push(node.tagName + ' overflow');
    }
    return violations;
  });
}

module.exports = {role,link,heading,last,revision,project,fixture,origin,session,navigate,submit,approveReview,auditLayout,
  evaluationPreview,launchSingle};
