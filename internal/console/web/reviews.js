import {h, svg, icon, anchor, button, actions, heading, panel, badge, empty, note, select, table, eyebrow,
  muted, hash, capitalize, date, relative, fmt, duration, formDialog} from './ui.js';
import {connectButton, runControl, runDialog, reviewerAvailable, modelList} from './projects.js';
import {findingActions} from './feedback.js';
import {reviewDelta} from './reviewdelta.js';
import {projectNoteButton} from './knowledge.js';
import {reviewSafety, pendingSupply} from './revision.js';
import {serviceStatus} from './readiness.js';

const tone = {running:'blue', queued:'amber', completed:'green', failed:'red', partial:'amber',
  critical:'red', high:'orange', medium:'amber', low:'blue'};
const state = status => badge(capitalize(status), tone[status] || 'neutral');
const severity = ['critical','high','medium','low','other'];
const findingLevel = finding => severity.includes(finding.severity) ? finding.severity : 'other';
const groupFindings = runs => {
  const counts = {critical:0, high:0, medium:0, low:0, other:0};
  for (const run of runs) for (const finding of run.findings || []) counts[findingLevel(finding)]++;
  return counts;
};
const runPath = run => 'reviews/' + encodeURIComponent(run.id);
const running = run => run.status === 'running' || run.status === 'queued';
const elapsed = run => run.startedAt && (run.finishedAt || run.status === 'running') ?
  ((run.finishedAt ? Date.parse(run.finishedAt) : Date.now()) - Date.parse(run.startedAt)) / 1000 : NaN;
const runDuration = run => run.status === 'running' && run.startedAt ?
  h('time', {datetime:run.startedAt,'data-timer':true}, duration(elapsed(run))) : duration(elapsed(run));
const cost = run => run.models?.length ? (run.costUsd > 0 ? '$' + run.costUsd.toFixed(4) : '—') : 'Subscription · no estimate';
const runName = run => run.number ? '#' + run.number : 'Code map';
const localDay = ms => new Date(ms).toLocaleDateString(undefined, {month:'short', day:'numeric'});

function needsAttention(run) {
  return run.gateConclusion === 'failure' || run.gateConclusion === 'action_required' ||
    run.policyFailures?.length > 0 || pendingSupply(run);
}

// One PR can have many historical failures. The attention filter includes
// only a PR's latest retained run so a newer success clears the warning.
function latestFailures(runs) {
  const seen = new Set();
  return new Set(runs.filter(run => {
    const key = run.projectId + '#' + run.number;
    if (!run.number || seen.has(key)) return false;
    seen.add(key);
    return needsAttention(run);
  }).map(run => run.id));
}

function runState(run) {
  const label = {success:'Check passed', failure:'Check failed', action_required:'Action required', cancelled:'Check canceled'};
  const check = pendingSupply(run) ? 'Supply verification' : label[run.gateConclusion] ||
    (run.policyFailures?.length ? 'Safeguard failed' : '');
  return h('div', 'run-state', state(run.status), check && h('small', needsAttention(run) ? 'red' :
    run.gateConclusion === 'success' ? 'green' : 'muted', check));
}

function reviewTable(runs) {
  const rows = runs.map(run => {
    const findings = run.findings || [];
    const worst = severity.find(key => findings.some(f => findingLevel(f) === key));
    return [
      h('div', 'run-label', h('span', 'mini-icon', icon(run.number ? 'reviews' : 'map')),
        h('div', 'stack',
          anchor(runPath(run), run.repo + ' ' + runName(run), 'row-link'),
          h('small', 'inline', run.number ? (run.panel ? 'Panel' : capitalize(run.depth)) : 'Index',
            run.head && h('span', 'inline', icon('commit', 13), hash(run.head))))),
      runState(run),
      worst ? badge(fmt(findings.length) + ' · ' + capitalize(worst), tone[worst], false) :
        run.number && run.status === 'completed' ? muted('0') : muted('—'),
      runDuration(run), relative(run.createdAt),
      h('a', {class: 'icon-button', href: '#/' + runPath(run), 'aria-label': 'View ' + run.repo + ' ' + runName(run)}, icon('right'))
    ];
  });
  return table(['Run', 'Status', 'Findings', 'Duration', 'Requested', ''], rows, 'runs-table');
}

function attention(ctx) {
  const projects = ctx.projects.filter(p => p.memories?.some(m => ['stale','expired'].includes(m.status)));
  const due = ctx.projects.filter(p => p.memoryHealth?.verificationDue || p.memoryHealth?.expiringSoon);
  const failed = latestFailures(ctx.runs).size;
  if (!projects.length && !failed && !due.length) return null;
  return note(h('div', 'attention',
    failed > 0 && anchor('reviews?focus=attention', failed + (failed === 1 ? ' PR needs' : ' PRs need') +
      ' a merge check or safeguard review', 'text-link'),
    projects.length > 0 && anchor('memory/' + encodeURIComponent(projects[0].id),
      projects.length + (projects.length === 1 ? ' project has' : ' projects have') + ' stale or expired memory', 'text-link'),
    !projects.length && due.length > 0 && anchor('memory/' + encodeURIComponent(due[0].id),
      due.length + (due.length === 1 ? ' project needs' : ' projects need') + ' a memory check', 'text-link')
  ), failed ? 'red' : 'amber');
}

function teams(run) {
  const rows = run.teams || [];
  if (!rows.length) return null;
  return panel('Review teams', run.unresolved > 0 ? badge(fmt(run.unresolved) + ' unresolved','amber') : null,
    table(['Model and focus','Requested','Responded','Usable','Nominated','Corroborated','Input tokens','Response tokens','Cost'],
      rows.map(team => [
        h('div', 'stack', h('code','',team.model), h('small','',team.focus)),
        fmt(team.requested),fmt(team.responded),fmt(team.usable),fmt(team.nominated),fmt(team.corroborated),
        fmt(team.inputTokens),fmt(team.outputTokens),
        team.model?.startsWith('heimdallm/') ? (team.costUsd > 0 ? '$' + team.costUsd.toFixed(4) : '—') : 'Plan'
      ]), 'team-table'),
    h('p', 'panel-copy', 'Nominations are distinct suggestions before teams combine their results. Corroborated counts findings supported by a team member. Several teams can support the same finding. Plan usage has no dollar estimate.'));
}

function findingEvidence(finding) {
  const models = finding.supportingModels || [];
  if (!finding.confirms && !models.length) return null;
  return h('div', 'evidence-badges',
    finding.confirms > 0 && badge(fmt(finding.confirms) + (finding.confirms === 1 ? ' confirmation' : ' confirmations'), 'green', false),
    models.map(name => h('code', '', name)));
}

function onboarding(ctx) {
  const s = ctx.system;
  const available = !s.offline && s.github;
  const provider = !s.offline && (s.engine || s.heimdallm);
  const step = (done, glyph, title, desc) => h('li', '',
    h('div', 'mini-icon ' + (done ? 'green' : ''), icon(done ? 'check' : glyph, 18)),
    h('div', 'stack', h('strong', '', title), h('span', 'muted', desc)));
  return [
    heading('Security overview', 'Pull request reviews and project context across your workspace.'),
    h('section', 'intro',
      h('div', 'intro-content', eyebrow('Getting started'),
        h('h2', '', !s.github ? 'Connect your GitHub App' : available ? 'Choose a repository' : 'GitHub credentials saved'),
        h('p', '', !s.github ? s.setupLocked ? 'Ask the host admin to configure the App. Check Settings for host requirements and installation steps.' :
          s.offline ? 'You can save App credentials offline. The host admin must enable a live profile before adding repositories or running reviews.' :
          'Install the App on selected repositories, then save its credentials. You can start manual reviews without a public webhook.' :
          available ? 'Add a project to map its default branch. Review policies and project memory stay scoped to each repository.' :
          'This deployment is offline. Enable GitHub access on the host before adding repositories.'),
        actions(connectButton(ctx), button('Explore sample data', ctx.toggleDemo, 'eye'))),
      h('img', {src:'./illustration.svg', alt:''})),
    h('div', 'overview-grid',
      panel('Setup checklist', muted((Number(Boolean(s.github)) + Number(Boolean(provider))) + ' of 4'),
        h('ol', 'steps',
          step(s.github, 'key', 'Configure GitHub', s.setupLocked ? 'App credentials are managed by the host admin.' : 'Save the App ID, private key and webhook secret.'),
          step(false, 'projects', 'Add a project', 'Select a repository from the installation and build its code map.'),
          step(provider, 'engine', 'Check the review runtime', provider ? 'Local checks passed. A test run can verify provider access.' :
            'Ask the host admin to provision a dedicated provider login, then recheck in Settings.'),
          step(false, 'reviews', 'Test a manual review', 'Confirm a known pull request revision. Eligible reviews can publish to GitHub.'))),
      serviceStatus(ctx))];
}

function historyChart(runs, count) {
  const days = Array.from({length:count}, (_, i) => {
    const date = new Date();
    date.setHours(0, 0, 0, 0);
    date.setDate(date.getDate() - (count - i - 1));
    return {date, completed:0, incomplete:0, other:0};
  });
  const lookup = new Map(days.map(day => [day.date.toDateString(), day]));
  for (const run of runs) {
    const day = lookup.get(new Date(run.createdAt).toDateString());
    if (!day) continue;
    if (run.status === 'completed') day.completed++;
    else if (run.status === 'failed' || run.status === 'partial') day.incomplete++;
    else day.other++;
  }
  const keys = {completed:'Completed', incomplete:'Failed or partial', other:'Other'};
  const total = day => day.completed + day.incomplete + day.other;
  const top = Math.max(4, Math.ceil(Math.max(...days.map(total)) / 4) * 4);
  const description = day => localDay(day.date) + ' · ' + Object.keys(keys).map(key => day[key] + ' ' + keys[key].toLowerCase()).join(' · ');
  const caption = h('div', {class:'chart-caption', 'aria-live':'polite'}, description(days.at(-1)));
  const bars = days.map((day, index) => {
    let y = 120;
    const parts = Object.keys(keys).map(key => {
      const height = day[key] * 120 / top;
      y -= height;
      return svg('rect', {x:0, y, width:28, height, class:key});
    });
    const show = () => caption.textContent = description(day);
    const label = index % Math.ceil(count / 7) === 0;
    return h('button', {class:'bar', type:'button', 'aria-label':description(day), title:description(day),
      onfocus:show, onmouseenter:show, onclick:show},
      svg('svg', {'aria-hidden':'true', viewBox:'0 0 28 120', preserveAspectRatio:'none'}, parts),
      h('span', '', label ? count > 7 ? day.date.getDate() : day.date.toLocaleDateString(undefined, {weekday:'short'}) : ''));
  });
  return h('div', 'chart',
    h('div', 'chart-legend', Object.keys(keys).map(key => h('span', 'inline', h('i', 'dot ' + key), keys[key]))),
    h('div', 'plot',
      h('div', 'grid-lines', [4,3,2,1,0].map(n => h('div', '', fmt(top*n/4)))),
      h('div', 'bars', bars)),
    caption);
}

function breakdown(counts) {
  const total = Object.values(counts).reduce((a,b) => a + b, 0);
  let start = 0;
  const circles = severity.filter(level => counts[level] > 0).map(level => {
    const part = counts[level] * 100 / total;
    const size = part < 100 ? Math.max(part * 0.8, part - 1.4) : 100;
    const circle = svg('circle', {cx:60, cy:60, r:50, pathLength:100, fill:'none',
      'stroke-width':12, class:tone[level] || 'neutral', stroke:'currentColor',
      'stroke-dasharray':size + ' ' + (100-size), 'stroke-dashoffset': -start, transform:'rotate(-90 60 60)'});
    start += part;
    return circle;
  });
  return h('div', 'breakdown',
    h('div', 'donut', svg('svg', {viewBox:'0 0 120 120', 'aria-hidden':'true'},
      svg('circle', {cx:60, cy:60, r:50, fill:'none', 'stroke-width':12, class:'track'}), circles),
      h('div', '', h('strong', '', fmt(total)), muted('Findings'))),
    h('dl', 'distribution', severity.filter(level => level !== 'other' || counts.other).map(level =>
      h('div', '', h('dt', 'inline', h('span', 'dot ' + (tone[level] || 'neutral')), capitalize(level)),
        h('dd', '', fmt(counts[level]))))));
}

export function overview(ctx) {
  if (!ctx.projects.length && !ctx.runs.length && !ctx.demo) return onboarding(ctx);
  const range = ctx.view.days || 14;
  const start = new Date();
  start.setHours(0, 0, 0, 0);
  start.setDate(start.getDate()-range+1);
  const reviews = ctx.runs.filter(run => run.number && Date.parse(run.createdAt) >= start.getTime());
  const done = reviews.filter(run => run.status === 'completed');
  const counts = groupFindings(reviews);
  const elapsedTimes = done.map(elapsed).filter(t => Number.isFinite(t) && t >= 0).sort((a,b) => a-b);
  const half = Math.floor(elapsedTimes.length/2);
  const median = elapsedTimes.length % 2 ? elapsedTimes[half] : (elapsedTimes[half-1] + elapsedTimes[half])/2;
  const metric = (label, value, text, glyph) => h('div', 'metric',
    h('div', 'metric-label', icon(glyph, 16), label), h('strong', '', value), h('small', '', text));
  const active = ctx.runs.filter(r => r.status === 'running').length;
  const waiting = ctx.runs.filter(r => r.status === 'queued').length;
  return [
    heading('Security overview', (ctx.scope || 'All organizations') + ' · Retained review history',
      select('Date range', [[7,'Last 7 days'],[14,'Last 14 days'],[30,'Last 30 days']], range,
        event => ctx.update({days:Number(event.target.value)})), runControl(ctx)),
    (!(ctx.system.engine || ctx.system.heimdallm) || ctx.system.offline) && note(['Review engine unavailable. ', anchor('settings','View service status','text-link')], 'amber'),
    attention(ctx),
    h('section', {class:'metrics', 'aria-label':'Review metrics'},
      metric('PR reviews', fmt(reviews.length), fmt(done.length) + ' completed', 'reviews'),
      metric('Findings', fmt(Object.values(counts).reduce((a,b) => a+b, 0)), (counts.critical + counts.high) + ' critical or high', 'shield'),
      metric('Median time', duration(median), 'Completed reviews', 'clock'),
      metric('Live queue', fmt(active + waiting), active + ' running · ' + waiting + ' waiting', 'activity')),
    h('div', 'overview-grid',
      panel('Review activity', muted('By request date'), historyChart(reviews, range)),
      panel('Finding severity', null, breakdown(counts))),
    panel('Recent runs', anchor('reviews', 'View all', 'text-link'),
      ctx.runs.length ? reviewTable(ctx.runs.slice(0, 6)) :
        empty('reviews', 'No runs yet', 'Queue a review or build a code map from the Projects page.', anchor('projects','Open projects','button')))
  ];
}

export function reviews(ctx) {
  const view = ctx.view;
  const search = h('input', {type:'search', placeholder:'Repository, PR, commit, finding…', 'aria-label':'Search runs', value:view.query || ''});
  const stateFilter = select('Status', [['','All statuses'], ...['queued','running','completed','failed','partial','canceled','skipped'].map(x => [x,capitalize(x)])],
    view.status || '', event => { view.status = event.target.value; filter(); });
  const type = select('Run type', [['','All runs'],['review','PR reviews'],['map','Code maps']],
    view.type || '', event => { view.type = event.target.value; filter(); });
  const failed = latestFailures(ctx.runs);
  const focusOptions = [['','All outcomes'],['attention','Latest check issues'],['rules','Safeguard failures'],
    ['supply','Latest supply issues'],
    ['critical','High or critical'],['findings','Any findings']];
  if (!focusOptions.some(([key]) => key === view.focus)) view.focus = '';
  const outcome = select('Outcome',focusOptions,view.focus,event => {
    view.focus = event.target.value;
    history.replaceState(null,'','#/reviews' + (view.focus ? '?focus=' + view.focus : ''));
    filter();
  });
  function matches(run) {
    switch (view.focus) {
      case 'attention': return failed.has(run.id);
      case 'rules': return run.policyFailures?.length > 0 || pendingSupply(run);
      case 'supply': return failed.has(run.id) && pendingSupply(run);
      case 'critical': return run.findings?.some(f => ['high','critical'].includes(f.severity));
      case 'findings': return run.findings?.length > 0;
      default: return true;
    }
  }
  const list = h('div', '');
  const size = 15;
  function filter(page = 0) {
    view.query = search.value;
    const term = search.value.trim().toLowerCase();
    const items = ctx.runs.filter(run => matches(run) &&
      (!view.status || view.status === run.status) && (!view.type || (run.number ? 'review' : 'map') === view.type) &&
      [run.repo, runName(run), run.head, ...(run.findings || []).map(f => [f.title,f.path,f.category].join(' ')),
        ...(run.policyFailures || []).map(f => [f.name,f.path].join(' ')),
        ...(run.supplyChain || []).map(f => [f.name,f.path].join(' '))].join(' ').toLowerCase().includes(term));
    view.index = Math.min(Math.max(0, Math.ceil(items.length / size) - 1), page);
    const start = view.index * size;
    if (!items.length) {
      list.replaceChildren(ctx.runs.length ? empty('search', 'No matching runs', 'Try another search term or clear the filters.',
        button('Clear filters', () => {
          history.replaceState(null,'','#/reviews');
          ctx.update({query:'',status:'',type:'',focus:'',index:0});
        })) :
        empty('reviews', 'No runs yet', 'Your queued reviews, completed scans and code maps will appear here.'));
      return;
    }
    const previous = button('Previous', () => filter(view.index - 1), 'left', 'small');
    const next = button('Next', () => filter(view.index + 1), 'right', 'small');
    previous.disabled = !start;
    next.disabled = start + size >= items.length;
    list.replaceChildren(reviewTable(items.slice(start, start + size)), h('div', 'pager',
      muted((start + 1) + '–' + Math.min(start+size, items.length) + ' of ' + items.length + ' runs'),
      items.length > size && actions(previous, next)));
  }
  search.addEventListener('input', () => filter());
  filter(view.index);
  return [
    heading('Reviews', 'Follow the queue and inspect each pull request review or code map build.', runControl(ctx)),
    panel(null, null, h('div', 'filters', search, stateFilter, type, outcome), list)
  ];
}

function cancel(ctx, run) {
  formDialog('Cancel run?', h('p', '', 'Stop the current run for ', h('strong', '', run.repo + ' ' + runName(run)),
    '? Any comments already published on GitHub will remain.'), 'Cancel run',
    () => ctx.change('runs/' + encodeURIComponent(run.id) + '/cancel', {}, 'Cancellation requested'), {danger:true});
}

export function reviewDetail(ctx, id) {
  const run = ctx.runs.find(r => r.id === id);
  const back = anchor('reviews','All runs','back','left');
  if (!run) return [back, empty('search', 'Run unavailable', 'Check the selected organization and refresh the review list.')];
  const project = ctx.projects.find(p => p.id === run.projectId);
  const canRerun = !ctx.demo && ctx.system.github && !ctx.system.offline && project?.enabled && (!run.number || reviewerAvailable(ctx.system,project));
  const gitLink = run.number > 0 && /^[a-z0-9_.-]+\/[a-z0-9_.-]+$/i.test(run.repo) &&
    h('a', {href:'https://github.com/' + run.repo + '/pull/' + run.number, target:'_blank', rel:'noopener noreferrer', class:'button'}, 'GitHub', icon('external'));
  // Feedback addresses the stored finding index, even when display order differs.
  const findings = (run.findings || []).map((finding,index) => ({finding,index}))
    .sort((a,b) => severity.indexOf(findingLevel(a.finding)) - severity.indexOf(findingLevel(b.finding)));
  const comparison = reviewDelta(ctx,run);
  const item = (name, value) => h('div', 'setting', h('dt', '', name), h('dd', '', value));
  return [
    back,
    heading(run.repo + ' ' + runName(run), h('span', 'inline', state(run.status), 'Requested ' + date(run.createdAt)),
      !ctx.demo && gitLink,
      !ctx.demo && running(run) && button('Cancel run', () => cancel(ctx, run), 'stop', 'danger'),
      !running(run) && canRerun && button(run.number ? 'Run again' : 'Rebuild map',
        () => runDialog(ctx, project, !run.number, run.number, {head:run.head,base:run.base,baseRef:run.baseRef}), 'refresh', 'primary')),
    run.message && note(run.message, run.status === 'failed' ? 'red' : run.status === 'partial' ? 'amber' : 'blue'),
    h('div', 'split',
      panel('Run details', null, h('dl', 'settings-list',
        item('Trigger', run.reason || '—'), item('Started', date(run.startedAt)), item('Finished', date(run.finishedAt)),
        item('Duration', runDuration(run)), run.number > 0 && item('Review policy', (run.panel ? 'Independent panel' : capitalize(run.depth)) + ' · ' + run.team + ' agents'))),
      panel('Code context', run.map && anchor('map/' + encodeURIComponent('run:' + run.id), 'Explore map', 'text-link'),
        h('dl', 'settings-list', run.baseRef && item('Base branch', h('bdi','',run.baseRef)),
          item('Base', hash(run.base || run.map?.base)), item('Head', hash(run.head || run.map?.head)),
          item('Indexed files', fmt(run.map?.files)), item('Changed files', fmt(run.map?.changed)), item('Impacted files', fmt(run.map?.impacted))))),
    run.gateConclusion && panel('Merge check', badge(capitalize(run.gateConclusion.replaceAll('_', ' ')),
      run.gateConclusion === 'success' ? 'green' : run.gateConclusion === 'failure' ? 'red' : 'amber'),
      h('p', 'panel-copy', 'GitHub enforces this result only when Argus / review is required by branch rules.')),
    run.number > 0 && reviewSafety(ctx,run),
    run.policyFailures?.length > 0 && panel('Safeguard failures', badge(fmt(run.policyFailures.length),'red'),
      h('ul', 'findings', run.policyFailures.map(rule => h('li','', icon('warning'),
        h('div', 'stack', h('strong','', rule.name), h('code','',rule.path), h('p','',rule.reason)))))),
    run.number > 0 && h('div', 'split',
      panel('Sleipnir usage', null, h('dl', 'settings-list',
        item('Models', modelList(run)),
        item('Workers observed', fmt(run.workers)), item('Input tokens', fmt(run.inputTokens)),
        item('Response tokens', fmt(run.outputTokens)), item('Reported cost', cost(run)), item('Comments posted', fmt(run.posted)))),
      run.restricted ? panel('Review memory',badge('Excluded','neutral',false),
        h('p','panel-copy','Project memories are excluded from restricted reviews.')) :
      panel('Review memory', project && anchor('memory/' + encodeURIComponent(project.id), 'View memory', 'text-link'),
        h('dl', 'settings-list', item('Included', fmt(run.memory?.included)), item('Active', fmt(run.memory?.active)),
          item('Pending', fmt(run.memory?.pending)), item('Stale or expired', run.memory ? fmt(run.memory.stale + run.memory.expired) : '—')))),
    run.number > 0 && teams(run),
    run.number > 0 && panel('Findings', comparison ?
      h('div','delta-toolbar',muted(fmt(findings.length)),comparison.toggle) : muted(fmt(findings.length)),
      comparison?.content,
      findings.length ? h('ol', 'findings', findings.map(({finding:f,index}) =>
        h('li', '', state(findingLevel(f)), h('div', 'stack', h('strong', '', f.title || f.category || 'Finding'),
          h('small', '', f.category && f.category + ' · ', f.path && h('code', '', f.path + (f.line ? ':' + f.line : ''))),
          comparison?.markers[index],findingEvidence(f),findingActions(ctx,project,run,index,!run.restricted && projectNoteButton(ctx,project,f.path)))))) :
        empty('shield', 'No findings recorded', run.status === 'completed' ? 'This run returned no findings.' :
          'An unfinished review cannot establish that a pull request is clear.'))
  ];
}
