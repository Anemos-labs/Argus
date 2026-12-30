import {h, svg, icon, anchor, button, modal, select, fmt, duration, date, hash, capitalize, badge} from './ui.js';
import {activeSeconds, attemptsFor, usageSummary, revisionID, dollars} from './usage.js';
import {queueTime} from './live.js';

const count=(n,label)=>fmt(n)+' '+label+(n===1?'':'s');
const time=n=>n>0 && n<1 ? '<1s' : duration(n);
const ref=r=>r.repo+' #'+r.number;
const order=[
  ['attempts','Most attempts'],['repeats','Most reruns'],['seconds','Most active time'],
  ['turns','Most provider turns'],['tokens','Most tokens'],['cost','Highest reported cost']
];
const fields=[
  ['seconds','Active time',time],['turns','Provider turns',fmt],
  ['tokens','Tokens',fmt],['cost','Reported USD',dollars]
];

function timingBar(seconds,longest) {
  if (!longest || !Number.isFinite(seconds)) return null;
  return svg('svg',{viewBox:'0 0 100 4',class:'pr-time','aria-hidden':'true',preserveAspectRatio:'none'},
    svg('rect',{width:seconds/longest*100,height:4,rx:1,fill:'currentColor'}));
}

function totals(stats,compact=false,longest=0) {
  return fields.map(([key,name,format])=>{
    const value=stats[key];
    return h('span','pr-stat',h('span','pr-label',name),
      h('strong','',value ? format(value.total) : '—'),
      key==='seconds' && timingBar(value?.total,longest),
      value && value.count<stats.attempts && h('small','',
        compact?'Partial':fmt(value.count)+' of '+fmt(stats.attempts)+' reported'));
  });
}

function showHistory(runs,current) {
  const stats=usageSummary(runs);
  const known=new Set();
  const again=new Set();
  // A rerun is the newer of two retained attempts on the same head, base
  // and target branch. A changed target or an unknown base is not a match.
  for (const run of runs.slice().reverse()) {
    const key=revisionID(run);
    if (!key) continue;
    if (known.has(key)) again.add(run.id);
    known.add(key);
  }
  const entries=h('ol',{class:'pr-attempts','aria-label':'Finished attempts'});
  const summary=h('div','pr-usage-summary',
    h('strong','',ref(runs[0])),
    h('div','inline',[count(stats.attempts,'attempt'),count(known.size,'known revision'),
      count(stats.repeats,'rerun'),stats.unknown>0 && fmt(stats.unknown)+' unknown'].filter(Boolean).join(' · ')),
    h('div','pr-totals',totals(stats)),
    h('p','','Reruns use the same head, base and target branch. Active time excludes queue wait. ',
      'Bars compare each attempt with the longest one. Totals use reported values before rounding. Subscription quota has no dollar estimate.'));
  const longest=Math.max(...runs.map(activeSeconds));
  const dialog=modal('PR usage',h('div','dialog-content',summary,entries),'pr-usage-dialog');
  const dismiss=()=>dialog.close();
  window.addEventListener('hashchange',dismiss);
  dialog.addEventListener('close',()=>window.removeEventListener('hashchange',dismiss),{once:true});
  for (const run of runs) {
    const wait=queueTime(run);
    const report=run.id===current ? badge('This report','blue',false) :
      anchor('reviews/'+encodeURIComponent(run.id),'Open report','text-link','right');
    const status=run.status==='completed' ? badge('Completed','green') :
      badge(capitalize(run.status || 'Unknown'),run.status==='failed'?'red':'amber');
    const info=[
      run.startedAt && (run.models?.length?'Heimdallm':'Astra'),
      wait && 'Queue '+wait,
      run.coverage?.started>0 && fmt(run.coverage.started)+(run.coverage.started===1?' pass':' passes'),
      run.coverage?.paths>0 && Number.isSafeInteger(run.coverage.verified) &&
        fmt(run.coverage.verified)+' of '+count(run.coverage.paths,'file')+' verified'
    ].filter(Boolean);
    entries.append(h('li','',
      h('div','pr-attempt-head',h('div','inline',status,again.has(run.id) && badge('Rerun','amber',false),
        h('small','',date(run.finishedAt))),report),
      revisionID(run) ? h('div','pr-commits',h('span','','Head ',hash(run.head)),
        h('span','','Base ',hash(run.base)),h('bdi','',run.baseRef)) :
        h('small','','Revision unavailable'),
      h('p','',info.join(' · ')),h('div','pr-totals',totals(usageSummary([run]),false,longest))));
  }
}

export function attemptsButton(ctx,project,run) {
  if (!project || !run.number) return null;
  const runs=attemptsFor(ctx.runs,[project]).filter(r=>r.number===run.number);
  if (runs.length<2) return null;
  return button('PR usage · '+count(runs.length,'attempt'),()=>showHistory(runs,run.id),'clock','small');
}

function pullGroups(runs,projects) {
  const groups=new Map();
  for (const run of attemptsFor(runs,projects)) {
    const key=JSON.stringify([run.projectId,run.number]);
    if (!groups.has(key)) groups.set(key,[]);
    groups.get(key).push(run);
  }
  return [...groups.values()].map(items=>({items,stats:usageSummary(items)}));
}

export function prUsage(runs,projects,view) {
  const groups=pullGroups(runs,projects);
  if (!groups.length) return null;
  const state=view.usage ||= {sort:'attempts',page:0,filter:'all'};
  const perPage=6;
  const options=[
    ['all','All PRs',()=>true],
    ['multiple','Multiple attempts',stats=>stats.attempts>1],
    ['repeat','Same commits',stats=>stats.repeats>0]
  ];
  const update=(key,event)=>{
    state[key]=event.target.value;
    state.page=0;
    draw();
  };
  const filter=select('Filter PR usage',options.map(([key,label,accept])=>
    [key,label+' · '+fmt(groups.filter(g=>accept(g.stats)).length)]),state.filter,e=>update('filter',e));
  const sort=select('Sort PR usage',order,state.sort,e=>update('sort',e));
  const rows=h('div','pr-usage-rows');
  const pageLabel=h('span',{role:'status'});
  const change=n=>{
    state.page+=n;
    draw();
    rows.querySelector('button')?.focus();
  };
  const back=button('Previous page',()=>change(-1),'left','small');
  const next=button('Next page',()=>change(1),'right','small');
  const pages=h('div','pager',h('div','actions',back,next));
  const selection=h('section',{class:'panel pr-usage','aria-label':'PR usage'},
    h('div','panel-top',h('h2','','PR usage'),h('div','pr-usage-controls',filter,sort)),
    h('div','pr-usage-note',h('p','','Compare finished attempts in the console history. Reruns have identical commits and target branch. ',
      'Time bars are relative to the longest total in this selection. Partial totals include only reported measurements.'),pageLabel),
    h('div',{class:'pr-usage-labels','aria-hidden':'true'},'Pull request',
      h('span','pr-totals',fields.map(([,name])=>h('span','',name))),icon('right',15)),rows,pages);
  function draw() {
    const accept=options.find(([key])=>key===state.filter)[2];
    const rank=({stats})=>stats[state.sort]?.total ?? stats[state.sort] ?? -1;
    const list=groups.filter(g=>accept(g.stats)).sort((a,b)=>rank(b)-rank(a));
    const longest=Math.max(0,...list.map(g=>g.stats.seconds?.total || 0));
    const last=Math.max(0,Math.ceil(list.length/perPage)-1);
    state.page=Math.min(state.page,last);
    const offset=state.page*perPage;
    pages.hidden=last===0;
    back.disabled=state.page===0;
    next.disabled=state.page===last;
    pageLabel.textContent=list.length ? fmt(offset+1)+'–'+fmt(Math.min(list.length,offset+perPage))+' of '+count(list.length,'PR') : 'No matching PRs';
    rows.replaceChildren(...list.slice(offset,offset+perPage).map(({items,stats},i)=>
      h('button',{type:'button',class:'pr-usage-row',onclick:()=>showHistory(items),
        'aria-label':'Compare attempts for '+ref(items[0]),'aria-describedby':'pr-count-'+i+' pr-stats-'+i},
        h('span','pr-usage-id',h('strong','',ref(items[0])),
          h('small',{id:'pr-count-'+i},count(stats.attempts,'attempt'),
            stats.repeats>0 && [' · ',h('span','',count(stats.repeats,'rerun'))])),
        h('span',{class:'pr-totals',id:'pr-stats-'+i},totals(stats,true,longest)),icon('right',15))));
  }
  draw();
  return selection;
}
