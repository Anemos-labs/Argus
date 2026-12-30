import {h,svg,icon,duration,fmt,anchor} from './ui.js';
import {stageNames,stageReference,stageData} from './stagehistory.js';

export const explanations={
  access:'Argus checks whether the job can start.',
  github:'Argus checks repository access and the selected revision with GitHub.',
  checkout:'Git fetches and verifies the requested commits in a temporary workspace.',
  fetch:'Older runs counted GitHub setup and fetching commits together.',
  map:'Argus follows dependencies to find related files and tests.',
  inventory:'Argus checks the full change list and the project’s requirements before review.',
  search:'Context selection includes looking up related code requested by reviewers. Search replies do not count as reviews.',
  review:'The review stage includes waiting for replies across all passes. Argus checks the evidence before verifying a file.',
  synthesis:'Argus checks the evidence in the reviewers’ replies.',
  verify:'Argus checks that the pull request, project and review context still match.',
  publish:'Argus sends the approved results to GitHub.',
  finalize:'Argus finishes the GitHub check, including checking discussions on completed reviews.'
};

export function elapsed(ms) {
  if (ms<1000) return ms<1?'<1 ms':fmt(ms)+' ms';
  if (ms<60000) return fmt(ms/1000)+'s';
  return duration(ms/1000);
}

export function timedLink(run,label) {
  return anchor('reviews/'+encodeURIComponent(run.id)+'?timing=stages',label,'text-link');
}

function stageRow({stage,visits},current,reference) {
  const value=h('strong','');
  const bar=svg('rect',{height:6,rx:3});
  const prior=reference?.stages.get(stage);
  const count=reference?.matches.length;
  const then=reference && h('span','stage-then',prior?
    (count>1?'Median ':'Prior ')+elapsed(prior.median)+(prior.n<count?' · '+prior.n+'/'+count:''):'No prior time');
  const element=h('div',{class:'stage-row','data-stage':stage},
    h('dt','',stageNames[stage],visits>1 && h('span','stage-visits',fmt(visits)+' rounds'),
      current===stage && h('span','stage-now','Now')),
    h('dd','',svg('svg',{'aria-hidden':'true',viewBox:'0 0 1000 6',preserveAspectRatio:'none'},bar),value,then));
  return {element,bar,value,prior};
}

function referenceInfo(run,reference,current) {
  const {matches,last,active,queue}=reference;
  const single=matches.length===1;
  const earlier=matches[0].run;
  const heading=single ? timedLink(earlier,last?'Previous matching review of this PR':'Similar PR #'+earlier.number) :
    fmt(matches.length)+' similar PRs';
  const paths=n=>fmt(n)+(n===1?' file':' files');
  const scope=last ? paths(last.coverage.paths)+' then, '+paths(run.coverage.paths)+' now' :
    paths(run.coverage.paths)+' per review';
  const delta=h('strong','stage-delta');
  const focus=h('span','');
  const element=h('div',{class:'stage-reference',role:'group','aria-label':'Timing comparison'},
    h('div','',h('strong','',heading),h('span','',scope)),
    h('div','',delta,focus),
    queue && h('div','',h('strong','','Queue wait · '+elapsed(queue.now)),
      h('span','',(single?'Prior ':'Median ')+elapsed(queue.median))));
  function update(total,largest,stage) {
    const diff=total-active;
    const text=(current?'Active so far':'Active time')+' · '+elapsed(total);
    if (delta.textContent!==text) delta.textContent=text;
    const prior=(single?'Prior ':'Median ')+elapsed(active);
    let hint=prior;
    if (diff>0 || !current && diff<0) hint+=' · '+elapsed(Math.abs(diff))+(diff>0?' longer':' shorter');
    if (stage && largest>0) hint+='. Largest increase · '+stageNames[stage]+' (+'+elapsed(largest)+')';
    if (focus.textContent!==hint) focus.textContent=hint;
  }
  return {element,update};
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
  const reference=stageReference(ctx,run,data);
  const comparison=reference && referenceInfo(run,reference,current);
  const items=rows.map(row=>stageRow(row,current,reference));
  const summary=h('span',{class:'stage-summary',id:id+'-summary'});
  const note=h('p','');
  const content=h('div',{id,class:'stage-body',hidden:ctx.view.timedRun!==run.id},
    comparison?.element,h('dl','stage-chart',items.map(item=>item.element)),note,
    h('p','','Each stage includes all rounds. Parallel work counts once. Queue time is separate.'),
    reference && h('p','','Matches use the same project, target branch, models, team size, depth, review mode and context options.',
      reference.matches.length>1 && ' One verified review per PR. Each median uses only reviews that recorded that stage.'));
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
    let longest=0,index=-1,increase=0,slower;
    for (const [i,row] of rows.entries()) {
      const time=row.ms+(row.stage===current?extra:0);
      if (time>longest) {longest=time;index=i;}
      const {bar,value,prior}=items[i];
      if (prior && time-prior.median>increase) {
        increase=time-prior.median;
        slower=row.stage;
      }
      bar.setAttribute('width',total?Math.round(1000*time/total):0);
      const label=elapsed(time);
      if (value.textContent!==label) value.textContent=label;
    }
    comparison?.update(total,increase,slower);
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
