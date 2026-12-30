// Exercise the actual Go embed, security headers and auth middleware on a
// throwaway loopback listener with a synthetic token and a fresh test App key.
const assert = require('node:assert/strict');
const {test,before,after} = require('node:test');
const {spawn, execFileSync} = require('node:child_process');
const {randomBytes,generateKeyPairSync} = require('node:crypto');
const {once} = require('node:events');
const {mkdtempSync,rmSync,mkdirSync,writeFileSync} = require('node:fs');
const {tmpdir} = require('node:os');
const {join,resolve} = require('node:path');
const {createInterface} = require('node:readline');
const {chromium,firefox,webkit} = require('playwright');
const engine = {chromium,firefox,webkit}[process.env.ARGUS_UI_BROWSER || 'chromium'];

// Reuse one immutable binary and browser per suite. Each test still gets
// a fresh server, admin token, state directory and isolated browser context.
let browser, buildDir, bin;
before(async () => {
  buildDir = mkdtempSync(join(tmpdir(), 'argus-console-build-'));
  bin = join(buildDir,'reviewer');
  execFileSync('go', ['build','-o',bin,'./cmd/reviewer'], {cwd:resolve(__dirname,'../..')});
  browser = await engine.launch();
});
after(async () => {
  await browser?.close();
  if (buildDir) rmSync(buildDir,{recursive:true,force:true});
});

async function openService(t, catalog, viaFile = false) {
  const dir = mkdtempSync(join(tmpdir(), 'argus-console-test-'));
  let service, page;
  t.after(async () => {
    await page?.close();
    if (service && service.exitCode == null && service.signalCode == null) {
      const exited = once(service,'exit');
      service.kill('SIGTERM');
      await exited;
    }
    rmSync(dir, {recursive:true,force:true});
  });
  if (catalog) {
    mkdirSync(join(dir,'state'), {mode:0o700});
    writeFileSync(join(dir,'state','catalog.json'), JSON.stringify(catalog), {mode:0o600});
  }
  const token = randomBytes(32).toString('hex');
  service = spawn(bin, [], {cwd:dir,env:{REVIEWER_ADMIN_TOKEN:token,
    REVIEWER_STATE:join(dir,'state'),REVIEWER_LIVE:'false',REVIEWER_ADMIN_ADDR:'127.0.0.1:0'}});
  const reader = createInterface({input:service.stderr});
  const [line] = await once(reader,'line');
  const ready = JSON.parse(line);
  assert.equal(ready.live,false);
  assert.match(ready.admin,/^127\.0\.0\.1:\d+$/);
  const origin = 'http://' + ready.admin;
  page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const problems = [];
  await page.route('**/*', route => {
    if (new URL(route.request().url()).origin === origin) return route.continue();
    problems.push('Unexpected network destination');
    return route.abort();
  });
  page.on('pageerror', err => problems.push(err.message));
  page.on('console', msg => {
    if (msg.type() === 'error' && !msg.text().includes('401')) problems.push(msg.text());
  });
  // Playwright’s WebKit response event reports cached redirects as 200.
  // Observe the status returned to the application by fetch itself.
  await page.addInitScript(() => {
    const send = window.fetch;
    window.fetch = async (...args) => {
      const response = await send.apply(window, args);
      if (args[0] === '/api/state') window.lastStateStatus = response.status;
      return response;
    };
  });
  const home = await page.goto(origin);
  assert.match(home.headers()['content-security-policy'],/script-src 'self'/);
  assert.equal(home.headers()['x-content-type-options'],'nosniff');
  const password = page.getByLabel('Console access token');
  if (viaFile) {
    const sent = [];
    const track = req => { if (req.method()==='POST') sent.push(new URL(req.url()).pathname); };
    page.on('request',track);
    const file = page.locator('input[type=file]');
    const choose = page.getByRole('button',{name:'Choose token file'});
    const select = async buffer => {
      const picker = page.waitForEvent('filechooser');
      await choose.click();
      await (await picker).setFiles({name:'admin.token',mimeType:'text/plain',buffer});
    };
    for (const invalid of [Buffer.from('short'), Buffer.from(token+'\n'+token), Buffer.alloc(1025,65), Buffer.alloc(64,0xff)]) {
      await select(invalid);
      await page.getByRole('alert').waitFor();
      await page.waitForFunction(() => document.querySelector('input[type=file]').files.length===0);
      assert.equal(await password.inputValue(),'');
    }
    assert.equal(await page.getByRole('button',{name:/Show access token/}).count(),0);
    await select(Buffer.from(token+'\r\n'));
    await page.getByText(/Token loaded locally/).waitFor();
    assert.deepEqual(sent,[]);
    assert.equal(await password.getAttribute('type'),'password');
    assert.equal(await file.evaluate(input=>input.files.length),0);
    assert.equal((await page.content()).includes(token),false);
    assert.equal(await page.evaluate(()=>localStorage.length + sessionStorage.length),0);
    page.off('request',track);
  } else await password.fill(token);
  await page.getByRole('button',{name:'Sign in'}).click();
  await page.getByRole('button',{name:'Refresh state'}).click();
  await page.waitForFunction(() => window.lastStateStatus === 304);
  const cookies = await page.context().cookies();
  assert.equal(cookies.length,1);
  assert.equal(cookies[0].httpOnly,true);
  assert.equal(cookies[0].sameSite,'Strict');
  await page.evaluate(() => document.fonts.ready);
  return {page, password, problems};
}

test('embedded Argus serves fonts, loads a token file locally and saves offline setup', {timeout:90000}, async t => {
  const {page, password, problems} = await openService(t,null,true);
  for (const font of ['14px Inter', '26px Manrope', '14px "JetBrains Mono"']) {
    const count = await page.evaluate(async font => (await document.fonts.load(font, 'Argus')).length, font);
    assert.ok(count > 0, `Expected an embedded font face for ${font}`);
  }
  await page.getByRole('button',{name:'Connect GitHub'}).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/Numeric App ID/).fill('42');
  const {privateKey} = generateKeyPairSync('rsa',{modulusLength:2048,privateKeyEncoding:{type:'pkcs1',format:'pem'}});
  await dialog.getByLabel(/Private key/).setInputFiles({
    name:'generated-test.pem',mimeType:'text/plain',buffer:Buffer.from(privateKey)});
  await dialog.getByText(/No webhook URL or secret needed/).waitFor();
  assert.equal(await dialog.locator('[name=secret]').isDisabled(),true);
  await dialog.getByRole('button',{name:'Save credentials'}).click();
  await page.getByRole('heading',{name:'Settings'}).waitFor();
  await page.getByText('GitHub App 42').waitFor();
  assert.equal((await page.content()).includes('-----BEGIN'), false);
  await page.reload();
  await page.getByText('GitHub App 42').waitFor();
  await page.getByRole('button',{name:'Sign out'}).click();
  await password.waitFor();
  assert.equal((await page.context().cookies()).length,0);
  const help = page.getByText('Where do I find my token?');
  const paths = page.locator('.token-help code');
  assert.equal(await paths.first().isVisible(),false);
  await help.click();
  assert.deepEqual(await paths.allTextContents(),['~/.local/share/argus-reviewer/admin.token','~/.local/share/argus/admin.token']);
  for (const width of [320,390,820,1400]) {
    await page.setViewportSize({width,height:680});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true);
  }
  assert.equal(await password.inputValue(),'');
  assert.deepEqual(problems,[]);
});

test('real offline API persists rules and scoped memory, then removes only the selected project', {timeout:90000}, async t => {
  const projects = ['Orbit','Gallery'].map((name,i) => ({
    id:'44-' + (100 + i), installation:44, repositoryId:100+i, repo:'Lyra/' + name, private:true,
    branch:'main',enabled:true,automatic:false,depth:'standard',team:8,budget:4,timeoutMinutes:90,
    memoryDays:30,gate:'off',rules:[],models:[]
  }));
  const runs = Array.from({length:20}, (_,index) => {
    const createdAt = new Date(Date.now()-3600000*(index+1)).toISOString();
    return {id:'run' + index, repo:projects[0].repo, projectId:projects[0].id, number:100-index, status:'completed',
      createdAt, startedAt:createdAt,finishedAt:createdAt,depth:'standard',team:8,reason:'manual',message:'Test run',findings:[]};
  });
  const {page,problems} = await openService(t,{version:1,projects,runs});
  const dialog = page.getByRole('dialog');
  const button = (name,scope=page) => scope.getByRole('button',{name,exact:true});
  const submit = async name => {
    await button(name,dialog).click();
    await dialog.waitFor({state:'hidden'});
  };
  await page.getByRole('link',{name:'Projects',exact:true}).click();
  await page.getByRole('link',{name:'Lyra/Orbit',exact:true}).click();
  await button('Edit settings').click();
  await dialog.getByLabel('GitHub merge check').selectOption('high');
  await button('Add rule').click();
  await dialog.getByLabel('Rule name').fill('Service tests');
  await dialog.getByLabel('When this changes').fill('service/**');
  await dialog.getByLabel('Require a separate change').fill('tests/**');
  await dialog.getByText('Test these rules on sample paths').click();
  const paths=dialog.getByLabel('Added or modified paths');
  const removed=dialog.getByLabel('Removed paths');
  const results=dialog.getByRole('list',{name:'Sample path results'});
  await paths.fill('service/cart.go');
  await removed.fill('tests/cart_test.go');
  await button('Test paths',dialog).click();
  await results.getByText('Companion missing').waitFor();
  await paths.fill('tests/cart_test.go');
  await removed.fill('service/cart.go');
  assert.equal(await results.count(),0);
  await button('Test paths',dialog).click();
  await results.getByText('Requirement met').waitFor();
  await removed.fill('');
  await button('Test paths',dialog).click();
  await results.getByText('No trigger').waitFor();
  await dialog.getByLabel('Require a separate change').fill('');
  assert.equal(await results.count(),0);
  await paths.fill('service/cart.go');
  await button('Test paths',dialog).click();
  await results.getByText('Manual review').waitFor();
  await dialog.getByLabel('Require a separate change').fill('tests/**');
  await submit('Save settings');
  await page.getByText('Service tests').waitFor();

  await button('Memory').click();
  await button('Add memory').click();
  await dialog.getByLabel(/Review note/).fill('Review total calculation');
  await dialog.getByLabel(/Evidence files/).fill('src/total.go');
  await submit('Save memory');
  await page.locator('.memory-entry').getByText('Pending').waitFor();
  await button('Add memory').click();
  await dialog.getByLabel(/Review note/).fill('Test new features');
  await dialog.getByLabel('Scope').selectOption('org');
  await submit('Save memory');
  await page.reload();
  await page.getByText('Test new features').waitFor();
  const projectNote = page.getByText('Review total calculation');
  await projectNote.waitFor();
  await page.getByLabel('Project',{exact:true}).selectOption('44-101');
  await page.waitForURL('**/#/memory/44-101');
  // WebKit can expose the new URL before dispatching hashchange to the app.
  await projectNote.waitFor({state:'detached'});
  await page.getByText('Test new features').waitFor();

  await page.getByRole('link',{name:'Projects',exact:true}).click();
  await page.getByRole('link',{name:'Lyra/Orbit',exact:true}).click();
  await button('Remove project').click();
  await dialog.getByLabel(/Type Lyra\/Orbit to confirm/).fill('Lyra/Orbit');
  await submit('Remove project');
  await page.waitForURL('**/#/projects');
  await page.reload();
  await page.getByRole('link',{name:'Lyra/Gallery',exact:true}).waitFor();
  assert.equal(await page.getByText('Lyra/Orbit').count(),0);
  await page.getByRole('link',{name:'Memory',exact:true}).click();
  await page.getByText('Test new features').waitFor();
  assert.deepEqual(problems,[]);
});

test('the offline console keeps a private rating on its original finding and never creates a memory from it', {timeout:90000}, async t => {
  const project = {id:'44-101', installation:44,repositoryId:101,repo:'Lyra/Orbit',private:true,
    branch:'main',enabled:true,automatic:false,depth:'standard',team:8,budget:4,timeoutMinutes:90,
    memoryDays:30,gate:'off',rules:[],models:[]};
  const when = new Date(Date.now()-180000).toISOString();
  const run = {id:'prior',projectId:project.id,repo:project.repo,head:'a'.repeat(40),number:23,status:'completed',
    createdAt:when,startedAt:when,finishedAt:when,depth:'standard',team:8,reason:'manual',
    findings:[{severity:'low',path:'views/main.go',line:10,title:'Missing label',confirms:2},
      {severity:'high',path:'src/payments.go',line:11,title:'Missing total',confirms:2}]};
  const {page,problems} = await openService(t,{version:1,projects:[project],runs:[run]});
  const button = (name,scope=page) => scope.getByRole('button',{name,exact:true});
  const dialog = page.getByRole('dialog');
  const first = page.locator('.findings li').first();
  const save = async outcome => {
    await dialog.getByLabel('Rating').selectOption(outcome);
    await button('Save feedback',dialog).click();
    await dialog.waitFor({state:'hidden'});
  };
  await page.getByRole('link',{name:'Lyra/Orbit #23',exact:true}).click();
  await button('Rate finding',first).click();
  await save('follow_up');
  await page.reload();
  await first.getByText('Follow-up').waitFor();
  assert.equal(await page.locator('.findings li').last().getByText('Follow-up').count(),0);
  await page.getByRole('link',{name:'Projects',exact:true}).click();
  await page.getByRole('link',{name:'Lyra/Orbit',exact:true}).click();
  await page.getByText('1 of 2 eligible findings rated').waitFor();
  await page.getByText('Reviews marked for follow-up').click();
  await page.getByRole('link',{name:'PR #23',exact:true}).click();
  await button('Edit feedback',first).click();
  await save('incorrect');
  await first.getByText('Incorrect').waitFor();
  await button('Edit feedback',first).click();
  await save('clear');
  await page.reload();
  await button('Rate finding',first).waitFor();
  await page.getByRole('link',{name:'View memory'}).click();
  await page.getByText('No memories yet').waitFor();
  assert.deepEqual(problems,[]);
});

test('argus demo opens a read-only workspace without any server API or repository',async t=>{
  const cli=join(buildDir,'argus');
  execFileSync('go',['build','-o',cli,'./cmd/argus'],{cwd:resolve(__dirname,'../..')});
  const page=await browser.newPage();
  page.setDefaultTimeout(10000);
  const dir=mkdtempSync(join(tmpdir(),'argus-demo-'));
  const demo=spawn(cli,['demo'],{cwd:dir,env:{}});
  const reader=createInterface({input:demo.stdout});
  t.after(async()=>{
    reader.close();
    await page.close();
    if (demo.exitCode==null && demo.signalCode==null) {
      const exited=once(demo,'exit');
      demo.kill('SIGTERM');
      assert.deepEqual(await exited,[0,null]);
    }
    rmSync(dir,{recursive:true,force:true});
  });
  const [line]=await once(reader,'line',{signal:AbortSignal.timeout(15000)});
  const origin=line.match(/^Open (http:\/\/127\.0\.0\.1:\d+)\//)?.[1];
  assert.ok(origin);
  const problems=[];
  page.on('pageerror',err=>problems.push(err.message));
  page.on('console',msg=>{if(msg.type()==='error') problems.push(msg.text());});
  await page.route('**/*',route=>{
    const request=route.request(),url=new URL(request.url());
    if (url.origin===origin && request.method()==='GET' &&
        (url.pathname==='/' || /^\/[-a-z0-9]+\.(js|css|svg|woff2)$/.test(url.pathname))) return route.continue();
    problems.push('Unexpected request '+url.pathname);
    return route.abort();
  });
  await page.goto(origin);
  const has=name=>page.getByRole('button',{name,exact:true});
  await page.getByRole('link',{name:'Inspect the failed check'}).click();
  await page.getByLabel('Finding severity').waitFor();
  await page.reload();
  await page.getByLabel('Example guide').waitFor();
  await page.getByRole('link',{name:'What should I test?'}).click();
  await page.getByLabel('Search depth').waitFor();
  await has('Restart demo').click();
  await page.getByRole('radio',{name:'What blocks this PR?',checked:true}).waitFor();
  assert.equal(await has('Sign out').count(),0);
  assert.equal(await has('Exit preview').count(),0);
  assert.equal(await page.locator('input[type=password]').count(),0);
  assert.deepEqual(problems,[]);
});
