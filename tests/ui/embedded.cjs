// Exercise the actual Go embed, security headers and auth middleware on a
// throwaway loopback listener with a synthetic token and a fresh test App key.
const assert = require('node:assert/strict');
const {test,before,after} = require('node:test');
const {spawn, execFileSync} = require('node:child_process');
const {randomBytes,generateKeyPairSync} = require('node:crypto');
const {once} = require('node:events');
const {mkdtempSync,rmSync,mkdirSync,writeFileSync,readFileSync} = require('node:fs');
const {pathToFileURL} = require('node:url');
const {tmpdir} = require('node:os');
const {join,resolve} = require('node:path');
const {createInterface} = require('node:readline');
const {chromium,firefox,webkit} = require('playwright');
const engine = {chromium,firefox,webkit}[process.env.ARGUS_UI_BROWSER || 'chromium'];

// Reuse one immutable binary and browser per suite. Each test still gets
// a fresh server, admin token, state directory and isolated browser context.
let browser, buildDir, bin, cli;
before(async () => {
  buildDir = mkdtempSync(join(tmpdir(), 'argus-console-build-'));
  bin = join(buildDir,'reviewer');
  execFileSync('go', ['build','-o',bin,'./cmd/reviewer'], {cwd:resolve(__dirname,'../..')});
  cli=join(buildDir,'argus');
  execFileSync('go',['build','-o',cli,'./cmd/argus'],{cwd:resolve(__dirname,'../..')});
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
        (url.pathname==='/' || /^\/ui\/[a-f0-9]{32}\/[-a-z0-9]+\.(js|css|svg|woff2)$/.test(url.pathname))) return route.continue();
    problems.push('Unexpected request '+url.pathname);
    return route.abort();
  });
  await page.goto(origin);
  const has=name=>page.getByRole('button',{name,exact:true});
  await page.getByRole('link',{name:'Inspect the failed check'}).click();
  await page.getByLabel('Finding severity').waitFor();
  await has('Show 1 blocking finding').click();
  assert.equal(await page.locator('#saved-findings>li:visible').count(),1);
  await has('Context from 3 other files').click();
  const context=page.getByRole('region',{name:'Supporting context'});
  assert.deepEqual(await context.locator('.context-files dd').allTextContents(),['2','1','0']);
  await context.getByText('5 excerpts and search details').click();
  await context.getByText(/5 excerpts prepared/).waitFor();
  await page.reload();
  await page.getByLabel('Example guide').waitFor();
  await page.getByRole('link',{name:'What should I test?'}).click();
  await page.getByLabel('Search depth').waitFor();
  await has('Compare scans').click();
  assert.deepEqual(await page.locator('.scan-break code').allTextContents(),
    ['src/orders/service_test.go','src/receipts/render.go']);
  assert.equal(await page.locator('.scan-rows a').count(),0);
  await has('Restart demo').click();
  await page.getByRole('radio',{name:'What blocks this PR?',checked:true}).waitFor();
  assert.equal(await has('Sign out').count(),0);
  assert.equal(await has('Exit preview').count(),0);
  assert.equal(await page.locator('input[type=password]').count(),0);
  assert.deepEqual(problems,[]);
});

async function reportFixture(t) {
  const dir=mkdtempSync(join(tmpdir(),'argus-report-'));
  // WebKit's offline emulation rejects even a file:// navigation. Block
  // network requests directly there and still fail on any attempted use.
  const page=await browser.newPage({offline:engine!==webkit,serviceWorkers:'block',acceptDownloads:true,viewport:{width:1180,height:780}});
  page.setDefaultTimeout(6000);
  const errors=[];
  t.after(async()=>{
    await page.close();
    rmSync(dir,{recursive:true,force:true});
    assert.deepEqual(errors,[]);
  });
  const env={
    PATH:process.env.PATH,HOME:dir,TMPDIR:dir,LANG:'C',GIT_ATTR_NOSYSTEM:'1',GIT_CONFIG_GLOBAL:'/dev/null',
    GIT_CONFIG_NOSYSTEM:'1',GIT_AUTHOR_NAME:'Example',GIT_AUTHOR_EMAIL:'dev@example.invalid',
    GIT_COMMITTER_NAME:'Example',GIT_COMMITTER_EMAIL:'dev@example.invalid'
  };
  const git=(...args)=>execFileSync('git',args,{cwd:dir,env,encoding:'utf8'}).trim();
  git('init','-q','--template=','-b','main');
  const write=(name,text)=>writeFileSync(join(dir,name),text);
  const url=pathToFileURL(join(dir,'report.html')).href;
  if (engine===webkit) {
    await page.context().route(/^(?!file:|blob:)/,route=>route.abort());
    await page.context().routeWebSocket('**/*',ws=>{errors.push('Unexpected socket');return ws.close();});
  }
  page.on('request',req=>{ if (req.url()!==url && !req.url().startsWith('blob:')) errors.push('Unexpected request'); });
  page.on('pageerror',err=>errors.push(err.message));
  const open=async(...args)=>{
    rmSync(join(dir,'report.html'),{force:true});
    execFileSync(cli,[...args,'--html','report.html'],{cwd:dir,env,encoding:'utf8'});
    const output=readFileSync(join(dir,'report.html'),'utf8');
    assert.equal(output.includes('keep this sample out'),false);
    await page.goto(url);
    await page.locator('#report').waitFor();
  };
  write('price.ts','export const price = 4;\n');
  write('cart.ts',"import {price} from './price';\nexport const line = price;\n");
  write('cart.test.ts',"import {line} from './cart';\nconsole.log(line);\n");
  write('AGENTS.md','# Guidelines\nkeep this sample out\n');
  git('add','.');
  git('commit','-qm','Example');
  const task=(...args)=>execFileSync(cli,[...args,'--task'],{cwd:dir,env,encoding:'utf8'});
  return {page,git,open,write,task,group:page.getByLabel('Show files'),details:page.getByRole('region',{name:'File details'}),
    button:name=>page.getByRole('button',{name,exact:true})};
}

test('agent task preview follows the current view and shares only the selected edits',async t=>{
  const {page,open,write,git,task,button,details}=await reportFixture(t);
  write('price.ts','export const price = 10;\n');
  write('transport.ts','export const route = "keep this sample out";\n');
  git('add','price.ts','transport.ts');
  write('price.ts','export const price = 15;\n');
  await open('check','--staged');
  await button('2 Changed files').click();
  const dialog=page.getByRole('dialog',{name:'Agent review task'});
  const trigger=button('Prepare agent task');
  const preview=dialog.getByRole('textbox',{name:'Review task'});
  await trigger.press('Enter');
  await dialog.getByText('2 files to review').waitFor();
  await dialog.getByText('Caller · cart.ts').waitFor();
  await dialog.getByText('Test · cart.test.ts').waitFor();
  await dialog.getByText('Preview text to copy').click();
  assert.equal(await preview.inputValue(),task('check','--staged'));
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  assert.ok(await trigger.evaluate(el=>el===document.activeElement));
  await page.getByLabel('Filter paths').fill('price');
  await page.setViewportSize({width:320,height:720});
  await page.emulateMedia({colorScheme:'dark'});
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{
    async writeText(text) { window.copied=text; }
  }}));
  await trigger.click();
  await dialog.getByText('Current view includes 1 of 2 eligible files.').waitFor();
  assert.equal(await preview.isVisible(),false);
  await button('Copy task').press('Enter');
  await dialog.getByText('Task copied.').waitFor();
  const value=await page.evaluate(()=>window.copied);
  assert.match(value,/argus check --staged --json/);
  assert.match(value,/"path":"price\.ts"/);
  assert.doesNotMatch(value,/transport|sample out|export const/);
  assert.equal(await dialog.evaluate(el=>el.scrollWidth>el.clientWidth),false);
  await button('Close').click();
  await details.getByLabel('Viewed').check();
  await page.getByLabel('Hide viewed').check();
  assert.ok(await trigger.isDisabled());
});

test('agent tasks page through an offline scan with manual copy and no hidden paths',async t=>{
  const {page,open,write,git,button,task}=await reportFixture(t);
  for (let i=0;i<33;i++) write('area '+String(i).padStart(2,'0')+'.ts','export const value = '+i+';\n');
  git('add','--all');
  await open('scan','--staged');
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined}));
  const dialog=page.getByRole('dialog',{name:'Agent review task'});
  const preview=dialog.getByRole('textbox',{name:'Review task'});
  await button('Prepare agent task').click();
  const parts=task('scan','--staged').trimEnd().split('\n\n');
  assert.equal(parts.length,3);
  assert.match(parts.join(''),/"path":"price.ts".+"test":"cart.test.ts"/);
  for (let i=0;i<parts.length;i++) {
    if (i>0) await button('Next task').click();
    await dialog.getByText('Task '+(i+1)+' of 3').waitFor();
    await button('Copy task').click();
    await dialog.getByText('Text selected. Copy it manually.').waitFor();
    assert.equal(await preview.inputValue(),parts[i]+'\n');
    assert.ok(await preview.evaluate(el=>el.selectionEnd===el.value.length && el.selectionStart===0));
  }
  assert.ok(await button('Next task').isDisabled());
  await button('Previous task').click();
  assert.equal(await preview.inputValue(),parts[1]+'\n');
  await button('Close').click();
  await page.getByLabel('Filter paths').fill('price.ts');
  await button('Prepare agent task').click();
  await dialog.getByText('Preview text to copy').click();
  assert.match(await preview.inputValue(),/"path":"price.ts"/);
  assert.doesNotMatch(await preview.inputValue(),/cart/);
  await button('Close').click();
  await page.getByLabel('Filter paths').fill('area 1');
  await page.setViewportSize({width:320,height:660});
  await button('Prepare agent task').click();
  await dialog.getByText('10 files to review').waitFor();
  await dialog.getByText('Preview text to copy').click();
  assert.doesNotMatch(await preview.inputValue(),/area [02]|cart|price/);
  assert.equal(await dialog.evaluate(el=>el.scrollWidth>el.clientWidth),false);
});

test('offline checks, scans and checklists identify the selected commits after a branch switch',async t=>{
  const {page,open,git,write,button}=await reportFixture(t);
  const fork=git('rev-parse','HEAD');
  git('switch','-q','-c','topic');
  write('price.ts','export const price = 42;\n');
  git('commit','-qam','Update price');
  const tip=git('rev-parse','HEAD');
  git('switch','-q','main');
  write('unrelated.ts','export const other = true;\n');
  git('add','unrelated.ts');
  git('commit','-qm','Unrelated work');
  const base=git('rev-parse','HEAD');
  for (const cmd of ['check','scan']) {
    await open(cmd,'--head',tip,'--base',base);
    const info=await page.locator('#coverage').textContent();
    for (const label of ['Selected commit · '+tip,'Base commit · '+base,'Merge base · '+fork]) {
      assert.ok(info.includes(label),label);
    }
    assert.doesNotMatch(await page.locator('#subtitle').textContent(),/HEAD/);
    const downloaded=page.waitForEvent('download');
    await button('Save checklist').click();
    const text=readFileSync(await (await downloaded).path(),'utf8');
    for (const name of [base,tip,fork]) assert.ok(text.includes(name));
    assert.doesNotMatch(text,/HEAD ·|unrelated\.ts/);
    assert.equal(git('rev-parse','HEAD'),base);
  }
});

test('an empty report offers a local command that matches the comparison',async t=>{
  const {page,open,git,write,button}=await reportFixture(t);
  await page.setViewportSize({width:320,height:680});
  await open('check');
  const next=page.locator('#notices .empty-check');
  await next.getByText('Explore the current commit').waitFor();
  assert.equal(await next.locator('code').textContent(),'argus scan');
  write('price.ts','export const price = 5;\n');
  git('commit','-qam','Update price');
  await open('check');
  const last='argus check --base HEAD~1';
  await next.getByText('Review the last commit').waitFor();
  assert.equal(await next.locator('code').textContent(),last);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{
    async writeText(text) { window.copied=text; }
  }}));
  await button('Copy command '+last).press('Enter');
  await next.getByRole('status').getByText('Copied').waitFor();
  assert.equal(await page.evaluate(()=>window.copied),last);
  await open('check','--staged');
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined}));
  await button('Copy command argus check --unstaged').press('Space');
  await next.getByText('Copy this command manually',{exact:false}).waitFor();
  assert.equal(await next.getByRole('status').locator('code').textContent(),'argus check --unstaged');
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  await open('check','--base','HEAD~1');
  assert.equal(await next.count(),0);
});

test('staging details explain an empty review without adding undone edits to the checklist',async t=>{
  const {page,open,git,write,button,details}=await reportFixture(t);
  const panel=page.locator('#workspace');
  const toggle=panel.locator('summary');
  const rows=panel.locator('.stage-file');
  const filter=panel.getByLabel('Show edits');
  write('price.ts','export const price = 5;\n');
  git('add','price.ts');
  write('price.ts','export const price = 4;\n');
  await open('check');
  await page.getByText('No changes in this comparison.',{exact:true}).waitFor();
  assert.equal(await page.locator('.next-step').count(),0);
  assert.equal(await button('Save checklist').isVisible(),false);
  assert.match(await toggle.innerText(),/1 file edited after staging/);
  await toggle.press('Enter');
  assert.match(await rows.innerText(),/price\.ts[\s\S]*Staged → Unstaged → No net change/);
  assert.equal(await panel.getByRole('button').count(),0);
  await panel.getByText('argus check --staged').waitFor();

  git('switch','-qc','topic');
  write('extra.ts','export const extra = 2;\n');
  git('add','extra.ts');
  git('commit','-qm','Extra','--','extra.ts');
  write('cart.ts',"import {price} from './price';\nexport const line = price+1;\n");
  const tip=git('rev-parse','HEAD');
  await open('check','--base','main','--worktree');
  await toggle.click();
  assert.match(await toggle.innerText(),/1 committed · 1 staged · 2 unstaged/);
  assert.equal(await rows.count(),3);
  await filter.selectOption({label:'Staged'});
  assert.equal(await rows.count(),1);
  assert.match(await rows.innerText(),/price\.ts/);
  await filter.selectOption({label:'Unstaged'});
  assert.equal(await rows.count(),2);
  await page.getByLabel('Filter paths',{exact:true}).fill('missing');
  await panel.getByRole('button',{name:'cart.ts'}).click();
  await details.getByRole('heading',{name:'cart.ts',exact:true}).waitFor();
  await details.getByText('Unstaged',{exact:true}).waitFor();
  await page.locator('button[data-group=edited]').click();
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await download).path(),'utf8');
  assert.match(saved,/cart\.ts\n +Unstaged/);
  assert.match(saved,/extra\.ts\n +Committed/);
  assert.ok(saved.includes('HEAD · '+tip));
  assert.doesNotMatch(saved,/price\.ts|Selected commit/);

  await open('check','--base','main','--staged');
  await toggle.click();
  assert.doesNotMatch(await panel.innerText(),/unstaged|edited after staging|cart\.ts/i);
  assert.match(await panel.innerText(),/price\.ts/);
  for (const target of ['--worktree','--staged']) {
    await open('scan','--base','main',target);
    const scope=await page.locator('#coverage').textContent();
    assert.ok(scope.includes('HEAD · '+tip) && scope.includes('Git trees · '));
    assert.doesNotMatch(await page.locator('#report').innerText(),/selected commit/i);
  }
  await open('check','--base','main');
  assert.equal(await panel.isVisible(),false);
});

test('staging details filter long literal paths at 320px',async t=>{
  const {page,open,git,write}=await reportFixture(t);
  const long='edit-'+ 'x'.repeat(110)+'<b>17.ts';
  for (let i=0;i<13;i++) write('edit-'+i+'.ts','export const file = '+i+';\n');
  write(long,'export const extra = 2;\n');
  git('add','--all');
  write(long,'export const extra = 3;\n');
  await page.setViewportSize({width:320,height:740});
  await page.emulateMedia({colorScheme:'dark'});
  await open('scan','--worktree');
  const panel=page.locator('#workspace');
  await panel.locator('summary').click();
  const rows=panel.locator('.stage-file');
  assert.equal(await rows.count(),10);
  await panel.getByRole('button',{name:'Show 4 more'}).click();
  assert.equal(await rows.count(),14);
  const input=panel.getByLabel('Filter edits by path');
  await input.fill('not present');
  await panel.getByText(/No matching edits/).waitFor();
  await input.fill('<B>');
  assert.equal(await rows.count(),1);
  assert.ok((await rows.innerText()).includes(long));
  assert.equal(await rows.locator('b').count(),0);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  assert.match(await page.locator('#coverage').textContent(),/Scanned Git tree/);
});

test('offline build changes give context without adding a manual task',async t=>{
  const {page,git,open,write,group,details}=await reportFixture(t);
  write('Makefile','test:\n\tnode --test\n');
  git('add','Makefile');
  await open('check','--staged','--fail-on-gaps');
  await details.getByRole('heading',{name:'Makefile',exact:true}).waitFor();
  await details.getByText('Build and release automation',{exact:true}).waitFor();
  assert.equal(await group.inputValue(),'edited');
  assert.doesNotMatch(await page.locator('#report').innerText(),/human verification|requires approval|requires manual/i);
  assert.equal(await group.locator('option[value="checks"]').count(),0);
});

test('an unchanged Node test explains how it launches a script and reaches an edit',async t=>{
  const {page,open,git,write,details,button}=await reportFixture(t);
  write('format.mjs','export const format = String;\n');
  write('cli.mjs',"import {format} from './format.mjs';\nconsole.log(format(4));\n");
  write('launch.test.cjs',[
    "const {spawnSync} = require('node:child_process');",
    "spawnSync(process.execPath, ['cli.mjs', 'keep this sample out'], {cwd:__dirname});"
  ].join('\n'));
  git('add','.');
  git('commit','-qm','Add CLI test');
  write('format.mjs','export const format = value => String(value).trim();\n');
  git('add','format.mjs');
  await page.setViewportSize({width:320,height:680});
  await open('check','--staged');
  const route=details.locator('.route').filter({hasText:'launches'});
  assert.deepEqual(await route.locator('.edge').allTextContents(),['launches','imports']);
  await route.getByRole('button',{name:'launch.test.cjs'}).click();
  await details.getByRole('heading',{name:'Suggested test',exact:true}).waitFor();
  assert.deepEqual(await route.locator('.edge').allTextContents(),['launches','imports']);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await download).path(),'utf8');
  assert.match(saved,/launch\.test\.cjs  launches → cli\.mjs  imports → format\.mjs/);
  await route.getByRole('button',{name:'format.mjs'}).click();
  await details.getByRole('heading',{name:'format.mjs',exact:true}).waitFor();
});

test('more locations point to callers and tests beyond the preview without claiming their lines were supplied',async t=>{
  const {page,open,write,git,button,group,details}=await reportFixture(t);
  write('prices.ts','export function EstimatePrice() {return 15}\n');
  for (let i=0;i<36;i++) {
    const name='store'+String(i).padStart(2,'0')+(i%2?'.test.ts':'.ts');
    write(name,"import {EstimatePrice} from './prices';\n"+'// other behavior before this call\n'.repeat(100)+
      'const item'+i+' = EstimatePrice();\n'+'// more of the same module\n'.repeat(100));
  }
  git('add','.');
  git('commit','-qm','All locations');
  write('prices.ts','export function EstimatePrice() {return 25}\n');
  await page.addInitScript(()=>{
    window.copied=[];
    Object.defineProperty(navigator,'clipboard',{value:{async writeText(value) {
      if (window.copied.length) throw new Error('Unavailable in this browser');
      window.copied.push(value);
    }}});
  });
  await open('check');
  const sample=await page.locator('#data').evaluate(node=>JSON.parse(node.textContent).report.review.context);
  const {excerpts,suggestions}=sample.passes[0];
  assert.equal(suggestions.length,12);
  assert.ok(suggestions.every(s=>s.line===102 && !excerpts.some(e=>e.path===s.path)));
  assert.deepEqual(new Set(suggestions.map(s=>s.kind)),new Set(['test','caller']));
  assert.equal(sample.files.source+sample.files.tests+sample.files.docs,excerpts.filter(e=>e.kind!=='changed').length);
  const path=suggestions[0].path;
  await page.setViewportSize({width:320,height:700});
  await page.getByRole('button',{name:/^1 Changed file$/}).click();
  const toggle=details.getByText('12 more locations to inspect',{exact:true});
  await toggle.press('Enter');
  await button('Inspect '+path+' at line 102 in pass 1').click();
  await details.getByRole('heading',{name:path,exact:true}).waitFor();
  await details.getByText('Where to look next',{exact:true}).waitFor();
  await details.getByText(/Pass 1 · (Test|Caller) · Line 102/).waitFor();
  assert.equal(await group.inputValue(),'suggested');
  assert.equal(await details.getByText('Review input preview',{exact:true}).count(),0);
  assert.deepEqual(await page.evaluate(()=>window.copied),[]);
  const copy=button('Copy location '+path+':102');
  await copy.press('Enter');
  await details.getByText('Copied',{exact:true}).waitFor();
  assert.deepEqual(await page.evaluate(()=>window.copied),[path+':102']);
  await copy.press('Space');
  await details.getByText('Copy this location manually',{exact:false}).waitFor();
  assert.equal(await details.locator('.copy-location code').textContent(),path+':102');
  assert.equal(await page.evaluate(()=>window.getSelection().toString()),path+':102');
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await button('Back to prices.ts').click();
  await button('Inspect '+path+' at line 102 in pass 1').waitFor();
  await page.locator('#passes summary').click();
  await button('Show more locations').click();
  await page.getByLabel('Filter paths',{exact:true}).fill(path);
  const downloading=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await downloading).path(),'utf8');
  assert.ok(saved.includes('[ ] '+path));
  assert.match(saved,/Inspect next · Pass 1 · (Test|Caller) · Line 102/);
  assert.doesNotMatch(saved,/Preview ·|item\d+|EstimatePrice|store99/);
});

test('context preview opens exact ranges from outside the change and keeps a filtered checklist',async t=>{
  const {page,open,write,button,group,details}=await reportFixture(t);
  write('price.ts','export const price = 8;\n');
  await open('check');
  const summary=page.locator('#passes summary');
  assert.match(await summary.innerText(),/Context preview.*3 files outside your edits/s);
  await summary.press('Enter');
  const preview=details.locator('.context-paths');
  await preview.locator('summary').press('Enter');
  await preview.getByText(/Pass 1 · Guidance · Lines 1–2/).waitFor();
  await preview.getByText(/Pass 1 · Related code · Lines 1–2 · Linked to an edit/).waitFor();
  await preview.getByText(/Pass 1 · Test · Lines 1–2/).waitFor();
  const testLink=preview.locator('.route');
  assert.equal((await testLink.innerText()).replace(/\s/g,''),'cart.test.ts→cart.ts→price.ts');
  await testLink.getByRole('button',{name:'cart.ts',exact:true}).click();
  await details.getByRole('heading',{name:'cart.ts',exact:true}).waitFor();
  await button('Back to price.ts').click();
  await button('Preview cart.test.ts in pass 1').click();
  assert.equal(await group.inputValue(),'outside');
  await details.getByRole('heading',{name:'cart.test.ts',exact:true}).waitFor();
  assert.equal(await details.locator('.route').count(),1);
  await button('Back to price.ts').click();
  await button('Preview AGENTS.md in pass 1').click();
  assert.equal(await group.inputValue(),'outside');
  await details.getByRole('heading',{name:'AGENTS.md',exact:true}).waitFor();
  await details.getByText('Lines 1–2').waitFor();
  assert.equal(await page.locator('#list [title="price.ts"]').count(),0);
  await button('Back to price.ts').click();
  assert.equal(await group.inputValue(),'edited');
  await button('Preview AGENTS.md in pass 1').waitFor();
  await button('Show other files').click();
  assert.equal(await group.inputValue(),'outside');
  await page.setViewportSize({width:320,height:680});
  await page.getByRole('searchbox').fill('cart.test');
  const tests=page.waitForEvent('download');
  await button('Save checklist').click();
  const testList=readFileSync(await (await tests).path(),'utf8');
  assert.match(testList,/Preview · Pass 1 · Test · Lines 1–2/);
  assert.equal(testList.split('cart.test.ts → cart.ts → price.ts').length,2);
  await page.getByRole('searchbox').fill('AGENTS');
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await download).path(),'utf8');
  assert.match(saved,/\[ \] AGENTS.md\s+Preview · Pass 1 · Guidance · Lines 1–2/);
  assert.doesNotMatch(saved,/price\.ts|cart\.ts|keep this sample out/);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
});

test('the offline HTML report links tests to edits, preserves navigation and downloads just the filtered checklist',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  await open('check');
  await page.getByText('No changes in this comparison.',{exact:true}).waitFor();
  write('price.ts','export const price = 5;\n');
  await open('check');
  await details.getByRole('heading',{name:'price.ts',exact:true}).waitFor();
  await details.getByText(/Nearest test is 2 links away/).waitFor();
  await details.getByRole('button',{name:'cart.test.ts'}).click();
  assert.equal(await group.inputValue(),'all');
  await details.getByRole('heading',{name:'cart.test.ts',exact:true}).waitFor();
  await button('Back to price.ts').click();
  assert.equal(await group.inputValue(),'edited');
  await group.selectOption('context');
  await button('AGENTS.md').click();
  await details.getByText(/Pass 1 · Guidance/).waitFor();
  await group.selectOption('all');
  const find=page.getByRole('searchbox');
  await find.fill('CART.');
  await find.press('Enter');
  await page.keyboard.press('End');
  const marked=await page.locator('#list [aria-current]').getAttribute('title');
  await page.keyboard.press('v');
  assert.ok(await details.getByRole('checkbox',{name:'Viewed'}).isChecked());
  await find.fill(marked);
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=await download;
  assert.equal(saved.suggestedFilename(),'argus-checklist.txt');
  const text=readFileSync(await saved.path(),'utf8');
  assert.deepEqual(text.split('\n').filter(line=>line.startsWith('[')),['[x] '+marked]);
  await page.getByLabel('Hide viewed').check();
  assert.equal(await button('Save checklist').isDisabled(),true);
  await button('Show all paths').click();
  assert.equal(await page.locator('#list .file').count(),4);
  await page.reload();
  assert.equal(await page.locator('.mark.done').count(),0);
  write('fix.json',JSON.stringify({format:'argus-plan-v1',repo:'team/demo',number:3,head:git('rev-parse','HEAD'),
    findings:[{path:'price.ts',line:1,severity:'medium'}]}));
  await open('check','--plan','fix.json');
  await details.getByText('Line 1 · medium · Line edited').waitFor();
  assert.equal(await group.inputValue(),'findings');
  git('rm','-qf','price.ts');
  write('opaque.bin',Buffer.from([0,1,2]));
  git('add','opaque.bin');
  await open('check','--staged');
  await page.getByText(/related path.*outside your edits/).waitFor();
  await details.getByText(/Binary or invalid text/).waitFor();
  await group.selectOption('tests');
  await details.getByText(/previous revision/i).first().waitFor();
});

test('repository HTML report supports file navigation, long paths and small screens without a local service',async t=>{
  const {page,git,open,write,group,details,button}=await reportFixture(t);
  const long='very-long-'.repeat(18)+'sample.ts';
  write(long,'export const field = 1;\n');
  for(let n=0;n<39;n++) write('fixture'+n+'.ts',"import {price} from './price';\nexport const flag = price + "+n+';\n');
  git('add','.');
  git('commit','-qm','More paths');
  await open('scan');
  assert.equal(await page.locator('#list .file').count(),30);
  await button('Next').click();
  assert.equal(await page.locator('#list .file').count(),13);
  await page.keyboard.press('Home');
  await details.getByRole('heading',{name:'price.ts',exact:true}).waitFor();
  const callers=page.getByLabel('Filter direct callers');
  const route=details.locator('section').filter({has:page.getByRole('heading',{name:'Nearest test path'})});
  assert.deepEqual(await route.getByRole('button').allTextContents(),['cart.test.ts','cart.ts']);
  await route.getByRole('button',{name:'cart.test.ts'}).click();
  await details.getByRole('heading',{name:'cart.test.ts',exact:true}).waitFor();
  await button('Back to price.ts').click();
  await callers.fill('FIXTURE38');
  await details.getByText('1 matching path').waitFor();
  await details.getByRole('button',{name:'fixture38.ts'}).click();
  await button('Back to price.ts').click();
  assert.equal(await callers.inputValue(),'FIXTURE38');
  await callers.fill('');
  await route.getByRole('button',{name:'cart.ts',exact:true}).click();
  await details.getByRole('heading',{name:'Dependencies · 1'}).waitFor();
  await group.selectOption('tests');
  await details.getByRole('heading',{name:'cart.test.ts',exact:true}).waitFor();
  await group.selectOption('all');
  await page.getByRole('searchbox',{name:'Filter paths'}).fill('very-long');
  await details.getByRole('heading',{name:long,exact:true}).waitFor();
  for (const [width,colorScheme] of [[1200,'light'],[740,'dark'],[360,'light'],[320,'dark']]) {
    await page.setViewportSize({width,height:740});
    await page.emulateMedia({colorScheme});
    const wide=await page.evaluate(()=>[...document.querySelectorAll('body,#report,#list,#detail,button')].some(el=>el.scrollWidth>el.clientWidth+2));
    assert.equal(wide,false,'Overflow at '+width);
  }
  await button(long).click();
  await button('Return to files').click();
  assert.equal(await page.evaluate(()=>document.activeElement.title),long);
});

test('offline coverage separates execution, missing data and static links across the report and checklist',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('price.ts','export const price = 8;\nexport const fee = 2;\n');
  write('cart.ts',"import {price} from './price';\nexport const line = price+2;\n");
  write('runner.go','package task\nfunc f() int {return 1}\n');
  git('add','runner.go');
  write('stats.info','TN:keep this sample out\nSF:price.ts\nDA:1,1\nDA:2,0\nend_of_record\nSF:other/unlisted.ts\nDA:2,4\nend_of_record');
  write('blocks.out','mode: atomic\nrunner.go:2.14,2.24 1 0\n');
  await open('check','--coverage','stats.info','--coverage','blocks.out');
  const coverage=page.getByRole('region',{name:'Test coverage'});
  await coverage.getByText('Recorded lines in edits').waitFor();
  await coverage.getByText('Go blocks touching edits').waitFor();
  await coverage.getByText(/1 unmatched/).waitFor();
  assert.doesNotMatch(await coverage.textContent(),/0 ambiguous|past the end/);
  await button('Files with misses · 2').press('Enter');
  assert.equal(await group.inputValue(),'missed');
  assert.equal(await page.locator('#list .file').count(),2);
  await details.getByRole('heading',{name:'Imported coverage'}).waitFor();
  assert.deepEqual(await details.locator('.coverage-ranges code').allTextContents(),['2','1']);
  await details.getByRole('button',{name:'cart.test.ts'}).click();
  await button('Back to price.ts').click();
  assert.equal(await group.inputValue(),'missed');
  await button('runner.go, Missed').click();
  await details.getByText('2.14–2.24',{exact:true}).waitFor();
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const text=readFileSync(await (await download).path(),'utf8');
  assert.match(text,/1 hit · 1 missed at 2/);
  assert.match(text,/0 hit · 1 missed at 2\.14–2\.24/);
  assert.doesNotMatch(text,/cart\.ts\n|unlisted|sample out/);
  for (const width of [1100,865,700,360,320]) {
    await page.setViewportSize({width,height:740});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  }
  await button('Without data · 1').click();
  assert.equal(await group.inputValue(),'unmeasured');
  await details.getByText(/No report matched this file/).waitFor();
  await open('scan','--coverage','stats.info');
  await coverage.getByText(/1 file with locations past the end/).waitFor();
  assert.equal(await button('Files with misses · 2').count(),0);
  await button('Without data · 2').click();
  await page.locator('#list .file').filter({hasText:'price.ts'}).click();
  await details.getByText(/past the end of this file/).waitFor();
});

test('review groups follow split edits and preserve checklist filters on a phone',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  const lines=Array.from({length:245},(_,i)=>'// item '+i+' '+'.'.repeat(46)).join('\n')+'\n';
  write('price.ts','export const price = 8;\n'+lines);
  write('cart.ts',"import {price} from './price';\nexport const line = price*2;\n"+lines);
  git('add','price.ts','cart.ts');
  await open('check','--staged');
  const summary=page.locator('#passes summary');
  assert.match(await summary.innerText(),/2 passes · 1 link across passes/);
  await summary.click();
  await button('Show pass 1').click();
  assert.equal(await group.inputValue(),'pass-1');
  assert.equal(await page.locator('#list .file').count(),1);
  await details.getByRole('heading',{name:'cart.ts',exact:true}).waitFor();
  await details.getByText(/Depends on · Pass 2 · Line 1 in this preview/).waitFor();
  await details.getByText(/Edit at line 2 linked to price\.ts/).waitFor();
  await button('Copy location cart.ts:2').waitFor();
  await button('Depends on price.ts in pass 2').click();
  assert.equal(await group.inputValue(),'pass-2');
  await details.getByRole('heading',{name:'price.ts',exact:true}).waitFor();
  await details.getByLabel('Viewed').check();
  await button('Back to cart.ts').click();
  assert.equal(await group.inputValue(),'pass-1');
  await page.setViewportSize({width:320,height:680});
  await page.emulateMedia({colorScheme:'dark'});
  await button('Show across passes').click();
  assert.equal(await group.inputValue(),'across');
  assert.equal(await page.locator('#list .file').count(),2);
  await page.getByLabel('Hide viewed').check();
  await button('Open pass 1').click();
  assert.equal(await group.inputValue(),'pass-1');
  await button('Back to cart.ts').click();
  assert.equal(await group.inputValue(),'across');
  assert.ok(await page.getByLabel('Hide viewed').isChecked());
  assert.equal(await page.locator('#list .file').count(),1);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await download).path(),'utf8');
  assert.match(saved,/Estimated pass 1/);
  assert.match(saved,/Check 1 direct link to edits in other passes/);
  assert.match(saved,/Edit at line 2 shared across passes/);
  assert.doesNotMatch(saved,/price\.ts|export const/);
});

test('branch scan follows earlier test paths without adding old names to the inventory or checklist',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('order.ts','export const count=1\n');
  write('before.ts',"import './second'\n");
  write('second.ts',"import './before'\n");
  git('add','.');
  git('commit','-qm','Branch point');
  git('mv','price.ts','item.ts');
  git('rm','cart.test.ts','before.ts');
  write('cart.ts',"import './item'\n");
  write('second.ts','export const x=true\n');
  write('order.test.ts',"import './order'\n");
  git('add','.');
  git('commit','-qm','Move and redirect');
  await open('scan','--base','HEAD~1');
  assert.equal(await group.inputValue(),'branch');
  const summary=page.locator('#comparison>summary');
  assert.match(await summary.innerText(),/1 earlier only/);
  await summary.click();
  await page.locator('#comparison').getByText('Import loop · 2 files at the branch point').click();
  await page.locator('#comparison code').filter({hasText:/^before\.ts$/}).waitFor();
  await page.locator('[data-group="lost"]').click();
  assert.equal(await group.inputValue(),'lost');
  assert.equal(await page.locator('#list .file').count(),2);
  await page.getByLabel('Filter paths').fill('ITEM');
  await details.getByRole('heading',{name:'Exact move'}).waitFor();
  const prior=details.locator('section').filter({has:page.getByRole('heading',{name:'Lost test link'})});
  assert.deepEqual(await prior.locator('code').allTextContents(),['cart.test.ts','cart.ts','price.ts']);
  assert.equal(await prior.getByRole('button').count(),0);
  await details.getByLabel('Viewed').check();
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const text=readFileSync(await (await download).path(),'utf8');
  assert.match(text,/Branch point · [a-f0-9]{40}/);
  assert.match(text,/\[x\] item\.ts\n +Lost test link/);
  assert.doesNotMatch(text,/price\.ts|cart|before\.ts|order\.ts|export const/);
  await page.locator('[data-group="gained"]').click();
  await details.getByRole('heading',{name:'Gained a test link'}).waitFor();
  await details.getByRole('button',{name:'order.test.ts',exact:true}).click();
  await button('Back to order.ts').click();
  assert.equal(await group.inputValue(),'gained');
  await group.selectOption('earlier');
  await details.getByRole('heading',{name:'second.ts'}).waitFor();
  await group.selectOption('all');
  assert.equal(await page.locator('#list .file').count(),5);
  assert.doesNotMatch(await page.locator('#list').textContent(),/price\.ts|cart\.test\.ts|before\.ts/);
  for (const width of [740,360,320]) {
    await page.setViewportSize({width,height:700});
    await page.emulateMedia({colorScheme:'dark'});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  }
});

test('branch scan compares complete loop membership and keeps a prior-only report readable',async t=>{
  const {page,git,open,write,group,details}=await reportFixture(t);
  write('a.ts',"import './b'\n");
  write('b.ts',"import './a'\n");
  git('add','.');
  git('commit','-qm','Existing loop');
  write('a.ts',"import './b'\nimport './c'\n");
  write('c.ts',"import './a'\n");
  git('add','.');
  git('commit','-qm','Expand loop');
  await open('scan','--base','HEAD^');
  assert.match(await page.locator('#comparison>summary').innerText(),/1 changed/);
  await group.selectOption('changed');
  assert.equal(await page.locator('#list .file').count(),3);
  await page.locator('#list').getByRole('button',{name:/^c\.ts,/}).click();
  await details.getByRole('heading',{name:'All files in the loop group · 3'}).waitFor();
  await details.getByText('Import loop · 2 files at the branch point').click();
  assert.deepEqual(await details.locator('.prior-group code').allTextContents(),['a.ts','b.ts']);
  await open('scan');
  assert.equal(await page.locator('#comparison').isVisible(),false);
  await group.selectOption('loops');
  assert.equal(await page.locator('#list .file').count(),3);
  await open('scan','--base','HEAD');
  assert.equal(await group.inputValue(),'all');
  assert.match(await page.locator('#comparison>summary').innerText(),/1 same/);
  git('rm','a.ts','b.ts','c.ts','cart.ts','cart.test.ts','price.ts');
  git('commit','-qm','No current source');
  await open('scan','--base','HEAD^');
  await page.getByText('There are no indexed files to explore.').waitFor();
  await page.locator('#comparison>summary').click();
  await page.getByText('Import loop · 3 files at the branch point').click();
  assert.deepEqual(await page.locator('#comparison .prior-group code').allTextContents(),['a.ts','b.ts','c.ts']);
});

test('suggested test order explains shared changes, other tests and unmatched paths offline',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('fee.ts','export const fee = 0;\n');
  write('tax.ts','export const tax = 0;\n');
  write('extra.ts','export const extra = 0;\n');
  write('a.test.ts',"import './fee';\n");
  write('b.test.ts',"import './fee';\nimport './tax';\n");
  write('z.test.ts',"import './price';\n");
  git('add','.');
  git('commit','-qm','Add checkout tests');
  for(const path of ['fee','price','tax','extra']) write(path+'.ts','export const '+path+' = 50;\n');
  write('z.test.ts',"import './price';\n// Check the new price\n");
  git('add','.');
  await open('check','--staged');
  const card=page.getByRole('region',{name:'Suggested test order'});
  await card.getByRole('heading',{name:'Start with 2 of 4 tests'}).waitFor();
  await card.getByText(/4 of 5 paths matched/).waitFor();
  const unchanged=button('Try 1 unchanged test');
  await unchanged.press('Enter');
  assert.equal(await group.inputValue(),'unchanged');
  assert.equal(await unchanged.getAttribute('aria-pressed'),'true');
  assert.equal(await page.evaluate(()=>document.activeElement.title),'cart.test.ts');
  await details.getByRole('heading',{name:'Route to an edit'}).waitFor();
  await details.getByRole('button',{name:'price.ts',exact:true}).first().waitFor();
  await button('View test order').press('Enter');
  assert.equal(await group.inputValue(),'first');
  assert.equal(await page.evaluate(()=>document.activeElement.title),'z.test.ts');
  assert.equal(await button('View test order').getAttribute('aria-pressed'),'true');
  await details.getByText('This test changed.').waitFor();
  await page.keyboard.press('ArrowDown');
  await details.getByRole('heading',{name:'Suggested order · 2 of 2'}).waitFor();
  const changes=details.locator('section').filter({has:page.getByRole('heading',{name:'Linked changes · 2'})});
  assert.deepEqual(await changes.getByRole('button').allTextContents(),['fee.ts','tax.ts']);
  await changes.getByRole('button',{name:'tax.ts'}).click();
  assert.equal(await group.inputValue(),'all');
  await details.getByRole('heading',{name:'tax.ts'}).waitFor();
  await details.getByText('Suggested test 2',{exact:true}).waitFor();
  await button('Back to b.test.ts').click();
  assert.equal(await group.inputValue(),'first');
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const saved=readFileSync(await (await download).path(),'utf8');
  assert.deepEqual(saved.split('\n').filter(row=>row.startsWith('[')),['[ ] z.test.ts','[ ] b.test.ts']);
  assert.match(saved,/Suggested order · 1 of 2 · Changed test/);
  assert.match(saved,/b\.test\.ts → fee\.ts\n    b\.test\.ts → tax\.ts/);
  assert.doesNotMatch(saved,/a\.test\.ts|export const|extra\.ts/);
  await group.selectOption('tests');
  assert.deepEqual(await page.locator('#list .file').evaluateAll(rows=>rows.map(r=>r.title)),
    ['z.test.ts','b.test.ts','a.test.ts','cart.test.ts']);
  for (const width of [1040,920,860,720,360,320]) {
    await page.setViewportSize({width,height:700});
    await page.emulateMedia({colorScheme:width>800?'light':'dark'});
    assert.equal(await page.evaluate(()=>[...document.querySelectorAll('body,#list,#test-plan,#detail,button')]
      .some(e=>e.scrollWidth>e.clientWidth+2)),false,'Overflow at '+width);
  }
  await button('1 unmatched path').click();
  assert.equal(await group.inputValue(),'unlinked');
  await details.getByRole('heading',{name:'extra.ts'}).waitFor();
  await details.getByText(/No static path from a test/).waitFor();
  await open('scan');
  assert.equal(await card.count(),0);
});

test('offline test order follows Go helpers and explains skipped file names',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('cart.go','package shop\ntype cart struct{}\nfunc build() *cart { return &cart{} }\n');
  write('amount.go','package shop\nfunc (*cart) amount() int { return 1 }\n');
  write('snapshot.go','package shop\nconst order = 1\n');
  write('order_test.go','package shop\nfunc TestOrder(){ c := build(); c.amount() }\n');
  write('total_linux.go','package shop\nfunc total() int { return 1 }\n');
  write('total_windows.go','package shop\nfunc total() int { return 2 }\n');
  write('sum.go','package shop\nfunc sum() int { return total() }\n');
  git('add','.');
  git('commit','-qm','Add cart helpers');
  write('amount.go','package shop\nfunc (*cart) amount() int { return 2 }\n');
  write('snapshot.go','package shop\nconst order = 2\n');
  await open('check');
  assert.match(await page.locator('#coverage').textContent(),/2 possible Go links left out because multiple files matched/);
  await button('View test order').click();
  assert.equal(await group.inputValue(),'first');
  await details.getByRole('heading',{name:'order_test.go'}).waitFor();
  await details.getByRole('button',{name:'amount.go',exact:true}).click();
  await details.getByText('Suggested test 1',{exact:true}).waitFor();
  await button('1 unmatched path').click();
  await details.getByRole('heading',{name:'snapshot.go'}).waitFor();
  await details.getByText(/Argus skips this file or folder name/).waitFor();
  await page.setViewportSize({width:320,height:740});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
});

test('a compatibility suggestion opens the affected edit without requiring another test candidate',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('rate.ts','export function rate(a:number) {return a;}\n');
  write('rate.test.ts',"import './rate';\n");
  git('add','.');
  git('commit','-qm','Calculate rate');
  write('rate.ts','// Daily rate\nexport function rate(a:number,days:number) {return a/days;}\n');
  await open('check');
  await page.locator('#test-plan').getByText(/TypeScript export 1 → 2/).first().waitFor();
  await button('Show the edit').press('Enter');
  assert.equal(await group.inputValue(),'idea');
  assert.equal(await page.evaluate(()=>document.activeElement.title),'rate.ts');
  await details.getByRole('heading',{name:'What to test · line 2'}).waitFor();
  await details.getByText(/Try an existing caller/).waitFor();
  await page.setViewportSize({width:320,height:740});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
});

test('test order distinguishes edits outside the map from old routes and supports unchanged fix plan files',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('AGENTS.md','# New guidance\n');
  await open('check');
  assert.equal(await page.locator('#test-plan').isVisible(),false);
  await group.selectOption('unlinked');
  await details.getByText('This file is outside the code map, so Argus cannot trace its tests.').waitFor();
  const fix={format:'argus-plan-v1',repo:'team/demo',number:3,head:git('rev-parse','HEAD'),
    findings:['price.ts','cart.ts'].map(path=>({path,line:1,severity:'medium'}))};
  write('follow.json',JSON.stringify(fix));
  await open('check','--plan','follow.json');
  await button('View test order').click();
  await details.getByRole('heading',{name:'Linked files in the fix plan · 2'}).waitFor();
  await details.getByRole('button',{name:'price.ts',exact:true}).click();
  await details.getByText('Suggested test 1',{exact:true}).waitFor();
  git('rm','-q','price.ts');
  await open('check','--staged');
  await page.getByRole('heading',{name:'No static test path within 3 links'}).waitFor();
  assert.equal(await button('View test order').count(),0);
  await button('1 unmatched path').click();
  await details.getByText(/Removed or renamed/).waitFor();
  await group.selectOption('tests');
  await details.getByRole('heading',{name:'Route in the previous revision'}).waitFor();
});

test('repository test priorities put execution before history and carry focused next steps into the offline checklist',async t=>{
  const {page,git,open,write,group,button,details}=await reportFixture(t);
  write('order.ts','export const order=0\n');
  write('order.test.ts',"import './order'\n");
  git('add','.');git('commit','-qm','Test order');
  for(const value of [1,2,3]) {
    write('badge.ts','export const number='+value+'\n');
    write('theme.test.ts','export const current='+value+'\n');
    write('status.ts','export const code='+value+'\n');
    git('add','.');git('commit','-qm','Change display');
  }
  git('rm','order.test.ts');git('commit','-qm','Drop a test link');
  write('coverage.info','SF:price.ts\nDA:1,0\nend_of_record\nSF:status.ts\nDA:1,2\nend_of_record\n');
  await open('scan','--base','HEAD~1','--coverage','coverage.info');
  await button('Test priorities · 3').press('Enter');
  assert.equal(await group.inputValue(),'priorities');
  assert.deepEqual(await page.locator('#list .filename').allTextContents(),['price.ts','order.ts','badge.ts']);
  assert.match(await details.innerText(),/Test priority 1 of 3/i);
  await details.getByText(/Extend a linked test/).waitFor();
  await details.getByRole('button',{name:'cart.test.ts'}).click();
  await button('Back to price.ts').click();
  assert.equal(await group.inputValue(),'priorities');
  await button('order.ts, Lost test link').click();
  await details.getByText(/Check the earlier test path/).waitFor();
  await button('badge.ts, No test link').click();
  await details.getByText(/It changed alongside this file 3 times/).waitFor();
  await details.locator('.test-advice').getByRole('button',{name:'theme.test.ts'}).click();
  await button('Back to badge.ts').click();
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const text=readFileSync(await (await download).path(),'utf8');
  for (const phrase of ['Test priority 1 of 3 · Missed','Nearest test · cart.test.ts → cart.ts → price.ts',
    'Test priority 2 of 3 · Lost test link','Test priority 3 of 3 · No test link · 3 recent edits','theme.test.ts']) {
    assert.ok(text.includes(phrase),phrase+' missing from '+text);
  }
  assert.doesNotMatch(text,/status\.ts/);
  for (const width of [1150,830,450,320]) {
    await page.setViewportSize({width,height:740});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
  }
  await page.getByLabel('Filter paths').fill('order');
  assert.equal(await page.locator('#list .file').count(),1);
  await details.getByText(/Test priority 2 of 3/).waitFor();
});

test('recorded tests in the offline report follow runtime links in both directions without exposing test IDs',async t=>{
  const {page,git,open,write,button,group,details}=await reportFixture(t);
  write('test_credit.py','def test_credit(): pass\n');
  write('test_discount.py','def test_discount(): pass\n');
  write('cost.py','cost = 4\n');
  write('saving.py','saving = 0\n');
  git('add','.');
  git('commit','-qm','Synthetic runtime imports');
  write('cost.py','cost = 9\n');
  write('saving.py','saving = 2\n');
  const hit=tests=>({executed_lines:[1],missing_lines:[],contexts:{'1':tests.map(name=>name+'.py::test[keep this sample out]|run')}});
  write('result.json',JSON.stringify({meta:{format:3,version:'7.18',show_contexts:true},files:{
    'cost.py':hit(['test_discount','test_credit']),'saving.py':hit(['test_discount'])
  }}));
  await open('check','--coverage','result.json');
  await button('Recorded tests · 2').press('Enter');
  assert.equal(await group.inputValue(),'observed');
  assert.equal(await page.evaluate(()=>document.activeElement.title),'test_discount.py');
  await details.getByRole('heading',{name:'Edited files reached · 2'}).waitFor();
  const find=page.getByLabel('Filter by test or source path');
  await find.fill('saving');
  assert.equal(await page.locator('#list .file').count(),1);
  await details.getByRole('button',{name:'saving.py'}).click();
  await details.getByRole('heading',{name:'Tests that reached this code · 1'}).waitFor();
  await details.getByText(/suite reached edits here without a static test path/).waitFor();
  await details.getByText('First hit at line 1 · 1 line',{exact:true}).waitFor();
  await details.getByRole('button',{name:'test_discount.py',exact:true}).click();
  await button('Back to saving.py').click();
  await button('Back to test_discount.py').click();
  assert.equal(await find.inputValue(),'saving');
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const text=readFileSync(await (await download).path(),'utf8');
  assert.match(text,/Reached · saving\.py · First hit at line 1/);
  assert.match(text,/Reached · cost\.py/);
  assert.doesNotMatch(text,/test_credit|sample out/);
  await page.setViewportSize({width:320,height:650});
  await open('scan','--coverage','result.json');
  await button('Recorded tests · 2').click();
  await details.getByRole('heading',{name:'Files reached · 2'}).waitFor();
  await details.getByRole('button',{name:'cost.py'}).click();
  await details.getByRole('heading',{name:'Tests that reached this code · 2'}).waitFor();
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
});

test('offline report separates packaging links from browser test execution',async t=>{
  const {page,git,open,write,button,details}=await reportFixture(t);
  write('assets.go','package site\nimport "embed"\n//go:embed detail.js\nvar Site embed.FS\n');
  write('assets_test.go','package site\nfunc TestAssets(){_,_=Site.ReadFile("detail.js")}\n');
  write('detail.js','export const display = false;\n');
  git('add','.');
  git('commit','-qm','Package script');
  write('detail.js','export const display = true;\n');
  write('stats.info','SF:detail.js\nDA:1,1\nend_of_record\n');
  await open('check','--test-coverage','cart.test.ts=stats.info');
  await page.getByRole('heading',{name:/Static test suggestions/}).waitFor();
  await details.getByText(/All mapped test paths go through Go embedding/).waitFor();
  await details.getByRole('heading',{name:'Tests that reached this code · 1'}).waitFor();
  await details.getByRole('button',{name:'cart.test.ts'}).click();
  await details.getByRole('heading',{name:'Edited files reached · 1'}).waitFor();
  await button('View test order').click();
  await details.getByRole('heading',{name:'assets_test.go'}).waitFor();
  await details.getByText('Go embed only',{exact:true}).waitFor();
});

test('offline checks show lost test links outside the diff without mixing old and current names',async t=>{
  const {page,git,open,button,group,details}=await reportFixture(t);
  git('rm','cart.test.ts');
  git('mv','price.ts','sale.ts');
  await open('check','--staged');
  await page.setViewportSize({width:320,height:740});
  await button('View lost test links').click();
  assert.equal(await group.inputValue(),'lost');
  assert.equal(await page.locator('#list .file').count(),2);
  assert.match(await page.locator('#test-plan').innerText(),/2 files lost a test link \(1 outside the diff\)/);
  await page.getByLabel('Filter paths').fill('sale');
  const prior=details.locator('section').filter({hasText:'Before this change'});
  await prior.waitFor();
  assert.deepEqual(await prior.locator('.route code').allTextContents(),['cart.test.ts','cart.ts','price.ts']);
  assert.equal(await prior.locator('.route button').count(),0);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  await details.getByLabel('Viewed').check();
  const download=page.waitForEvent('download');
  await button('Save checklist').click();
  const text=readFileSync(await (await download).path(),'utf8');
  assert.match(text,/\[x\] sale\.ts\n +A static test link disappeared/);
  assert.doesNotMatch(text,/cart\.test\.ts|price\.ts|export const/);
});

test('offline report keeps the usable review estimate beside an oversized file',async t=>{
  const {page,git,open,write,group,details}=await reportFixture(t);
  write('archive.md','x'.repeat(2097153));
  git('add','archive.md');
  await open('check','--staged');
  await page.getByText('No files could be prepared for AI review.',{exact:true}).waitFor();
  assert.equal(await page.getByText(/Estimated review size/).count(),0);
  write('price.ts','export const price = 6;\n');
  git('add','price.ts');
  await open('check','--staged');
  await page.getByText('Argus can review 1 of 2 changed files.',{exact:true}).waitFor();
  await page.getByText('What Argus checked',{exact:true}).click();
  await page.getByText(/Estimated review size · 1 parallel pass or 1 standard pass/).waitFor();
  await group.selectOption('gaps');
  await details.getByText(/exceeded the byte limit/).waitFor();
  assert.doesNotMatch(await details.innerText(),/No nearby static test|Run the tests to check|manually/);
  await page.setViewportSize({width:320,height:680});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
});
