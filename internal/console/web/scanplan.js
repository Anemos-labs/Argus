// File IDs are indices in this exact scan. Keep exploration local, and
// never join IDs across revisions. One multi-source walk gives every
// affected file a shortest path back to a selection, even in a cycle.
export function changePlan(files, selected, depth) {
  const queue = [...selected].sort((a,b)=>a-b);
  const seen = new Set(queue);
  const routes = new Map(queue.map(id=>[id,[id]]));
  const tests = [], callers = [];
  for (let i=0; i<queue.length; i++) {
    const id = queue[i], path = routes.get(id);
    if (files[id].test) tests.push(id);
    else if (path.length>1) callers.push(id);
    if (path.length>depth) continue;
    for (const caller of files[id].callers || []) {
      if (seen.has(caller)) continue;
      seen.add(caller);
      routes.set(caller,[caller,...path]);
      queue.push(caller);
    }
  }
  return {tests,callers,routes};
}

export const sharedWithoutTest = (file, depth, minimum) =>
  !file.test && file.consumers>=minimum && (!file.testDistance || file.testViaEmbed || file.testDistance>depth);

// The saved scan owns the graph and static order. A local report can
// only put measured misses first and remove rows with recorded hits.
export function testPriorities(report,history,measurements) {
  const {files}=report;
  // Earlier service versions only returned caller counts.
  const rows=report.testPriorities || fileOrder(files).filter(i=>sharedWithoutTest(files[i],3,3));
  if (!measurements) return rows;
  const edits=i=>history?.edits.get(i) || 0;
  const first=measurements.misses.slice().sort((a,b)=>edits(b)-edits(a) ||
    files[b].consumers-files[a].consumers || a-b);
  return [...first,...rows.filter(i=>!measurements.data.has(i))];
}

// A test distance is measured on this exact filtered graph. Walk strictly
// downhill, including across cycles. Never use an unlinked file as a test.
export function nearestTest(files,id) {
  const route=[id];
  let left=files[id]?.testDistance;
  if (!Number.isInteger(left) || left<1 || left>=files.length) return [];
  for (;left>0;left--) {
    id=files[id].callers?.find(i=>left===1 ? files[i]?.test :
      !files[i]?.test && files[i]?.testDistance===left-1);
    if (id===undefined) return [];
    route.push(id);
  }
  return route.reverse();
}

export function fileOrder(files) {
  return files.map((_,i)=>i).sort((a,b)=>files[b].consumers-files[a].consumers ||
    files[b].dependencies-files[a].dependencies || a-b);
}

// Plan exports are portable. Expand IDs into paths and keep paths out of
// command strings. A selected test is a length-one route.
export function planExport(project, report, selected, depth, plan) {
  const path = i=>report.files[i].path;
  const route = i=>plan.routes.get(i).map(path);
  return {
    version:1, repository:project.repo, branch:project.branch, revision:report.base,
    partial:report.partial, skipped:report.skipped, excluded:report.excluded, unresolved:report.unresolved,
    tentative:report.tentative || 0, parseGaps:report.parseGaps || 0,
    depth, selected:[...selected].sort((a,b)=>a-b).map(path),
    candidateTests:plan.tests.map(route), dependentFiles:plan.callers.map(route),
    ...plan.suggestions?.length && {historySuggestions:plan.suggestions.map(({id,from,shared,edits})=>({
      path:path(id),selected:path(from),test:Boolean(report.files[id].test),shared,edits
    }))},
    interpretation:'Static file paths run from a dependent to a selected file. No tests were executed.'
  };
}
