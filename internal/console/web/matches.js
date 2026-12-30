import {canRate, ratingChoice} from './feedback.js';

// Only Argus can compare the private source keys. Validate links against
// this snapshot before following them. Never create a link from a title,
// a location, a discussion or a rating.
function compatible(a,b) {
  return a.number===b.number && a.projectId===b.projectId && a.repo.toLowerCase()===b.repo.toLowerCase() &&
    Boolean(a.restricted)===Boolean(b.restricted) && a.baseRef && a.baseRef===b.baseRef &&
    a.base.toLowerCase()===b.base.toLowerCase() && a.team===b.team && a.depth===b.depth &&
    ['panel','earlierCode','discussionContext','mergedDiscussions'].every(key=>Boolean(a[key])===Boolean(b[key])) &&
    JSON.stringify(a.models || [])===JSON.stringify(b.models || []) && Date.parse(b.finishedAt)<=Date.parse(a.createdAt);
}

function links(current,older) {
  if (!Array.isArray(current.earlierFindings) || current.earlierFindings.length>100) return;
  const result=new Map();
  const seen=new Set();
  for (const group of current.earlierFindings) {
    const previous=older.get(group?.runId);
    if (!previous || seen.has(previous) || !compatible(current,previous.run) ||
        !Array.isArray(group.pairs) || group.pairs.length>100) return;
    seen.add(previous);
    const used=new Set();
    for (const pair of group.pairs) {
      if (!Array.isArray(pair) || pair.length!==2 || !pair.every(Number.isInteger)) return;
      const [i,j]=pair;
      if (result.has(i) || used.has(j) || !canRate(current,i) || !canRate(previous.run,j)) return;
      used.add(j);
      const now=current.findings[i], then=previous.run.findings[j];
      if (!now.category || now.category!==then.category || now.path!==then.path ||
          (current.head.toLowerCase()===previous.run.head.toLowerCase() && now.line!==then.line)) return;
      const earlier=previous.links?.get(j);
      const prior=earlier?.ratings || [];
      const rating=previous.ratings.get(j);
      const ratings=rating && !prior.includes(rating)?[...prior,rating]:prior;
      result.set(i,{run:previous.run,index:j,earlier,count:1+(earlier?.count || 0),ratings});
    }
  }
  return result;
}

// One pass in admission order. Share tails between matched findings rather
// than copying every earlier observation into every later row.
export function earlierMatches(runs) {
  if (!runs.some(run=>run.earlierFindings?.length)) return ()=>null;
  const older=new Map();
  const ids=new Set(), duplicates=new Set();
  for (const run of runs) {
    if (ids.has(run.id)) duplicates.add(run.id);
    ids.add(run.id);
  }
  for (let i=runs.length-1;i>=0;i--) {
    const run=runs[i];
    if (!run.id || duplicates.has(run.id) || run.summaryComplete!==true || run.status!=='completed' ||
        typeof run.repo!=='string' || !run.repo || typeof run.head!=='string' || typeof run.base!=='string' || !run.base ||
        !Array.isArray(run.findings) || !run.findings.length || run.unsavedFindings || run.unresolved ||
        run.unresolvedHigh || run.map?.partial || !(Date.parse(run.createdAt)<=Date.parse(run.finishedAt))) continue;
    const ratings=new Map((run.feedback || []).map(item=>[item.index,ratingChoice(item.outcome)]));
    older.set(run.id,{run,ratings,links:links(run,older)});
  }
  return (run,index)=>older.get(run.id)?.links?.get(index);
}
