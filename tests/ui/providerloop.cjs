// The real embedded UI, adminauth, browser navigation and temporary provider
// store run together. The issuer and Sleipnir adapter are entirely synthetic.
const {test} = require('node:test');
const {execFileSync,spawn} = require('node:child_process');
const {randomBytes} = require('node:crypto');
const {once} = require('node:events');
const {mkdtempSync,rmSync} = require('node:fs');
const {tmpdir} = require('node:os');
const {resolve,join} = require('node:path');
const {createInterface} = require('node:readline');
const {chromium,firefox,webkit} = require('playwright');

const root=resolve(__dirname,'../..');
const engine={chromium,firefox,webkit}[process.env.ARGUS_UI_BROWSER || 'chromium'];
const button=(scope,name)=>scope.getByRole('button',{name,exact:true});
const link=(scope,name)=>scope.getByRole('link',{name,exact:true});
const verify=condition=>{if(!condition) throw new Error('check failed');};

async function bounded(promise,ms) {
  let timer;
  try {
    return await Promise.race([promise,new Promise((_,reject)=>{
      timer=setTimeout(()=>reject(new Error('deadline')),ms);
    })]);
  } finally { clearTimeout(timer); }
}

function headers(response,referrer) {
  const h=response.headers();
  verify(h['content-security-policy']?.includes("script-src 'self'"));
  verify(h['content-security-policy'].includes("frame-ancestors 'none'"));
  verify(h['x-content-type-options']==='nosniff' && h['x-frame-options']==='DENY');
  verify(h['cross-origin-opener-policy']==='same-origin' && h['cross-origin-resource-policy']==='same-origin');
  verify(h['referrer-policy']===referrer);
}

// Observe only public lifecycle flags. Never return cookies, identities,
// redirect parameters or raw HTTP bodies to the test reporter.
async function phase(page,expected) {
  const ok=await page.evaluate(async target=>{
    const response=await fetch('/api/state',{credentials:'same-origin',cache:'no-store'});
    if (response.status!==200 || response.headers.get('cache-control')!=='no-store') return false;
    const raw=await response.text();
    if (/private-marker|auth\.openai\.com|argus-browser-fixture-/.test(raw)) return false;
    const {system}=JSON.parse(raw);
    const setup=system.providerSetup;
    const busy=!['idle','complete'].includes(target);
    const connected=target==='complete';
    return setup.managed===true && setup.phase===target && setup.busy===busy &&
      Boolean(setup.flowId)===busy && Boolean(setup.expiresAt)===busy &&
      setup.chatgpt===connected && system.engine===connected &&
      !localStorage.length && !sessionStorage.length && !document.cookie;
  },expected);
  verify(ok);
}

test('real Argus admin handoff through a synthetic loopback issuer and local disconnect',{timeout:185000},async t=>{
  const dir=mkdtempSync(join(tmpdir(),'argus-provider-loop-'));
  const bin=join(dir,'console.test');
  let browser,service,exited,lines;
  t.after(async()=>{
    try {
      if(service && service.exitCode==null && service.signalCode==null) {
        service.stdin.end();
        try { await bounded(exited,3500); }
        catch { service.kill('SIGKILL'); await bounded(exited,3000).catch(()=>{}); }
      }
      lines?.close();
      if (browser) await bounded(browser.close(),6000).catch(()=>{});
    } finally { rmSync(dir,{recursive:true,force:true}); }
  });
  let stage='compile offline console fixture';
  try {
    const env={GOPROXY:'off',GOWORK:'off',GOENV:'off',TMPDIR:dir};
    for(const key of ['PATH','HOME','GOROOT','GOPATH','GOMODCACHE','GOCACHE','XDG_CACHE_HOME']) {
      if(process.env[key]) env[key]=process.env[key];
    }
    execFileSync('go',['test','-buildvcs=false','-c','-o',bin,'./internal/console'],
      {cwd:root,env,stdio:'pipe',timeout:80000,killSignal:'SIGKILL'});
    stage='launch isolated browser';
    browser=await engine.launch({timeout:15000});
    stage='start ephemeral loopback listeners';
    service=spawn(bin,['-test.run=^TestBrowserSignInLoop$','-test.timeout=90s'],{
      cwd:dir,env:{ARGUS_UI_PROVIDER_LOOP:'synthetic-only',TMPDIR:dir,HOME:dir},stdio:['pipe','pipe','ignore']
    });
    service.stdin.on('error',()=>{});
    exited=once(service,'exit').then(([code])=>code).catch(()=>-1);
    lines=createInterface({input:service.stdout});
    const ready=once(lines,'line').then(([line])=>/^ARGUS_LOOP (\d{4,5}) (\d{4,5})$/.exec(line));
    const token='argus-browser-fixture-'+randomBytes(32).toString('hex');
    const send=value=>service.stdin.write(value+'\n');
    send(token);
    const ports=await bounded(Promise.race([ready,exited.then(()=>null)]),10000);
    verify(ports);
    const origin='http://127.0.0.1:'+ports[1];
    const issuer='http://127.0.0.2:'+ports[2];
    const context=await browser.newContext({serviceWorkers:'block',viewport:{width:1280,height:850}});
    context.setDefaultTimeout(10000);
    let unexpected=false;
    const local=url=>[origin,issuer].includes(new URL(url).origin);
    // Register before any page or popup. The Go fixture independently blocks
    // any redirect that would leave these two exact loopback listeners.
    await context.route(url=>!local(url),route=>{
      unexpected=true;
      return route.abort();
    });
    await context.routeWebSocket('**/*',ws=>{unexpected=true;return ws.close();});
    const writes=[];
    let handoffs=0;
    context.on('request',req=>{
      if (!local(req.url())) unexpected=true;
      if (req.method()==='POST') writes.push(new URL(req.url()).pathname);
      if (req.url()===origin+'/api/providers/chatgpt/open') handoffs++;
    });
    context.on('weberror',()=>{unexpected=true;});
    const page=await context.newPage();
    stage='load protected console';
    const home=await page.goto(origin);
    headers(home,'same-origin');
    const password=page.getByLabel('Console access token');
    await password.fill(token);
    stage='same-origin console login';
    await button(page,'Sign in').click();
    await link(page,'Settings').click();
    const panel=page.getByRole('region',{name:'Review providers'});
    await panel.waitFor();
    const cookies=await context.cookies(origin+'/api/state');
    verify(cookies.length===1 && cookies[0].name==='argus_session' && cookies[0].httpOnly &&
      cookies[0].sameSite==='Strict' && cookies[0].path==='/api/' && cookies[0].domain==='127.0.0.1');
    verify((await context.cookies(origin+'/auth/callback')).length===0);
    verify((await context.cookies(issuer+'/authorize')).length===0);
    await phase(page,'idle');

    stage='start synthetic sign-in';
    await button(panel,'Sign in with ChatGPT').click();
    await panel.getByText('Preparing sign-in',{exact:true}).waitFor();
    await phase(page,'starting');
    send('authorize');
    stage='observe browser authorization request';
    const open=link(panel,'Open ChatGPT');
    await open.waitFor();
    verify(await open.getAttribute('href')==='/auth/chatgpt');
    verify(await open.getAttribute('rel')==='noopener noreferrer');
    await phase(page,'authorize');

    // Direct navigation shares the owner's authenticated session and a
    // pending login. Even then, it lacks the deliberate click in Settings.
    stage='wait for explicit approval on direct handoff navigation';
    for (const fragment of ['', '#'+randomBytes(16).toString('hex')]) {
      const direct=await context.newPage();
      const bridge=await direct.goto(origin+'/auth/chatgpt'+fragment);
      headers(bridge,'no-referrer');
      verify(bridge.headers()['cache-control']==='no-store');
      const fallback=link(direct,'Continue to ChatGPT');
      await fallback.waitFor();
      verify(await fallback.getAttribute('href')==='/api/providers/chatgpt/open');
      // An unpaired, well-formed channel ID must also be stripped and wait
      // for manual approval. Never inspect the real tab's transient ID.
      verify(handoffs===0 && direct.url()===origin+'/auth/chatgpt');
      verify(await direct.evaluate(()=>!localStorage.length && !sessionStorage.length));
      await direct.close();
    }
    await page.bringToFront();
    await phase(page,'authorize');

    stage='open same-origin handoff with the browser session';
    const [popup]=await Promise.all([context.waitForEvent('page'),open.click()]);
    stage='render synthetic issuer';
    await link(popup,'Approve synthetic account').waitFor();
    stage='enforce private popup';
    verify(handoffs===1 && popup.url()===issuer+'/authorize');
    verify(await open.getAttribute('href')==='/auth/chatgpt');
    verify(await popup.evaluate(()=>window.opener===null && !document.referrer && !document.cookie));
    stage='return from separate loopback site';
    const [received]=await Promise.all([popup.waitForResponse(r=>r.url()===origin+'/auth/received'),
      link(popup,'Approve synthetic account').click()]);
    headers(received,'no-referrer');
    verify(received.headers()['cache-control']==='no-store');
    await popup.getByRole('heading',{name:'Return to Argus'}).waitFor();
    verify(popup.url()===origin+'/auth/received');
    verify(!(await popup.content()).includes('private-marker'));
    await popup.close();
    await page.bringToFront();

    stage='observe exchange in progress';
    await panel.getByText('Waiting for ChatGPT',{exact:true}).waitFor();
    await phase(page,'exchanging');
    send('confirm');
    stage='masked confirmation of dedicated test identity';
    await button(panel,'Confirm email').click();
    await phase(page,'confirm');
    const dialog=page.getByRole('dialog');
    const email=dialog.getByLabel('Account email',{exact:true});
    verify(await email.getAttribute('type')==='password' && await email.getAttribute('autocomplete')==='off');
    verify(await email.inputValue()==='' && await button(dialog,'Confirm account').isDisabled());
    await email.fill('private-marker@example.invalid');
    await button(dialog,'Confirm account').click();
    stage='observe temporary profile install';
    await panel.getByText('Saving the login',{exact:true}).waitFor();
    await phase(page,'saving');
    verify(await button(panel,'Cancel sign-in').count()===0);
    send('install');
    stage='verify saved login and local readiness';
    await panel.getByText('Login saved',{exact:true}).waitFor();
    await phase(page,'complete');
    verify(!/private-marker|argus-browser-fixture-/.test(await page.content()));

    stage='disconnect temporary provider';
    await button(panel,'Disconnect ChatGPT').click();
    await button(dialog,'Disconnect locally').click();
    await panel.getByText('No login',{exact:true}).waitFor();
    await phase(page,'idle');
    stage='end console session';
    await button(page,'Sign out').click();
    await password.waitFor();
    verify((await context.cookies()).length===0);
    verify(!unexpected && writes.join(',')==='/api/login,/api/providers/chatgpt/start,/api/providers/chatgpt/confirm,/api/providers/chatgpt/disconnect,/api/logout');
    await context.close();
    stage='verify server checks and cleanup';
    service.stdin.end('finish\n');
    verify(await bounded(exited,5000)===0);
  } catch {
    // Playwright errors can include request URLs, typed values and page text.
    // Only fixed step names may reach stdout, including on fixture failure.
    throw new Error('Offline sign-in test failed at step “'+stage+'”.');
  }
});
