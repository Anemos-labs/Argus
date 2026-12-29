import {h, anchor, button, heading, panel, badge, empty, note, field, select, table, muted, hash,
  date, fmt, pct, formDialog, toast, tokensPer, runtimeLabel, runtimeBadge} from './ui.js';

const sourceNames = {console:'Console', pilot:'Pilot', previous:'Previous', archive:'Archive', import:'Operator import'};
const source = item => sourceNames[item.source] || 'Unknown source';
const complete = item => item.planned > 0 && item.completed === item.planned && item.failed === 0;
const hasFailures = item => item.failed > 0 || item.configs?.some(config =>
  Object.values(config.failures || {}).some(n => n > 0));
const splits = item => [...(item.splits || [])].sort().join(' + ');
// The arm ID identifies a panel's instructions and map format. Depth,
// impact and team size alone are identical for D and every panel.
export const panelVariants = new Map([
  ['E',{name:'Independent panel'}],
  ['F',{name:'Explicit guidance',detail:'Clarifies supported inputs and which changed lines to cite. Uses the same map as E.'}],
  ['G',{name:'Balanced map',detail:'Uses a compact, balanced impact map with the original instructions from E.'}],
  ['H',{name:'Guidance + balanced map',detail:'Combines the instructions from F with the map from G.'}]
]);
const panelIDs = item => (item.configs || []).filter(c => panelVariants.has(c.id)).map(c => c.id);
// The original report format predates the runtime field and used Docker.
const runtime = item => item.runtime || 'docker';
function caption(item) {
  const ids = panelIDs(item);
  return date(item.generated_at) + ' · ' + item.id.slice(0,8) + ' · ' + source(item) + ' · ' +
    runtimeLabel(runtime(item)) + (ids.length ? ' · ' + ids.join(', ') + ' experimental' : '');
}
const imported = item => item.source === 'import';
const warning = () => note('Operator-supplied report. Its structure and arithmetic were checked. Its origin and execution are unverified.', 'amber');
const signed = n => (n > 0 ? '+' : '') + fmt(n);
const delta = (a,b,unit = ' pp') => Number.isFinite(a) && Number.isFinite(b) ?
  signed((b-a)*(unit === ' pp' ? 100 : 1)) + unit : '—';

// Keep state on the route. A polling refresh or a changed chart metric
// should restore the same tab. The bigger report tables render on demand.
export function evaluationTabs(prefix, title, state, sections) {
  const items = sections.filter(Boolean);
  const selected = Math.max(0,items.findIndex(item => item.key === state.tab));
  const tabs = items.map(({key,label,count,unit},i) => h('button',{
    type:'button', role:'tab', id:prefix + '-tab-' + key, 'aria-controls':prefix + '-panel-' + key,
    'aria-description':Number.isFinite(count) ? fmt(count) + ' ' + (unit || label.toLowerCase()) : null,
    onclick:() => activate(i,true), onkeydown:event => {
      const target = {ArrowLeft:(i+items.length-1)%items.length, ArrowRight:(i+1)%items.length,
        Home:0, End:items.length-1}[event.key];
      if (!Number.isInteger(target) || event.altKey || event.metaKey || event.ctrlKey) return;
      event.preventDefault();
      activate(target,true);
    }
  },label,Number.isFinite(count) && h('span',{'aria-hidden':'true'},fmt(count),unit && ' ' + unit)));
  const areas = items.map(({key},i) => h('div',{role:'tabpanel',id:prefix + '-panel-' + key,
    'aria-labelledby':tabs[i].id, tabindex:0, class:'evaluation-pane'}));
  function populate(index) {
    const area = areas[index];
    if (!area.childElementCount) area.append(h('div','evaluation-sections',items[index].content()));
  }
  function activate(index, focus) {
    state.tab = items[index].key;
    tabs.forEach((tab,i) => {
      tab.tabIndex = index === i ? 0 : -1;
      tab.setAttribute('aria-selected',String(index === i));
      areas[i].hidden = index !== i;
    });
    populate(index);
    if (focus) tabs[index].focus();
  }
  items.forEach(({eager},i) => { if (eager) populate(i); });
  activate(selected,false);
  return h('div','evaluation-tabs',h('div',{class:'evaluation-tablist',role:'tablist','aria-label':title},tabs),areas);
}

// A plan ID includes configuration choices and limits. A change of plan or
// harness may be worth inspecting, but it is not an isolated experiment.
function differences(a,b) {
  const fields = [['protocol','protocol'],['assessment','assessment'],['model','model'],['effort','effort'],['corpus','corpus']];
  const issues = fields.filter(([key]) => !a[key] || a[key] !== b[key]).map(([,name]) => name);
  if (!splits(a) || splits(a) !== splits(b)) issues.push('split');
  if (runtime(a) !== runtime(b) || !['docker','file-only','evidence-only'].includes(runtime(a))) issues.push('runtime');
  return issues;
}

function comparable(a, b) {
  return a.id === b.id && a.team === b.team && a.depth === b.depth && Boolean(a.impact) === Boolean(b.impact) &&
    a.planned === b.planned && a.planned_labels === b.planned_labels;
}

// Call out opposing movements only. Avoid ranking configurations, rounding
// an unavailable metric to zero, or interpreting a tiny displayed zero.
function tradeoffs(matches) {
  const changes = [];
  for (const [before,after] of matches) {
    const up = [], down = [];
    const measure = (a,b,scale,better,worse) => {
      if (!Number.isFinite(a) || !Number.isFinite(b) || Math.abs((b-a)*scale) < .005) return;
      if ((b-a)*scale > 0) up.push(better);
      else down.push(worse);
    };
    measure(before.f1,after.f1,100,'higher F1','lower F1');
    measure(before.recall,after.recall,100,'higher recall','lower recall');
    measure(before.clean_false_alarm_rate,after.clean_false_alarm_rate,-100,'lower false alarm rate','higher false alarm rate');
    measure(before.median_seconds,after.median_seconds,-1,'shorter median time','longer median time');
    measure(tokensPer(before,before.completed),tokensPer(after,after.completed),-1,'fewer tokens per review','more tokens per review');
    if (up.length && down.length) changes.push(h('li','',
      h('strong','',before.id),h('span','',up.join(', '),' · ',down.join(', '))));
  }
  return changes.length > 0 && h('div','evaluation-tradeoffs',
    h('h3','','Candidate trade-offs'),h('ul','',changes));
}

function compare(reference, candidate, running) {
  if (reference.id === candidate.id) return note('Choose two different evaluations.');
  if (running && [reference,candidate].some(row => row.source === 'console')) {
    return note('The current evaluation is changing. Select a finished report to compare.', 'amber');
  }
  if (!complete(reference) || !complete(candidate)) {
    return note('Comparison requires two complete evaluations. Inspect an incomplete report to see failed and remaining trials.', 'amber');
  }
  const incompatible = differences(reference, candidate);
  if (incompatible.length) return note('Differences are hidden because these fields differ or are missing — ' + incompatible.join(', ') + '.', 'amber');
  const matches = [];
  for (const before of reference.configs || []) {
    const after = candidate.configs?.find(other => comparable(before,other));
    if (after) matches.push([before,after]);
  }
  if (!matches.length) return note('No shared configuration has matching settings and planned case counts.', 'amber');
  return [
    (reference.plan_id !== candidate.plan_id || reference.sleipnir_version !== candidate.sleipnir_version) &&
      note('The plan or Sleipnir version changed. Budgets, timeouts or case selection may also differ.', 'amber'),
    tradeoffs(matches),
    table(['Configuration','Reference F1','Candidate F1','Δ F1','Δ Recall','Δ False alarms','Δ Median time','Δ Tokens / review'],
      matches.map(([a,b]) => [
        panelVariants.has(a.id) ? h('div','stack',h('strong','', a.id + ' · ' + panelVariants.get(a.id).name),h('small','amber','Experimental')) :
          h('strong', '', a.id + ' · ' + a.depth + (a.impact ? ' + map' : '')),
        pct(a.f1),pct(b.f1),delta(a.f1,b.f1),
        delta(a.recall,b.recall),delta(a.clean_false_alarm_rate,b.clean_false_alarm_rate),delta(a.median_seconds,b.median_seconds,' s'),
        delta(tokensPer(a,a.completed),tokensPer(b,b.completed),'')
      ]),'comparison-table'),
    h('p','panel-copy', 'Only matching configurations are shown. Changes are candidate minus reference, in percentage points, seconds or tokens per completed review. ',
      'Missing usage hides the token change. These comparisons are descriptive.')
  ];
}

function comparison(state, running) {
  const items = state.list.items;
  if (items.length < 2) return panel('Compare reports',null,
    empty('evaluations','Two reports needed','Compare complete reports from the same corpus and runtime. You can import existing summaries.'));
  const preferred = items.filter(item => complete(item) && !(running && item.source === 'console'));
  const candidate = items.find(row => row.id === state.candidate) || preferred[0] || items[0];
  const compatible = preferred.filter(item => item !== candidate && !differences(candidate,item).length);
  const reference = items.find(row => row.id === state.reference) ||
    compatible.find(item => item.configs?.some(a => candidate.configs?.some(b => comparable(a,b)))) ||
    compatible[0] || items.find(item => item !== candidate);
  const options = items.map(row => [row.id,caption(row)]);
  const result = h('div', 'comparison-result');
  const before = select('Reference evaluation',options,reference.id,render);
  const after = select('Candidate evaluation',options,candidate.id,render);
  const beforeInfo = h('div', 'inline');
  const afterInfo = h('div', 'inline');
  function describe(target, item) {
    target.replaceChildren(runtimeBadge(runtime(item)), muted(splits(item) || '—', ' · Corpus ', hash(item.corpus)));
  }
  function render() {
    state.reference = before.value;
    state.candidate = after.value;
    const a = items.find(item => item.id === state.reference);
    const b = items.find(item => item.id === state.candidate);
    describe(beforeInfo, a);
    describe(afterInfo, b);
    result.replaceChildren(h('div', 'comparison-result', (imported(a) || imported(b)) && warning(), compare(a,b,running)));
  }
  render();
  return panel('Compare reports', button('Swap reports',() => {
    [before.value,after.value] = [after.value,before.value];
    render();
  },'caret','small'),
    h('div','fields history-choices',
      h('div','stack',field('Reference',before),beforeInfo),h('div','stack',field('Candidate',after),afterInfo)),result);
}

function importDialog(ctx, state, refresh) {
  const maxBytes = state.list?.maxBytes || 4194304;
  formDialog('Import evaluation', [
    h('p','', 'Choose an aggregate Argus benchmark summary. Imports stay separate from the latest console run.'),
    field('Report file', h('input', {type:'file', name:'report', accept:'.json,application/json', required:true}),
      'Use summary.json up to ' + fmt(maxBytes/1048576) + ' MiB.'),
    h('small','', 'The archive keeps up to ' + fmt(state.list?.limit || 24) + ' reports. When full, a new report replaces the oldest one received.'),
    note('Choose only a benchmark summary you intend to store on this server. Raw outputs, fixture data and credentials do not belong here.', 'amber')
  ], 'Import report', async data => {
    const file = data.get('report');
    if (!file.size || file.size > maxBytes) throw new Error('Choose a non-empty report within the size limit.');
    const bytes = await file.arrayBuffer();
    let summary;
    try { summary = JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(bytes)); }
    catch { throw new Error('The file is not valid JSON.'); }
    if (!summary?.protocol || !summary.model || !summary.corpus || !summary.generated_at || !Array.isArray(summary.configs)) {
      throw new Error('Choose an Argus evaluation summary.json file.');
    }
    // Preserve the exact upload so duplicate fields and numeric precision
    // remain visible to the server's strict validator.
    const result = await ctx.post('evaluations/history',bytes);
    state.lastImport = result.id;
    state.candidate = result.id;
    state.reference = '';
    toast('Report saved to history');
    await refresh(result.id);
  });
}

function historyTable(state, inspect, running) {
  const list = state.list;
  const receipt = item => Date.parse(item.savedAt) || 0;
  const imports = list.items.filter(imported).sort((a,b) => receipt(b) - receipt(a));
  // Creation time belongs to the uploaded document. Use the server's
  // receipt time when available, including after another operator imports.
  const latest = imports[0]?.savedAt ? imports[0] : imports.find(item => item.id === state.lastImport) || imports[0];
  const filters = list.items.length > 1;
  const origin = select('Report source',[['','All sources'],['import','Imports'],['local','Local reports']],
    filters && state.origin || '',render);
  const status = select('Report status',[['','All statuses'],['complete','Complete'],['incomplete','Incomplete'],
    ['failures','With failed attempts']],
    filters && state.status || '',render);
  const tableArea = h('div','evaluation-history-list');
  const count = h('small',{role:'status'});
  const reset = button('Clear filters',() => {
    status.value = origin.value = '';
    render();
    origin.focus();
  },null,'small');
  function row(item) {
    const active = running && item.source === 'console';
    const experiments = panelIDs(item);
    const open = active ? anchor('evaluations','View live','text-link') : button('Inspect', () => inspect(item),'right','small');
    open.setAttribute('aria-description',caption(item));
    return [
      h('div', 'stack', h('strong','',date(item.generated_at)), muted(hash(item.id))),
      h('div', 'stack', h('span', imported(item) ? 'amber' : '', source(item)),
        h('small','',imported(item) ? 'Origin unverified' : item.retained ? 'Retained' : 'Current snapshot')),
      h('div', 'stack', item.model, h('small','', item.effort + ' · ' + (item.assessment || '—')),
        runtimeBadge(runtime(item))),
      h('div', 'stack', (item.configs || []).map(arm => arm.id).join(' / '), muted(splits(item) || '—'),
        experiments.length > 0 && h('small','amber',experiments.join(', ') + (experiments.length === 1 ? ' · Experimental panel' : ' · Experimental panels'))),
      h('div', 'stack', active ? badge('Running','blue') : complete(item) ? badge('Complete','green') : badge('Incomplete','amber'),
        h('small','',fmt(item.completed) + ' of ' + fmt(item.planned)),
        item.failed > 0 ? h('small','amber',fmt(item.failed) + ' failed') :
          hasFailures(item) && h('small','','Earlier attempts failed')),
      open
    ];
  }
  function render() {
    state.origin = origin.value;
    state.status = status.value;
    const filtered = list.items.filter(item => {
      if (state.origin && imported(item) !== (state.origin === 'import')) return false;
      if (state.status === 'failures') return hasFailures(item);
      return !state.status || complete(item) === (state.status === 'complete');
    });
    reset.hidden = !state.origin && !state.status;
    count.textContent = fmt(filtered.length) + ' of ' + fmt(list.items.length) + ' reports';
    tableArea.replaceChildren(filtered.length ?
      table(['Generated','Source','Model','Configurations','Trials',''],filtered.map(row),'history-table') :
      list.items.length ? empty('search','No matching reports','Clear filters to see all saved reports.') :
      empty('evaluations','No saved reports','You can import an existing summary. Evaluations are optional for pull request reviews.'));
  }
  render();
  const retained = list.items.filter(row=>row.retained).length;
  return panel('Saved reports', muted(fmt(retained) + ' / ' + fmt(list.limit) + ' retained'),
    latest && h('div','evaluation-import',
      h('div','stack',h('strong','',receipt(latest) ? 'Imported ' + date(latest.savedAt) :
        'Generated ' + date(latest.generated_at)),muted('Report ',hash(latest.id),' · Origin unverified')),
      button(receipt(latest) || latest.id === state.lastImport ? 'Open latest import' : 'Open imported report',
        () => inspect(latest),'right','small')),
    filters && h('div','filters evaluation-filters',origin,status,reset,count),tableArea);
}

export function historyPage(ctx, reportPanel) {
  const state = ctx.view.history ||= {};
  const frame = h('div','history-page');
  state.generation ||= 0;
  function focus(selector) {
    if (!frame.isConnected) return;
    const target = frame.querySelector(selector);
    if (target?.matches('h1')) target.tabIndex = -1;
    target?.focus({preventScroll:true});
    window.scrollTo(0,0);
  }

  function show() {
    const content = [];
    const active = ctx.system.benchmarkRunning;
    if (state.report) {
      const {item, summary} = state.report;
      content.push(button('Evaluation history', () => {
        state.report = null;
        show();
        focus('[aria-selected="true"]');
      }, 'left','quiet'),
      heading('Saved evaluation', caption(item), state.list.items.length > 1 && button('Compare this run', () => {
        state.candidate = item.id;
        state.reference = '';
        state.tab = 'compare';
        state.report = null;
        show();
        focus('[aria-selected="true"]');
      }, 'evaluations')),
      imported(item) && warning(),
      h('div','map-meta inline',item.protocol, ' · ',item.assessment, ' · ',splits(item), ' · Plan ',hash(item.plan_id)),
      reportPanel(ctx,summary));
    } else {
      content.push(anchor('evaluations','Current evaluation','back','left'),
        heading('Evaluation history','Inspect saved summaries or compare two completed reports.',
          button('Refresh history', () => refresh(), 'refresh'),
          button('Import report', () => importDialog(ctx, state, refresh),'plus','primary')));
      if (state.error) content.push(note(state.error,'red'));
      if (state.loading) content.push(h('p', {role:'status',class:'muted'},'Loading evaluations…'));
      else if (state.list) {
        if (state.list.skipped) content.push(note(fmt(state.list.skipped) +
          (state.list.skipped === 1 ? ' report' : ' reports') + ' could not be validated or loaded.', 'amber'));
        content.push(evaluationTabs('evaluation-history','Evaluation history',state,[
          {key:'saved',label:'Saved reports',count:state.list.items.length,eager:true,
            content:() => historyTable(state,inspect,active)},
          {key:'compare',label:'Compare reports',content:() => comparison(state,active)}
        ]));
      }
    }
    frame.replaceChildren(h('div','history-page',content));
  }

  async function inspect(item) {
    const current = ++state.generation;
    state.loading = true;
    state.error = '';
    show();
    try {
      const summary = await ctx.get('evaluations/history/' + encodeURIComponent(item.id));
      if (current !== state.generation) return;
      state.report = {item,summary};
      ctx.view.metric = ctx.view.split = ctx.view.language = ctx.view.suite = ctx.view.paired = '';
      ctx.view.reportTabs = {};
      ctx.view.showCounts = false;
    } catch (err) {
      if (current === state.generation) state.error = err.message;
    } finally {
      if (current === state.generation) {
        state.loading = false;
        show();
        if (state.report) focus('h1');
      }
    }
  }

  async function refresh(openID) {
    const current = ++state.generation;
    state.loading = true;
    state.error = '';
    show();
    try {
      const list = await ctx.get('evaluations/history');
      if (current !== state.generation) return;
      list.items ||= [];
      state.list = list;
      if (openID) {
        const item = list.items.find(item=>item.id === openID);
        if (item && !(ctx.system.benchmarkRunning && item.source === 'console')) await inspect(item);
      }
    } catch (err) {
      if (current === state.generation) state.error = err.message;
    } finally {
      if (current === state.generation) {
        state.loading = false;
        show();
      }
    }
  }

  const revision = [ctx.system.benchmarkRunning,ctx.data.evaluations?.generated_at].join('/');
  if (!state.report && (!state.list || state.revision !== revision || state.loading)) {
    state.revision = revision;
    refresh();
  } else show();
  return frame;
}
