import {attemptsFor,completeCoverage,percentiles,queueMS,revisionID,sameReviewSettings} from './usage.js';

export const stageNames={
  access:'Starting job', github:'GitHub setup', checkout:'Fetching commits',
  fetch:'GitHub and Git combined', map:'Mapping code',
  inventory:'Planning review', search:'Selecting context', review:'Reviewing changes',
  synthesis:'Checking responses', verify:'Verifying results', publish:'Publishing results',
  finalize:'Finalizing the check'
};

const known=stage=>typeof stage==='string' && Object.hasOwn(stageNames,stage);

// The current visit starts at the end of the last recorded interval.
// Require a complete breakdown before displaying proportions. Older runs
// have just the queue and review clocks, and cannot be reconstructed.
export function stageData(run) {
  const active=run.status==='running';
  const live=active && run.live;
  const rows=active?live?.stageTimes:run.stageTimes;
  if (!Array.isArray(rows) || rows[0]?.stage!=='access' || rows.length>Object.keys(stageNames).length ||
      run.status==='queued' || (active && (run.finishedAt || !known(live.stage)))) return null;
  const last=active?live.since:run.finishedAt;
  if (typeof run.startedAt!=='string' || typeof last!=='string') return null;
  const start=Date.parse(run.startedAt), end=Date.parse(last);
  if (!(start>0 && end>=start)) return null;
  let remaining=end-start;
  const seen=new Set();
  for (const row of rows) {
    if (!known(row?.stage) || seen.has(row.stage) || !Number.isSafeInteger(row.ms) || row.ms<0 || row.ms>remaining ||
        !Number.isSafeInteger(row.visits) || row.visits<1 || row.visits>1000000) return null;
    remaining-=row.ms;
    seen.add(row.stage);
  }
  if (remaining!==0 || active && !seen.has(live.stage)) return null;
  return {rows,start,end,current:active?live.stage:null};
}

// Measure only retained jobs with complete, internally consistent clocks.
// Each stage has its own denominator. Skipped stages contribute no sample.
export function stageSeries(sample) {
  const groups=new Map();
  for (const {run,data} of sample) {
    for (const {stage,ms,visits} of data.rows) {
      if (!groups.has(stage)) groups.set(stage,[]);
      groups.get(stage).push({ms,visits,run});
    }
  }
  return [...groups.entries()].map(([stage,values])=>({stage,n:values.length,...percentiles(values.map(x=>x.ms)),
    values:values.sort((a,b)=>b.ms-a.ms || Date.parse(b.run.finishedAt)-Date.parse(a.run.finishedAt))}))
    .sort((a,b)=>b.median-a.median || b.p95-a.p95);
}

export function timedRuns(runs,projects) {
  return attemptsFor(runs,projects).filter(run=>run.status==='completed')
    .map(run=>({run,data:stageData(run)})).filter(value=>value.data);
}

// Prefer the latest comparable review of this PR, even if the diff grew.
// For other PRs require the same path count. Keep at most one per PR so a
// string of retries cannot move the median.
export function stageReference(ctx,run,data) {
  const project=ctx.projects?.find(p=>p.id===run.projectId);
  const n=run.coverage?.paths;
  if (!project || typeof run.repo!=='string' || project.repo.toLowerCase()!==run.repo.toLowerCase() ||
      !Number.isSafeInteger(run.number) || run.number<=0 || !revisionID(run) ||
      !Number.isSafeInteger(n) || n<=0 || !(data.current || run.status==='completed' && completeCoverage(run.coverage))) return null;
  const candidates=timedRuns(ctx.runs,[project]).filter(({run:r,data:prior})=>{
    const c=r.coverage;
    return r.id!==run.id && prior.end<=data.start && r.baseRef===run.baseRef && revisionID(r) &&
      sameReviewSettings(r,run) && completeCoverage(c) && Boolean(c.parallel)===Boolean(run.coverage.parallel);
  }).sort((a,b)=>b.data.end-a.data.end);
  const last=candidates.find(x=>x.run.number===run.number);
  const seen=new Set();
  const matches=last?[last]:candidates.filter(({run:r})=>{
    if (r.coverage.paths!==n || seen.has(r.number)) return false;
    seen.add(r.number);
    return true;
  });
  if (!matches.length) return null;
  const series=stageSeries(matches);
  const waited=queueMS(run);
  const waits=matches.map(x=>queueMS(x.run)).filter(v=>v!==null);
  return {
    last:last?.run, matches,
    stages:new Map(series.map(row=>[row.stage,row])),
    active:percentiles(matches.map(x=>x.data.end-x.data.start)).median,
    queue:waited!==null && waits.length===matches.length ?
      {now:waited,median:percentiles(waits).median} : null
  };
}
