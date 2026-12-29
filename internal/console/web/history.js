import {h, anchor, button, heading, panel, badge, empty, note, field, select, table, muted, hash,
  date, fmt, pct, formDialog, toast, tokensPer, runtimeLabel, runtimeBadge} from './ui.js';

const sourceNames = {console:'Console', pilot:'Pilot', previous:'Previous', archive:'Archive', import:'Operator import'};
const source = item => sourceNames[item.source] || 'Unknown source';
const complete = item => item.planned > 0 && item.completed === item.planned && item.failed === 0;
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
    table(['Configuration','Reference F1','Candidate F1','ΔF1','ΔRecall','ΔFalse alarms','ΔMedian time','ΔTokens / review'],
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
  if (items.length < 2) return null;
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
  return panel('Compare reports', null,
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
    state.candidate = result.id;
    state.reference = '';
    toast('Report saved to history');
    await refresh(result.id);
  });
}

function historyTable(state, inspect, running) {
  const list = state.list;
  const rows = list.items.map(item => {
    const active = running && item.source === 'console';
    const experiments = panelIDs(item);
    return [
      h('div', 'stack', h('strong','',date(item.generated_at)), muted(hash(item.id))),
      h('div', 'stack', h('span', imported(item) ? 'amber' : '', source(item)),
        h('small','',imported(item) ? 'Origin unverified' : item.retained ? 'Retained' : 'Current snapshot')),
      h('div', 'stack', item.model, h('small','', item.effort + ' · ' + (item.assessment || '—')),
        runtimeBadge(runtime(item))),
      h('div', 'stack', (item.configs || []).map(arm => arm.id).join(' / '), muted(splits(item) || '—'),
        experiments.length > 0 && h('small','amber',experiments.join(', ') + (experiments.length === 1 ? ' · Experimental panel' : ' · Experimental panels'))),
      h('div', 'stack', active ? badge('Running','blue') : complete(item) ? badge('Complete','green') : badge('Incomplete','amber'),
        h('small','',fmt(item.completed) + ' of ' + fmt(item.planned))),
      active ? anchor('evaluations','View live','text-link') : button('Inspect', () => inspect(item),'right','small')
    ];
  });
  const retained = list.items.filter(row=>row.retained).length;
  return panel('Saved reports', muted(fmt(retained) + ' / ' + fmt(list.limit) + ' retained'),
    rows.length ? table(['Generated','Source','Model','Configurations','Trials',''],rows,'history-table') :
      empty('evaluations','No saved reports','Start an evaluation or import a summary to compare results here.'));
}

export function historyPage(ctx, reportPanel) {
  const state = ctx.view.history ||= {};
  const frame = h('div','history-page');
  state.generation ||= 0;

  function show() {
    const content = [];
    const active = ctx.system.benchmarkRunning;
    if (state.report) {
      const {item, summary} = state.report;
      content.push(button('Evaluation history', () => {
        state.report = null;
        show();
        window.scrollTo(0,0);
      }, 'left','quiet'),
      heading('Saved evaluation', caption(item), state.list.items.length > 1 && button('Compare this run', () => {
        state.candidate = item.id;
        state.reference = '';
        state.report = null;
        show();
        window.scrollTo(0,0);
      }, 'evaluations')),
      imported(item) && warning(),
      h('div','map-meta inline',item.protocol, ' · ',item.assessment, ' · ',splits(item), ' · Plan ',hash(item.plan_id)),
      reportPanel(ctx,summary));
    } else {
      content.push(anchor('evaluations','Current evaluation','back','left'),
        heading('Evaluation history','Inspect saved reports and compare matching configurations.',
          button('Refresh history', () => refresh(), 'refresh'),
          button('Import report', () => importDialog(ctx, state, refresh),'plus','primary')));
      if (state.error) content.push(note(state.error,'red'));
      if (state.loading) content.push(h('p', {role:'status',class:'muted'},'Loading evaluations…'));
      else if (state.list) {
        if (state.list.skipped) content.push(note(fmt(state.list.skipped) +
          (state.list.skipped === 1 ? ' report' : ' reports') + ' could not be validated or loaded.', 'amber'));
        content.push(comparison(state,active),historyTable(state,inspect,active));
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
      if (frame.isConnected) window.scrollTo(0,0);
    } catch (err) {
      if (current === state.generation) state.error = err.message;
    } finally {
      if (current === state.generation) {
        state.loading = false;
        show();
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
