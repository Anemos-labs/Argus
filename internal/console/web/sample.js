// A self-contained, opt-in tour. This data never crosses the network, enters
// the live snapshot or enables a write. No real projects or trials are shown.
export function sample() {
  const since = minutes => new Date(Date.now() - minutes * 60000).toISOString();
  const paths = ['src/orders/service.go','src/api/router.go','src/orders/store.go','cmd/server/main.go',
    'src/audit/events.go','src/orders/service_test.go','src/receipts/render.go','src/orders/pricing.go','go.mod'];
  const map = {
    base:'ab317b20', files:paths.length, edges:10, parsed:2, reused:7, skipped:0,
    changed:0, impacted:0, paths, languages:{Go:8, 'Go module':1},
    links:[[1,0],[3,1],[0,2],[0,4],[5,0],[0,7],[6,0],[3,8],[6,7],[2,4]].map(([from,to], i) =>
      ({from:paths[from], to:paths[to], kind:i === 7 ? 'module' : 'uses'}))
  };
  const snapshot = {...map, head:'c1f24ba3', head_parsed:1, changed:1, impacted:4,
    changed_paths:[paths[0]], test_paths:[paths[5]], impacted_paths:[paths[1],paths[3],paths[5],paths[6]]};
  const memory = (id,text,path,status,org = false) => ({
    id,text,paths:org ? [] : [path],org,ttlDays:30,status,
    reason:status === 'stale' ? 'Evidence changed on the default branch.' : '',
    confirmedAt:since(6*1440), verifiedAt:since(60), expiresAt:since(-24*1440), baseSHA:'ab317b20',
    evidence:org ? [] : [{path,mode:'100644',blob:'7bc918ab'}]
  });
  const policy = memory('org','Every new public endpoint needs a contract test.', '', 'active', true);
  const projects = ['Lyra-Works/orbit-api','Lyra-Works/ledger','Lyra-Works/identity','Atlas-Studio/relay'].map((repo,i) => ({
    id:'sample-' + i, repo, installation:i === 3 ? 200 : 100, repositoryId:1000 + i, branch:'main',
    private:true, enabled:true, automatic:i !== 1, gate:'high',
    feedbackSummary:{eligible:0,rated:0,helpful:0,incorrect:0,duplicate:0,followUp:0},
    rules:[{name:'Require service tests',when:'src/orders/service.go',require:'src/orders/*_test.go'}], depth:['standard','survey','deep','standard'][i],
    team:i === 2 ? 12 : 8, budget:4, timeoutMinutes:90, memoryDays:30, mapAt:since(75 + i * 121), map,
    memories:i === 0 ? [memory('stale','Order totals are calculated before writing a receipt.',paths[7],'stale'),
      memory('note','Order state changes emit an audit event.',paths[0],'active'),policy] : i === 3 ? [] : [policy]
  }));
  const entries = [
    ['medium','Validation','Missing boundary check for the new order count'],
    ['low','Reliability','Receipt tests skip empty item lists'],
    ['high','Data integrity','A retry can record an order twice'],
    ['medium','Consistency','Invoice total and receipt total use different rounding']
  ];
  const dayCounts = [3,5,4,2,4,1,2,5,1,3,4,5,2,3,3,4,2,3,0,2,1,3,1,2,1,3,2,1,4,2];
  let seq = 0;
  const runs = dayCounts.flatMap((count, day) => Array.from({length:count}, (_, index) => {
    const i = seq++;
    const p = projects[i%4];
    const status = i === 0 ? 'running' : i === 1 ? 'queued' : i%10 === 4 ? 'partial' : i%12 === 5 ? 'failed' : 'completed';
    const minutes = day*1440 + index * 61 + 5;
    const finding = entries[i%4];
    const number = i % 13 === 3 ? 0 : 832 - i;
    const findings = number && status === 'completed' && i%3 !== 0 ?
      [{severity:finding[0], category:finding[1], title:finding[2],path:paths[i%6],line:20 + i,confirms:p.depth === 'deep' ? 3 : 2,supportingModels:['Example model']}] : [];
    const feedback = [];
    if (findings.length) {
      p.feedbackSummary.eligible++;
      const outcome = ['helpful','duplicate','helpful','follow_up','incorrect',null][Math.floor(i/4)%6];
      if (outcome) {
        feedback.push({index:0,outcome,updatedAt:since(minutes-20)});
        p.feedbackSummary.rated++;
        p.feedbackSummary[outcome === 'follow_up' ? 'followUp' : outcome]++;
      }
    }
    const completed = status === 'completed';
    return {
      id:'run-' + i, projectId:p.id, repo:p.repo, number, reason:number ? 'synchronize' : 'push', status,
      createdAt:since(minutes), startedAt:status === 'queued' ? null : since(minutes-1),
      finishedAt:i < 2 ? null : since(minutes-8-i%12), head:'c1f24ba3'+String(i).padStart(32,'0'), base:map.base, feedback,
      depth:p.depth, team:p.team, findings, map:number ? snapshot : map, posted:findings.length,
      teams:completed && number ? [{model:'Example model',focus:'Code behavior',requested:p.team,responded:p.team,
        usable:p.team,nominated:findings.length,corroborated:findings.length,inputTokens:23211,outputTokens:4238}] : [],
      gateConclusion:completed && number ? (i === 2 || findings[0]?.severity === 'high' ? 'failure' : 'success') : '',
      policyFailures:i === 2 ? [{name:'Require service tests', path:paths[0], reason:'No matching test change in the pull request.'}] : [],
      memory:{active:2, included:2, stale:0, pending:0, expired:0}, workers:p.team, inputTokens:23211, outputTokens:4238,
      message:completed ? '' : ({running:'Reading project context.',queued:'Waiting for a worker.',partial:'Time limit reached.',failed:'Review unavailable.'})[status]
    };
  }));
  const configs = ['A','B','C'].map((id,i) => ({
    id,depth:['survey','standard','deep'][i],team:8,worker_min:8,planned:20,attempts:20,completed:20,failed:0,retries:0,
    true_positives:8+i,false_positives:2,false_negatives:2-i,duplicates:0,unproven:1,control_cases:10,
    precision:(8+i)/(10+i),recall:(8+i)/10,recall_floor:(8+i)/10,f1:(16+i*2)/(20+i),location_accuracy:0.9,
    clean_false_alarm_rate:0.2,twin_pass_rate:0.6+i/10,cost_usd:0,list_usd:0,missing_usage:20,
    median_seconds:177+i*92,p95_seconds:380+i*126
  }));
  return {
    system:{version:'Preview',model:'Example model',effort:'medium',runtime:'docker',workers:2,active:1,waiting:1,github:true,
      engine:true,engineStatus:'Simulated for this preview.',bot:'argus',appName:'Sample installation',webhook:true,offline:false},
    projects, runs,
    evaluations:{model:'Example model',effort:'medium',generated_at:since(240),corpus:'example',planned:60,completed:60,failed:0,retries:0,
      configs,comparisons:[{left:'A',right:'B',pairs:20,wins:2,ties:15,losses:3,delta_f1:-0.05,excluded:0}],
      breakdown:configs.map(config => ({...config, split:'dev',suite:'Example',language:'Go'}))}
  };
}
