import {h, svg, heading, panel, empty, select, button, anchor, badge, icon, muted, fmt, pct, duration, date} from './ui.js';
import {dollars,percentiles} from './usage.js';
import {prUsage} from './prusage.js';
import {stagePerformance} from './stageperformance.js';

const outcomes = [
  ['completed','Completed','green'], ['partial','Partial','amber'], ['failed','Failed','red'],
  ['canceled','Canceled','orange'], ['skipped','Skipped','blue'], ['unavailable','Unavailable','neutral']
];
const conclusions = [
  ['success','Passed','green'], ['failure','Failed','red'],
  ['actionRequired','Action required','amber'], ['neutral','Neutral','blue'], ['canceled','Canceled','neutral']
];
const intervals = [['queue','Queue wait'],['execution','Active time'],['completion','End to end']];
const providers = [['astra','Astra'],['heimdallm','Heimdallm']];
const count = value => Number.isSafeInteger(value) && value >= 0;
const amount = value => Number.isFinite(value) && value >= 0;
const samples = n => fmt(n) + (n === 1 ? ' sample' : ' samples');
const own = (object,key) => object && Object.hasOwn(object,key) ? object[key] : null;

function elapsed(ms) {
  if (!amount(ms)) return '—';
  if (ms && ms < 1) return '<1 ms';
  if (ms < 1000) return fmt(ms) + ' ms';
  return ms < 60000 ? fmt(ms/1000) + ' s' : duration(ms/1000);
}

// The opt-in tour has its own example runs, abbreviated commits and no
// provider attribution. Live measurements always come from the service.
function sampleMeasurements(ctx) {
  const finished = ctx.runs.filter(r => r.number > 0 && r.finishedAt);
  const series = (runs,from,to) => {
    const values = runs.map(r => Date.parse(r[to])-Date.parse(r[from])).filter(amount);
    const {median,p95}=percentiles(values);
    return {samples:values.length,medianMs:median,p95Ms:p95};
  };
  function example(runs) {
    const done = runs.filter(r => r.status === 'completed');
    const statuses = Object.fromEntries(outcomes.map(([key]) => [key,runs.filter(r => r.status === key).length]));
    const checks = Object.fromEntries(conclusions.map(([key]) => {
      const status = ({actionRequired:'action_required',canceled:'cancelled'})[key] || key;
      return [key,runs.filter(r => r.gateConclusion === status).length];
    }));
    checks.reported = Object.values(checks).reduce((a,b) => a+b,0);
    return {attempts:runs.length,...statuses,checks,repeatAttempts:0,revisionSamples:0,
      queue:series(runs,'createdAt','startedAt'),completion:series(done,'createdAt','finishedAt'),
      execution:series(done,'startedAt','finishedAt')};
  }
  const all = example(finished);
  return {all,organizations:{[ctx.scope]:all},projects:Object.fromEntries(ctx.projects.map(p =>
    [p.id,example(finished.filter(r => r.projectId === p.id))]))};
}

// A missing selected scope must never fall back to a wider one. All numbers
// come from a single server response, including the percentile samples.
function valid(card,demo) {
  const totals = (data,fields,total) => count(total) && fields.every(([key]) => count(data?.[key])) &&
    fields.reduce((sum,[key]) => sum + data[key],0) === total;
  if (!totals(card,outcomes,card?.attempts) || !totals(card.checks,conclusions,card.checks?.reported) ||
      card.checks.reported > card.attempts || !count(card.revisionSamples) || card.revisionSamples > card.attempts ||
      !count(card.repeatAttempts) || card.repeatAttempts > card.revisionSamples) return false;
  for (const [key] of intervals) {
    const d = card[key];
    if (!count(d?.samples) || d.samples > (key === 'queue' ? card.attempts : card.completed) ||
        (d.samples ? !amount(d.medianMs) || !amount(d.p95Ms) : d.medianMs !== null || d.p95Ms !== null)) return false;
  }
  if (demo) return true;
  for (const [key] of providers) {
    const p = card.providers?.[key];
    if (!count(p?.started) || p.started > card.attempts || !count(p.usageSamples) ||
        !count(p.costSamples) || p.usageSamples > p.started || p.costSamples > p.started ||
        (p.usageSamples ? !count(p.inputTokens) || !count(p.outputTokens) : p.inputTokens !== null || p.outputTokens !== null) ||
        (p.costSamples ? !amount(p.costUsd) : p.costUsd !== null)) return false;
  }
  return true;
}

function counts(data,fields) {
  return h('dl','ops-counts',fields.map(([key,label,tone]) => h('div','',
    h('dt','',h('span','dot '+tone),label),h('dd','',fmt(data[key])))));
}

function overview(card) {
  let start = 0;
  const parts = outcomes.map(([key,,tone]) => {
    const x = start;
    start += card[key];
    return svg('rect',{x,y:0,width:card[key],height:1,class:tone,fill:'currentColor'});
  });
  const metric = (label,glyph,value,detail) => h('div','metric',
    h('dt','metric-label',icon(glyph,16),label),h('dd','',h('strong','',value),h('small','',detail)));
  return h('section',{class:'panel ops-summary','aria-label':'Review outcomes'},
    h('dl','ops-metrics',
      metric('Finished attempts','reviews',fmt(card.attempts),'All outcomes'),
      metric('Completion rate','check',pct(card.completed/card.attempts),fmt(card.completed)+' completed'),
      metric('Median total time','clock',elapsed(card.completion.medianMs),samples(card.completion.samples)),
      metric('Repeat attempts','refresh',card.revisionSamples ? fmt(card.repeatAttempts) : '—',
        card.revisionSamples ? 'Of '+fmt(card.revisionSamples)+' with revision data' : 'No full revisions')),
    h('div','ops-outcomes',
      svg('svg',{'aria-hidden':'true',viewBox:'0 0 '+card.attempts+' 1',preserveAspectRatio:'none'},parts),
      counts(card,outcomes),
      h('small','','Repeats count additional attempts for the same project, PR, head, base and target branch.')));
}

function timing(card) {
  const max = Math.max(1,...intervals.map(([key]) => card[key].p95Ms || 0));
  const marker = (label,tone) => h('span','inline',h('span','dot '+tone),label);
  const rows = intervals.map(([key,label]) => {
    const d = card[key];
    const bar = (value,tone,y) => svg('rect',{x:0,y,width:100*value/max,height:4,fill:'currentColor',class:tone});
    return h('div','ops-interval',
      h('dt','',label,h('small','',samples(d.samples))),
      h('dd','',h('span','ops-timing-values',
        h('span','',marker('Median','amber'),h('strong','',elapsed(d.medianMs))),
        h('span','',marker('P95','blue'),h('strong','',elapsed(d.p95Ms)))),
        d.samples > 0 && svg('svg',{'aria-hidden':'true',viewBox:'0 0 100 11',preserveAspectRatio:'none'},
          bar(d.medianMs,'amber',0),bar(d.p95Ms,'blue',7))));
  });
  return panel('Review timing',muted('P95 · 95th percentile'),h('dl','ops-intervals',rows),
    h('p','panel-copy','Queue wait covers started attempts. Active time and end-to-end time cover completed attempts. End-to-end time includes the wait.'));
}

function checks(card) {
  const {checks} = card;
  let start = 0;
  const parts = conclusions.filter(([key]) => checks[key]).map(([key,,tone]) => {
    const size = checks[key]*100/checks.reported;
    const offset = start;
    start += size;
    return svg('circle',{cx:56,cy:56,r:48,pathLength:100,fill:'none',stroke:'currentColor',class:tone,
      'stroke-width':10,'stroke-dasharray':size+' '+(100-size),'stroke-dashoffset':-offset,transform:'rotate(-90 56 56)'});
  });
  const chart = h('div','ops-ring',
    svg('svg',{viewBox:'0 0 112 112','aria-hidden':'true'},
      svg('circle',{cx:56,cy:56,r:48,fill:'none',class:'ops-track','stroke-width':10}),parts),
    h('div','',h('strong','',fmt(checks.reported)),h('small','','Reported')));
  return panel('GitHub checks',null,h('div','ops-checks',chart,counts(checks,conclusions)),
    h('p','panel-copy','Argus recorded check conclusions for ',fmt(checks.reported),' of ',fmt(card.attempts),
      ' attempts. A completed review can still have a failed check.'));
}

function usage(card) {
  const details = providers.map(([key,name]) => {
    const p = card.providers[key];
    const item = (label,value) => h('div','',h('dt','',label),h('dd','',value));
    const cost = dollars(p.costUsd);
    return h('section',{class:'ops-provider','aria-label':name},
      h('div','ops-provider-title',h('h3','inline',icon('engine',16),name),muted(fmt(p.started)+' started')),
      h('dl','',item('Input tokens',fmt(p.inputTokens)),item('Output tokens',fmt(p.outputTokens)),item('Reported cost',cost)),
      h('small','','Token samples ',fmt(p.usageSamples),' of ',fmt(p.started),' · Cost samples ',fmt(p.costSamples),' of ',fmt(p.started)));
  });
  return panel('Provider usage',null,h('div','ops-providers',details),
    h('p','panel-copy','Starts count dispatched reviews, even if they stop before a model call. Token and USD totals include reported samples only. A dash means no measurement was reported.'));
}

function comparison(view,projects,choose) {
  const entries = projects.map(project => {
    const card = own(view.result.projects,project.id);
    return {project,card:valid(card,view.demo) ? card : null};
  });
  const sort = select('Sort projects by',[
    ['attempts','Most attempts'],['failed','Most failures'],['median','Longest median time']
  ],view.sort || 'attempts',event => {
    view.sort = event.target.value;
    page(0);
  });
  const columns = ['Attempts','Completed','Failed','Samples','Median','P95'];
  const rows = h('tbody');
  const table = h('table',{class:'ops-table','aria-label':'Project comparison'},
    h('thead','',h('tr','',['Project',...columns].map(label => h('th',{scope:'col'},label)))),rows);
  const range = h('small',{role:'status'});
  const size = 5;
  const previous = button('Previous',() => page(view.offset-size),'left','small');
  const next = button('Next',() => page(view.offset+size),'right','small');
  previous.id = 'ops-previous';
  next.id = 'ops-next';
  function page(start) {
    const score = ({card}) => (sort.value === 'median' ? card?.completion.medianMs : card?.[sort.value]) ?? -1;
    entries.sort((a,b) => score(b)-score(a) || a.project.repo.localeCompare(b.project.repo));
    const offset = view.offset = Math.max(0,Math.min(start,Math.floor((entries.length-1)/size)*size));
    const end = Math.min(offset+size,entries.length);
    rows.replaceChildren(...entries.slice(offset,end).map(({project,card}) => {
      const values = [fmt(card?.attempts),fmt(card?.completed),fmt(card?.failed),fmt(card?.completion.samples),
        elapsed(card?.completion.medianMs),elapsed(card?.completion.p95Ms)];
      return h('tr','',h('th',{scope:'row'},h('button',{type:'button',class:'ops-project-link',
        'aria-label':'Open performance for '+project.repo,onclick:event => event.currentTarget.isConnected && choose(project.id)},
        h('bdi','',project.repo),icon('right',15))),
        values.map((value,i) => h('td',{'data-label':columns[i]},value)));
    }));
    range.textContent = (offset+1)+'–'+end+' of '+entries.length+' projects';
    const focused = document.activeElement;
    previous.disabled = offset === 0;
    next.disabled = end === entries.length;
    if (focused === next && next.disabled) previous.focus();
    if (focused === previous && previous.disabled) next.focus();
  }
  page(view.offset || 0);
  return panel('Project comparison',sort,
    h('p','ops-table-note','Samples, median and P95 use completed end-to-end times. Select a project for details.'),
    table,entries.length > size && h('div','pager',range,h('div','actions',previous,next)));
}

export function operations(ctx) {
  const caption = 'Finished PR attempts from the latest 200 retained jobs. Code maps and active jobs are excluded.';
  const route = location.hash;
  const projects = [...ctx.projects].sort((a,b) => a.repo.localeCompare(b.repo));
  // An organization can gain or lose projects while this page is open.
  // Keep measurements during a refresh only for the same set of projects.
  const group = JSON.stringify([ctx.demo,ctx.scope,projects.map(p => [p.id,p.repo])]);
  const previous = ctx.view.operations;
  const keep = previous?.scope === ctx.scope && previous?.demo === ctx.demo &&
    projects.some(p => p.id === previous.project);
  const view = ctx.view.operations = previous?.group === group ? previous :
    {group,demo:ctx.demo,scope:ctx.scope,project:keep ? previous.project : ''};
  if (ctx.demo) view.result ??= sampleMeasurements(ctx);
  const body = h('div','ops-body');
  const selected = () => body.isConnected && location.hash === route && ctx.view.operations === view;
  const label = ctx.scope ? 'All projects in ' + ctx.scope : 'All organizations';
  const project = select('Performance project',[['','All projects'],...projects.map(p => [p.id,p.repo])],view.project,event => {
    if (!selected()) return;
    view.project = event.target.value;
    delete view.usage;
    delete view.expanded;
    paint();
  });
  const refresh = button('Refresh performance',load,'refresh');
  refresh.id = 'ops-refresh';
  const scope = h('strong');
  const status = h('span',{class:'ops-status',role:'status'});
  const header = h('div','ops-controls',h('div','ops-scope',scope,status),h('div','ops-actions',
    h('span','select-frame',project),ctx.demo ? badge('Sample measurements','amber') : refresh));

  function message() {
    if (ctx.demo) {
      status.textContent = 'Built-in example reviews only.';
      return;
    }
    const busy = Boolean(view.request);
    refresh.disabled = busy || Boolean(ctx.failure);
    refresh.setAttribute('aria-busy',String(busy));
    body.setAttribute('aria-busy',String(busy));
    status.classList.toggle('amber',Boolean(ctx.failure || view.failed));
    if (ctx.failure || view.failed) {
      status.textContent = view.result ? 'Refresh failed. Showing earlier measurements.' : 'Could not load performance.';
    } else if (busy) {
      status.textContent = view.result ? 'Updating performance…' : 'Loading performance…';
    } else if (view.result?.sampleAt) {
      status.textContent = 'Latest finish across all projects · '+date(view.result.sampleAt);
    } else status.textContent = 'No finish time recorded';
  }
  function paint() {
    const focused = document.activeElement;
    const key = body.contains(focused) && (focused.id || focused.getAttribute('aria-label'));
    scope.textContent = projects.find(p => p.id === view.project)?.repo || label;
    message();
    const result = view.result;
    if (!result) {
      if (ctx.failure || view.failed) body.replaceChildren(panel(null,null,empty('warning','Measurements unavailable',
        'Check the connection, then refresh performance.')));
      return;
    }
    const card = view.project ? own(result.projects,view.project) :
      ctx.scope ? own(result.organizations,ctx.scope) : result.all;
    if (!valid(card,ctx.demo)) {
      body.replaceChildren(panel(null,null,empty('warning','Scope unavailable',
        'Refresh the project list and performance to load measurements for this selection.')));
    } else if (!card.attempts) {
      body.replaceChildren(panel(null,null,empty('reviews','No finished PR attempts',
        'This selection has no pull request attempts in the retained history.',anchor('reviews','View reviews','button'))));
    } else {
      body.replaceChildren(overview(card),h('div','ops-breakdown',timing(card),checks(card)),
        ctx.demo ? panel('Provider usage',null,h('p','panel-copy','Sample reviews have no provider measurements.')) : usage(card));
      const selectedProjects=projects.filter(p=>!view.project || p.id===view.project);
      const stages=stagePerformance(ctx.runs,selectedProjects,view);
      if (stages) body.insertBefore(stages,body.lastChild);
      const history=prUsage(ctx.runs,selectedProjects,view);
      if (history) body.append(history);
      if (!view.project && projects.length > 1) body.append(comparison(view,projects,id => {
        if (!selected()) return;
        view.project = project.value = id;
        delete view.usage;
        delete view.expanded;
        paint();
        project.focus({preventScroll:true});
        header.scrollIntoView({block:'start'});
      }));
    }
    if (key && !focused.isConnected) {
      const replacement = [...body.querySelectorAll('button,select')].find(el => el.id === key || el.getAttribute('aria-label') === key);
      replacement?.focus({preventScroll:true});
    }
    if (view.restoreTiming) queueMicrotask(()=>{
      if (!selected()) return;
      delete view.restoreTiming;
      const row=document.getElementById('stage-slowest-'+view.sourceStage);
      const target=row && !row.hidden && [...row.querySelectorAll('a')].find(el=>el.hash==='#/'+view.to) ||
        body.querySelector('.ops-stage-toggle') || project;
      if (document.activeElement===document.querySelector('main')) {
        target.focus({preventScroll:true});
        target.scrollIntoView({block:'center'});
      }
    });
  }
  async function load() {
    if (ctx.demo || !selected() || ctx.failure) return;
    // A 304 can rebuild this route during an outstanding read. Join that
    // same read, but start a new one for each replacement state snapshot.
    if (view.request?.snapshot !== ctx.data) view.request = {snapshot:ctx.data,promise:ctx.get('operations')};
    const request = view.request;
    view.failed = false;
    message();
    try {
      const result = await request.promise;
      if (!selected() || view.request !== request) return;
      if (!result || !result.organizations || !result.projects ||
          !(result.sampleAt === null || typeof result.sampleAt === 'string' && Number.isFinite(Date.parse(result.sampleAt)))) {
        throw new Error();
      }
      view.result = result;
      view.snapshot = ctx.data;
    } catch {
      if (!selected() || view.request !== request) return;
      view.failed = true;
    }
    view.request = null;
    paint();
  }
  if (ctx.failure) view.request = null;
  paint();
  if (!ctx.demo && !ctx.failure && (view.request || view.snapshot !== ctx.data || view.failed)) queueMicrotask(load);
  return [heading('Performance',caption),header,body];
}
