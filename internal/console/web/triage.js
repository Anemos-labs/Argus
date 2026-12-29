import {h, icon, iconButton, anchor, badge, select, relative} from './ui.js';
import {pendingSupply} from './revision.js';

const filters = [
  ['all','All'], ['supply','Verification'], ['rules','Rules'], ['checks','Merge checks'],
  ['high','High / critical'], ['incomplete','Incomplete'], ['active','Active']
];
const orders = [['priority','Priority'],['newest','Newest first'],['oldest','Oldest first']];
const pageSize = 4;
// Reuse one formatter while grouping the full retained history.
const fmt = new Intl.NumberFormat('en-US').format;
const statuses = new Map([['failed','Review failed'],['partial','Partial review'],['skipped','Skipped'],
  ['canceled','Review canceled'],['cancelled','Review canceled']]);

// Match the visible projects by identity. The newest request supersedes all
// older attempts for this PR, even when its job is still waiting to start.
function latestReviews(ctx) {
  const visible = new Map(ctx.projects.map(project => [project.id,project.repo]));
  const latest = new Map();
  for (const run of ctx.runs) {
    if (!Number.isSafeInteger(run.number) || run.number < 1 || !visible.has(run.projectId) ||
        visible.get(run.projectId) !== run.repo) continue;
    const key = run.projectId + '#' + run.number;
    const requested = Date.parse(run.createdAt);
    const prior = latest.get(key);
    if (!prior || Number.isFinite(requested) && (!Number.isFinite(prior.requested) || requested > prior.requested)) {
      latest.set(key,{run,requested});
    }
  }
  return [...latest.values()];
}

// Only fixed labels and counts enter the queue. Details such as filenames,
// provider messages and review text belong in the individual report.
function classify({run,requested}) {
  const reasons = [];
  const add = (key,label,tone,action) => reasons.push({key,label,tone,action});
  const active = run.status === 'running' || run.status === 'queued';
  if (pendingSupply(run)) add('supply','Supply verification pending','amber',
    'Check the full diff and verify sources independently.');
  const rules = run.policyFailures?.length;
  if (rules) add('rules',fmt(rules) + (rules === 1 ? ' unmet rule' : ' unmet rules'),'orange',
    'Inspect the project rules and the changes they require.');
  if (run.gateConclusion === 'failure') add('checks','Check failed','red',
    'Review the failed check and confirm the branch rules.');
  if (run.gateConclusion === 'action_required') add('checks','Action required','amber',
    'Inspect the check and resolve the reported issue.');
  // Same outcome set as the Reviews page's "Latest check issues" filter.
  const attention = reasons.length > 0;
  const critical = run.findings?.filter(f => f.severity === 'critical').length || 0;
  const high = run.findings?.filter(f => f.severity === 'high').length || 0;
  if (critical || high) add('high',[critical && fmt(critical) + ' critical',high && fmt(high) + ' high'].filter(Boolean).join(' · '),
    critical ? 'red' : 'orange','Inspect the findings against the reviewed revision.');
  if (!active && run.status !== 'completed') add('incomplete',statuses.get(run.status) || 'Status unavailable','amber',
    'Read the run details before deciding whether to retry.');
  if (run.gateConclusion === 'cancelled') add('incomplete','Check canceled','amber',
    'Confirm whether the revision needs another check.');
  if (active) add('active',run.status === 'running' ? 'Running' : 'Queued','blue',
    'Wait for this run to finish before acting on its results.');
  const priority = active ? 4 : critical ? 0 : attention ? 1 : high ? 2 : 3;
  return {run,requested,reasons,attention,priority};
}

function reportRow({run,reasons,priority},filter) {
  const focus = filter === 'all' && priority === 0 ? 'high' : filter;
  const next = reasons.find(r => r.key === 'active') || reasons.find(r => r.key === focus) || reasons[0];
  const sha = typeof run.head === 'string' && /^[0-9a-f]{7,64}$/i.test(run.head) && run.head.slice(0,8);
  return h('li','', anchor('reviews/' + encodeURIComponent(run.id),[
    h('span','triage-id',h('strong','',h('bdi','',run.repo),' #' + run.number),
      h('small','inline',sha && h('code','',sha),sha && '·',relative(run.createdAt))),
    h('span','triage-task',h('span','inline',reasons.map(r => badge(r.label,r.tone,false))),
      h('small','',next.action)),
    h('span','triage-link',h('span','','Report'),icon('right',16))
  ],'triage-report'));
}

export function safeguardsOverview(ctx) {
  if (!ctx.projects.length) return null;
  const latest = latestReviews(ctx);
  if (!latest.length) return null;
  const rows = latest.map(classify).filter(item => item.reasons.length);
  const section = h('section',{class:'panel triage','aria-labelledby':'triage-title'});
  const title = h('h2',{id:'triage-title'},'Review queue');
  const count = fmt(latest.length) + (latest.length === 1 ? ' PR' : ' PRs');
  if (!rows.length) {
    section.append(h('div','panel-top',title,h('small','','No queue entries · ' + count + ' in retained history')),
      h('p','panel-copy','Only the latest retained run per PR is considered. Confirm current status and branch rules on GitHub.'));
    return section;
  }
  const view = ctx.view.triage ||= {filter:'all',order:'priority',page:0};
  const sort = select('Sort review queue',orders,view.order,event => {
    view.order = event.target.value;
    draw(0);
  }, {title:'Priority puts critical findings first, then safeguards and checks, high findings, incomplete reviews and active jobs.'});
  const byFilter = new Map(filters.map(([key]) => [key,
    key === 'all' ? rows : rows.filter(item => item.reasons.some(r => r.key === key))]));
  const controls = filters.map(([key,label]) => h('button',{
    type:'button',id:'triage-' + key,onclick:() => { view.filter = key; draw(0); }
  },label,h('span','',fmt(byFilter.get(key).length))));
  const list = h('ul',{'aria-label':'Matching PR reports',class:'triage-list'});
  const empty = h('p','panel-copy','This filter matches no retained PRs. Choose another category or select All.');
  const info = h('span',{role:'status','aria-atomic':'true'});
  const previous = iconButton('left','Previous queue page',() => draw(view.page-1));
  const next = iconButton('right','Next queue page',() => draw(view.page+1));
  const attention = rows.filter(item => item.attention).length;
  const link = attention > 0 && anchor('reviews?focus=attention',fmt(attention) +
    (attention === 1 ? ' PR needs' : ' PRs need') + ' a merge check or safeguard review','text-link');
  section.append(
    h('div','panel-top',h('div','inline',title,h('small','',fmt(rows.length) + ' of ' + count)),sort),
    h('p','triage-scope','Latest retained run per PR across all dates. Categories can overlap. Check GitHub for current PR status and branch rules.'),
    h('div',{role:'group','aria-label':'Filter review queue',class:'triage-filters'},controls),
    list,empty,h('div','triage-footer',link,h('div','triage-pager',info,previous,next)));

  function draw(page) {
    const matches = byFilter.get(view.filter);
    matches.sort((a,b) => {
      if (view.order === 'priority' && a.priority !== b.priority) return a.priority-b.priority;
      if (!Number.isFinite(a.requested) || !Number.isFinite(b.requested)) {
        return Number.isFinite(b.requested) - Number.isFinite(a.requested);
      }
      return view.order === 'oldest' ? a.requested-b.requested : b.requested-a.requested;
    });
    controls.forEach((control,i) => control.setAttribute('aria-pressed',String(filters[i][0] === view.filter)));
    view.page = Math.max(0,Math.min(page,Math.ceil(matches.length/pageSize)-1));
    const offset = view.page*pageSize;
    const end = Math.min(offset+pageSize,matches.length);
    list.replaceChildren(...matches.slice(offset,end).map(row => reportRow(row,view.filter)));
    list.hidden = !matches.length;
    empty.hidden = !!matches.length;
    info.textContent = (matches.length > pageSize ? fmt(offset+1) + '–' + fmt(end) + ' of ' : '') +
      fmt(matches.length) + (matches.length === 1 ? ' PR' : ' PRs');
    previous.hidden = next.hidden = matches.length <= pageSize;
    previous.disabled = !offset;
    next.disabled = end >= matches.length;
  }
  draw(view.page);
  return section;
}
