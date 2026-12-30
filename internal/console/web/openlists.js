// An open PR list is a transient GitHub read. State refreshes can update the
// saved results alongside it, but must never refetch titles or start a review.
export const batchSize=5;
const commit=/^[0-9a-f]{40}([0-9a-f]{24})?$/;

export function eligibleProjects(ctx,projects=ctx.projects) {
  return projects.filter(p=>p.enabled && (!ctx.scope || p.repo.split('/')[0]===ctx.scope));
}

function signature(ctx,projects) {
  return JSON.stringify([ctx.sessionEpoch,ctx.scope,ctx.demo,projects.map(p=>[
    p.id,p.installation,p.repositoryId,p.repo,p.policyRevision
  ])]);
}

function canRead(system) {
  return system?.github && !system.offline;
}

function validList(data) {
  if (!Array.isArray(data?.pulls) || typeof data.partial!=='boolean' || data.pulls.length>100) return false;
  const seen=new Set();
  return data.pulls.every(p=>{
    if (!Number.isSafeInteger(p?.number) || p.number<1 || p.number>2147483647 || seen.has(p.number)) return false;
    seen.add(p.number);
    return typeof p.title==='string' && p.title.trim() && typeof p.draft==='boolean' &&
      typeof p.baseRef==='string' && p.baseRef.trim() && typeof p.head==='string' && typeof p.base==='string' &&
      commit.test(p.head) && commit.test(p.base) && p.base.length===p.head.length &&
      typeof p.updatedAt==='string' && Number.isFinite(Date.parse(p.updatedAt));
  });
}

function exampleLists(ctx,projects) {
  const lists=new Map(projects.map(p=>[p.id,{pulls:[]}]));
  const now=ctx.data.sampledAt;
  function add(index,title,changes={}) {
    const run=ctx.data.runs[index];
    lists.get(run.projectId)?.pulls.push({title,number:run.number,head:run.head,base:run.base.padEnd(40,'0'),
      baseRef:'main',updatedAt:new Date(now-(3+index*4)*60000).toISOString(),...changes});
  }
  add(0,'Keep order totals consistent during a price change');
  add(1,'Reconcile pending payments at the end of the day');
  add(2,'Retry a checkout after the connection drops');
  add(3,'Add a delivery estimate to order receipts',{number:833,head:'b8e9'.padEnd(40,'0')});
  add(4,'Check tax rounding for split orders',{head:'fa81'.padEnd(40,'0')});
  add(7,'Show transfers awaiting settlement',{draft:true,number:834});
  add(6,'Send receipts in the customer’s language');
  add(8,'Carry a discount over to the replacement order',{baseRef:'release'});
  return lists;
}

export function prepareLists(ctx,projects) {
  const view=ctx.view.openPulls;
  const key=signature(ctx,projects);
  const ready=projects.length>0 && canRead(ctx.system) && !ctx.failure;
  if (!ready || key!==view.key) {
    const first=view.key===undefined;
    view.job?.abort();
    Object.assign(view,{key,project:'',query:'',group:'all',page:0,order:'action',filtersOpen:false,
      lists:ctx.demo ? exampleLists(ctx,projects) : new Map(),
      notice:first || !ready ? '' : 'Project access changed. Refresh the list to check GitHub.'});
    return ready && !ctx.demo && first;
  }
  return false;
}

// A single controller owns a batch, including the gaps between projects.
// Page redraws only replace its painter. Navigation aborts the batch and
// drops that reference before a direct trip to a report saves this view.
export async function loadLists(ctx,projects,paint) {
  const view=ctx.view.openPulls;
  if (view.job || !projects.length || ctx.demo) return;
  const job=new AbortController();
  const live=()=>view.job===job && !job.signal.aborted;
  const current=()=>canRead(ctx.currentSystem()) &&
    signature(ctx,eligibleProjects(ctx,ctx.currentProjects() || []))===view.key;
  const stop=()=>job.abort();
  const finish=()=>{
    window.removeEventListener('pagehide',stop);
    if (view.job===job) {
      view.job=null;
      job.paint();
    }
  };
  job.paint=paint;
  view.job=job;
  view.notice='';
  window.addEventListener('pagehide',stop);
  job.signal.addEventListener('abort',()=>{
    view.notice='Loading stopped. Completed projects are still listed.';
    finish();
  },{once:true});
  function changed() {
    view.lists.clear();
    view.notice='Project access changed. Refresh the dashboard and try again.';
  }
  try {
    for (const project of projects.slice(0,batchSize)) {
      if (!live()) return;
      if (!current()) return changed();
      job.repo=project.repo;
      job.paint();
      let result;
      try {
        result=await ctx.get('projects/'+encodeURIComponent(project.id)+'/pulls',job.signal);
        if (!validList(result)) throw new Error('Incomplete response. Retry this project.');
        result={...result,checkedAt:new Date().toISOString()};
      } catch (err) {
        result={error:err.message,stop:err.status===429 || err.status===403 || err.status===401};
      }
      if (!live()) return;
      if (!current()) return changed();
      view.lists.set(project.id,result);
      if (result.stop) break;
    }
  } finally {
    if (live()) finish();
  }
}
