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
