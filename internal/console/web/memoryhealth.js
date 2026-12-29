import {h, svg, button, select, fmt} from './ui.js';

const day = 86_400_000_000_000n;
const week = 7n * day;
const ranges = [
  ['withinDay', 'Within 24 h'], ['oneToSevenDays', '1–7 days'],
  ['sevenToThirtyDays', '7–30 days'], ['overThirtyDays', 'Over 30 days'], ['unknown', 'Unknown']
];

// Keep the server's RFC3339Nano precision. Millisecond rounding can put a
// note on the wrong side of a window or a reminder boundary.
export function instant(value) {
  const parts = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)$/.exec(value);
  if (!parts || parts[1].startsWith('0001-')) return null;
  const ms = Date.parse(parts[1] + parts[3]);
  return Number.isFinite(ms) ? BigInt(ms) * 1_000_000n + BigInt((parts[2] || '').padEnd(9, '0')) : null;
}

function range(start, end) {
  if (start === null || end === null || end < start) return 'unknown';
  const span = end - start;
  return span <= day ? 'withinDay' : span <= week ? 'oneToSevenDays' :
    span <= 30n * day ? 'sevenToThirtyDays' : 'overThirtyDays';
}

// Mirror memory.Health and ExplainHealth for list membership at the same
// observation time. A note can be due for both verification and renewal.
function classify(entry, now) {
  const confirmed = instant(entry.confirmedAt);
  const verified = instant(entry.verifiedAt);
  const expiry = instant(entry.expiresAt);
  const status = expiry === null || expiry <= now ? 'expired' : entry.status;
  const keys = new Set();
  if (status === 'expired') keys.add('expired');
  if (status === 'stale' && !entry.org) keys.add(verified === null ?
    'unavailableAtFirstCheck' : 'changedOrUnavailableAfterPin');
  if (status === 'active') {
    if (!entry.org && (verified === null || now - verified >= week)) keys.add('due');
    if (expiry - now <= week && (confirmed === null || expiry - now <= (expiry - confirmed) / 4n)) keys.add('soon');
  }
  if (keys.size) keys.add('attention');
  keys.add('confirmationAge.' + range(confirmed, now));
  if (status === 'active') keys.add('activeExpiry.' + range(now, expiry));
  return {scope:entry.org ? 'policies' : 'project', keys};
}

export function memoryHealth(ctx, project, {status, search, list, filter}) {
  const data = project.memoryBreakdown;
  const now = instant(project.memoryHealthAsOf);
  const entries = project.memories || [];
  if (!entries.length || !data?.project || !data.policies || now === null) {
    return {element:null, matches:() => true, sync:() => {}};
  }

  const rows = new Map(entries.map(e => [e, classify(e, now)]));
  if (ctx.view.memoryHealth?.project !== project.id) {
    ctx.view.memoryHealth = {project:project.id, scope:'all', metric:'activeExpiry', selected:''};
  }
  const view = ctx.view.memoryHealth;
  const inScope = row => view.scope === 'all' || view.scope === row.scope;
  const matches = entry => inScope(rows.get(entry)) && (!view.selected || rows.get(entry).keys.has(view.selected));
  const total = group => group.active + group.pending + group.stale + group.expired;
  const scope = select('Memory scope', [['all','All scopes · ' + fmt(entries.length)],
    ['project','Project notes · ' + fmt(total(data.project))],
    ['policies','Organization policies · ' + fmt(total(data.policies))]], view.scope,
    () => {view.scope = scope.value; view.selected = ''; draw(); filter();});
  const metrics = [['activeExpiry','Active expiry'], ['confirmationAge','Confirmation age']].map(([key, label]) =>
    h('button', {type:'button', 'data-metric':key, onclick:() => {
      if (view.metric === key) return;
      view.metric = key;
      if (view.selected.includes('.')) view.selected = '';
      draw();
      filter();
    }}, label));
  const chart = h('div', 'mh-chart');
  const attention = h('div', 'mh-attention');
  const timingHint = h('small', '');
  const reminderHint = h('small', '');
  const results = h('small', {role:'status'});
  list.id = 'memory-results';
  const jump = button('Go to list', () => {
    list.scrollIntoView({block:'start'});
    list.querySelector('summary')?.focus();
  }, null, 'small');
  jump.setAttribute('aria-controls', list.id);
  const clear = button('Clear filters', () => {
    view.scope = scope.value = 'all';
    view.selected = status.value = search.value = '';
    draw();
    filter();
    scope.focus();
  }, null, 'small quiet');

  const controls = new Map();
  function draw() {
    controls.clear();
    const groups = view.scope === 'all' ? [data.project, data.policies] : [data[view.scope]];
    const counts = new Map();
    for (const row of rows.values()) {
      if (inScope(row)) for (const key of row.keys) counts.set(key, (counts.get(key) || 0) + 1);
    }
    function choice(key, label, count = counts.get(key) || 0, track) {
      const control = h('button', {type:'button', class:'mh-choice', 'aria-controls':list.id,
        disabled:!count || counts.get(key) !== count,
        onclick:() => {view.selected = view.selected === key ? '' : key; filter();}},
      h('span', '', label), track, h('strong', '', fmt(count)));
      controls.set(key, control);
      return control;
    }
    for (const control of metrics) control.setAttribute('aria-pressed', String(control.dataset.metric === view.metric));
    const age = view.metric === 'confirmationAge';
    const size = groups.reduce((n, g) => n + (age ? total(g) : g.active), 0);
    chart.classList.toggle('mh-age', age);
    chart.replaceChildren(timingHint, ...ranges.flatMap(([key, label]) => {
      const count = groups.reduce((n, g) => n + g[view.metric][key], 0);
      if (key === 'unknown' && !count) return [];
      const bar = svg('svg', {width:'100%', height:5, 'aria-hidden':'true'},
        svg('rect', {width:(size ? count / size * 100 : 0) + '%', height:5, rx:2.5}));
      return choice(view.metric + '.' + key, label, count, bar);
    }));
    const reasons = view.scope === 'policies' ? {} : data.staleReasons;
    const actions = [
      ['unavailableAtFirstCheck', 'Stale · evidence unavailable at first check'],
      ['changedOrUnavailableAfterPin', 'Stale · evidence changed or unavailable after verification'],
      ['expired', 'Expired'], ['due', 'Evidence check due'], ['soon', 'Expiring soon']
    ];
    attention.replaceChildren(choice('attention', 'Needs attention'), reminderHint,
      ...actions.filter(([key]) => counts.has(key)).map(([key, label]) => choice(key, label, reasons?.[key])));
    if (view.selected && controls.get(view.selected)?.disabled !== false) view.selected = '';
  }

  function sync(count) {
    for (const [key, control] of controls) control.setAttribute('aria-pressed', String(key === view.selected));
    timingHint.textContent = view.selected === 'confirmationAge.unknown' ?
      'The confirmation date is missing or later than this snapshot.' :
      (view.metric === 'confirmationAge' ? 'Time since human confirmation for all statuses.' : 'Time left for active entries.') +
      ' Ranges include the upper limit.';
    reminderHint.textContent = view.selected === 'soon' ?
      'Renewal reminders start in the final quarter of the confirmation period, up to 7 days before expiry.' :
      view.selected === 'due' ? 'Last verified at least 7 days ago or no verification on record.' :
      controls.get('attention').disabled ? 'No overdue checks, stale notes or renewals due.' :
      'Each entry counts once, even with two reminders.';
    results.textContent = 'Showing ' + fmt(count) + ' of ' + fmt(entries.length);
    clear.disabled = !(view.selected || view.scope !== 'all' || status.value || search.value);
    jump.disabled = !count;
  }
  draw();
  const element = h('section', {class:'panel memory-health', 'aria-label':'Memory health'},
    h('div', 'mh-head', h('h2', '', 'Memory health'), scope),
    h('div', 'mh-grid', h('div', '', h('div', {class:'mh-metrics', role:'group', 'aria-label':'Timing'}, metrics), chart), attention),
    h('div', 'mh-foot', results, clear, jump));
  return {element, matches, sync};
}
