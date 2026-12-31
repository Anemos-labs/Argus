// A self-contained, opt-in tour. This data never crosses the network, enters
// the live snapshot or enables a write. No real projects or reviews are shown.
export function sample() {
  const sampledAt = Date.now();
  const since = minutes => new Date(sampledAt - minutes * 60000).toISOString();
  const paths = ['src/orders/service.go','src/api/router.go','src/orders/store.go','cmd/server/main.go',
    'src/audit/events.go','src/orders/service_test.go','src/receipts/render.go','src/orders/pricing.go','go.mod'];
  const map = {
    base:'ab317b20', files:paths.length, edges:10, parsed:2, reused:7, skipped:0,
    changed:0, impacted:0, paths, languages:{Go:8, 'Go module':1},
    links:[[1,0],[3,1],[0,2],[0,4],[5,0],[0,7],[6,0],[3,8],[6,7],[2,4]].map(([from,to], i) =>
      ({from:paths[from], to:paths[to], kind:i === 7 ? 'module' : 'uses'}))
  };
  function snapshot(head,changed) {
    const impacted=[paths[1],paths[3],paths[5]].filter(path=>!changed.includes(path));
    const patterns=changed.length===1 ? {compared:36,broad:1,together:[{
      file:{path:changed[0],edits:10},other:{path:paths[5],test:true,edits:11},shared:7}]} : undefined;
    return {...map,head,patterns,head_parsed:changed.length,changed:changed.length,impacted:impacted.length,
      changed_paths:changed,test_paths:[paths[5]],impacted_paths:impacted};
  }
  const memory = (id,text,path,status,org = false) => ({
    id,text,paths:org ? [] : [path],org,ttlDays:30,status,
    reason:status === 'stale' ? 'Evidence changed on the default branch.' : '',
    confirmedAt:since(6*1440), verifiedAt:since(60), expiresAt:since(-24*1440), baseSHA:'ab317b20',
    evidence:org ? [] : [{path,mode:'100644',blob:'7bc918ab'}]
  });
  const policy = memory('org','Every new public endpoint needs a contract test.', '', 'active', true);
  const projects = ['Lyra-Works/orbit-api','Lyra-Works/ledger','Lyra-Works/checkout','Atlas-Studio/relay'].map((repo,i) => ({
    id:'sample-' + i, repo, installation:i === 3 ? 200 : 100, repositoryId:1000 + i, branch:'main',
    private:true, enabled:true, automatic:i !== 1, gate:'high',
    feedbackSummary:{eligible:0,rated:0,helpful:0,incorrect:0,duplicate:0,followUp:0},
    rules:[{name:'Require service tests',when:'src/orders/service.go',require:'src/orders/*_test.go'}], depth:['standard','survey','deep','standard'][i],
    team:8, budget:4, timeoutMinutes:90, memoryDays:30, mapAt:since(75 + i * 121), map,
    memories:i === 0 ? [memory('stale','Order totals are calculated before writing a receipt.',paths[7],'stale'),
      memory('note','Order state changes emit an audit event.',paths[0],'active'),policy] : i === 3 ? [] : [policy]
  }));
  const entries = [
    ['medium','Validation','Missing boundary check for the new order count'],
    ['low','Reliability','Receipt tests skip empty item lists'],
    ['high','Data integrity','A retry can record an order twice'],
    ['medium','Consistency','Invoice total and receipt total use different rounding']
  ];
  // A single changed file only uses eight of the project's available slots.
  const model='heimdallm/example/reviewer';
  // Show how to compare completed reviews without measuring a demo
  // visitor or consulting the live operations endpoint.
  const stages=rows=>rows.map(([stage,ms])=>({stage,ms,visits:1}));
  function finishedStages(i) {
    const total=(7+i%12)*60000;
    const mapping=(20+i%5*15)*1000;
    const search=i===9?12000:0;
    return stages([['access',1000],['github',2000],['checkout',12000],['map',mapping],['inventory',5000],
      ...(search?[['search',search]]:[]),['review',total-mapping-search-45000],
      ['synthesis',19000],['verify',3000],['publish',2000],['finalize',1000]]);
  }
  const activeReview={
    models:[model],team:128,providerTurns:1,inputTokens:6340,outputTokens:31,
    coverage:{parallel:true,paths:1,verified:0,started:1,planned:1,batch:1},
    live:{stage:'review',since:since(0.5),deadline:since(-86),lastEvent:since(0.1),
      stageTimes:stages([['access',200],['github',1300],['checkout',2500],['map',76000],['inventory',2000],['search',128000],['review',0]]),
      events:18,responses:6,inputTokens:40891,outputTokens:734,targets:[paths[7]],
      groups:[{label:model,expected:8,started:8,active:2,workers:6,responses:6,events:18,
        lastEvent:since(0.1),done:false}]}
  };
  const dayCounts = [3,5,4,2,4,1,2,5,1,3,4,5,2,3,3,4,2,3,0,2,1,3,1,2,1,3,2,1,4,2];
  // A missing test and an earlier discussion block every threshold.
  // The unconfirmed low-severity concern affects only strict "all".
  const comparisons = {
    2:{all:'failure',high:'failure','all-strict':'failure','high-strict':'failure'},
    6:{all:'success',high:'success','all-strict':'action_required','high-strict':'success'},
    9:{all:'action_required',high:'action_required','all-strict':'action_required','high-strict':'action_required'}
  };
  const titles = {
    832:'Calculate order totals before checkout',831:'Export receipts as a CSV',
    830:'Retry a checkout after a timeout',828:'Route orders to the nearest store',
    827:'Import invoices in batches',826:'Keep a copy of the latest receipt',
    825:'Send delivery reminders',824:'Apply discounts to the order total',
    823:'Round invoice totals once',822:'Save orders from a guest checkout',
    818:'Apply a gift card at checkout',815:'Notify customers about a refund',
    810:'Recover an interrupted payment',806:'Resume an order from a saved cart',
    798:'Retry an order after reconnecting',794:'Add a shortcut to reorder items',
    786:'Import a quote into checkout',782:'Finalize pending orders',
    774:'Allow payment by invoice',770:'Submit an order from the cart',762:'Restore a previous checkout'
  };
  let seq = 0;
  const runs = dayCounts.flatMap((count, day) => Array.from({length:count}, (_, index) => {
    const i = seq++;
    const p = projects[i%4];
    const status = i === 0 ? 'running' : i === 1 ? 'queued' : i%10 === 4 ? 'partial' : i%12 === 5 ? 'failed' : 'completed';
    const minutes = i===1 ? 2 : day*1440 + index * 61 + 5;
    // Keep the abbreviated commits distinct when browsing the sample queue.
    const head = (0xcafe100+i).toString(16).padEnd(40,'0');
    const finding = entries[i%4];
    // Two reviews of one PR demonstrate a line that moved after a rating.
    const number = i===40 ? 824 : i % 13 === 3 ? 0 : 832 - i;
    const issue = ([severity,category,title],line) => ({severity,category,title,path:paths[0],line,
      confirms:p.depth === 'deep' ? 3 : 2,supportingModels:['Example model']});
    const findings = number && status === 'completed' && i%3 !== 0 ? [issue(finding,20+i)] : [];
    if (number===822) findings[0].title='Guest orders lose their shipping address';
    if (number===810) findings[0].title='Resuming a payment can charge the card twice';
    if (i===2) findings.push(issue(entries[3],64),
      issue(['low','Validation','An empty receipt number produces a blank link'],85));
    const feedback = [];
    if (findings.length) {
      p.feedbackSummary.eligible+=findings.length;
      const outcome = ['helpful','duplicate','helpful','follow_up','incorrect',null][Math.floor(i/4)%6];
      if (outcome) {
        feedback.push({index:0,outcome,updatedAt:since(minutes-20)});
        p.feedbackSummary.rated++;
        p.feedbackSummary[outcome === 'follow_up' ? 'followUp' : outcome]++;
      }
    }
    const completed = status === 'completed';
    const reviewed = completed && number>0;
    const changed = i===0 ? [paths[7]] : i===2 ? [paths[0]] : [paths[0],paths[5]];
    const active = p.memories.filter(item=>item.status==='active').length;
    const used = number>0 && status!=='queued' && status!=='running';
    return {
      id:'run-' + i, projectId:p.id, repo:p.repo, number, pullTitle:titles[number],
      reason:!number?'push':p.automatic?'synchronize':'manual', status,
      createdAt:since(minutes), startedAt:status === 'queued' ? null : since(minutes-1),
      finishedAt:i < 2 ? null : since(minutes-8-i%12), head, base:map.base.padEnd(40,'0'),baseRef:'main',feedback,
      depth:p.depth, team:p.team, findings, posted:findings.length,
      map:number ? snapshot(head,changed) : map,
      sources:reviewed ? {searchable:8,changed:changed.length,source:3,tests:changed.length===1?1:0,together:changed.length===1?1:0,
        ...(i===9?{searchPlans:1,lookups:2,matched:1,includedLookups:1,suggestedLocations:3,chosenLocations:1,includedLocations:1}:{}),
        files:{edited:changed.length,source:2,tests:changed.length===1?1:0,docs:0,lookupOnly:i===9?1:0}} : undefined,
      coverage:reviewed ? {paths:changed.length,verified:changed.length,planned:1,started:1,completed:1} : undefined,
      stageTimes:reviewed ? finishedStages(i) : undefined,
      teams:reviewed ? [{model:'Example model',focus:'Code behavior',requested:p.team,responded:p.team,
        usable:p.team,nominated:findings.length,corroborated:findings.length,inputTokens:23211,outputTokens:4238}] : [],
      gateConclusion:i===9?'action_required':reviewed ? (i === 2 || findings.some(f=>f.severity==='high') ? 'failure' : 'success') : '',
      checkDecision:reviewed ? {mode:'high',reason:i===2?'rules':i===9?'discussions':
        findings.some(f=>f.severity==='high')?'finding':'passed'} : undefined,
      discussionGate:i===9?{total:2,open:0,missingReasons:1}:undefined,
      exampleThreads:i===9?{total:2,open:0,missingReasons:1,
        pending:[{root:'1',open:false,missingReason:true,outdated:true}]}:undefined,
      checkComparison:comparisons[i],
      unresolved:i===6?1:0, unconfirmed:i===6?[{path:paths[0],line:34,severity:'low',confirms:1,
        evidence:{required:3,different:1,kind:'correctness'}}]:[],
      policyFailures:i === 2 ? [{name:'Require service tests', path:paths[0], reason:'No matching test change in the pull request.'}] : [],
      memory:used ? {active,included:active,stale:p.memories.length-active,pending:0,expired:0} : undefined,
      workers:used?p.team:0, inputTokens:used?23211:0, outputTokens:used?4238:0,
      message:({queued:'Waiting for an available worker.',partial:'Time limit reached.',failed:'Review unavailable.'})[status] || '',
      ...(i===0 && activeReview),
      ...((i===8 || i===40) && {summaryComplete:true})
    };
  }));
  // The second push alters the service. Pricing itself didn't change,
  // but the service test can no longer reach it through the service.
  const latest=runs[8], previous=runs[40];
  latest.earlierFindings=[{runId:previous.id,pairs:[[0,0]]}];
  latest.sinceReview={runId:previous.id,from:previous.head,changed:1,files:2,dropped:0,paths:[paths[0]]};
  latest.lostTests={base:latest.base,files:1,outside:1,examples:[
    {path:paths[7],outside:true,route:[paths[5],paths[0],paths[7]]}
  ]};
  // The latest project settings leave the older reports unchanged.
  Object.assign(projects[0],{team:activeReview.team,models:activeReview.models});
  return {
    sampledAt,
    system:{version:'Preview',model:'Example model',effort:'medium',runtime:'file-only',heimdallm:true,workers:1,active:1,waiting:1,github:true,
      engine:true,engineStatus:'Simulated for this preview.',bot:'argus',appName:'Sample installation',webhook:true,offline:false},
    projects, runs
  };
}

// The sample code map contains one test and nine source links. These IDs
// follow the same alphabetical order as a saved scan.
export function sampleScan(base) {
  const files = [
    ['cmd/server/main.go',1,[],0],
    ['src/api/router.go',1,[0],0],
    ['src/audit/events.go',0,[4,6],2],
    ['src/orders/pricing.go',0,[4,7],2],
    ['src/orders/service.go',3,[1,5,7],1],
    ['src/orders/service_test.go',1,[],0],
    ['src/orders/store.go',1,[4],2],
    ['src/receipts/render.go',2,[],0]
  ].map(([path,dependencies,callers,testDistance],i)=>({
    path,dependencies,callers,testDistance,consumers:callers.filter(id=>id!==5).length,test:i===5,bytes:1200+i*101
  }));
  const path=(id,edits)=>({path:files[id].path,edits,test:files[id].test});
  const tests=path(5,11),service=path(4,10),pricing=path(3,10),receipt=path(7,6);
  for (const row of [tests,service,pricing,receipt]) files.find(f=>f.path===row.path).recentEdits=row.edits;
  const patterns={compared:36,broad:1,often:[tests,service,pricing,receipt],together:[
    {file:pricing,other:tests,shared:7},{file:service,other:tests,shared:7},{file:pricing,other:receipt,shared:5}]};
  const changes={base:'57ce29df',files:8,tests:1,links:9,rows:[
    {file:2,consumers:2,testDistance:3},{file:4,consumers:2,testDistance:2},
    {file:5,kind:'edited',test:true},{file:6,consumers:1,testDistance:3},
    {file:7,testDistance:1,earlierCaller:5}
  ]};
  return {base,files,indexed:9,excluded:1,links:9,tests:1,skipped:0,unresolved:0,partial:false,cycles:[],copies:[],patterns,changes,testPriorities:[7]};
}
