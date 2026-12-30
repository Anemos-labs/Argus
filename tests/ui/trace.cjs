const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture, session, navigate, heading, role, auditLayout} = require('./browser.cjs');

const base = 'a'.repeat(40);
const focus = 'src/billing/price.ts';
const middle = 'src/checkout/summary.ts';
const end = 'web/checkout/page.tsx';
const endpoint = '/api/projects/p1/map/trace';
const edge = (from, to, kind = 'imports') => ({from, to, kind});
function workspace() {
  const state = fixture();
  state.projects[0].map = {base, files:4, edges:3, paths:[focus,middle], links:[edge(focus,'lib/math.ts'),edge(middle,focus)]};
  return state;
}
function response(query, overrides = {}) {
  const {from, direction, depth, target = ''} = query;
  const paths = [from,middle,end].slice(0,depth+1);
  const links = paths.slice(1).map((p,i) => direction === 'callers' ? edge(p,paths[i]) : edge(paths[i],p));
  const nodes = paths.map((path,i) => ({path,depth:i,incoming:1,outgoing:1}));
  const reached = paths.includes(target);
  return {base,from,direction,depth,target,nodes,links,route:reached ? links.slice(0,paths.indexOf(target)) : [],
    reached,totalNodes:nodes.length,totalLinks:links.length,partial:false,truncated:false,depthLimited:false,...overrides};
}
const trace = page => page.getByRole('region', {name:'Multi-hop explorer'});
const target = page => trace(page).getByLabel('Target path (optional)');
const submit = page => role(trace(page),'Trace paths');

test('trace requests use the selected project and exact base, keeping the direct map available', async t => {
  const {page,calls} = await session(t, {state:workspace(),respond:call => ({json:response(call.data)})});
  await navigate(page,'map/p1');
  await submit(page).waitFor();
  await role(page,'Inspect ' + middle).waitFor();
  assert.deepEqual(calls,[]);
  await submit(page).click();
  await trace(page).locator('.trace-level summary').nth(1).click();
  await role(page,'Find route to ' + end).waitFor();
  assert.deepEqual(calls,[{target:endpoint,method:'POST',data:{base,from:focus,direction:'callers',depth:3}}]);
  await role(page,'Find route to ' + end).press('Enter');
  await heading(page,'Shortest route · 2 hops').waitFor();
  assert.equal(await target(page).inputValue(),end);
  assert.deepEqual(calls.at(-1).data,{base,from:focus,direction:'callers',depth:3,target:end});
  assert.deepEqual(await page.locator('.trace-route code').allTextContents(),[focus,middle,end]);
  assert.equal(await page.locator('.trace-via.up').count(),2);
  await role(page,'Inspect ' + middle).waitFor();
});

test('dependency routes retain edge direction and use an exact baseline lookup to re-center the one-hop view', async t => {
  const {page,calls} = await session(t,{state:workspace(),respond:call => {
    if (call.method === 'GET') return {json:{base,focus:end,matches:[end],total:1,incoming:[edge(middle,end)],outgoing:[]}};
    return {json:response(call.data)};
  }});
  await navigate(page,'map/p1');
  await page.getByLabel('Trace direction').selectOption('dependencies');
  await page.getByLabel('Maximum hops').selectOption('6');
  await target(page).fill(end);
  assert.equal(calls.length,0);
  await submit(page).press('Enter');
  const route = trace(page).locator('.trace-route');
  await route.waitFor();
  assert.equal(await route.locator('.trace-via.down').count(),2);
  assert.deepEqual(calls,[{target:endpoint,method:'POST',data:{base,from:focus,target:end,direction:'dependencies',depth:6}}]);
  await role(route,'Center map on ' + end).press('Enter');
  await heading(page,end).waitFor();
  assert.equal(await page.getByLabel('Find file').inputValue(),end);
  assert.equal(await target(page).inputValue(),'');
  assert.equal(await route.count(),0);
  assert.equal(await page.evaluate(() => document.activeElement.tagName),'H3');
  assert.equal(calls.length,2);
  assert.equal(calls[1].method,'GET');
  assert.equal(calls[1].target,'/api/projects/p1/map?q=' + encodeURIComponent(end));
});

test('coverage warnings distinguish samples, depth limits, isolated files and a zero-hop route', async t => {
  const {page,calls} = await session(t,{state:workspace(),respond:call => {
    if (call.data.depth === 1) return {json:response(call.data,{depthLimited:true,partial:true,truncated:true,totalNodes:171,totalLinks:180})};
    if (call.data.depth === 6) return {json:response(call.data,{nodes:[{path:focus,depth:0,incoming:0,outgoing:0}],links:[],totalNodes:1,totalLinks:0})};
    return {json:response(call.data)};
  }});
  await navigate(page,'map/p1');
  await page.getByLabel('Maximum hops').selectOption('1');
  await target(page).fill(end);
  await submit(page).click();
  await trace(page).getByText('2 of 171 files · 1 of 180 links · within 1 hop').waitFor();
  await trace(page).getByText(/incomplete coverage.*Only a sample.*beyond 1 hop/).waitFor();
  await trace(page).getByText(/No route to/).waitFor();
  assert.equal(await page.locator('.trace-route').count(),0);
  await role(page,'Extend to 2 hops').click();
  await heading(page,'Shortest route · 2 hops').waitFor();
  assert.deepEqual(calls.map(c => c.data.depth),[1,2]);
  assert.equal(calls[1].data.target,end);
  await target(page).fill(focus);
  await submit(page).click();
  await heading(page,'Shortest route · 0 hops').waitFor();
  assert.equal(await trace(page).locator('.trace-via').count(),0);
  await target(page).clear();
  await page.getByLabel('Maximum hops').selectOption('6');
  await submit(page).click();
  await trace(page).getByText(/No callers found/).waitFor();
  assert.equal(await trace(page).locator('.trace-level').count(),0);
  assert.equal(calls.length,4);
});

test('exact targets are validated locally and never interpreted as markup or stored in a URL', async t => {
  const name = 'checkout/<b data-unsafe=1>/' + 'x'.repeat(165) + '/Résumé.ts';
  const {page,calls} = await session(t,{state:workspace(),respond:call => {
    const data = response(call.data);
    const links = [edge(middle,focus),edge(name,middle)];
    data.nodes[2].path = name;
    return {json:{...data,reached:true,route:links,links}};
  }});
  await navigate(page,'map/p1');
  for (const path of ['../bad','/absolute','nested//file','x\\y','é'.repeat(161),'  ']) {
    await target(page).fill(path);
    await submit(page).click();
    await trace(page).getByRole('alert').getByText(/exact repository path/).waitFor();
    assert.equal(await target(page).getAttribute('aria-invalid'),'true');
  }
  assert.equal(calls.length,0);
  await target(page).fill(name);
  await submit(page).click();
  await heading(page,'Shortest route · 2 hops').waitFor();
  assert.equal(calls.length,1);
  assert.equal(calls[0].data.target,name);
  assert.equal(await page.locator('[data-unsafe]').count(),0);
  assert.deepEqual(await trace(page).locator('.trace-route code').allTextContents(),[focus,middle,name]);
  assert.equal(new URL(page.url()).hash,'#/map/p1');
  await trace(page).locator('.trace-level summary').nth(1).click();
  await trace(page).locator('.trace-links summary').click();
  await page.evaluate(axe.source);
  for (const width of [320,390,620,820,1030,1360]) {
    await page.setViewportSize({width,height:840});
    assert.deepEqual(await auditLayout(page),[], 'trace layout at ' + width);
    assert.deepEqual(await trace(page).evaluate(el => [el,...el.querySelectorAll('.trace-list,.trace-form,.trace-step,.trace-level')]
      .filter(item => item.scrollWidth > item.clientWidth + 1).map(item => item.className)),[]);
  }
});

test('changing the query discards an older response and retires previous result actions', async t => {
  let release;
  const waiting = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state:workspace(),respond:async call => {
    if (call.data.depth === 3) await waiting;
    return {json:response(call.data)};
  }});
  await navigate(page,'map/p1');
  const first = page.waitForResponse(r => r.url().endsWith(endpoint) && r.request().postDataJSON().depth === 3);
  await submit(page).click();
  assert.equal(await role(page,'Tracing…').isDisabled(),true);
  await target(page).fill(end);
  await page.getByLabel('Maximum hops').selectOption('2');
  await submit(page).click();
  await heading(page,'Shortest route · 2 hops').waitFor();
  const former = await role(page.locator('.trace-route'),'Center map on ' + end).elementHandle();
  release();
  await (await first).finished();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  await heading(page,'Shortest route · 2 hops').waitFor();
  await page.getByLabel('Trace direction').selectOption('dependencies');
  assert.equal(await page.locator('.trace-route').count(),0);
  await former.evaluate(element => element.click());
  assert.deepEqual(calls.map(call => call.data.depth),[3,2]);
});

test('switching projects during a pending trace on identical paths never carries results or controls across', async t => {
  const state = workspace();
  state.projects[1].map = state.projects[0].map;
  let release;
  const waiting = new Promise(resolve => {release = resolve;});
  const {page,calls} = await session(t,{state,respond:async call => {
    if (call.target === endpoint) await waiting;
    return {json:response(call.data)};
  }});
  await navigate(page,'map/p1');
  await target(page).fill(end);
  const reply = page.waitForResponse(r => r.url().endsWith(endpoint));
  await submit(page).click();
  await role(page,'Tracing…').waitFor();
  await navigate(page,'map/p2');
  assert.equal(await target(page).inputValue(),'');
  release();
  await (await reply).finished();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  assert.equal(await page.locator('.trace-output *').count(),0);
  await submit(page).click();
  await trace(page).locator('.trace-levels').waitFor();
  assert.deepEqual(calls.map(c => c.target),[endpoint,'/api/projects/p2/map/trace']);
});

test('server errors and mismatched response metadata never leave routes actionable', async t => {
  const state = workspace();
  let attempt = 0;
  const {page,calls} = await session(t,{state,respond:call => {
    const code = [400,404,409][attempt++];
    if (code) return {status:code,json:{error:'<invalid>'}};
    return {json:response(call.data,{base:'b'.repeat(40)})};
  }});
  await navigate(page,'map/p1');
  await target(page).fill(end);
  for (const message of [/Check the exact paths/,/missing from this map/,/map changed or is unavailable/]) {
    await submit(page).click();
    await trace(page).getByRole('alert').getByText(message).waitFor();
  }
  assert.equal(await submit(page).isDisabled(),true);
  assert.equal(await target(page).isDisabled(),true);
  await role(page,'Inspect ' + middle).click();
  assert.equal(await trace(page).count(),0);
  await role(page,'Refresh state').click();
  await submit(page).click();
  await trace(page).getByRole('alert').getByText(/map changed or is unavailable/).waitFor();
  assert.equal(await submit(page).isDisabled(),true);
  assert.equal(await trace(page).locator('.trace-results').count(),0);
  assert.equal(calls.length,4);
});

test('re-centering refuses the first substring match when the exact file disappeared', async t => {
  const {page,calls} = await session(t,{state:workspace(),respond:call => call.method === 'GET' ?
    {json:{base,focus:'other/' + end,matches:['other/' + end],total:1}} : {json:response(call.data)}});
  await navigate(page,'map/p1');
  await target(page).fill(end);
  await submit(page).click();
  await role(page.locator('.trace-route'),'Center map on ' + end).click();
  await page.getByText(/Refresh before searching/).waitFor();
  await heading(page,focus).waitFor();
  assert.equal(await trace(page).count(),0);
  assert.equal(await heading(page,'other/' + end).count(),0);
  assert.equal(calls.length,2);
});

test('sample, historical runs and expired sessions expose no working trace controls', async t => {
  const state = workspace();
  state.runs = [{id:'old',projectId:'p1',repo:state.projects[0].repo,status:'completed',
    createdAt:'2025-01-01T00:00:00Z',map:state.projects[0].map}];
  const {page,calls,expire} = await session(t,{state});
  await navigate(page,'map/run%3Aold');
  await heading(page,'Impact map').waitFor();
  assert.equal(await trace(page).count(),0);
  await role(page,'Explore sample data').click();
  await navigate(page,'map');
  assert.equal(await trace(page).count(),0);
  await role(page,'Exit preview').click();
  await navigate(page,'map/p1');
  await target(page).fill(end);
  expire();
  await submit(page).click();
  await page.getByLabel('Console access token').waitFor();
  assert.equal(await trace(page).count(),0);
  assert.equal(await page.locator('body').getByText(end).count(),0);
  assert.equal(calls.length,0);
});

test('filtering an 80-node neighborhood stays local and restores collapsed levels', async t => {
  const {page,calls} = await session(t,{state:workspace(),width:320,respond:call => {
    const nodes = [{path:focus,depth:0,incoming:1,outgoing:0},{path:middle,depth:1,incoming:78,outgoing:1}];
    const links = [edge(middle,focus)];
    for (let i=0; i<78; i++) {
      const path = 'services/checkout-' + i + '/handler.go';
      nodes.push({path,depth:2,incoming:0,outgoing:1});
      links.push(edge(path,middle));
    }
    return {json:response(call.data,{nodes,links,truncated:true,totalNodes:385,totalLinks:384})};
  }});
  await navigate(page,'map/p1');
  await submit(page).click();
  const filter = page.getByLabel('Filter traced files');
  await filter.fill('no-such-file');
  await trace(page).getByText('No matches in the sample.').waitFor();
  await filter.fill('CHECKOUT-75/');
  await trace(page).getByText('1 match',{exact:true}).waitFor();
  await role(page,'Find route to services/checkout-75/handler.go').waitFor();
  assert.equal(await trace(page).getByRole('button',{name:/Find route to/}).count(),1);
  await filter.clear();
  assert.deepEqual(await trace(page).locator('.trace-level').evaluateAll(items => items.map(node => node.open)),[true,false]);
  assert.equal(calls.length,1);
});

test('refresh retains a route only on the same baseline and never replays a request', async t => {
  const {page,calls,state} = await session(t,{state:workspace(),respond:call => ({json:response(call.data)})});
  await navigate(page,'map/p1');
  await target(page).fill(end);
  await submit(page).click();
  await heading(page,'Shortest route · 2 hops').waitFor();
  const original = await trace(page).elementHandle();
  await role(page,'Refresh state').click();
  await original.waitForElementState('hidden');
  await heading(page,'Shortest route · 2 hops').waitFor();
  state.projects[0].map.base = 'f'.repeat(40);
  await role(page,'Refresh state').click();
  await page.locator('.map-meta code').getByText('ffffffff').waitFor();
  assert.equal(await target(page).inputValue(),'');
  assert.equal(await page.locator('.trace-results').count(),0);
  assert.equal(calls.length,1);
});

test('a disconnected or misordered route never creates controls for response data', async t => {
  const {page,calls} = await session(t,{state:workspace(),respond:call => {
    const data = response(call.data);
    data.route.reverse();
    return {json:data};
  }});
  await navigate(page,'map/p1');
  await target(page).fill(end);
  await submit(page).click();
  await trace(page).getByText(/trace could not be loaded/).waitFor();
  assert.equal(await trace(page).locator('.trace-results').count(),0);
  assert.equal(await submit(page).isEnabled(),true);
  assert.equal(calls.length,1);
});

function scanState() {
  const state=fixture();
  state.system.repositoryScan=true;
  Object.assign(state.projects[0],{map:{base,files:11,edges:10,paths:['lib/money.ts'],links:[]},mapAt:new Date().toISOString(),policyRevision:'policy-one'});
  return state;
}
function scanData() {
  const files=[
    ['app/preview.ts',[1,8],2,0],
    ['app/view.ts',[0],2,0],
    ['lib/money.ts',[0,1,3,5,7],0,2],
    ['lib/orders.ts',[6],1,1],
    ['lib/parser.ts',[5,7,8],0,0],
    ['pages/details.ts',[8],2,0],
    ['tests/order.test.ts',[],1,0],
    ['web/checkout.ts',[],2,0],
    ['web/receipt.ts',[],3,0]
  ].map(([path,callers,dependencies,testDistance],i)=>({path,callers,dependencies,testDistance,bytes:320,
    consumers:callers.filter(j=>j!==6).length,test:i===6}));
  return {base,files,indexed:11,links:13,tests:1,skipped:0,unresolved:0,partial:false,excluded:2,
    cycles:[{members:[0,1],route:[0,1,0]}],copies:[[3,7]]};
}

const selectScan = (page,path)=>page.getByRole('checkbox',{name:'Select '+path,exact:true});
const scanPaths = page=>page.locator('.scan-rows .scan-path').allTextContents();
async function downloadJSON(page,label) {
  const event=page.waitForEvent('download');
  await role(page,label).click();
  const file=await event;
  assert.match(file.suggestedFilename(),/^argus-a{12}-(?:scan|plan)\.json$/);
  const stream=await file.createReadStream();
  const chunks=[];
  for await (const chunk of stream) chunks.push(chunk);
  return JSON.parse(Buffer.concat(chunks));
}

test('repository scan plans a change across shared callers and a loop without posting selected paths',async t=>{
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:scanData()})});
  await navigate(page,'map/p1');
  await page.getByRole('main').getByRole('link',{name:'Repository scan'}).click();
  await heading(page,'Repository scan').waitFor();
  await role(page,'All files').waitFor();
  await page.getByText('Scan a local checkout').click();
  await page.getByText('argus scan --html scan.html',{exact:true}).waitFor();
  await page.getByText('--coverage coverage.xml',{exact:true}).waitFor();
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async value=>{window.copied=value;}}}));
  await role(page,'Copy comparison').click();
  assert.equal(await page.evaluate(()=>window.copied),'argus scan --base main --html branch.html');
  await role(page,'Copy command').click();
  assert.equal(await page.evaluate(()=>window.copied),'argus scan --html scan.html');
  assert.deepEqual(calls,[{target:'/api/projects/p1/map/scan',method:'POST',data:{base,policyRevision:'policy-one'}}]);
  assert.equal(await role(page,'Change plan').isDisabled(),true);
  assert.equal((await scanPaths(page))[0],'lib/money.ts');
  assert.equal(await page.locator('.scan-rows a').first().getAttribute('href'),'https://github.com/Lyra/merchant/blob/'+base+'/lib/money.ts');
  assert.deepEqual(await downloadJSON(page,'Download JSON'),{version:1,repository:'Lyra/merchant',branch:'main',...scanData()});
  await selectScan(page,'lib/money.ts').press('Space');
  await role(page,'View plan').click();
  await page.getByText('1 test · 6 callers within 3 links').waitFor();
  const first=page.locator('.scan-affected').first();
  assert.deepEqual(await first.locator('code').allTextContents(),['tests/order.test.ts','lib/orders.ts','lib/money.ts']);
  await page.getByLabel('Search depth').selectOption('1');
  await page.getByText('0 tests · 5 callers within 1 link').waitFor();
  await page.getByLabel('Search depth').selectOption('6');
  await role(page,'All files').click();
  await page.getByRole('searchbox').fill('Orders.TS');
  assert.deepEqual(await scanPaths(page),['lib/orders.ts']);
  await selectScan(page,'lib/orders.ts').click();
  await role(page,'Change plan').click();
  const plan=await downloadJSON(page,'Download plan');
  assert.equal(plan.depth,6);
  assert.equal(plan.revision,base);
  assert.deepEqual(plan.selected,['lib/money.ts','lib/orders.ts']);
  assert.deepEqual(plan.candidateTests,[['tests/order.test.ts','lib/orders.ts']]);
  assert.equal(new Set(plan.dependentFiles.map(path=>path[0])).size,5);
  await role(page,'Remove lib/money.ts').click();
  await page.getByText('1 test · 0 callers within 6 links').waitFor();
  await role(page,'Clear').click();
  assert.equal(await role(page,'Change plan').isDisabled(),true);
  assert.equal(calls.length,1);
  assert.equal(new URL(page.url()).hash,'#/scan/p1');
});

test('repository scan filters leads and groups without turning a missing test link into a coverage claim',async t=>{
  const report={...scanData(),partial:true,unresolved:3,skipped:2};
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:report})});
  await navigate(page,'scan/p1');
  await page.getByText(/2 skipped entries, 3 unresolved imports/).waitFor();
  await role(page,'Check tests').click();
  const priority=page.getByRole('article',{name:'lib/parser.ts'});
  assert.equal(await page.locator('.scan-priority').count(),1);
  assert.deepEqual(await priority.locator('.scan-path').allTextContents(),['lib/parser.ts','pages/details.ts']);
  assert.equal(await selectScan(page,'pages/details.ts').count(),0);
  assert.match(await priority.innerText(),/Caller to check/);
  await page.getByLabel('Test list').selectOption('custom');
  await page.getByLabel('Search depth').selectOption('1');
  assert.deepEqual(await scanPaths(page),['lib/money.ts','lib/parser.ts']);
  await page.getByLabel('Minimum callers').selectOption('10');
  await page.getByText(/No files match these caller/).waitFor();
  await role(page,'Import loops').click();
  assert.deepEqual(await page.locator('.scan-route code').allTextContents(),['app/preview.ts','app/view.ts','app/preview.ts']);
  await role(page,'Identical files').click();
  assert.deepEqual(await scanPaths(page),['lib/orders.ts','web/checkout.ts']);
  await page.getByRole('searchbox').fill('web/');
  assert.deepEqual(await scanPaths(page),['web/checkout.ts']);
  await page.getByRole('searchbox').fill('missing');
  await role(page,'Reset filters').click();
  await role(page,'All files').click();
  await page.getByRole('combobox',{name:'Show',exact:true}).selectOption('tests');
  await selectScan(page,'tests/order.test.ts').click();
  await role(page,'Change plan').click();
  await page.getByText('Selected test',{exact:true}).waitFor();
  assert.equal(calls.length,1);
});

test('repository scan discards late projects, revisions and policies, and keeps selection across unrelated updates',async t=>{
  const state=scanState();
  const other=state.projects[1];
  const later='e'.repeat(40);
  Object.assign(other,{map:{...state.projects[0].map,base:later},policyRevision:'other'});
  let release;
  const delayed=new Promise(resolve=>{release=resolve;});
  const {page,calls}=await session(t,{state,respond:async call=>{
    if (call.target.includes('/p1/')) await delayed;
    const report=scanData();
    report.files[2].path=call.data.policyRevision+'.ts';
    return {json:{...report,base:call.data.base}};
  }});
  const first=page.waitForResponse(r=>r.url().endsWith('/p1/map/scan'));
  await navigate(page,'scan/p1');
  await page.getByText('Reading the saved code map…').waitFor();
  await page.getByLabel('Project',{exact:true}).selectOption('p2');
  await selectScan(page,'other.ts').click();
  release();
  await first;
  assert.equal(await selectScan(page,'policy-one.ts').count(),0);
  await role(page,'Refresh state').click();
  await role(page,'View plan').waitFor();
  assert.equal(calls.length,2);
  other.policyRevision='next';
  await role(page,'Refresh state').click();
  await selectScan(page,'next.ts').waitFor();
  assert.equal(await role(page,'Change plan').isDisabled(),true);
  other.map={...other.map,base:'4'.repeat(40)};
  await role(page,'Refresh state').click();
  await page.locator('.scan-rows a[href*="/blob/444444"]').first().waitFor();
  assert.equal(calls.length,4);
});

test('repository scan handles missing maps, stale reports, failed reads and sample mode',async t=>{
  const state=scanState();
  let attempt=0;
  const {page,calls}=await session(t,{state,respond:()=>{
    if (++attempt===1) return {status:409,json:{error:'Rebuild the map.'}};
    return {json:{...scanData(),base:attempt===2?'c'.repeat(40):base}};
  }});
  await navigate(page,'scan/p2');
  await heading(page,'Build a code map first').waitFor();
  await role(page,'Build code map').waitFor();
  assert.equal(calls.length,0);
  await navigate(page,'scan/p1');
  await page.getByText('Rebuild the map.').waitFor();
  await role(page,'Try scan again').click();
  await page.getByText(/different revision/).waitFor();
  assert.equal(await role(page,'All files').count(),0);
  await role(page,'Try scan again').click();
  await role(page,'Import loops').waitFor();
  await role(page,'Explore sample data').click();
  await navigate(page,'scan');
  await selectScan(page,'src/orders/service.go').click();
  await role(page,'View plan').click();
  assert.equal(await page.locator('.scan-rows a').count(),0);
  assert.equal(await role(page,'Download JSON').count(),0);
  assert.equal(calls.length,3);
});

test('repository scan limits large result windows, keeps long paths readable and escapes filenames',async t=>{
  const data=scanData();
  const name='src/<i data-path>who?</i>/part #1 '+ 'a'.repeat(164) +'.tsx';
  data.files[0].path=name;
  while(data.files.length<12000) {
    data.files.push({path:'lib/group'+String(data.files.length).padStart(5,'0')+'.js',bytes:300,dependencies:0,consumers:0});
  }
  data.copies=[data.files.map((_,i)=>i)];
  data.indexed=data.files.length;
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:data})});
  await navigate(page,'scan/p1');
  await page.getByText('1–12 of 12,000 files').waitFor();
  await role(page,'Next').click();
  await page.getByText('13–24 of 12,000 files').waitFor();
  await page.getByRole('searchbox').fill('11999');
  await selectScan(page,'lib/group11999.js').click();
  await role(page,'Identical files').click();
  assert.equal(await page.locator('.scan-member').count(),12);
  await role(page,'Next files').click();
  await page.locator('.scan-member input').first().press('Space');
  assert.equal(await page.locator('.scan-member input').first().isChecked(),true);
  await role(page,'Previous files').click();
  await selectScan(page,name).click();
  assert.equal(await page.locator('[data-path]').count(),0);
  assert.match(await page.locator('.scan-member a').first().getAttribute('href'),/%3Ci%20data-path%3Ewho%3F.*%231/);
  await page.evaluate(axe.source);
  for (const [view,width] of [['Identical files',320],['Import loops',675],['Change plan',1050],['All files',1360]]) {
    await role(page,view).click();
    await page.setViewportSize({width,height:820});
    assert.deepEqual(await auditLayout(page),[],view+' at '+width);
    assert.deepEqual(await page.locator('.scan-body').evaluate(el=>[el,...el.querySelectorAll('.scan-file,.scan-tools,.scan-route,.scan-selection,.scan-group')]
      .filter(n=>n.scrollWidth>n.clientWidth+1).map(n=>n.className)),[]);
  }
  await page.getByLabel('Color theme').first().selectOption('light');
  await page.evaluate(()=>{
    for (const a of document.getAnimations()) if (a instanceof CSSTransition) a.finish();
  });
  assert.deepEqual(await auditLayout(page),[]);
  assert.equal(calls.length,1);
});

function patternScan() {
  const r=scanData();
  const entry=(id,edits)=>({path:r.files[id].path,edits,test:r.files[id].test});
  const page=entry(7,6),test=entry(6,7),orders=entry(3,5);
  return {...r,patterns:{compared:18,broad:2,often:[test,page,orders],together:[
    {file:page,other:test,shared:5},{file:page,other:orders,shared:4}]}};
}

test('change history adds a file to the plan without inventing an import or counting a test twice',async t=>{
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:patternScan()})});
  await navigate(page,'scan/p1');
  await role(page,'Often edited').click();
  const frequent=page.locator('.scan-history');
  assert.equal(await frequent.count(),3);
  assert.match(await frequent.first().innerText(),/7 edits/);
  await page.getByRole('region',{name:'Scan results'}).getByText(/Compared 18 recent commits. Skipped 2/).waitFor();
  await page.getByRole('searchbox').fill('CHECKout');
  assert.equal(await frequent.count(),1);
  await selectScan(page,'web/checkout.ts').press('Space');
  await role(page,'Change plan').click();
  const hints=page.getByRole('region',{name:'Related edits'});
  await hints.waitFor();
  assert.equal(await page.locator('.scan-affected').count(),0);
  assert.match(await hints.innerText(),/Changed in 5 of 6 edits/);
  const plan=await downloadJSON(page,'Download plan');
  assert.deepEqual(plan.candidateTests,[]);
  assert.deepEqual(plan.dependentFiles,[]);
  assert.deepEqual(plan.historySuggestions,[
    {path:'tests/order.test.ts',selected:'web/checkout.ts',test:true,shared:5,edits:6},
    {path:'lib/orders.ts',selected:'web/checkout.ts',test:false,shared:4,edits:6}]);
  await page.getByLabel('Show',{exact:true}).selectOption('tests');
  assert.equal(await hints.locator('button').count(),1);
  await page.getByLabel('Show',{exact:true}).selectOption('all');
  await page.evaluate(axe.source);
  for (const width of [320,900,1360]) {
    await page.setViewportSize({width,height:800});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Add to plan lib/orders.ts').press('Enter');
  assert.ok(await role(page,'Remove lib/orders.ts').evaluate(e=>e===document.activeElement));
  await hints.waitFor({state:'hidden'});
  const updated=await downloadJSON(page,'Download plan');
  assert.equal(updated.historySuggestions,undefined);
  assert.deepEqual(updated.candidateTests,[['tests/order.test.ts','lib/orders.ts']]);
  assert.equal(calls.length,1);
});

test('change history rejects stale file metadata without losing the saved graph',async t=>{
  const report=patternScan();
  report.patterns.together[0].other={path:'unlisted.ts',edits:7};
  const {page}=await session(t,{state:scanState(),respond:()=>({json:report})});
  await navigate(page,'scan/p1');
  await role(page,'All files').waitFor();
  assert.equal(await role(page,'Often edited').count(),0);
  await selectScan(page,'web/checkout.ts').click();
  await role(page,'View plan').click();
  assert.equal(await page.getByText(/unlisted.ts/).count(),0);
  assert.equal((await downloadJSON(page,'Download plan')).historySuggestions,undefined);
});

test('repository scan explains a test link in place and keeps selection independent of inspection',async t=>{
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:scanData()})});
  await navigate(page,'scan/p1');
  const show=role(page,'Test in 2 links for lib/money.ts');
  await show.press('Enter');
  assert.equal(await show.getAttribute('aria-expanded'),'true');
  const route=page.locator('.scan-nearest:visible');
  const paths=route.locator('.scan-route code');
  assert.deepEqual(await paths.allTextContents(),['tests/order.test.ts','lib/orders.ts','lib/money.ts']);
  assert.equal(await role(page,'Change plan').isDisabled(),true);
  assert.equal(await route.getByRole('link').first().getAttribute('href'),
    'https://github.com/Lyra/merchant/blob/'+base+'/tests/order.test.ts');
  await selectScan(page,'lib/money.ts').check();
  assert.equal(await paths.count(),3);
  await show.press('Space');
  assert.equal(await show.getAttribute('aria-expanded'),'false');
  assert.equal(await paths.count(),0);
  await page.getByRole('searchbox').fill('orders.ts');
  await role(page,'Direct test for lib/orders.ts').click();
  assert.deepEqual(await paths.allTextContents(),['tests/order.test.ts','lib/orders.ts']);
  assert.equal(calls.length,1);
});

test('repository scan pages a long test path on a phone and stops at missing links',async t=>{
  const path=i=>'assets/'+(i===26?'release.test.js':'style-'+i+'-'+'long'.repeat(32)+'.css');
  const files=Array.from({length:27},(_,i)=>({path:path(i),consumers:i<25?1:0,test:i===26,
    dependencies:i?1:0,callers:i===26?[]:[i+1],testDistance:26-i,bytes:1024}));
  files.push({path:'missing.html',callers:[0],testDistance:2,consumers:1,dependencies:0});
  const report={...scanData(),files,links:27,indexed:28,excluded:0,cycles:[],copies:[]};
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:report})});
  await page.setViewportSize({width:320,height:730});
  await navigate(page,'scan/p1');
  await page.getByRole('searchbox').fill('style-0-');
  await role(page,'Test in 26 links for '+path(0)).click();
  const codes=page.locator('.scan-nearest .scan-route code');
  assert.equal(await codes.count(),12);
  assert.equal(await codes.first().textContent(),path(26));
  await role(page,'Later files').click();
  assert.equal(await codes.first().textContent(),path(15));
  await role(page,'Later files').click();
  assert.equal(await codes.last().textContent(),path(0));
  await role(page,'Earlier files').click();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.getByRole('searchbox').fill('missing.html');
  await role(page,'Test in 2 links for missing.html').click();
  await page.getByText(/missing part of the path/).waitFor();
  assert.equal(await codes.count(),0);
  assert.equal(calls.length,1);
});

function priorityScan() {
  const report=patternScan();
  for (const [id,n] of [[3,5],[6,7],[7,6]]) report.files[id].recentEdits=n;
  report.files[8].recentEdits=3;
  report.patterns.limited=true;
  report.testPriorities=[7,8,4];
  return report;
}
function localMeasurements() {
  const row=(path,hit,missed,blocks=0)=>({path,state:'measured',lines:{hit,missed},blocks:{hit:0,missed:blocks},
    regions:missed||blocks?[{start:12,end:13,hit:false}]:[]});
  return {version:1,scope:'scan',head:base,coverage:{files:[
    row('lib/money.ts',8,2,1),row('lib/orders.ts',3,1),row('web/checkout.ts',4,0),
    row('tests/order.test.ts',3,1),row('fixture/omitted.ts',0,5),
    {path:'web/receipt.ts',state:'out_of_range'}
  ]}};
}
async function chooseMeasurements(page,data) {
  const dialog=page.getByRole('dialog',{name:'Use local test results'});
  await dialog.getByLabel('Local scan JSON').setInputFiles({name:'scan.json',mimeType:'application/json',
    buffer:Buffer.from(typeof data==='string'?data:JSON.stringify(data))});
  await role(dialog,'Show results').click();
}
const priorityPaths=page=>page.locator('.scan-priority').evaluateAll(rows=>rows.map(row=>row.getAttribute('aria-label')));

test('test priorities separate frequent edits from callers and keep selected targets distinct from hints',async t=>{
  const report=priorityScan();
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:report})});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
  const checkout=page.getByRole('article',{name:'web/checkout.ts'});
  assert.match(await checkout.innerText(),/Test edited alongside this file 5 of 6 times/);
  assert.equal(await checkout.getByRole('checkbox').count(),1);
  await selectScan(page,'web/checkout.ts').press('Space');
  await role(page,'View plan').click();
  const plan=await downloadJSON(page,'Download plan');
  assert.deepEqual(plan.selected,['web/checkout.ts']);
  assert.deepEqual(plan.candidateTests,[]);
  assert.equal(plan.historySuggestions[0].path,'tests/order.test.ts');
  await role(page,'Often edited').click();
  await selectScan(page,'web/receipt.ts').waitFor();
  assert.equal(await page.locator('.scan-history').count(),4);
  await role(page,'Check tests').click();
  await page.getByLabel('Test list').selectOption('custom');
  assert.equal(await selectScan(page,'web/checkout.ts').count(),0);
  await page.getByLabel('Test list').selectOption('ranked');
  assert.equal(await selectScan(page,'web/checkout.ts').isChecked(),true);
  assert.equal(calls.length,1);
});

test('test priorities read local results for this exact scan without sending, exporting or carrying the file to a new policy',async t=>{
  const state=scanState(),report=priorityScan();
  const {page,calls}=await session(t,{state,respond:()=>({json:report}),width:320});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await chooseMeasurements(page,localMeasurements());
  await role(page,'Remove results').waitFor();
  assert.equal(await role(page,'Remove results').evaluate(e=>e===document.activeElement),true);
  assert.deepEqual(await priorityPaths(page),['lib/orders.ts','lib/money.ts','web/receipt.ts','lib/parser.ts']);
  assert.equal(await page.getByText(/fixture\/omitted/).count(),0);
  const money=page.getByRole('article',{name:'lib/money.ts'});
  assert.match(await money.innerText(),/Missed 2 lines and 1 block/);
  assert.match(await money.getByRole('link',{name:'See line 12'}).getAttribute('href'),/\/blob\/a{40}\/lib\/money.ts#L12$/);
  await role(page,'Test in 2 links for lib/money.ts').click();
  await page.getByText('Nearest test path',{exact:true}).waitFor();
  const receipt=page.getByRole('article',{name:'web/receipt.ts'});
  assert.match(await receipt.innerText(),/No matching measurement/);
  assert.doesNotMatch(await receipt.innerText(),/Missed/);
  for (const width of [320,650,1240]){
    await page.setViewportSize({width,height:820});
    assert.deepEqual(await auditLayout(page),[]);
  }
  const downloaded=await downloadJSON(page,'Download JSON');
  assert.deepEqual(downloaded.files,report.files);
  assert.equal(downloaded.coverage,undefined);
  assert.deepEqual(downloaded.testPriorities,report.testPriorities);
  assert.equal(calls.length,1);
  await role(page,'Refresh state').click();
  await role(page,'Remove results').click();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
  await role(page,'Use local test results').click();
  await chooseMeasurements(page,localMeasurements());
  await role(page,'Remove results').waitFor();
  state.projects[0].policyRevision='next';
  await role(page,'Refresh state').click();
  await selectScan(page,'app/preview.ts').waitFor();
  await role(page,'Check tests').click();
  await role(page,'Use local test results').waitFor();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
  assert.equal(calls.length,2);
});

test('test priorities reject stale or inconsistent measurements and leave the map intact',async t=>{
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:priorityScan()})});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  const report=localMeasurements();
  const row=report.coverage.files[0];
  const single=(...files)=>({...report,coverage:{files}});
  for (const [data,why] of [
    ['{file','Couldn’t read'],
    [{...report,scope:'tracked'},'Choose a JSON file'],
    [{...report,head:'b'.repeat(40)},'Different revision'],
    [single(row,row),'Unexpected measurements'],
    [single({...row,lines:{missed:-1,hit:1}}),'Unexpected measurements'],
    [single({...row,lines:{missed:500001,hit:0}}),'Unexpected measurements'],
    [single({...row,regions:[{start:0,hit:false}]}),'Unexpected measurements'],
    [single({...row,path:'fixture/omitted.ts'}),'No matching measurements']
  ]) {
    await chooseMeasurements(page,data);
    await page.getByRole('alert').filter({hasText:why}).waitFor();
  }
  await role(page,'Cancel').click();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
  assert.equal(calls.length,1);
});

test('test priorities in the sample are read only',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  await navigate(page,'scan');
  await role(page,'Check tests').click();
  assert.deepEqual(await priorityPaths(page),['src/receipts/render.go']);
  assert.equal(await role(page,'Use local test results').count(),0);
  assert.equal(calls.length,0);
});

test('test priorities discard local results if the map changes during the file read',async t=>{
  const state=scanState();
  const {page,calls}=await session(t,{state,respond:call=>({json:{...priorityScan(),base:call.data.base}})});
  await page.evaluate(()=>{
    const read=File.prototype.text;
    File.prototype.text=async function(){
      await new Promise(resolve=>{window.releaseLocalScan=resolve;});
      return read.call(this);
    };
  });
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  await chooseMeasurements(page,localMeasurements());
  await page.waitForFunction(()=>typeof window.releaseLocalScan==='function');
  state.projects[0].map.base='f'.repeat(40);
  // Simulate a background refresh while the modal owns focus.
  await page.locator('#refresh').evaluate(node=>node.click());
  await page.locator('.scan-rows a[href*="/blob/ffff"]').first().waitFor();
  await page.getByRole('dialog',{name:'Use local test results'}).waitFor({state:'hidden'});
  await page.evaluate(()=>window.releaseLocalScan());
  await role(page,'Check tests').click();
  await role(page,'Use local test results').waitFor();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
  assert.equal(calls.length,2);
});

test('recorded tests link measured sources and known test paths in both directions and keep results local',async t=>{
  const report=priorityScan();
  report.files[2].testViaEmbed=true;
  const {page,calls}=await session(t,{state:scanState(),respond:()=>({json:report}),width:320});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  const local=localMeasurements();
  local.coverage.testPaths=['tests/order.test.ts','ignored/hidden.test.ts','lib/parser.ts'];
  const sample={test:0,first:6,lines:3,blocks:0};
  local.coverage.files[0].tests=[sample,{...sample,test:1},{...sample,test:2}];
  local.coverage.files[2].tests=[{...sample,first:15}];
  await chooseMeasurements(page,local);
  const money=page.getByRole('article',{name:'lib/money.ts'});
  await money.getByText('Reached by 1 test file').press('Enter');
  await money.getByRole('link',{name:'tests/order.test.ts'}).waitFor();
  assert.match(await money.getByRole('link',{name:'First hit at line 6 in lib/money.ts'}).getAttribute('href'),/lib\/money.ts#L6$/);
  await role(money,'Go embed only for lib/money.ts').click();
  await money.getByText(/packaged file behaves at runtime/).waitFor();
  await role(page,'Recorded tests').click();
  const testFile=page.getByRole('article',{name:'tests/order.test.ts'});
  await testFile.getByText('Reached 2 files').click();
  assert.equal(await page.locator('.scan-rows article').count(),1);
  assert.equal(await page.getByText('ignored/hidden.test.ts').count(),0);
  await testFile.getByRole('link',{name:'web/checkout.ts',exact:true}).waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.getByLabel('Filter by path').fill('checkout');
  await testFile.getByText('1 matching file of 2').click();
  await testFile.getByRole('link',{name:'First hit at line 15'}).waitFor();
  assert.equal(await testFile.getByText('lib/money.ts').count(),0);
  await role(page,'All files').click();
  await page.getByLabel('Filter by path').fill('web/checkout.ts');
  await page.getByText('Reached by 1 test file').waitFor();
  await page.getByLabel('Show',{exact:true}).selectOption('source');
  await role(page,'Recorded tests').click();
  await testFile.getByText('Reached 2 files').waitFor();
  const saved=await downloadJSON(page,'Download JSON');
  assert.equal(saved.coverage,undefined);
  assert.equal(saved.testPaths,undefined);
  await role(page,'Remove results').click();
  assert.equal(await page.getByText(/Reached by/).count(),0);
  assert.equal(calls.length,1);
});

test('recorded tests reject duplicate, out-of-bounds and impossible counts',async t=>{
  const {page}=await session(t,{state:scanState(),respond:()=>({json:priorityScan()})});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  const hit={test:0,lines:1,blocks:0,first:9};
  const local=localMeasurements();
  local.coverage.testPaths=['tests/order.test.ts','unmapped.test.ts'];
  for (const tests of [[hit,hit],[{...hit,test:2}],[{...hit,first:0}],[{...hit,lines:9}],[{...hit,blocks:1}],[{...hit,lines:0}]]) {
    local.coverage.files[0].tests=tests;
    await chooseMeasurements(page,local);
    await page.getByRole('alert').filter({hasText:'Unexpected measurements'}).waitFor();
  }
  await role(page,'Cancel').click();
  assert.deepEqual(await priorityPaths(page),['web/checkout.ts','web/receipt.ts','lib/parser.ts']);
});

test('recorded tests page long lists only when expanded and keep their keyboard position',async t=>{
  const report=priorityScan(),local=localMeasurements();
  const tests=Array.from({length:10},(_,i)=>'integration/'+(i===8?'component-'.repeat(10):'')+'load-'+i+'.test.ts');
  report.files.push(...tests.map(path=>({path,callers:[],dependencies:0,test:true,consumers:0})));
  local.coverage.testPaths=tests;
  local.coverage.files[0].tests=tests.map((_,test)=>({test,lines:1,blocks:0,first:6}));
  const {page}=await session(t,{state:scanState(),respond:()=>({json:report}),width:320});
  await navigate(page,'scan/p1');
  await role(page,'Check tests').click();
  await role(page,'Use local test results').click();
  await chooseMeasurements(page,local);
  const money=page.getByRole('article',{name:'lib/money.ts'});
  const items=money.locator('.scan-hit-list .scan-pair');
  assert.equal(await items.count(),0);
  await money.getByText('Reached by 10 test files').press('Space');
  await role(money,'Next hits').waitFor();
  assert.equal(await items.count(),8);
  await role(money,'Next hits').press('Enter');
  assert.equal(await items.count(),2);
  assert.equal(await money.getByRole('link',{name:tests[8]}).evaluate(el=>el===document.activeElement),true);
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await role(money,'Previous hits').press('Enter');
  assert.equal(await money.getByRole('link',{name:tests[0]}).evaluate(el=>el===document.activeElement),true);
});
