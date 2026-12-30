// Use only the console snapshot. GitHub size metadata and historical usage
// never enter a permit, a model assignment or a decision about coverage.
const positive = n => Number.isSafeInteger(n) && n>0;
const count = n => Number.isSafeInteger(n) && n>=0;
const present = s => typeof s==='string' && s.length>0 && s.trim()===s;
const flag = v => v===undefined || typeof v==='boolean';
const paid = run => Array.isArray(run.models) && run.models.length>0;
const sha = value => typeof value==='string' && /^[a-f0-9]{40}([a-f0-9]{24})?$/i.test(value) && /[^0]/.test(value);
const bytes = new TextEncoder();

export const measuredTokens = run => count(run.inputTokens) && count(run.outputTokens) &&
  positive(run.inputTokens+run.outputTokens);
export const reportedCost = run => paid(run) && run.costUsd>0 && Number.isFinite(run.costUsd);

const currency = [2,4].map(minimumFractionDigits=>new Intl.NumberFormat('en-US',{
  style:'currency',currency:'USD',minimumFractionDigits,maximumFractionDigits:6
}));
export function dollars(value, detailed=false) {
  if (!Number.isFinite(value) || value<0) return '—';
  if (value>0 && value<0.000001) return '<$0.000001';
  return currency[detailed ? 1 : 0].format(value);
}

// As in the performance report, an interrupted stream can have tokens
// without a billing result. Its zero is not evidence of a zero charge.
export function observedCost(run) {
  if (reportedCost(run)) return run.costUsd;
  if (paid(run) && run.status==='completed' && run.costUsd===0 &&
      positive(run.inputTokens) && positive(run.outputTokens)) return 0;
  return null;
}

export function activeSeconds(run) {
  if (!present(run.startedAt) || !present(run.finishedAt)) return null;
  const elapsed=Date.parse(run.finishedAt)-Date.parse(run.startedAt);
  return count(elapsed) ? elapsed/1000 : null;
}

export function revisionID(run) {
  if (!sha(run.head) || !sha(run.base) || run.head.length!==run.base.length || !present(run.baseRef) ||
      bytes.encode(run.baseRef).length>1024 || /[\x00-\x20\x7f]/.test(run.baseRef)) return null;
  return [run.head.toLowerCase(),run.base.toLowerCase(),run.baseRef].join('/');
}

export function attemptsFor(runs,projects) {
  const repos=new Map(projects.map(p=>[p.id,p.repo?.toLowerCase()]));
  const seen=new Set();
  return runs.filter(r=>{
    if (!present(r.id) || bytes.encode(r.id).length>128 || seen.has(r.id) ||
        !positive(r.number) || !present(r.repo) || repos.get(r.projectId)!==r.repo.toLowerCase() ||
        !Number.isFinite(Date.parse(r.finishedAt)) || ['queued','running'].includes(r.status)) return false;
    seen.add(r.id);
    return true;
  });
}

function measurements(runs,get,integer=false) {
  const values=runs.map(get).filter(n=>Number.isFinite(n) && n>=0).sort((a,b)=>a-b);
  if (!values.length) return null;
  const total=values.reduce((sum,v)=>sum+v,0);
  if (!Number.isFinite(total) || integer && !count(total)) return null;
  const i=Math.floor(values.length/2);
  const median=values.length%2 ? values[i] : (values[i-1]+values[i])/2;
  return {count:values.length,total,median};
}

export function usageSummary(runs) {
  const revisions=runs.map(revisionID).filter(Boolean);
  return {
    attempts:runs.length,
    repeats:revisions.length-new Set(revisions).size,
    unknown:runs.length-revisions.length,
    seconds:measurements(runs,activeSeconds),
    turns:measurements(runs,r=>positive(r.providerTurns) ? r.providerTurns : null,true),
    // The performance dashboard counts only positive input/output pairs.
    tokens:measurements(runs,r=>positive(r.inputTokens) && positive(r.outputTokens) ? r.inputTokens+r.outputTokens : null,true),
    passes:measurements(runs,r=>positive(r.coverage?.started) ? r.coverage.started : null,true),
    cost:measurements(runs,observedCost)
  };
}

function sameSettings(run,project,preview) {
  const left=run.models ?? [], right=project.models ?? [];
  if (!Array.isArray(left) || !Array.isArray(right) || left.length!==right.length ||
      !left.every((model,i)=>present(model) && model===right[i])) return false;
  const same=(a,b)=>flag(a) && flag(b) && Boolean(a)===Boolean(b);
  return positive(project.team) && run.team===project.team && present(project.depth) && run.depth===project.depth &&
    same(run.panel,project.panel) && same(run.restricted,preview.restricted || !preview.private) &&
    same(run.earlierCode,preview.earlierCode) && same(run.discussionContext,preview.discussionContext) &&
    same(run.mergedDiscussions,preview.mergedDiscussions);
}

// Keep one qualifying observation per other PR so a repeatedly retried PR
// cannot dominate the history. The snapshot is newest first. Deliberately
// avoid cost extrapolation by PR size or provider model name.
export function comparableRuns(runs,project,preview) {
  if (!positive(preview.size?.files)) return [];
  const seen=new Set();
  return attemptsFor(runs,[project]).filter(r=>{
    const c=r.coverage;
    if (r.number===preview.number || seen.has(r.number) || r.status!=='completed' ||
        !revisionID(r) || !sameSettings(r,project,preview) || activeSeconds(r)===null ||
        !c || c.paths!==preview.size.files || c.paths!==c.verified || c.stop ||
        c.binary || c.excluded || c.rejected || !positive(c.started)) return false;
    seen.add(r.number);
    return true;
  });
}
