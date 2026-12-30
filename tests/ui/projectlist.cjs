// Synthetic console snapshots only. The browser harness intercepts every
// request. Saving a mode here cannot check GitHub or schedule a review.
const assert = require('node:assert/strict');
const {suite,test} = require('node:test');
const axe = require('axe-core');
const {role,link,project,fixture,revision,session,navigate,submit,auditLayout} = require('./browser.cjs');
const {signed,manual,option,usage,commands,mapCheck,poll} = require('./support/project.cjs');

suite('Project directory and GitHub connections',{concurrency:2},()=>{
test('project directory filters instantly and restores the selected repository on return',async t=>{
  const state=fixture();
  Object.assign(state.projects[0],{branch:'Release/2027',gate:'high-strict'});
  const {page,calls}=await session(t,{state});
  await navigate(page,'projects');
  const search=page.getByRole('searchbox',{name:'Filter projects'});
  const repos=page.locator('.projects-table .row-link');
  await search.fill('  LYRA/mer  ');
  assert.deepEqual(await repos.allTextContents(),['Lyra/merchant']);
  await search.fill('2027');
  assert.deepEqual(await repos.allTextContents(),['Lyra/merchant']);
  await page.getByLabel('Project merge rule').selectOption('strict');
  await link(page,'Lyra/merchant').click();
  await page.getByRole('heading',{name:'Lyra/merchant'}).waitFor();
  await page.locator('main').getByRole('link',{name:'Projects',exact:true}).click();
  await search.waitFor();
  assert.equal(await search.inputValue(),'2027');
  assert.equal(await page.getByLabel('Project merge rule').inputValue(),'strict');
  assert.equal(await repos.evaluate(el=>document.activeElement===el),true);
  await search.fill('Atlas');
  await page.getByText('No matching projects').waitFor();
  await role(page,'Clear filters').click();
  assert.equal(await search.inputValue(),'');
  assert.equal(await search.evaluate(el=>document.activeElement===el),true);
  assert.deepEqual(await repos.allTextContents(),['Lyra/merchant','Atlas/client']);
  assert.deepEqual(calls,[]);
});

test('project directory separates blocked delivery, a daily cap, a paused project and a missing provider',async t=>{
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only',webhook:false});
  state.projects=[
    {...project('Lyra/hooks','hook'),automatic:true,gate:'all'},
    {...project('Lyra/watched','watch'),automatic:true,polling:true,gate:'all-strict',
      automaticUsage:usage({used:4,pending:0,blocked:true})},
    {...project('Lyra/disabled','paused'),enabled:false},
    {...project('Atlas/paid','paid'),models:['heimdallm/lyra/slot-1'],private:false},
    project('Atlas/manual','manual')
  ];
  const {page,calls}=await session(t,{state,width:360});
  await navigate(page,'projects');
  const filters=role(page,'Filters');
  const search=page.getByRole('searchbox',{name:'Filter projects'});
  const repos=page.locator('.projects-table .row-link');
  const status=page.getByLabel('Project status');
  const mode=page.getByLabel('Project review mode');
  assert.equal(await status.isVisible(),false);
  await filters.press('Enter');
  assert.equal(await filters.getAttribute('aria-expanded'),'true');
  await status.selectOption('attention');
  assert.deepEqual(await repos.allTextContents(),['Lyra/hooks','Atlas/paid']);
  await page.getByText('Delivery off',{exact:true}).waitFor();
  await page.getByText('Provider needed',{exact:true}).waitFor();
  await mode.selectOption('signed');
  await filters.press('Space');
  assert.equal(await status.isVisible(),false);
  await page.getByText('Needs attention (2) · Signed webhooks',{exact:true}).waitFor();
  assert.deepEqual(await repos.allTextContents(),['Lyra/hooks']);
  await role(page,'Clear filters').click();
  await search.fill('Heimdallm public');
  assert.deepEqual(await repos.allTextContents(),['Atlas/paid']);
  assert.equal(await role(page,'Review').count(),0);
  await search.fill('');
  await filters.click();
  await status.selectOption('paused');
  assert.deepEqual(await repos.allTextContents(),['Lyra/disabled']);
  assert.equal(await role(page,'Review').count(),0);
  await status.selectOption('capped');
  await mode.selectOption('polling');
  await page.getByLabel('Project merge rule').selectOption('all');
  await page.getByText('Limit reached',{exact:true}).waitFor();
  await page.getByText(/Manual reviews are outside this daily limit/).waitFor();
  await page.getByText(/Unconfirmed concerns at this level also block/).waitFor();
  assert.deepEqual(await repos.allTextContents(),['Lyra/watched']);
  await role(page,'Review').click();
  const picker=page.getByRole('dialog',{name:'Run review'});
  assert.equal(await picker.getByRole('combobox',{name:'Project'}).inputValue(),'watch');
  await role(picker,'Cancel').click();
  assert.deepEqual(calls.map(c=>[c.method,c.target]),[['GET','/api/projects/watch/pulls']]);
  assert.ok(!page.url().includes('watch'));
});

test('project directory filters stay inside the chosen organization and reset when it changes',async t=>{
  const {page,calls}=await session(t);
  await navigate(page,'projects');
  const search=page.getByRole('searchbox',{name:'Filter projects'});
  await search.fill('lyra');
  await link(page,'Lyra/merchant').click();
  await page.getByRole('heading',{name:'Lyra/merchant'}).waitFor();
  await page.goBack();
  await search.waitFor();
  assert.equal(await search.inputValue(),'lyra');
  await page.goForward();
  await page.getByRole('heading',{name:'Lyra/merchant'}).waitFor();
  await page.goBack();
  await search.waitFor();
  assert.equal(await search.inputValue(),'lyra');
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.equal(await search.inputValue(),'');
  await search.fill('lyra');
  await page.getByText('No matching projects').waitFor();
  await role(page,'Clear filters').click();
  assert.deepEqual(await page.locator('.projects-table .row-link').allTextContents(),['Atlas/client']);
  assert.deepEqual(calls,[]);
});

test('project directory distinguishes a provider change from ongoing reviews',async t=>{
  const state=fixture();
  state.system.providerSetup={managed:true,revision:'test',busy:true,phase:'busy',chatgpt:true,heimdallm:false};
  state.system.runtime='file-only';
  const {page,calls}=await session(t,{state});
  await navigate(page,'projects');
  assert.equal(await role(page,'Review').count(),0);
  await link(page,'Check progress').waitFor();
  await link(page,'Lyra/merchant').click();
  assert.equal(await role(page,'Run review').isDisabled(),true);
  await navigate(page,'projects');
  state.system.providerSetup.phase='idle';
  await poll(page);
  await role(page,'Review').first().waitFor();
  assert.equal(await role(page,'Review').count(),2);
  state.system.github=false;
  await poll(page);
  await page.getByText('GitHub unavailable',{exact:true}).first().waitFor();
  assert.equal(await role(page,'Review').count(),0);
  assert.deepEqual(calls,[]);
});

test('project directory keeps row actions visible with long branch names on laptop and mobile',async t=>{
  const state=fixture();
  Object.assign(state.projects[0],{branch:'feature/'+'a'.repeat(110),gate:'high-strict',
    repo:'Lyra/'+'shop'.repeat(22),automatic:true,allowCommands:true});
  const {page}=await session(t,{state,width:1024});
  await navigate(page,'projects');
  await page.evaluate(axe.source);
  for (const width of [1024,1366,780,375,320]) {
    await page.setViewportSize({width,height:800});
    assert.deepEqual(await auditLayout(page),[],String(width));
    assert.equal(await page.locator('.projects-table').evaluate(el=>{
      const scroller=el.parentElement;
      return scroller.scrollWidth<=scroller.clientWidth+1 && [...el.querySelectorAll('a,button')].every(control=>{
        const rect=control.getBoundingClientRect();
        return rect.left>=0 && rect.right<=innerWidth && rect.width>0;
      });
    }),true,String(width));
  }
});

test('adding a project takes the operator to its manual settings without starting reviews', async t => {
  const state = fixture();
  const added = project('Other/alpha','p3');
  const {page,calls} = await session(t,{state,respond:call=>{
    if (call.target === '/api/discover') return {json:{projects:[added]}};
    if (call.target === '/api/projects') state.projects.push(added);
  }});
  await navigate(page,'projects');
  await page.getByLabel('Organization').selectOption('Lyra');
  await role(page,'Add project').click();
  const add = page.getByRole('dialog',{name:'Add project'});
  await add.getByText(/Manual mode.*Edit settings/).waitFor();
  await add.getByLabel(/GitHub repositories/).selectOption({index:0});
  await submit(page,'Add project');
  await page.getByRole('heading',{name:'Other/alpha',exact:true}).waitFor();
  assert.equal(new URL(page.url()).hash,'#/projects/p3');
  assert.equal(await page.getByLabel('Organization').inputValue(),'Other');
  await role(page,'Edit settings').click();
  assert.equal(await option(page,manual).isChecked(),true);
  assert.equal(await commands(page).isChecked(),false);
  assert.equal(await mapCheck(page).isChecked(),false);
  assert.deepEqual(calls.map(call=>call.target),['/api/discover','/api/projects']);
});

test('registration explains private App scope and multi-organization setup before leaving Argus',async t=>{
  const state=fixture();
  state.projects=[];
  state.system.github=false;
  const {page,calls}=await session(t,{state});
  await navigate(page,'projects');
  await role(page,'Register App').click();
  const registration=page.getByRole('dialog',{name:'Register a GitHub App'});
  await registration.getByText(/Only the owning organization can install/).waitFor();
  await registration.getByText(/one App ID.*multiple organizations.*selected repositories.*Add project/).waitFor();
  await submit(page,'Close');
  await role(page,'Connect GitHub').click();
  await page.getByRole('dialog',{name:'Connect GitHub App'}).getByText(/one App ID.*multiple organizations/).waitFor();
  assert.deepEqual(calls,[]);
});

const discovery={method:'POST',target:'/api/discover',data:{}};
const installationLookup={method:'POST',target:'/api/github/install',data:{}};
const appIdentity={slug:'argus-test',owner:'Anemos-labs',ownerType:'Organization',visibility:'private'};
const organizationDialog=page=>page.getByRole('dialog',{name:'Add organization',exact:true});
const repositoryDialog=page=>page.getByRole('dialog',{name:'Add project',exact:true});

test('repository picker searches all pages and clears selection on every page or filter change',async t=>{
  const state=fixture();
  const inventory=Array.from({length:103},(_,i)=>({
    ...project('Other/shop-'+String(i+1).padStart(3,'0'),'s'+i),installation:99,private:i!==102,branch:'trunk'
  }));
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[...state.projects,...inventory]}};
    if (call.target==='/api/projects') state.projects.push(inventory[102]);
  }});
  await navigate(page,'projects');
  await page.getByLabel('Organization').selectOption('Lyra');
  await page.setViewportSize({width:320,height:700});
  await role(page,'Add project').click();
  const dialog=repositoryDialog(page), search=dialog.getByLabel('Filter repositories');
  const list=dialog.getByLabel(/GitHub repositories/), add=role(dialog,'Add project');
  await list.waitFor();
  assert.equal(await list.locator('option').count(),50);
  assert.equal(await add.isDisabled(),true);
  await dialog.getByText(/1–50 of 103/).waitFor();
  await list.selectOption({index:0});
  assert.equal(await add.isEnabled(),true);
  await role(dialog,'Next repositories').click();
  assert.equal(await add.isDisabled(),true);
  assert.equal(await list.inputValue(),'');
  await role(dialog,'Next repositories').click();
  await dialog.getByText(/101–103 of 103/).waitFor();
  assert.equal(await role(dialog,'Next repositories').isDisabled(),true);
  await role(dialog,'Previous repositories').click();
  await list.selectOption({index:1});
  await search.fill('  OTHER/shop-103 ');
  await search.press('Enter');
  assert.equal(await add.isDisabled(),true);
  assert.deepEqual(calls,[discovery]);
  assert.equal(await list.locator('option').count(),1);
  assert.match(await list.locator('option').textContent(),/Other\/shop-103.*Public/);
  await list.selectOption({index:0});
  await dialog.getByText(/trunk/).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Add project');
  assert.deepEqual(calls,[discovery,{method:'POST',target:'/api/projects',data:{installation:99,repo:'Other/shop-103'}}]);
  await page.getByRole('heading',{name:'Other/shop-103',exact:true}).waitFor();
});

test('repository picker cancels slow discovery on close and ignores the abandoned request',async t=>{
  const {page,calls}=await session(t);
  await page.evaluate(()=>{
    const native=window.fetch;
    window.fetch=(url,options)=>{
      if (url!=='/api/discover') return native(url,options);
      window.discoverySignal=options.signal;
      return new Promise((resolve,reject)=>options.signal.addEventListener('abort',()=>reject(options.signal.reason)));
    };
  });
  await navigate(page,'projects');
  await role(page,'Add project').click();
  const loading=page.getByRole('dialog',{name:'Discover projects'});
  await role(loading,'Close dialog').click();
  await page.waitForFunction(()=>window.discoverySignal?.aborted);
  assert.equal(await page.locator('dialog[open]').count(),0);
  assert.deepEqual(calls,[]);
});

test('repository picker rechecks registrations after a background update',async t=>{
  const state=fixture(), added=project('Other/new','p3');
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[added]}};
  }});
  await navigate(page,'projects');
  await role(page,'Add project').click();
  const dialog=repositoryDialog(page);
  await dialog.getByLabel(/GitHub repositories/).selectOption({index:0});
  state.projects.push(added);
  await poll(page);
  await role(dialog,'Add project').click();
  await dialog.getByRole('alert').getByText(/already added/).waitFor();
  await role(dialog,'Refresh repositories').click();
  await dialog.getByText('No new repositories',{exact:true}).waitFor();
  assert.deepEqual(calls,[discovery,discovery]);
});

test('repository picker separates missing access from existing projects and refreshes without adding',async t=>{
  const state=fixture(), extra=project('Other/first','p3');
  const inventory=[{...state.projects[1],repo:'atlas/CLIENT'},extra];
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:inventory}};
  }});
  await navigate(page,'projects');
  await page.getByLabel('Organization').selectOption('Lyra');
  await page.setViewportSize({width:320,height:700});
  await role(page,'Add project').click();
  const dialog=repositoryDialog(page), search=dialog.getByLabel('Filter repositories');
  await search.fill('Other/second');
  await dialog.getByText(/No matching repositories/).waitFor();
  await dialog.getByText(/archived or disabled/i).waitFor();
  assert.equal(await role(dialog,'Add project').isDisabled(),true);
  inventory.push(project('Other/second','p4'));
  await role(dialog,'Refresh repositories').click();
  await dialog.getByLabel(/GitHub repositories/).waitFor();
  assert.equal(await search.inputValue(),'Other/second');
  assert.equal(await role(dialog,'Add project').isDisabled(),true);
  assert.equal(await dialog.locator('option').count(),1);
  await search.fill('ATLAS/client');
  await dialog.getByText(/already added/i).waitFor();
  assert.equal(await role(dialog,'Add project').isDisabled(),true);
  await role(dialog,'Open Atlas/client').click();
  await page.getByRole('heading',{name:'Atlas/client',exact:true}).waitFor();
  assert.equal(await page.getByLabel('Organization').inputValue(),'Atlas');
  assert.deepEqual(calls,[discovery,discovery]);
});

// Inspect the destination without clicking through. The mock browser must
// never open GitHub, even when the link would normally launch a new tab.
async function checkAppLink(dialog,label,href) {
  const item=link(dialog,label);
  await item.waitFor();
  assert.equal(await item.getAttribute('href'),href);
  assert.equal(await item.getAttribute('target'),'_blank');
  const rel=(await item.getAttribute('rel')||'').split(/\s+/);
  assert.ok(rel.includes('noopener') && rel.includes('noreferrer'));
}

test('adding a second organization keeps the first project policy and requires explicit repository selection',async t=>{
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only',setupLocked:true});
  const existing={...project('Anemos-labs/merchant','p1'),automatic:true,team:12,gate:'high',policyRevision:'preserve'};
  state.projects=[structuredClone(existing)];
  const second={...project('Lyra/merchant','p2'),installation:82,repositoryId:201};
  let installed=false;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===installationLookup.target) return {json:appIdentity};
    if (call.target===discovery.target) return {json:{projects:installed?[existing,second]:[existing]}};
    if (call.target==='/api/projects') state.projects.push(second);
  }});
  await navigate(page,'projects');
  const scope=page.getByLabel('Organization',{exact:true});
  await scope.selectOption('Anemos-labs');
  await role(page.locator('main'),'Add organization').focus();
  await page.keyboard.press('Enter');
  const dialog=organizationDialog(page);
  await checkAppLink(dialog,'Install on GitHub','https://github.com/apps/argus-test/installations/new');
  await checkAppLink(dialog,'App settings','https://github.com/organizations/Anemos-labs/settings/apps/argus-test');
  const copy=await dialog.innerText();
  assert.match(copy,/Only the App owner/i);
  assert.match(copy,/Advanced[\s\S]*Make public/i);
  assert.match(copy,/anyone/i);
  assert.match(copy,/Only select repositories/i);
  assert.equal(await dialog.locator('input,textarea').count(),0);
  assert.deepEqual(calls,[installationLookup]);

  // Simulate granting the same App access in GitHub, then return to Argus.
  installed=true;
  await role(dialog,'Refresh repositories').click();
  const add=repositoryDialog(page);
  await role(add,'Add organization').waitFor();
  const list=add.getByLabel(/GitHub repositories/);
  await list.waitFor();
  const repositories=await list.locator('option').allTextContents();
  assert.equal(repositories.length,1);
  assert.match(repositories[0],/^Lyra\/merchant\b/);
  assert.deepEqual(calls,[installationLookup,discovery]);
  await list.selectOption({index:0});
  await submit(page,'Add project');
  await page.getByRole('heading',{name:second.repo,exact:true}).waitFor();
  assert.equal(new URL(page.url()).hash,'#/projects/p2');
  assert.equal(await scope.inputValue(),'Lyra');
  await role(page,'Edit settings').click();
  const policy=page.getByRole('dialog',{name:'Review settings'});
  assert.equal(await option(policy,manual).isChecked(),true);
  await submit(page,'Cancel');
  await scope.selectOption('Anemos-labs');
  await navigate(page,'projects/p1');
  await page.getByRole('heading',{name:existing.repo,exact:true}).waitFor();
  await role(page,'Edit settings').click();
  assert.equal(await option(policy,signed).isChecked(),true);
  assert.equal(await policy.getByLabel('Concurrent reviewers').inputValue(),'12');
  assert.equal(await policy.getByLabel('Concurrent reviewers').isVisible(),false);
  assert.equal(await policy.getByLabel('GitHub merge check').inputValue(),'high');
  assert.deepEqual(state.projects,[existing,second]);
  assert.deepEqual(calls,[installationLookup,discovery,
    {method:'POST',target:'/api/projects',data:{installation:82,repo:'Lyra/merchant'}}]);
});

test('Settings and empty or failed discovery offer an installation path with read-only App credentials',async t=>{
  const state=fixture();
  state.system.setupLocked=true;
  let metadata={...appIdentity,owner:'Helios',ownerType:'User',visibility:'public'};
  let unavailable=false;
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if (call.target===installationLookup.target) return {json:metadata};
    if (call.target===discovery.target) return unavailable?{status:502,json:{error:'Unavailable'}}:{json:{projects:state.projects}};
  }});
  await navigate(page,'settings');
  const app=page.getByRole('region',{name:'GitHub App',exact:true});
  assert.equal(await role(app,'Replace credentials').count(),0);
  await role(app,'Add organization').click();
  const dialog=organizationDialog(page);
  await checkAppLink(dialog,'Install on GitHub','https://github.com/apps/argus-test/installations/new');
  await checkAppLink(dialog,'App settings','https://github.com/settings/apps/argus-test');
  assert.doesNotMatch(await dialog.innerText(),/Only the App owner/i);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Cancel');

  metadata={slug:'argus-test',visibility:'unknown'};
  await navigate(page,'projects');
  await role(page,'Add project').click();
  const empty=repositoryDialog(page);
  await empty.getByText('No new repositories',{exact:true}).waitFor();
  await role(empty,'Add organization').click();
  await checkAppLink(dialog,'Install on GitHub','https://github.com/apps/argus-test/installations/new');
  assert.match(await dialog.innerText(),/visibility/i);
  assert.equal(await link(dialog,'App settings').count(),0);
  assert.equal(await page.locator('dialog[open]').count(),1);
  unavailable=true;
  await role(dialog,'Refresh repositories').click();
  const failed=page.getByRole('dialog',{name:'Discovery failed',exact:true});
  await role(failed,'Add organization').click();
  await checkAppLink(dialog,'Install on GitHub','https://github.com/apps/argus-test/installations/new');
  await submit(page,'Cancel');
  assert.deepEqual(calls,[installationLookup,discovery,installationLookup,discovery,installationLookup]);
});

test('unverified App identities expose no installation links and retry only on request',async t=>{
  const responses=[
    {status:502,json:{error:'sentinel-response https://fixture.invalid/unverified'}},
    {json:{...appIdentity,slug:'../sentinel-response'}},
    {json:{...appIdentity,slug:'https://fixture.invalid/sentinel-response'}},
    {json:{...appIdentity,owner:'org?sentinel-response'}},
    {json:{...appIdentity,ownerType:'sentinel-response'}},
    {json:{...appIdentity,visibility:'sentinel-response'}}
  ];
  let next=0;
  const {page,calls}=await session(t,{respond:call=>{
    if (call.target===installationLookup.target) return responses[next++]||{json:appIdentity};
  }});
  await navigate(page,'projects');
  const dialog=organizationDialog(page);
  for (let i=0;i<responses.length;i++) {
    const response=page.waitForResponse(r=>r.url().endsWith(installationLookup.target));
    await (i===0?role(page,'Add organization'):role(dialog,'Try again')).click();
    await (await response).finished();
    await dialog.getByRole('alert').filter({hasText:/Could not verify the connected GitHub App/}).waitFor();
    assert.doesNotMatch(await dialog.innerText(),/sentinel-response|fixture\.invalid/);
    assert.equal(await dialog.locator('a[href]').count(),0);
    assert.equal(await role(dialog,'Refresh repositories').count(),0);
    assert.deepEqual(calls,Array(i+1).fill(installationLookup));
  }
  await role(dialog,'Try again').click();
  await checkAppLink(dialog,'Install on GitHub','https://github.com/apps/argus-test/installations/new');
  assert.equal(await role(dialog,'Try again').count(),0);
  await submit(page,'Cancel');
  assert.deepEqual(calls,Array(responses.length+1).fill(installationLookup));
});

test('cancel, navigation and a changed App retire pending installation lookups',async t=>{
  let pending;
  const {page,calls,state}=await session(t,{respond:call=>call.target===installationLookup.target?pending:undefined});
  for (const leave of ['cancel','navigate','changed']) {
    await navigate(page,'projects');
    let release;
    pending=new Promise(resolve=>{release=resolve;});
    const request=page.waitForRequest(r=>r.url().endsWith(installationLookup.target));
    const response=page.waitForResponse(r=>r.url().endsWith(installationLookup.target));
    await role(page,'Add organization').click();
    await request;
    const dialog=organizationDialog(page);
    await dialog.waitFor();
    if (leave==='cancel') await submit(page,'Close dialog');
    else if (leave==='navigate') await navigate(page,'settings');
    else {
      state.system.appName='Replacement App';
      await poll(page);
    }
    if (leave!=='changed') await dialog.waitFor({state:'hidden'});
    release({json:appIdentity});
    await (await response).finished();
    await dialog.waitFor({state:'hidden'});
    await poll(page);
    assert.equal(await dialog.count(),0);
    assert.equal(await link(page,'Install on GitHub').count(),0);
  }
  assert.deepEqual(calls,Array(3).fill(installationLookup));
});

test('disconnected, offline and sample pages do not offer organization installation',async t=>{
  const state=fixture();
  state.projects=[];
  state.system.github=false;
  const {page,calls}=await session(t,{state});
  async function hidden() {
    for (const route of ['projects','settings']) {
      await navigate(page,route);
      assert.equal(await role(page,'Add organization').count(),0);
      assert.equal(await link(page,'Install on GitHub').count(),0);
    }
  }
  await hidden();
  Object.assign(state.system,{github:true,offline:true,runtime:'offline'});
  await poll(page);
  await hidden();
  Object.assign(state.system,{offline:false,runtime:'docker'});
  await poll(page);
  await role(page,'Add organization').waitFor();
  await navigate(page,'overview');
  await role(page.locator('main'),'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await hidden();
  assert.deepEqual(calls,[]);
});

const refreshTarget='/api/projects/p1/refresh';
const refreshLabel='Refresh from GitHub';
const refreshDialog=page=>page.getByRole('dialog',{name:refreshLabel,exact:true});

test('a paused project can preview a new branch and refresh without sending project settings',async t=>{
  const state=fixture();
  const savedProject=state.projects[0];
  Object.assign(savedProject,{enabled:false,policyRevision:'first',team:11,gate:'high'});
  const branch='release/next';
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...project(savedProject.repo,'p1'),branch}]}};
    if (call.target===refreshTarget) Object.assign(savedProject,{branch,policyRevision:'second'});
  }});
  await navigate(page,'projects/p1');
  assert.deepEqual(calls,[]);
  await role(page,refreshLabel).click();
  const dialog=refreshDialog(page);
  await dialog.getByText('main',{exact:true}).waitFor();
  await dialog.getByText(branch,{exact:true}).waitFor();
  await dialog.getByText(/clears the saved code map/).waitFor();
  assert.equal(await dialog.getByRole('checkbox').count(),0);
  assert.deepEqual(calls,[discovery]);
  await submit(page,'Apply changes');
  assert.deepEqual(calls,[discovery,{method:'POST',target:refreshTarget,data:{branch,private:true,policyRevision:'first'}}]);
  await page.locator('#main').getByText(branch,{exact:true}).waitFor();
  await role(page,'Edit settings').click();
  assert.equal(await page.getByLabel(/Enable project/).isChecked(),false);
  assert.equal(await page.getByLabel('GitHub merge check').inputValue(),'high');
});

test('each visibility transition requires fresh confirmation and describes the settings reset',async t=>{
  const state=fixture();
  const p=state.projects[0];
  Object.assign(state.system,{runtime:'file-only',githubReports:true});
  Object.assign(p,{policyRevision:'first',automatic:true,allowCommands:true,mapRefresh:true,githubReports:true});
  const {page,calls}=await session(t,{state,width:320,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...p,private:!p.private}]}};
    if (call.target===refreshTarget) Object.assign(p,{private:call.data.private,policyRevision:'second',
      automatic:false,allowCommands:false,mapRefresh:false,githubReports:false});
  }});
  await navigate(page,'projects/p1');
  await page.evaluate(axe.source);
  const dialog=refreshDialog(page);
  const apply=role(dialog,'Apply changes');
  const confirm=dialog.getByRole('checkbox',{name:/confirm the visibility change from Private to Public/});
  await role(page,refreshLabel).click();
  await dialog.getByText(/GitHub reports for PRs that need approval.*Automatic reviews.*signed review commands.*daily map checks/).waitFor();
  assert.equal(await apply.isDisabled(),true);
  await confirm.check();
  assert.equal(await apply.isEnabled(),true);
  assert.deepEqual(await auditLayout(page),[]);
  await submit(page,'Cancel');
  assert.deepEqual(calls,[discovery]);
  await role(page,refreshLabel).click();
  assert.equal(await confirm.isChecked(),false);
  assert.equal(await apply.isDisabled(),true);
  await confirm.check();
  await submit(page,'Apply changes');
  assert.deepEqual(calls,[discovery,discovery,{method:'POST',target:refreshTarget,
    data:{branch:'main',private:false,policyRevision:'first'}}]);
  await page.getByText('Local findings',{exact:true}).waitFor();
  await role(page,refreshLabel).click();
  await dialog.getByRole('checkbox',{name:/confirm the visibility change from Public to Private/}).waitFor();
  assert.equal(await apply.isDisabled(),true);
  await submit(page,'Cancel');
  assert.equal(calls.filter(call=>call.target===refreshTarget).length,1);
});

test('missing installation, replaced identity, unavailable inventory and unchanged metadata never submit an update',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  let response;
  const {page,calls}=await session(t,{state,respond:call=>call.target===discovery.target ? response : undefined});
  await navigate(page,'projects/p1');
  const dialog=refreshDialog(page);
  for (const projects of [[],[{...p,installation:43}],[{...p,repositoryId:999}],[{...p,repo:'Other/renamed'}],
    [{...p,private:undefined}],[p,p]]) {
    response={json:{projects}};
    await role(page,refreshLabel).click();
    await dialog.getByRole('alert').filter({hasText:/saved installation.*Check GitHub App access/}).waitFor();
    assert.equal(await role(dialog,'Apply changes').count(),0);
    assert.doesNotMatch(await dialog.innerText(),/Other\/renamed/);
    await submit(page,'Close');
  }
  response={status:502,json:{error:'unavailable'}};
  await role(page,refreshLabel).click();
  await dialog.getByRole('alert').filter({hasText:/Could not read the GitHub App installations/}).waitFor();
  await submit(page,'Close');
  response={json:{projects:[p]}};
  await role(page,refreshLabel).click();
  await dialog.getByText(/No changes needed/).waitFor();
  assert.equal(await role(dialog,'Apply changes').count(),0);
  assert.deepEqual(calls,Array(8).fill(discovery));
});

test('a repository or settings change after preview retires the metadata update',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  let response;
  const {page,calls}=await session(t,{state,respond:call=>{
    if (call.target===discovery.target) return {json:{projects:[{...p,branch:'next'}]}};
    if (call.target===refreshTarget) return response;
  }});
  await navigate(page,'projects/p1');
  const dialog=refreshDialog(page);
  for (const [status,message] of [[409,/settings changed/],[403,/saved installation/]]) {
    response={status,json:{error:'unavailable'}};
    await role(page,refreshLabel).click();
    await role(dialog,'Apply changes').click();
    await dialog.getByRole('alert').filter({hasText:message}).waitFor();
    assert.equal(await role(dialog,'Apply changes').count(),0);
    await submit(page,'Close');
  }
  await role(page,refreshLabel).click();
  await role(dialog,'Apply changes').waitFor();
  state.system.github=false;
  await poll(page);
  await role(dialog,'Apply changes').click();
  await dialog.getByRole('alert').filter({hasText:/settings changed/}).waitFor();
  await submit(page,'Close');
  await role(page,refreshLabel).waitFor({state:'hidden'});
  assert.deepEqual(calls.map(call=>call.target),[discovery.target,refreshTarget,discovery.target,refreshTarget,discovery.target]);
});

test('metadata refresh waits for project jobs and ignores discovery completed after Cancel',async t=>{
  const state=fixture();
  const p=state.projects[0];
  p.policyRevision='first';
  state.runs=[{id:'queued-map',projectId:p.id,repo:p.repo,number:0,status:'queued',
    createdAt:new Date().toISOString(),depth:'index',team:0,findings:[]}];
  let finish;
  const inventory=new Promise(resolve=>{finish=resolve;});
  const {page,calls}=await session(t,{state,respond:call=>call.target===discovery.target ? inventory : undefined});
  await navigate(page,'projects/p1');
  assert.equal(await role(page,refreshLabel).isDisabled(),true);
  assert.deepEqual(calls,[]);
  state.runs=[];
  await poll(page);
  const response=page.waitForResponse(res=>res.url().endsWith(discovery.target));
  await role(page,refreshLabel).click();
  await refreshDialog(page).getByRole('status').filter({hasText:/Checking GitHub App access/}).waitFor();
  await submit(page,'Cancel');
  finish({json:{projects:[{...p,private:false}]}});
  await (await response).finished();
  await poll(page);
  assert.equal(await refreshDialog(page).count(),0);
  assert.deepEqual(calls,[discovery]);
});
});
