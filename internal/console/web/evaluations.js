import {h, svg, anchor, button, formDialog, field, heading, panel, badge, empty, note, table, select, muted, hash,
  capitalize, date, fmt, pct, duration, tokensPer, runtimeBadge, fileOnlyInfo} from './ui.js';

import {historyPage, panelVariants, evaluationTabs} from './history.js';
import {liveCorpus, planDialog} from './plan.js';

const money = value => Number.isFinite(value) ? '$' + value.toFixed(4) : '—';
const points = value => Number.isFinite(value) ? (value > 0 ? '+' : '') + fmt(value * 100) + ' pp' : '—';
const seconds = value => Number.isFinite(value) ? (value > 0 ? '+' : '') + fmt(value) + ' s' : '—';
const hasUsage = config => config.attempts > config.missing_usage;
const configNames = new Map([['A','Survey'], ['B','Standard'], ['C','Deep'], ['D','Standard with impact map'],
  ...Array.from(panelVariants, ([id,variant]) => [id,variant.name])]);
const label = config => h('div', 'arm', h('strong', '', config.id),
  panelVariants.has(config.id) ?
    h('div','stack',panelVariants.get(config.id).name,h('small','amber','Experimental · ' + config.team + ' workers')) :
    h('div', 'stack', capitalize(config.depth) + (config.impact ? ' + map' : ''), h('small', '', config.team + ' agents')));
const panelDetails = restricted =>
  'Each panel uses standard depth and a 12 KiB impact map limit. Eight independent Astra 6.3 Medium workers run before a separate coordinator. ' +
  (restricted ? 'Panels can receive paired merge-base and HEAD excerpts within a shared 8 KiB limit.' :
    'Compared with D, panels can receive up to 4 KiB of extra source context, including affected callers.');
const evidenceOnlyInfo = 'Workers receive supplied change evidence in an empty workspace, without a repository checkout or project notes. Clipped changes make the trial unavailable.';
const corpora = [
  {id:'fixtures',label:'Core fixtures',max:8},
  {id:'challenge',label:'Challenge',max:12,focus:'Multi-file changes checked against written policies.'},
  {id:'selfreview',label:'Argus self-review',max:12,focus:'Synthetic Go changes to Argus itself.'},
  {id:'constraints',label:'Constraints',max:8,focus:'Supported input ranges and closely matched controls.'},
  {id:'ledger',label:'Project administration',max:16,focus:'Inherited settings, reminders and retained history across projects. Some changes have two independent effects.'},
  {id:'continuity',label:'Project continuity',max:16,fullOnly:true,
    focus:'Identical patches appear in projects with opposite contracts. All four blocks run together. Expected labels are withheld from reviewers.'}
];

function availableCorpora({benchmark, corpora: live = benchmark ? ['fixtures'] : [], planCorpora: offered = live}) {
  return corpora.filter(({id}) => Array.isArray(offered) && offered.includes(id));
}

// Keep a common zero baseline. Report undefined rates separately so a
// configuration with no completed trials never appears to have scored zero.
function comparisonChart(ctx, configs) {
  const metrics = [
    ['f1','F1 score',pct,'Harmonic mean of precision and recall on completed trials.'],
    ['precision','Precision',pct,'Share of predicted findings that matched an expected finding.'],
    ['recall','Recall',pct,'Share of expected findings matched in completed trials.'],
    ['recall_floor','Recall floor',pct,'Recall counting failed and unstarted trials as missed labels.'],
    ['clean_false_alarm_rate','False alarms',pct,'Share of clean controls that drew a finding. Lower is better.'],
    ['location_accuracy','Location accuracy',pct,'Share of text matches with a correct source location.'],
    ['twin_pass_rate','Twin pass rate',pct,'Share of completed positive and control pairs that both passed.'],
    ['median_seconds','Median runtime',duration,'Median elapsed time of completed trials.'],
    ['p95_seconds','P95 runtime',duration,'95th percentile of elapsed time on completed trials.'],
    ['per_completion','Tokens per review',fmt,'Input and output tokens across all attempts per completed review. Missing usage hides this rate.'],
    ['per_match','Tokens per true positive',fmt,'Input and output tokens across all attempts per correct finding. Missing usage hides this rate.'],
    ['input_tokens','Input tokens',fmt,'Recorded input across all attempts. Missing usage is excluded.'],
    ['output_tokens','Output tokens',fmt,'Recorded output across all attempts. Missing usage is excluded.']
  ];
  const [key, labelText, format, description] = metrics.find(([key]) => key === ctx.view.metric) || metrics[0];
  const control = select('Compare metric', metrics.map(([key,label]) => [key,label]), key,
    event => ctx.update({metric:event.target.value}));
  const values = configs.map(c => {
    if (key === 'per_completion') return tokensPer(c,c.completed);
    if (key === 'per_match') return tokensPer(c,c.true_positives);
    return format === fmt && !hasUsage(c) ? null : c[key];
  });
  const limit = format === pct ? 1 : Math.max(...values.filter(Number.isFinite),1);
  const smaller = ['clean_false_alarm_rate','median_seconds','p95_seconds','per_completion','per_match'].includes(key);
  return panel('Compare configurations', control,
    h('div', 'compare', configs.map((c, index) => {
      const value = values[index];
      const known = Number.isFinite(value);
      return h('div', 'compare-row', label(c),
        h('div', 'measure', known ? svg('svg',{viewBox:'0 0 100 10', preserveAspectRatio:'none', 'aria-hidden':'true'},
          svg('rect',{width:Math.max(0,Math.min(100,100*value/limit)),height:10, class:smaller ? 'inverse' : 'normal'})) :
          h('span', 'unknown', 'No data')),
        h('strong', '', format(value)));
    })),
    h('p', 'panel-copy', description, ' ', values.some(Number.isFinite) ? labelText + ' scale from zero to ' + format(limit) + '.' :
      'No configuration has a measured value yet.'));
}

function quality(configs) {
  return table(['Configuration', 'Completed', 'Precision', 'Recall', 'Recall floor', 'F1', 'Location', 'False alarms'],
    configs.map(c => [label(c), fmt(c.completed) + ' / ' + fmt(c.planned), pct(c.precision), pct(c.recall), pct(c.recall_floor),
      h('div', 'score', pct(c.f1), Number.isFinite(c.f1) && h('progress', {value:c.f1, max:1, 'aria-label':'F1 for ' + c.id})),
      pct(c.location_accuracy), pct(c.clean_false_alarm_rate)]),'comparison-table');
}

function efficiency(configs) {
  return panel('Efficiency',null,
    table(['Configuration','Min responders','Median','P95','Tokens / review','Tokens / true positive'],
      configs.map(c => [label(c), c.completed ? fmt(c.worker_min) : '—', duration(c.median_seconds),duration(c.p95_seconds),
        fmt(tokensPer(c,c.completed)),fmt(tokensPer(c,c.true_positives))]), 'comparison-table efficiency-table'),
    h('p','panel-copy','Latency covers completed trials. Token rates include failed attempts and retries. Missing usage or a zero denominator hides the rate.'));
}

function costs(configs) {
  return table(['Configuration','Attempts','Failed','Retries','Input tokens','Output tokens','Billed','List estimate','Missing usage'],
    configs.map(c => [label(c),fmt(c.attempts),fmt(c.failed),fmt(c.retries),hasUsage(c) ? fmt(c.input_tokens) : '—',
      hasUsage(c) ? fmt(c.output_tokens) : '—',hasUsage(c) ? money(c.cost_usd) : '—',hasUsage(c) ? money(c.list_usd) : '—',
      fmt(c.missing_usage)]),'comparison-table cost-table');
}

function comparisons(ctx, rows) {
  const arms = [...new Set(rows.flatMap(row => [row.left,row.right]))].sort();
  const filter = rows.length > 10 && arms.includes(ctx.view.paired) ? ctx.view.paired : '';
  const visible = filter ? rows.filter(row => row.left === filter || row.right === filter) : rows;
  const choices = arms.map(id => [id,id + (configNames.has(id) ? ' · ' + configNames.get(id) : '')]);
  return panel('Paired trials', rows.length > 10 && h('span','select-frame pair-filter',
    select('Filter paired trials', [['','All pairs'],...choices],filter,event => ctx.update({paired:event.target.value}))),
    table(['Left vs right','Pairs','Excluded','Families','Wins / ties / losses','Mean ΔF1','95% interval','Mean Δtime'],
      visible.map(c => [h('strong','', c.left + ' vs ' + c.right),fmt(c.pairs),fmt(c.excluded),fmt(c.clusters),
        [c.wins,c.ties,c.losses].map(fmt).join(' / '),points(c.delta_f1),
        Number.isFinite(c.low_95) && Number.isFinite(c.high_95) ? points(c.low_95) + ' to ' + points(c.high_95) : '—',
        seconds(c.delta_seconds)]),'comparison-table paired-table'),
    h('p', 'panel-copy', filter && 'Showing ' + visible.length + ' of ' + rows.length + ' pairs involving ' + filter + '. ',
      'Both configurations must finish the same case and round. Positive changes mean higher F1 or longer runtime on the left. ',
      'The 95% interval resamples fixture families, grouping twins and repeated trials. Small samples can give misleadingly narrow intervals.'));
}

function breakdown(ctx, rows) {
  const filters = ['split','language','suite'];
  const selects = filters.map(key => {
    const values = [...new Set(rows.map(row => row[key]))].sort();
    return select(capitalize(key), [['','All ' + key + 's'], ...values.map(value => [value,value])],
      ctx.view[key] || '', event => ctx.update({[key]:event.target.value}));
  });
  const filtered = rows.filter(row => filters.every(key => !ctx.view[key] || row[key] === ctx.view[key]));
  return panel('By benchmark', null, h('div','filters',selects),
    filtered.length ? table(['Configuration','Split','Suite','Language','Trials','Precision','Recall','F1'],
      filtered.map(c => [label(c), c.split, c.suite, c.language, fmt(c.completed), pct(c.precision), pct(c.recall), pct(c.f1)]),'comparison-table') :
      empty('search', 'No matching benchmarks', 'Try a different language, suite or split.'));
}

function runMatrix(ctx, available) {
  const options = [...configNames];
  const count = h('small', {role:'status'});
  const inputs = options.map(([value]) => h('input', {type:'checkbox', name:'arm', value, checked:['A','B','C'].includes(value), onchange:update}));
  const panelInfo = h('small','');
  const extraCount = h('span','');
  const standard = [];
  const variants = [];
  options.forEach(([id,name],i) => {
    const detail = panelVariants.get(id)?.detail;
    if (detail) {
      variants.push(h('label','check-field',inputs[i],h('span','',h('strong','',id + ' · ' + name),h('small','',detail))));
    } else {
      standard.push(h('label','check-field',inputs[i],h('span','inline',id + ' · ' + name,
        id === 'E' && badge('Experimental','amber',false))));
    }
  });
  const restricted = ctx.system.runtime === 'file-only' && h('input', {type:'checkbox',name:'restricted',
    'aria-label':'Evidence-only review','aria-describedby':'runtime-detail',onchange:update});
  const runtime = h('small', {id:'runtime-detail'});
  const corpus = select('Corpus', available.map(item => [item.id,item.label]), available[0].id, configureCorpus,
    {name:'corpus',disabled:available.length === 1});
  let fixtureSplit = 'dev';
  const split = select('Split', [['dev','Development'],['holdout','Holdout']], fixtureSplit,
    () => { fixtureSplit = split.value; update(); }, {name:'split'});
  const limit = select('Cases per configuration', [], null, update, {name:'limit'});
  const batch = select('Maximum new trials', [1,2,3,4,6,8,12,16,24,32,48,64,96,128].map(n =>
    [n, n === 1 ? '1 trial' : n + ' trials']),1,update,{name:'maxNewTrials'});
  const cost = h('strong', {role:'status'});
  const holdout = h('small', '');
  function configureCorpus() {
    const item = available[corpus.selectedIndex];
    const core = item.id === 'fixtures';
    split.disabled = !core;
    split.value = core ? fixtureSplit : 'holdout';
    holdout.hidden = core;
    holdout.textContent = core ? '' : item.max + ' cases · Holdout only. ' + item.focus;
    const sizes = item.fullOnly ? [0] : [...Array.from({length:item.max/2}, (_,i) => (i+1)*2), 0];
    // Leaving a full-only corpus must not select all cases on the next one.
    const requested = limit.disabled || !limit.value ? sizes[0] : Number(limit.value);
    limit.disabled = Boolean(item.fullOnly);
    const all = item.fullOnly ? 'All ' + item.max + ' cases' : 'All cases';
    limit.replaceChildren(...sizes.map(size => h('option', {value:size}, size ? size + ' cases' : all)));
    limit.value = String(sizes.includes(requested) ? requested : sizes[0]);
    update();
  }
  function update() {
    const ids = inputs.filter(input => input.checked).map(input => input.value);
    const selected = ids.length;
    const extras = ids.filter(id => panelVariants.get(id)?.detail);
    extraCount.textContent = extras.length ? extras.join(', ') + ' selected' : 'None selected';
    extraCount.className = extras.length ? 'amber' : 'muted';
    const cases = Number(limit.value) || (corpus.value === 'fixtures' ? 0 : available[corpus.selectedIndex].max);
    const attempts = Math.min(Number(batch.value), selected * (cases || (split.value === 'holdout' ? 8 : 16)));
    cost.textContent = attempts ? 'Up to ' + attempts + (attempts === 1 ? ' new trial' : ' new trials') +
      ' · ' + fmt(attempts * 8) + ' requested workers and ' + fmt(attempts) + (attempts === 1 ? ' coordinator' : ' coordinators') : '';
    if (restricted) runtime.textContent = restricted.checked ? evidenceOnlyInfo :
      'File-only · ' + fileOnlyInfo + ' Select evidence-only to omit checkout and project notes.';
    panelInfo.hidden = !ids.some(id => panelVariants.has(id));
    panelInfo.textContent = panelDetails(restricted && restricted.checked) + ' All nine sessions share the trial budget.';
    count.textContent = !selected ? 'Choose at least one configuration.' : !cases ?
      'All available cases for ' + selected + (selected === 1 ? ' configuration.' : ' configurations.') :
      selected * cases + ' planned trials, one at a time.';
  }
  const experiments = h('details','panel-experiments',
    h('summary','',h('span','','Advanced configurations · F–H'),extraCount),
    h('small','','Each variant changes E independently. Select E as well to include the original panel.'),
    variants);
  function defaults() {
    corpus.selectedIndex = 0;
    fixtureSplit = 'dev';
    limit.value = '';
    batch.value = '1';
    for (const input of inputs) input.checked = input.defaultChecked;
    if (restricted) restricted.checked = false;
    experiments.open = false;
    configureCorpus();
  }
  configureCorpus();
  planDialog(ctx, [
    h('div','plan-tools',h('small','','These settings apply only to this benchmark.'),
      button('Restore defaults',defaults,'refresh','small quiet')),
    h('div', 'stack', h('div', 'evaluation-options', field('Corpus', corpus), field('Split', split),
      field('Cases per configuration', limit), field('Maximum new trials',batch)), holdout),
    h('fieldset', 'matrix', h('legend', '', 'Configurations'),standard,experiments,panelInfo),
    restricted && h('label', 'check-field', restricted, h('span', '', h('strong', '', 'Evidence-only review'), runtime)),
    h('div', 'stack trial-count',count,cost,
      h('small', '', 'Astra 6.3 Medium · The preview checks remaining trials and retries without using model capacity. A live launch requires separate confirmation.'))
  ], data => {
    if (!data.has('arm')) throw new Error('Choose at least one configuration.');
    // Disabled controls are absent from FormData. Read the locked values
    // directly and retain the original payload for default fixture runs.
    const maxNewTrials = Number(data.get('maxNewTrials'));
    if (!Number.isInteger(maxNewTrials) || maxNewTrials < 1 || maxNewTrials > 128) throw new Error('Choose a batch limit.');
    const request = {configs:data.getAll('arm').join(','), split:split.value, limit:Number(limit.value), maxNewTrials};
    if (corpus.value !== 'fixtures') request.corpus = corpus.value;
    if (data.has('restricted')) request.restricted = true;
    return request;
  }, () => available[corpus.selectedIndex].label);
}

function stopMatrix(ctx) {
  formDialog('Cancel evaluation?', h('p', '', 'Stop the current trial and the remaining queue? Completed results will be kept.'),
    'Cancel evaluation', () => ctx.change('evaluations/cancel', {}, 'Evaluation cancellation requested'), {danger:true});
}

export function evaluations(ctx, route) {
  if (route === 'history' && !ctx.demo) return historyPage(ctx,reportPanel);
  const summary = ctx.data.evaluations;
  const {benchmark, benchmarkRunning, benchmarkStatus} = ctx.system;
  const available = availableCorpora(ctx.system);
  const live = available.some(item => liveCorpus(ctx.system,item.id));
  const title = [heading('Evaluations', 'Optional benchmarks for quality, speed and cost. Pull request reviews work independently.',
    !ctx.demo && anchor('evaluations/history','History','button','clock'),
    !ctx.demo && (benchmarkRunning ? button('Cancel evaluation', () => stopMatrix(ctx), 'stop', 'danger') :
      available.length > 0 && button(live ? 'Start evaluation' : 'Preview plan',
        () => runMatrix(ctx,available), live ? 'plus' : 'eye'))),
    !ctx.demo && benchmark && !benchmarkRunning && !available.length && note('No supported benchmark corpus is available.', 'amber'),
    !ctx.demo && benchmarkStatus && note(benchmarkStatus, benchmarkRunning ? 'blue' : 'neutral')];
  const configs = summary?.configs || [];
  if (!summary || !configs.length) return [title, panel(null,null,
    empty('evaluations', benchmarkRunning ? 'Evaluation in progress' : 'No benchmark results yet',
      benchmarkRunning ? 'Metrics appear after the first trial finishes.' :
      'Open history to inspect an imported report or add an existing benchmark summary.',
      !ctx.demo && !benchmarkRunning && anchor('evaluations/history','View saved reports','button','clock')))];
  return [title,reportPanel(ctx,summary)];
}

const failureLabels = {
  timeout:'Trial timed out', interrupted:'Work interrupted', workspace:'Workspace unavailable', checkout:'Checkout unavailable',
  map:'Impact map unavailable', stream:'Incomplete event stream', subscription:'Unexpected subscription route',
  workers:'Too few responders', report:'Report unavailable', report_identity:'Revision mismatch',
  invalid_anchor:'Invalid source location', coordinator_answer:'Invalid coordinator response',
  worker_answers:'Too few usable responses', credentials:'Reviewer profile unavailable', cli:'Reviewer process failed',
  missing_result:'Missing result', model_drift:'Model or effort changed', unfinished:'Review unfinished',
  diff:'No verifiable changes', incomplete_report:'Incomplete report', inconsistent_report:'Inconsistent report',
  cleanup:'Cleanup failed', panel_session:'Panel session failed', panel_evidence:'Invalid panel evidence',
  panel_workers:'Panel responses rejected', evidence_mode:'Unsupported evidence mode', evidence_diff:'Incomplete change evidence',
  evidence_data:'Invalid evidence data', evidence_job:'Evidence workspace unavailable'
};

function failuresPanel(failures) {
  return panel('Failed attempts',null,
    failures.length ? table(['Configuration','Cause','Attempts'],failures.map(([id,cause,n]) => [
      h('strong','',id),h('div','stack',Object.hasOwn(failureLabels,cause) ? failureLabels[cause] : 'Review failed',
        h('small','',h('code','',cause))),fmt(n)
    ]),'comparison-table') : h('p','panel-copy','This summary does not include individual failure causes.'),
    h('p','panel-copy','These counts include earlier failed attempts on trials that later succeeded. ',
      'The run summary counts a failed trial only if its latest attempt failed.'));
}

function runDetails(summary,configs) {
  const panels = configs.filter(c => panelVariants.has(c.id));
  const variants = panels.filter(c => panelVariants.get(c.id).detail);
  const details = [
    ['Model',summary.model],['Effort',summary.effort],['Sleipnir',summary.sleipnir_version],
    ['Protocol',summary.protocol],['Assessment',summary.assessment],['Corpus ID',summary.corpus],['Plan ID',summary.plan_id]
  ];
  return panel('Run details',null,
    h('dl','evaluation-identities',details.map(([label,value]) =>
      h('div','',h('dt','',label),h('dd','',h('code','',value || '—'))))),
    panels.length > 0 && h('div','panel-copy panel-method',
      h('p','',badge('Experimental','amber',false),' ',panelDetails(summary.runtime === 'evidence-only')),
      variants.length > 0 && h('dl','',variants.map(({id}) => {
        const variant = panelVariants.get(id);
        return h('div','',h('dt','',id + ' · ' + variant.name),h('dd','',variant.detail));
      }))));
}

function reportPanel(ctx,summary) {
  const configs = summary.configs || [];
  const complete = summary.completed === summary.planned && summary.failed === 0 && summary.planned > 0;
  const failures = configs.flatMap(c => Object.entries(c.failures || {}).filter(([,n]) => n > 0)
    .map(([key,count]) => [c.id,key,count])).sort((a,b) => b[2]-a[2]);
  const incomplete = configs.some(c => c.missing_usage > 0);
  const remaining = summary.planned - summary.completed - summary.failed;
  const sections = [
    {key:'quality',label:'Review quality',content:() => [
      comparisonChart(ctx,configs),
      panel('Review quality', null, quality(configs), h('p', 'panel-copy',
        'F1 balances precision and recall. False alarms are measured on clean controls. A dash indicates insufficient data.')),
      h('details',{class:'panel evaluation-counts',open:ctx.view.showCounts,ontoggle:event => {
        if (event.target.isConnected) ctx.view.showCounts = event.target.open;
      }},h('summary','','Finding counts and control pairs'),
        table(['Configuration','True positives','False positives','Missed','Duplicates','Unproven','Control cases','Twin pass rate'],
          configs.map(c => [label(c), fmt(c.true_positives), fmt(c.false_positives), fmt(c.false_negatives),
            fmt(c.duplicates),fmt(c.unproven),fmt(c.control_cases),pct(c.twin_pass_rate)]),'comparison-table'))
    ]},
    (failures.length > 0 || summary.failed > 0) &&
      {key:'failures',label:'Failed attempts',count:failures.length ? failures.reduce((n,row) => n+row[2],0) : null,
        content:() => failuresPanel(failures)},
    summary.comparisons?.length > 0 &&
      {key:'paired',label:'Paired trials',count:summary.comparisons.length,
        unit:summary.comparisons.length === 1 ? 'comparison' : 'comparisons',content:() => comparisons(ctx,summary.comparisons)},
    summary.breakdown?.length > 0 &&
      {key:'benchmarks',label:'By benchmark',content:() => breakdown(ctx,summary.breakdown)},
    {key:'usage',label:'Usage and cost',content:() => [
      efficiency(configs),
      panel('Usage and cost', null, costs(configs),
        h('p', 'panel-copy', 'List estimates exclude subscription terms. Billed totals include all reported attempts. ',
          incomplete && 'Some attempts lack usage data. Totals can understate costs.'))
    ]},
    {key:'details',label:'Run details',content:() => runDetails(summary,configs)}
  ];
  return [
    ctx.demo && note('These illustrative numbers demonstrate the comparison view. They do not measure any model or product.', 'amber'),
    h('section',{class:'evaluation-run','aria-label':'Benchmark run'},
      h('div','evaluation-run-line',
        h('div','inline',complete ? badge('Complete','green') : badge('Incomplete','amber'),
          h('strong','',fmt(summary.completed) + ' / ' + fmt(summary.planned) + ' completed'),
          h('span',summary.failed ? 'amber' : 'muted',fmt(summary.failed) + ' failed'),
          muted(fmt(summary.retries) + ' retries'), remaining > 0 && muted(fmt(remaining) + ' unstarted')),
        h('span','muted',date(summary.generated_at))),
      h('div','evaluation-run-line',
        h('div','inline',runtimeBadge(summary.runtime || 'docker'),summary.model || '—',
          muted(capitalize(summary.effort) + ' effort · ' + (summary.sleipnir_version || 'Sleipnir'))),
        muted('Corpus ',hash(summary.corpus))),
      summary.runtime === 'file-only' && h('p','',fileOnlyInfo),
      summary.runtime === 'evidence-only' && h('p','',evidenceOnlyInfo),
      !complete && h('p','amber','Results are incomplete. Quality metrics use completed trials. Recall floor includes missed labels on failed and unstarted trials.')),
    evaluationTabs('evaluation-results','Report views',ctx.view.reportTabs ||= {},sections)
  ];
}
