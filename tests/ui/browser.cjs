// This browser harness intercepts every request. It never reads a token,
// uses an installation, sends a webhook, or starts a model.
const assert = require('node:assert/strict');
const {after} = require('node:test');
const path = require('node:path');
const {readFileSync} = require('node:fs');
const {chromium,firefox,webkit} = require('playwright');
const engine = {chromium,firefox,webkit}[process.env.ARGUS_UI_BROWSER || 'chromium'];
const axe = require('axe-core');

const web = path.resolve(__dirname, '../../internal/console/web');
const origin = 'http://127.0.0.1:40331';
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'";
// Keep the same cascade as the embedded server. The accessibility audit
// otherwise tries to inline imported sheets, which the console disallows.
const styles=readFileSync(path.join(web,'console.css'),'utf8').trim().split(/\r?\n/).map(line=>{
  const [,file]=line.match(/^@import "\.\/([a-z.-]+\.css)";$/);
  return readFileSync(path.join(web,file),'utf8')+'\n';
}).join('');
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
  runs:[]
});

// A name filter can skip every test in this file. Only launch for the
// first selected session, sharing its promise across concurrent tests.
let launch;
after(async () => { if (launch) await (await launch).close(); });

async function session(t, {state = fixture(), signedIn = true, respond, respondState, width = 1360} = {}) {
  const browser=await (launch ??= engine.launch());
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
      return route.fulfill({json:target.endsWith('/preview') ? revision(call.data.number) : {ok:true}});
    }
    const file = url.pathname.slice(1) || 'index.html';
    if (!/^[a-z0-9.-]+$/.test(file) || file.startsWith('.')) {
      errors.push('Unexpected asset');
      return route.abort();
    }
    const data=file==='console.css'?{contentType:'text/css',body:styles}:{path:path.join(web,file)};
    return route.fulfill({...data,headers:{'Content-Security-Policy':csp}});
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

module.exports = {role,link,heading,last,revision,project,fixture,origin,session,navigate,submit,approveReview,auditLayout};
