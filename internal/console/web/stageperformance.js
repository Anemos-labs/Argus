import {date,fmt,h,icon,svg} from './ui.js';
import {stageNames,stageSeries,timedRuns} from './stagehistory.js';
import {elapsed,timedLink} from './stagetimes.js';

const count=n=>fmt(n)+(n===1?' review':' reviews');

// Show the actual reviews behind a long stage. There can be several
// attempts with the same PR number, so include the finish time and keep
// the link bound to the retained run ID.
function slowest(row,view) {
  const name=stageNames[row.stage];
  return h('div','stage-slowest',
    h('strong','',row.n>5?'5 slowest reviews for this stage':row.n===1?'Review details':'Reviews from slowest to fastest'),
    h('ol',{'aria-label':'Longest times for '+name},row.values.slice(0,5).map(({run,ms,visits})=>{
      const finished=date(run.finishedAt);
      const link=timedLink(run,[h('bdi','',run.repo+' #'+run.number),h('span','',finished),
        h('strong','',elapsed(ms),visits>1 && ' · '+fmt(visits)+' rounds'),icon('right',14)]);
      link.addEventListener('click',()=>{view.sourceStage=row.stage;});
      return h('li','',link);
    })));
}

function timingRows(row,view,scale) {
  const {stage,n,median,p95}=row;
  const label=stageNames[stage];
  const id='stage-slowest-'+stage;
  const expanded=Boolean(view.expanded?.[stage]);
  const detail=h('tr',{class:'stage-extra',id,hidden:!expanded},
    h('td',{colspan:4},expanded && slowest(row,view)));
  const toggle=h('button',{class:'ops-stage-name',type:'button','aria-controls':id,
    'aria-expanded':String(expanded),'aria-label':'Reviews for '+label,
    onclick:()=>{
      detail.hidden=!detail.hidden;
      (view.expanded??={})[stage]=!detail.hidden;
      toggle.setAttribute('aria-expanded',String(!detail.hidden));
      if (!detail.hidden && !detail.firstChild.childElementCount) detail.firstChild.append(slowest(row,view));
    }},icon('down',16),label);
  const bar=(v,tone,y)=>svg('rect',{x:0,y,width:100*v/scale,height:4,class:tone,fill:'currentColor'});
  return [h('tr','',h('th',{scope:'row'},toggle,
    svg('svg',{viewBox:'0 0 100 11',preserveAspectRatio:'none','aria-hidden':'true'},
      bar(median,'amber',0),bar(p95,'blue',7))),
    h('td',{'data-label':'Reviews'},fmt(n)),
    h('td',{'data-label':'Median'},elapsed(median)),
    h('td',{'data-label':'P95'},elapsed(p95))),detail];
}

export function stagePerformance(runs,projects,view) {
  const sample=timedRuns(runs,projects);
  if (!sample.length) return null;
  const rows=stageSeries(sample);
  const lead=rows[0];
  const scale=Math.max(1,...rows.map(r=>Math.max(r.median,r.p95)));
  const content=h('div',{id:'stage-distribution',hidden:!view.stagesOpen},
    h('p','ops-stage-help','Select a stage to see its slowest reviews. Timings include all rounds of recorded, completed PR reviews. ',
      'P95 is the time by which 95% finished. For fewer than 20 reviews, it’s the longest time.',
      rows.some(row=>row.stage==='fetch') && ' Older reviews keep one combined time for GitHub setup and fetching commits.'),
    h('table',{class:'ops-table ops-stages','aria-label':'Completed review stages'},
      h('thead','',h('tr','',
        h('th',{scope:'col'},'Stage'),h('th',{scope:'col'},'Reviews'),
        h('th',{scope:'col'},h('span','dot amber'),' Median'),h('th',{scope:'col'},h('span','dot blue'),' P95'))),
      h('tbody','',rows.map(row=>timingRows(row,view,scale)))));
  const toggle=h('button',{class:'ops-stage-toggle',type:'button','aria-label':'Review stages',
    'aria-expanded':String(!content.hidden),'aria-controls':content.id,'aria-describedby':'stage-summary',onclick:()=>{
      content.hidden=!content.hidden;
      view.stagesOpen=!content.hidden;
      toggle.setAttribute('aria-expanded',String(!content.hidden));
    }},h('strong','',icon('clock',17),'Review stages'),
    h('span',{id:'stage-summary'},'Longest median · '+stageNames[lead.stage]+' · '+elapsed(lead.median)+' · '+count(lead.n)),icon('down',16));
  return h('section',{class:'panel ops-stage-panel','aria-label':'Review stages'},toggle,content);
}
