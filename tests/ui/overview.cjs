// No live calls. The dashboard is derived from the authenticated snapshot.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const axe = require('axe-core');
const {fixture,project,session,role,link,heading,navigate,submit,auditLayout} = require('./browser.cjs');

const delivery = page => page.getByRole('region',{name:'Automatic reviews'});
async function refresh(page) {
  const sync=page.waitForResponse(r=>r.url().endsWith('/api/state'));
  await role(page,'Refresh state').click();
  await (await sync).finished();
  await page.waitForFunction(()=>!document.querySelector('#refresh')?.hasAttribute('aria-busy'));
}

test('fresh setup keeps account actions accessible without starting work',async t=>{
  const state=fixture();
  Object.assign(state.system,{github:false,webhook:false,runtime:'file-only',engine:false,
    providerSetup:{managed:true,busy:false,revision:'fixture',phase:'idle',chatgpt:false,heimdallm:false}});
  state.projects=[];
  const {page,calls}=await session(t,{state});
  await heading(page,'Set up Argus').waitFor();
  const setup=page.getByRole('region',{name:'Set up reviews'});
  assert.equal(await setup.getByRole('progressbar').getAttribute('value'),'0');
  assert.equal(await setup.getByRole('progressbar').getAttribute('max'),'3');
  assert.equal(await setup.getByRole('listitem').count(),3);
  assert.equal(await role(setup,'Connect GitHub').isVisible(),true);
  assert.equal(await role(setup,'Register App').isVisible(),true);
  assert.equal(await link(setup,'Connect provider').getAttribute('href'),'#/settings/providers');
  assert.equal(await role(setup,'Add project').count(),0);
  await page.evaluate(axe.source);
  for (const width of [320,420,768,1001,1360]) {
    await page.setViewportSize({width,height:760});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await link(setup,'Connect provider').click();
  await page.waitForFunction(()=>document.activeElement?.id==='providers');
  await role(page,'Sign in with ChatGPT').waitFor();
  await role(page,'Add API key').waitFor();
  state.system.github=state.system.engine=true;
  state.system.providerSetup.chatgpt=true;
  await role(page,'Refresh state').click();
  await role(page,'Replace login').waitFor();
  await navigate(page,'overview');
  assert.equal(await setup.getByRole('progressbar').getAttribute('value'),'2');
  assert.equal(await role(setup,'Add project').isEnabled(),true);
  assert.deepEqual(calls,[]);
});

test('an unfinished login remains reachable when the other provider is configured',async t=>{
  const state=fixture();
  Object.assign(state.system,{engine:false,heimdallm:true,runtime:'file-only',
    providerSetup:{managed:true,chatgpt:false,heimdallm:true,revision:'active',busy:true,
      phase:'authorize',flowId:'synthetic-flow',expiresAt:new Date(Date.now()+60000).toISOString()}});
  state.projects=[];
  const {page,calls}=await session(t,{state});
  await link(page,'Continue sign-in').click();
  await page.waitForFunction(()=>document.activeElement?.id==='providers');
  await role(page,'Cancel sign-in').waitFor();
  assert.deepEqual(calls,[]);
});

test('discovery keeps a new project manual until the operator chooses and saves outbound checks',async t=>{
  const state=fixture();
  const [selected,other]=state.projects;
  state.projects=[];
  Object.assign(state.system,{runtime:'file-only',webhook:false});
  const {page,calls}=await session(t,{state,respond:call=>{
    if(call.target==='/api/discover') return {json:{projects:[other,selected]}};
    if(call.target==='/api/projects' && call.data.repo===selected.repo) {
      state.projects.push(selected);
      return {json:{ok:true}};
    }
    if(call.target==='/api/projects/p1/settings') {
      Object.assign(selected,call.data,{watchStatus:{reason:'',baseline:false,seen:0,limit:1024,failures:0}});
      return {json:{ok:true}};
    }
    return {status:404,json:{error:'Unexpected request'}};
  }});
  const dialog=page.getByRole('dialog');
  await role(page,'Add project').click();
  await dialog.getByLabel('Filter repositories').fill(selected.repo);
  await dialog.getByLabel(/GitHub repositories/).selectOption({index:0});
  await submit(page,'Add project');
  await heading(page,selected.repo).waitFor();
  await link(page,'Overview').click();
  await heading(page,'Review overview').waitFor();
  await delivery(page).getByText('Manual',{exact:true}).waitFor();
  assert.equal(await page.getByRole('progressbar').count(),0);
  assert.equal(await link(page,'Configure reviews').getAttribute('href'),'#/projects/p1');
  await page.setViewportSize({width:375,height:812});
  assert.ok(await link(page,'Configure reviews').evaluate(el=>el.getBoundingClientRect().bottom<=innerHeight),
    'setup must remain reachable before the empty activity chart on a phone');
  await link(page,'Configure reviews').click();
  await heading(page,selected.repo).waitFor();
  await role(page,'Edit settings').click();
  assert.equal(await dialog.getByRole('radio',{name:'Manual',exact:true}).isChecked(),true);
  await dialog.getByRole('radio',{name:'Check GitHub automatically'}).check();
  assert.deepEqual(calls.map(c=>c.target),['/api/discover','/api/projects']);
  await submit(page,'Save settings');
  assert.equal(calls[2].target,'/api/projects/p1/settings');
  assert.equal(selected.automatic,true);
  assert.equal(selected.polling,true);
  await link(page,'Argus home').click();
  await delivery(page).getByText('Baseline pending').waitFor();
  assert.equal(await link(page,'Configure reviews').count(),0);
  selected.watchStatus={...selected.watchStatus,reason:'baseline',baseline:true,lastSuccess:new Date().toISOString()};
  await refresh(page);
  await delivery(page).getByText('Watching').waitFor();
  assert.equal(calls.length,3);
});

test('dashboard shows rollout status per organization and treats unreported usage as unknown',async t=>{
  const state=fixture();
  Object.assign(state.system,{runtime:'file-only'});
  const recent=new Date().toISOString();
  const [one,two]=state.projects;
  Object.assign(one,{automatic:true,polling:true,watchStatus:{reason:'current',lastSuccess:recent}});
  Object.assign(two,{automatic:true,polling:true,watchStatus:{reason:'incomplete',lastSuccess:recent}});
  state.runs=[one,two].map((p,i)=>({repo:p.repo,projectId:p.id,id:'r'+i,number:i+20,createdAt:recent,status:'completed',
    startedAt:new Date(Date.now()-2000).toISOString(),finishedAt:recent,findings:[],depth:'standard',
    ...(i===0?{inputTokens:980,outputTokens:20,models:['heimdallm/synthetic/a'],costUsd:0.24}:{})}));
  const {page,calls}=await session(t,{state});
  const section=page.getByRole('region',{name:'Automatic reviews'});
  const metrics=page.getByRole('region',{name:'Review metrics'});
  await section.getByText('Watching').waitFor();
  await section.getByText('Check failed').waitFor();
  await metrics.getByText('$0.24 from 1 paid run').waitFor();
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.equal(await section.getByText('Watching').count(),0);
  await metrics.getByText('No usage reported').waitFor();
  assert.doesNotMatch(await section.innerText(),/merchant/);
  await page.getByLabel('Organization').selectOption('Lyra');
  assert.match(await section.innerText(),/merchant/);
  await section.getByRole('link').filter({hasText:one.repo}).click();
  await heading(page,one.repo).waitFor();
  assert.deepEqual(calls,[]);
});

test('successful polling with more revisions is separate from cap, reservation and delivery failures',async t=>{
  const state=fixture();
  state.system.runtime='file-only';
  const watchStatus={reason:'limited',baseline:true,lastSuccess:new Date().toISOString()};
  const cap={used:4,pending:0,limit:4,blocked:true,resetAt:'2030-05-04T00:00:00Z'};
  const polling={automatic:true,polling:true,watchStatus};
  state.projects=[
    {...project('Lyra/worker','worker'),...polling},
    {...project('Lyra/'+ 't'.repeat(100),'signed'),automatic:true,automaticUsage:cap},
    {...project('Lyra/commands','commands'),allowCommands:true,automaticUsage:{...cap,used:2,pending:2}},
    {...project('Lyra/reserved','reserved'),...polling,automaticUsage:{...cap,used:1}},
    {...project('Lyra/manual','manual'),automaticUsage:cap},
    {...project('Lyra/history','history'),...polling,watchStatus:{...watchStatus,reason:'capacity'}}
  ];
  const {page,calls}=await session(t,{state});
  const section=delivery(page);
  const row=id=>section.locator('a[href="#/projects/'+id+'"]');
  await row('worker').getByText('More pending').waitFor();
  await row('history').getByText('History full').waitFor();
  await row('signed').getByText('Limit reached').waitFor();
  await row('commands').getByText('Fully reserved').waitFor();
  assert.match(await row('commands').innerText(),/2 used.*2 pending.*4.*2030-05-04.*00:00 UTC/);
  await row('reserved').getByText('Starts blocked').waitFor();
  assert.equal(await row('manual').count(),0);
  assert.equal(await section.getByText(/needs attention/).textContent(),'1 needs attention');
  assert.equal(await section.getByText(/capped/).textContent(),'3 capped');
  await page.evaluate(axe.source);
  for(const width of [320,560,780,1060,1360]) {
    await page.setViewportSize({width,height:800});
    assert.deepEqual(await auditLayout(page),[]);
    assert.ok(await row('signed').evaluate(el=>el.scrollWidth<=el.clientWidth+1));
  }
  state.projects=state.projects.slice(0,5);
  state.projects[1].automaticUsage={...cap,used:0,blocked:false};
  state.projects[2].automaticUsage={...cap,resetAt:'invalid'};
  state.projects[3].watchStatus={...watchStatus,reason:'current',lastSuccess:new Date(Date.now()-60*60000).toISOString()};
  delete state.projects[3].automaticUsage;
  await refresh(page);
  await row('manual').getByText('Manual',{exact:true}).waitFor();
  await row('commands').getByText('Commands only').waitFor();
  await row('reserved').getByText('Check overdue').waitFor();
  assert.doesNotMatch(await section.innerText(),/Daily cap|UTC|capped|invalid/);
  assert.deepEqual(calls,[]);
});

test('overview links preserve calendar window, organization and relevant outcomes and can be cleared',async t=>{
  const state=fixture();
  const run=(id,age,overrides={},p=state.projects[0])=>{
    const then=new Date();
    then.setDate(then.getDate()-age);
    then.setHours(0,0,0,0);
    const createdAt=then.toISOString();
    return {id,repo:p.repo,projectId:p.id,number:100+age,status:'completed',depth:'standard',
      createdAt,startedAt:createdAt,finishedAt:new Date(then.getTime()+3000).toISOString(),...overrides};
  };
  state.runs=[
    run('today',0,{inputTokens:250,outputTokens:15}),
    run('lower',6,{findings:[{title:'Check',severity:'low'}]}),
    run('old',7,{findings:[{title:'Old',severity:'critical'}]}),
    run('new-map',1,{number:0}),
    run('pending-map',20,{number:0,status:'queued',startedAt:null,finishedAt:null}),
    run('running',1,{status:'running',finishedAt:null}),
    run('cost',2,{models:['heimdallm/example/demo'],costUsd:0.12,status:'partial'}),
    run('another',3,{findings:[{title:'Unrelated',severity:'high'}]},state.projects[1])
  ];
  const {page,calls}=await session(t,{state});
  await page.getByLabel('Organization').selectOption('Lyra');
  await page.getByLabel('Date range').selectOption('7');
  const metrics=page.getByRole('region',{name:'Review metrics'});
  const reports=()=>page.locator('main tbody a.row-link').evaluateAll(links=>links.map(a=>a.hash.split('/').at(-1)).sort());
  for (const [title,expected] of [
    ['PR reviews',['cost','lower','running','today']],
    ['Median time',['lower','today']],
    ['Tokens',['cost','today']],
    ['Live jobs',['pending-map','running']],
    ['Findings',['lower']]
  ]) {
    await metrics.getByRole('link').filter({hasText:title}).click();
    await heading(page,'Reviews').waitFor();
    const live=title==='Live jobs';
    assert.equal(await page.getByLabel('Date range').inputValue(),live?'':'7');
    assert.equal(await page.getByLabel('Run type').inputValue(),live?'':'review');
    assert.deepEqual(await reports(),expected);
    if(title!=='Findings') {
      await page.goBack();
      await heading(page,'Review overview').waitFor();
      assert.equal(await page.getByLabel('Date range').inputValue(),'7');
      assert.equal(await page.getByLabel('Organization').inputValue(),'Lyra');
    }
  }
  assert.equal(await page.getByLabel('Outcome').inputValue(),'findings');
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.deepEqual(await reports(),['another']);
  await page.getByLabel('Organization').selectOption('');
  await page.getByLabel('Status').selectOption('completed');
  await page.getByLabel('Search runs').fill('private-search');
  await page.getByLabel('Date range').selectOption('14');
  assert.doesNotMatch(page.url(),/private-search|Lyra|Atlas/);
  await page.reload();
  await heading(page,'Reviews').waitFor();
  assert.equal(await page.getByLabel('Search runs').inputValue(),'');
  assert.equal(await page.getByLabel('Status').inputValue(),'completed');
  assert.equal(await page.getByLabel('Outcome').inputValue(),'findings');
  assert.equal(await page.getByLabel('Date range').inputValue(),'14');
  assert.deepEqual(await reports(),['another','lower','old']);
  await page.evaluate(axe.source);
  for(const width of [320,560,780,1060,1360]) {
    await page.setViewportSize({width,height:800});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Clear filters').click();
  assert.equal(new URL(page.url()).hash,'#/reviews');
  assert.equal((await reports()).length,state.runs.length);
  assert.equal(await role(page,'Clear filters').isVisible(),false);
  await page.goto(new URL('#/reviews?days=700&status=unknown&type=any&focus=unrecognized',page.url()).href);
  await page.reload();
  await heading(page,'Reviews').waitFor();
  assert.equal((await reports()).length,state.runs.length);
  assert.equal(await role(page,'Clear filters').isVisible(),false);
  assert.deepEqual(calls,[]);
});

test('an unchanged server snapshot still ages a check and advances the local review window',async t=>{
  const state=fixture();
  const now=new Date(2030,3,10,23,40);
  const oldest=new Date(2030,3,4,12).toISOString();
  state.system.runtime='file-only';
  const p=state.projects[0];
  Object.assign(p,{automatic:true,polling:true,watchStatus:{reason:'current',baseline:true,lastSuccess:now.toISOString()}});
  state.runs=[{id:'edge',projectId:p.id,repo:p.repo,number:42,status:'completed',createdAt:oldest}];
  // WebKit's interception API cannot fulfill a 304. A 200 with the same
  // ETag exercises the equivalent unchanged-state branch without replacing fetch.
  const webkit=process.env.ARGUS_UI_BROWSER==='webkit';
  const tag='"same-snapshot"';
  const {page,calls}=await session(t,{state,respondState:headers=>!webkit && headers['if-none-match']===tag ?
    {status:304,headers:{etag:tag}} : {json:state,headers:{etag:tag}}});
  await page.clock.setFixedTime(now);
  await page.getByLabel('Date range').selectOption('7');
  await delivery(page).getByText('Watching').waitFor();
  const poll=async time=>{
    await page.clock.setFixedTime(time);
    const request=page.waitForResponse(r=>r.url().endsWith('/api/state'));
    await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
    const response=await request;
    assert.equal(response.request().headers()['if-none-match'],tag);
    assert.equal(response.status(),webkit?200:304);
  };
  await heading(page,'Review overview').click();
  await poll(new Date(2030,3,10,23,56));
  await delivery(page).getByText('Check overdue').waitFor();
  await page.getByRole('region',{name:'Review metrics'}).getByRole('link').filter({hasText:'PR reviews'}).click();
  await link(page,'Lyra/merchant #42').waitFor();
  await poll(new Date(2030,3,11,0,1));
  await heading(page,'No matching runs').waitFor();
  await role(page,'Clear filters').click();
  await link(page,'Lyra/merchant #42').waitFor();
  assert.deepEqual(calls,[]);
});

test('activity bars align at every range and width, including dates without labels',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  await page.locator('.banner.sample').waitFor();
  await page.evaluate(axe.source);
  for(const [width,range] of [[1300,7],[1001,14],[770,30],[390,14],[320,30]]) {
    await page.setViewportSize({width,height:730});
    await page.getByLabel('Date range').selectOption(String(range));
    await page.evaluate(()=>document.fonts.ready);
    const points=await page.locator('.bar svg').evaluateAll(items=>items.map(item=>item.getBoundingClientRect().bottom));
    assert.equal(points.length,range);
    const baseline=await page.locator('.grid-lines>div').last().evaluate(n=>n.getBoundingClientRect().top);
    assert.ok(points.every(point=>Math.abs(point-baseline)<=1),'chart must use a shared zero line');
    assert.deepEqual(await auditLayout(page),[]);
  }
  await role(page,'Open navigation').click();
  await page.getByRole('dialog').getByLabel('Organization').selectOption('Atlas-Studio');
  await page.getByRole('dialog').waitFor({state:'hidden'});
  assert.doesNotMatch(await page.locator('#main').innerText(),/Lyra-Works/);
  assert.deepEqual(calls,[]);
});

test('latest interruption leads to the exact run and keeps provider output separate from input',async t=>{
  const state=fixture();
  const p=state.projects[0];
  const now=new Date().toISOString();
  const episode={repo:p.repo,projectId:p.id,id:'attempt/3',number:37,status:'failed',depth:'standard',
    createdAt:now,finishedAt:now,message:'private-placeholder',inputTokens:238100,outputTokens:42500,
    coverage:{paths:928,verified:0},teams:[{requested:48,responded:31,usable:27},{requested:16,responded:11,usable:5}]};
  state.runs=[episode];
  const {page,calls}=await session(t,{state});
  const lead=page.getByRole('region',{name:'Latest PR review'});
  const metrics=page.getByRole('region',{name:'Review metrics'});
  await lead.getByText('0 of 928').waitFor();
  await lead.getByText('42 of 64').waitFor();
  await lead.getByText('32',{exact:true}).waitFor();
  assert.equal(await link(lead,'Inspect failure').getAttribute('href'),'#/reviews/attempt%2F3');
  assert.doesNotMatch(await lead.innerText(),/private-placeholder/);
  assert.equal(await lead.getByRole('link').count(),1);
  assert.equal(await metrics.getByTitle('238,100 input tokens').isVisible(),true);
  assert.equal(await metrics.getByTitle('42,500 output tokens').isVisible(),true);
  await metrics.getByText('No completed reviews').waitFor();
  await page.evaluate(axe.source);
  for (const width of [320,780,1360]) {
    await page.setViewportSize({width,height:780});
    assert.deepEqual(await auditLayout(page),[]);
  }
  await page.getByLabel('Organization').selectOption('Atlas');
  assert.equal(await lead.count(),0);
  await page.getByLabel('Organization').selectOption('Lyra');
  await lead.waitFor();
  state.runs.push({...episode,id:'attempt/4',createdAt:new Date(Date.now()+1000).toISOString(),status:'completed'});
  await refresh(page);
  assert.equal(await lead.count(),0);
  assert.deepEqual(calls,[]);
});

test('recent runs show one current review per PR and maps while metrics cover all history',async t=>{
  const state=fixture(), [p]=state.projects;
  state.system.pullStatus=true;
  const run=(id,number,mins,pullState,status='completed')=>{
    const createdAt=new Date(Date.now()-mins*60000).toISOString();
    return {id,number,projectId:p.id,repo:p.repo,createdAt,finishedAt:createdAt,status,pullState,depth:'standard',findings:[]};
  };
  state.runs=[
    run('old',32,7,'open'),run('closed',33,2,'closed','failed'),run('current',32,6,'open'),
    run('merged',31,1,'merged','failed'),run('outdated',34,3,'outdated','failed'),run('map',0,5),
    run('unknown',35,4,'unknown','partial')
  ];
  const {page,calls}=await session(t,{state,width:320});
  const rows=page.locator('main .runs-table tbody');
  const ids=()=>rows.locator('a.row-link').evaluateAll(links=>links.map(a=>a.hash.split('/').at(-1)));
  assert.deepEqual(await ids(),['unknown','map','current']);
  await rows.getByText('PR status unknown').waitFor();
  const lead=page.getByRole('region',{name:'Latest PR review'});
  await lead.getByText('PR status unknown').waitFor();
  assert.equal(await link(lead,'Inspect coverage').getAttribute('href'),'#/reviews/unknown');
  assert.equal(await link(page,'View all history').getAttribute('href'),'#/reviews?scope=all');
  const metrics=page.getByRole('region',{name:'Review metrics'});
  const total=metrics.getByRole('link').filter({hasText:'PR reviews'});
  assert.equal(await total.locator('strong').textContent(),'6');
  assert.equal(new URLSearchParams((await total.getAttribute('href')).split('?')[1]).get('scope'),'all');
  state.runs=state.runs.filter(r=>['merged','outdated','closed'].includes(r.pullState));
  await refresh(page);
  assert.equal(await lead.count(),0);
  await page.getByText('No current PR reviews or code maps to show.').waitFor();
  assert.equal(await total.locator('strong').textContent(),'3');
  assert.deepEqual(await ids(),[]);
  state.system.pullStatus=false;
  await refresh(page);
  assert.deepEqual(await ids(),['merged','closed','outdated']);
  assert.equal(await link(lead,'Inspect failure').getAttribute('href'),'#/reviews/merged');
  assert.deepEqual(calls,[]);
});

test('finished passes with coverage gaps contribute to duration and keep a partial label',async t=>{
  const state=fixture();
  const now=Date.now(), startedAt=new Date(now-34000).toISOString();
  state.system.pullStatus=true;
  state.runs=[{createdAt:startedAt,startedAt,finishedAt:new Date(now).toISOString(),repo:state.projects[0].repo,
    number:5,id:'partial',projectId:'p1',depth:'deep',status:'partial',pullState:'merged',
    coverage:{paths:37,verified:35,completed:6,planned:6,parallel:true}}];
  const {page}=await session(t,{state});
  const metrics=page.getByRole('region',{name:'Review metrics'});
  await metrics.getByText('1 finished · 1 partial').waitFor();
  const median=metrics.getByRole('link').filter({hasText:'Median time'});
  assert.match(await median.innerText(),/34s/);
  await median.click();
  await page.locator('main tbody a.row-link').waitFor();
  assert.equal(await page.getByLabel('Status',{exact:true}).inputValue(),'finished');
  await page.locator('main tbody').getByText('Partial coverage').waitFor();
});

test('the first review explains its effects and a paused project explains why it cannot start',async t=>{
  const state=fixture();
  state.projects=[state.projects[0]];
  const {page,calls}=await session(t,{state,width:375});
  await heading(page,'Review a pull request').waitFor();
  await page.getByText(/can post comments on GitHub/).waitFor();
  assert.equal(await page.getByRole('region',{name:'Review metrics'}).count(),0);
  assert.ok(await role(page,'Run review').isEnabled());
  state.projects[0].enabled=false;
  await role(page,'Refresh state').click();
  await page.getByText(/All projects are paused/).waitFor();
  assert.ok(await role(page,'Run review').isDisabled());
  assert.equal(await page.locator('.disabled-control').getAttribute('title'),'Enable a project in Projects first.');
  assert.deepEqual(calls,[]);
});

test('a paused project with a missing provider shows both blockers while maps need no provider',async t=>{
  const state=fixture();
  state.projects=[state.projects[0]];
  state.projects[0].enabled=false;
  state.system.engine=false;
  const {page,calls}=await session(t,{state});
  await page.getByText(/All projects are paused/).waitFor();
  await page.locator('main .note').getByText(/Astra is unavailable/).waitFor();
  const hint=async()=>page.locator('.disabled-control').filter({has:role(page,'Run review')}).getAttribute('title');
  assert.match(await hint(),/Enable a project.*provider is unavailable/);
  await navigate(page,'projects/p1');
  assert.match(await hint(),/Enable this project.*provider is unavailable/);
  await navigate(page,'map/p1');
  assert.match(await page.locator('.disabled-control').filter({has:role(page,'Build code map')}).getAttribute('title'),/^Enable this project in its review settings first\.$/);
  state.projects[0].enabled=true;
  await refresh(page);
  assert.ok(await role(page,'Build code map').isEnabled());
  assert.deepEqual(calls,[]);
});

test('the sample queue has distinct commits and a report to try the filters without writes',async t=>{
  const {page,calls}=await session(t);
  await role(page,'Explore sample data').click();
  const list=page.getByRole('list',{name:'Matching PR reports'});
  await list.getByRole('link').first().waitFor();
  const commits=await list.locator('code').allTextContents();
  assert.ok(commits.length>1);
  assert.equal(new Set(commits).size,commits.length);
  await list.getByRole('link').first().click();
  await page.getByLabel('Finding severity').selectOption('medium');
  assert.equal(await page.locator('#saved-findings li:visible').count(),1);
  await role(page,'Clear finding filters').click();
  assert.equal(await page.locator('#saved-findings li:visible').count(),3);
  assert.deepEqual(calls,[]);
});

test('guests can investigate sample reviews, change test depth and return to a blank sign-in',async t=>{
  const {page,calls}=await session(t,{signedIn:false,width:320});
  const network=[];
  page.on('request',request=>network.push(request.url()));
  const input=page.getByPlaceholder('Enter your access token');
  await input.fill('synthetic-value');
  await page.evaluate(axe.source);
  await role(page,'Explore sample data').click();
  await page.getByRole('group',{name:'Try an example'}).waitFor();
  assert.equal(await role(page,'Sign out').count(),0);
  assert.deepEqual(await auditLayout(page),[]);
  await link(page,'Inspect the failed check').click();
  await page.getByText('Merge check failed',{exact:true}).waitFor();
  const result=page.getByRole('region',{name:'Review outcome'});
  assert.match(await result.getByRole('button').first().innerText(),/1 unmet rule/);
  await role(result,'Show 1 blocking finding').click();
  assert.equal(await page.getByLabel('Finding severity').inputValue(),'blocking');
  const rows=page.locator('#saved-findings>li:visible');
  assert.equal(await rows.count(),1);
  assert.match(await rows.innerText(),/A retry can record an order twice/);
  assert.match(await rows.innerText(),/service\.go:22/);
  await link(page,'What should I test?').click();
  await page.getByLabel('Search depth').waitFor();
  const plan=role(page,'Change plan');
  assert.equal(await plan.getAttribute('aria-pressed'),'true');
  const path=page.getByLabel('Dependency path').first();
  assert.match((await path.textContent()),/service_test\.go.*service\.go.*pricing\.go/);
  await page.getByLabel('Search depth').selectOption('1');
  assert.equal(await page.locator('.scan-rows').getByText(/service_test\.go/).count(),0);
  assert.deepEqual(await auditLayout(page),[]);
  await link(page,'What changed after a push?').click();
  await page.locator('.review-update > summary').click();
  await page.locator('.lost-tests > summary').click();
  assert.match(await page.locator('.lost-tests').innerText(),/1 file · 1 outside the diff/);
  assert.deepEqual(await auditLayout(page),[]);
  await link(page,'Why is it still running?').click();
  await page.getByText('2 active',{exact:true}).first().waitFor();
  assert.match(await page.locator('main').innerText(),/6 of 8/);
  assert.deepEqual(await auditLayout(page),[]);
  await link(page,'Back to examples').click();
  await page.getByRole('radio',{name:'Why is it still running?',checked:true}).waitFor();
  await page.keyboard.press('Control+k');
  await page.getByLabel('Search console').waitFor();
  await page.keyboard.press('Escape');
  await role(page,'Exit preview').click();
  await input.waitFor();
  assert.equal(await input.inputValue(),'');
  assert.equal(new URL(page.url()).hash,'');
  assert.deepEqual(network.filter(url=>new URL(url).pathname.startsWith('/api/')),[]);
  assert.deepEqual(calls,[]);
});

test('sample shortcuts are keyboard accessible and never select files in ordinary scans',async t=>{
  const {page}=await session(t);
  await role(page,'Explore sample data').click();
  await page.getByLabel('Color theme').selectOption('light');
  await page.evaluate(axe.source);
  await page.getByRole('radio',{name:'What blocks this PR?'}).focus();
  await page.keyboard.press('ArrowDown');
  await page.getByRole('radio',{name:'What should I test?',checked:true}).waitFor();
  assert.deepEqual(await auditLayout(page),[]);
  await page.keyboard.press('Tab');
  assert.equal(await page.locator(':focus').innerText(),'Trace the test path');
  await page.keyboard.press('Enter');
  await page.getByLabel('Search depth').waitFor();
  await navigate(page,'scan/sample-2');
  await role(page,'Change plan').waitFor();
  assert.equal(await role(page,'Change plan').isDisabled(),true);
  assert.equal(await page.getByLabel('Example guide').count(),0);
  await navigate(page,'reviews/run-0?example=merge');
  assert.equal(await page.getByLabel('Example guide').count(),0);
  await role(page,'Examples').click();
  await page.getByLabel('Organization').selectOption('Atlas-Studio');
  assert.equal(await page.getByLabel('Review examples').count(),0);
  assert.doesNotMatch(await page.locator('main').innerText(),/checkout|orbit-api/);
  await role(page,'Examples').click();
  await page.getByLabel('Review examples').waitFor();
  await role(page,'Exit preview').click();
  await role(page,'Refresh state').waitFor();
  await navigate(page,'reviews/run-2?example=merge');
  assert.equal(await page.getByLabel('Example guide').count(),0);
});

test('the sign-in shell defers workspaces and the first review page stays available on return',async t=>{
  const {page,calls}=await session(t,{signedIn:false});
  const assets=()=>page.evaluate(()=>performance.getEntriesByType('resource').map(r=>new URL(r.name).pathname));
  const login=await assets();
  for (const file of ['overview','knowledge','reviews','projects','search','live','operations','constellation']) {
    assert.ok(!login.includes('/'+file+'.js'),'eagerly loaded '+file);
  }
  await page.getByLabel('Console access token').fill('synthetic-token');
  await role(page,'Sign in').click();
  await heading(page,'Review overview').waitFor();
  const dashboard=await assets();
  assert.ok(dashboard.includes('/overview.js'));
  for (const file of ['reviews','knowledge','search','operations']) assert.ok(!dashboard.includes('/'+file+'.js'),file);
  await navigate(page,'reviews');
  await heading(page,'Reviews').waitFor();
  await navigate(page,'overview');
  await navigate(page,'reviews');
  assert.equal((await assets()).filter(name=>name==='/reviews.js').length,1);
  assert.deepEqual(calls,[]);
});

test('a slow page cannot replace a newer route or a signed-out console',async t=>{
  const {page,calls}=await session(t);
  async function begin(route,title,file) {
    let release;
    const gate=new Promise(resolve=>{release=resolve;});
    t.after(release);
    const request=page.waitForRequest(req=>req.url().endsWith('/'+file));
    await page.route('**/'+file,async route=>{
      await gate;
      await route.fallback();
    },{times:1});
    await link(page,title).click();
    await request;
    await page.getByText('Opening '+title+'…',{exact:true}).waitFor();
    assert.equal(new URL(page.url()).hash,'#/'+route);
    return async()=>{
      const done=page.waitForResponse(r=>r.url().endsWith('/'+file));
      release();
      await (await done).finished();
      // Wait for this module's evaluation, including transitive imports.
      await page.evaluate(async name=>{await import('/'+name);},file);
    };
  }
  const first=await begin('operations','Performance','operations.js');
  await link(page,'Reviews').click();
  await heading(page,'Reviews').waitFor();
  await first();
  assert.equal(await page.locator('main').getAttribute('data-page'),'reviews');
  const second=await begin('scan','Repository scan','scan.js');
  await role(page,'Sign out').click();
  await heading(page,'Sign in to Argus').waitFor();
  await second();
  assert.equal(await page.locator('main[data-page]').count(),0);
  assert.equal(await page.title(),'Sign in · Argus');
  assert.deepEqual(calls,[]);
});

test('a missing page after an upgrade offers a focused recovery and keeps navigation usable',async t=>{
  const {page,calls}=await session(t);
  await page.getByLabel('Organization').selectOption('Lyra');
  await page.route('**/operations.js',route=>route.fulfill({status:404,body:''}),{times:1});
  await link(page,'Performance').click();
  await heading(page,'Could not open Performance').waitFor();
  assert.equal(await link(page,'Performance').getAttribute('aria-current'),'page');
  await role(page,'Reload dashboard').waitFor();
  assert.equal(await page.evaluate(()=>document.activeElement?.id),'main');
  await page.setViewportSize({width:320,height:730});
  await role(page,'Open navigation for Lyra').waitFor();
  await page.evaluate(axe.source);
  assert.deepEqual(await auditLayout(page),[]);
  await page.setViewportSize({width:1180,height:730});
  await link(page,'Reviews').click();
  await heading(page,'Reviews').waitFor();
  assert.deepEqual(calls,[]);
});
