import {h, svg, icon, anchor, button, badge, table, muted, hash, capitalize, date,
  relative, fmt, duration, formDialog} from './ui.js';
import {followUpFindings} from './feedback.js';
import {findingLevel, severity} from './findings.js';
import {reviewsPath} from './reviewfilters.js';
import {finishedWithGaps, checkLabel, checkProblem} from './revision.js';
import {latestReviews} from './triage.js';

const tone = {running:'blue', queued:'amber', completed:'green', failed:'red', partial:'amber',
  critical:'red', high:'orange', medium:'amber', low:'blue'};
export const state = status => badge(capitalize(status), tone[status] || 'neutral');
const runPath = run => 'reviews/' + encodeURIComponent(run.id);
export const running = run => run.status === 'running' || run.status === 'queued';
export function elapsed(run,ctx) {
  if (!run.startedAt || (!run.finishedAt && run.status!=='running')) return NaN;
  const end=run.finishedAt ? Date.parse(run.finishedAt) : ctx?.demo ? ctx.data.sampledAt : Date.now();
  return (end-Date.parse(run.startedAt))/1000;
}
export function runDuration(run,ctx) {
  const text=duration(elapsed(run,ctx));
  return run.status==='running' && run.startedAt && !ctx?.demo ?
    h('time', {datetime:run.startedAt,'data-timer':true}, text) : text;
}
export const runName = run => run.number ? '#' + run.number : 'Code map';
export const reviewTitle = run => run.number && run.pullTitle ?
  h('bdi',{class:'review-title',title:run.pullTitle},run.pullTitle) : null;
export function needsAttention(run) {
  return run.gateConclusion === 'failure' || run.gateConclusion === 'action_required' ||
    !!checkProblem(run) || run.policyFailures?.length > 0;
}

export const closedPR = run => run.number > 0 && ['merged','closed'].includes(run.pullState);
export const archived = run => closedPR(run) || (run.number > 0 && run.pullState === 'outdated');

// Select current PR runs before applying search or date filters. A filter
// must never turn a superseded failure into the current result.
export const latestSet = ctx => new Set(latestReviews(ctx).map(item=>item.run));
export function pullLabel(run,latest) {
  if (!latest || !run.number) return null;
  const label = {open:'PR open',closed:'PR closed',merged:'PR merged',outdated:'Outdated revision',checking:'Checking GitHub…'};
  const earlier = !running(run) && !archived(run) && !latest.has(run);
  return h('span','pr-state',earlier && 'Earlier run · ',
    Object.hasOwn(label,run.pullState) ? label[run.pullState] : 'PR status unknown');
}

export function canDelete(ctx,run) {
  return ctx?.system.runDeletion === true && !ctx.demo && Boolean(run.projectId && run.id) &&
    ['completed','partial','failed','skipped','canceled'].includes(run.status) &&
    typeof run.finishedAt === 'string' && Number.isFinite(Date.parse(run.finishedAt));
}

export function deleteRun(ctx,run,returnTo) {
  const commit = run.head || run.map?.head || run.base || run.map?.base;
  const path = 'projects/'+encodeURIComponent(run.projectId)+'/runs/'+encodeURIComponent(run.id)+'/delete';
  formDialog('Delete run?',[
    h('div','stack',h('strong','',run.repo+' '+runName(run)),
      h('span','','Requested '+date(run.createdAt)+' · '+capitalize(run.status)),
      commit && h('span','',run.number?'Head ':'Commit ',h('code','',commit))),
    h('p','','This permanently deletes the local run, findings and feedback. GitHub comments and checks, project memory and code maps stay in place.')
  ],'Delete run',()=>ctx.change(path,{confirm:run.id},'Run deleted',returnTo),{danger:true});
}

function deleteButton(ctx,run) {
  return h('button',{type:'button',class:'icon-button delete-run',title:'Delete run',
    'aria-label':'Delete run for '+run.repo+' '+runName(run)+' requested '+date(run.createdAt),
    onclick:()=>deleteRun(ctx,run)},
    svg('svg',{viewBox:'0 0 24 24',width:16,height:16,fill:'none',stroke:'currentColor','stroke-width':1.75,
      'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':'true'},
      svg('path',{d:'M4 6h16M9 6V3h6v3M6 6l1 14q0 1 1 1h8q1 0 1-1l1-14M10 10v7m4-7v7'})));
}

// Keep the search term in this tab only, outside the URL and browser storage.
// The list and the selected report can restore each other on Back and Forward.
function rememberList(ctx,run,links) {
  if (!ctx?.navigationState || ctx.view?.focus === undefined) return;
  for (const link of links) link.addEventListener('click',event=>{
    if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const {query,index,filtersOpen}=ctx.view;
    ctx.navigationState.list={id:run.id,path:reviewsPath(ctx.view),query,index,filtersOpen};
  });
}

export function runBadge(run) {
  // Completion only describes execution. Reserve green for a passing check.
  if (finishedWithGaps(run)) return badge('Partial coverage','amber');
  if (run.number>0 && run.status==='completed') return badge('Completed','neutral');
  return state(run.status);
}

function runState(run,earlier) {
  const check = checkLabel(run);
  if ((archived(run) || earlier) && !running(run)) {
    return h('div','run-state',runBadge(run),check && h('small','muted',check));
  }
  if (check && needsAttention(run) && run.status==='completed') {
    return h('div','run-state',badge(check,run.gateConclusion==='failure'?'red':'amber'),muted('Completed'));
  }
  return h('div', 'run-state', runBadge(run), check && h('small', needsAttention(run) ? 'red' :
    run.gateConclusion === 'success' ? 'green' : 'muted', check));
}

function findingCount(run,marked) {
  if (!run.number || running(run)) return muted('—');
  if (marked?.length) {
    const highest=findingLevel(marked[0]);
    return h('div','run-evidence',badge(capitalize(highest),tone[highest],false),
      h('small','',fmt(marked.length)+(marked.length===1?' follow-up':' follow-ups')));
  }
  const saved=run.findings || [];
  const worst=severity.find(key=>saved.some(f=>findingLevel(f)===key));
  const extra=run.unsavedFindings>0;
  const known=Array.isArray(run.findings) && (run.status==='completed' || saved.length || extra);
  const text=fmt(saved.length)+(extra?' saved':run.unresolved>0?' confirmed':'');
  const total=worst ? badge(text+' · '+capitalize(worst),tone[worst],false) : muted(known?text:'—');
  const followUps=followUpFindings(run).length;
  if (!extra && !run.unresolved && !followUps) return total;
  return h('div','run-evidence',total,extra && h('small','',fmt(run.unsavedFindings)+' more'),
    run.unresolved>0 && h('small','',fmt(run.unresolved)+' unconfirmed'),
    followUps>0 && h('small','inline',icon('lock',12),fmt(followUps)+(followUps===1?' follow-up':' follow-ups')));
}

export function reviewTable(runs,ctx,latest = ctx?.system.pullStatus === true ? latestSet(ctx) : null,followUps) {
  const rows = runs.map(run => {
    const marked=followUps?.get(run);
    const label = run.repo + ' ' + runName(run);
    const link = anchor(runPath(run),[label,reviewTitle(run)],'row-link');
    const view = h('a',{class:'icon-button',href:'#/'+runPath(run),'aria-label':'View '+label},h('span','','View'),icon('right'));
    rememberList(ctx,run,[link,view]);
    return [
      h('div', 'run-label', h('span', 'mini-icon', icon(run.number ? 'reviews' : 'map')),
        h('div', 'stack',
          link,
          marked && h('small','marked-finding',marked[0].title),
          h('small', 'inline', run.number ? (run.panel ? 'Panel' : capitalize(run.depth)) : 'Index',
            run.head && h('span', 'inline', icon('commit', 13), hash(run.head)),pullLabel(run,latest)))),
      runState(run,latest && run.number>0 && !latest.has(run)),
      findingCount(run,marked),
      runDuration(run,ctx), relative(run.createdAt),
      canDelete(ctx,run) ? h('div','run-actions',deleteButton(ctx,run),view) : view
    ];
  });
  return table(['Run', 'Status', followUps?'Follow-ups':'Findings', 'Duration', 'Requested', ''], rows, 'runs-table');
}
