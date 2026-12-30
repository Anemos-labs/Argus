import {h,svg,icon,duration,fmt} from './ui.js';

export const stageNames={
  access:'Checking access', fetch:'Fetching revisions', map:'Mapping code',
  inventory:'Planning review', search:'Selecting context', review:'Reviewing changes',
  synthesis:'Checking responses', verify:'Verifying results', publish:'Publishing results',
  finalize:'Finalizing the check'
};

const explanations={
  access:'Argus checks project access and whether this job can start.',
  fetch:'Argus checks access to the repository, then fetches and verifies the Git revisions.',
  map:'Argus maps dependencies to find related files and tests.',
  inventory:'Argus checks the full change list and the project’s requirements before review.',
  search:'Context selection includes looking up related code requested by reviewers. Search replies do not count as reviews.',
  review:'The review stage includes waiting for replies across all passes. Argus checks the evidence before verifying a file.',
  synthesis:'Argus checks the evidence in the reviewers’ replies.',
  verify:'Argus checks that the pull request, project and review context still match.',
  publish:'Argus sends the approved results to GitHub.',
  finalize:'Argus finishes the GitHub check, including checking discussions on completed reviews.'
};

const known=stage=>typeof stage==='string' && Object.hasOwn(stageNames,stage);
function elapsed(ms) {
  if (ms<1000) return ms===0?'<1 ms':fmt(ms)+' ms';
  if (ms<10000) return Math.round(ms/10)/100+'s';
  return duration(ms/1000);
}

// The current visit starts at the end of the last recorded interval.
// Require a complete breakdown before displaying proportions. Older runs
// have just the queue and review clocks, and cannot be reconstructed.
export function stageData(run) {
  const active=run.status==='running';
  const live=active && run.live;
  const rows=active?live?.stageTimes:run.stageTimes;
  if (!Array.isArray(rows) || rows[0]?.stage!=='access' || rows.length>Object.keys(stageNames).length ||
      run.status==='queued' || (active && (run.finishedAt || !known(live.stage)))) return null;
  const start=Date.parse(run.startedAt), end=Date.parse(active?live.since:run.finishedAt);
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

function stageRow({stage,visits},current) {
  const value=h('strong','');
  const bar=svg('rect',{height:6,rx:3});
  const element=h('div',{class:'stage-row','data-stage':stage},
    h('dt','',stageNames[stage],visits>1 && h('span','stage-visits',fmt(visits)+' rounds'),
      current===stage && h('span','stage-now','Now')),
    h('dd','',svg('svg',{'aria-hidden':'true',viewBox:'0 0 1000 6',preserveAspectRatio:'none'},bar),value));
  return {element,bar,value};
}

// Refresh times without rebuilding disclosure controls or announcing a
// changed accessible name every second. Counter updates never drive this clock.
const ticking=new WeakMap();
export function tickStageTimes(now,root) {
  for (const el of root.querySelectorAll('.stage-times')) ticking.get(el)?.(now);
}

export function stageBreakdown(ctx,run) {
  const data=stageData(run);
  if (!data || (data.current && ctx.failure)) return null;
  const {rows,start,end,current}=data;
  const id='stages-'+encodeURIComponent(run.id);
  const items=rows.map(row=>stageRow(row,current));
  const summary=h('span',{class:'stage-summary',id:id+'-summary'});
  const note=h('p','');
  const content=h('div',{id,class:'stage-body',hidden:ctx.view.timedRun!==run.id},
    h('dl','stage-chart',items.map(item=>item.element)),note,
    h('p','','Each stage includes all rounds. Parallel work counts once. Queue time is separate.'));
  const toggle=h('button',{class:'stage-toggle',type:'button','aria-label':'Stage times',
    'aria-controls':id,'aria-describedby':summary.id,'aria-expanded':String(!content.hidden),onclick:()=>{
      content.hidden=!content.hidden;
      ctx.view.timedRun=content.hidden?null:run.id;
      toggle.setAttribute('aria-expanded',String(!content.hidden));
    }},h('span','',icon('clock',15),'Stage times'),summary,icon('down',15));
  const panel=h('div',{class:'stage-times'+(current?'':' panel')},toggle,content);
  function refresh(now) {
    const extra=current?Math.max(0,now-end):0;
    const total=end-start+extra;
    let longest=0,index=-1;
    for (const [i,row] of rows.entries()) {
      const time=row.ms+(row.stage===current?extra:0);
      if (time>longest) {longest=time;index=i;}
      const {bar,value}=items[i];
      bar.setAttribute('width',total?Math.round(1000*time/total):0);
      const label=elapsed(time);
      if (value.textContent!==label) value.textContent=label;
    }
    items.forEach(({element},i)=>element.classList.toggle('longest',index===i));
    const stage=rows[index]?.stage;
    const text=stage?(current?'Longest so far':'Longest stage')+' · '+stageNames[stage]+' · '+elapsed(longest):'Under 1 ms';
    if (summary.textContent!==text) summary.textContent=text;
    const detail=stage?explanations[stage]:'';
    if (note.textContent!==detail) note.textContent=detail;
  }
  refresh(ctx.demo?ctx.data.sampledAt:Date.now());
  if (current && !ctx.demo) ticking.set(panel,refresh);
  return panel;
}
