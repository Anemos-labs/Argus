import {h, icon, iconButton, button, anchor, badge, select, relative} from './ui.js';
import {oldBuildCheck, finishedWithGaps, recordedCheck, checkProblem, omittedPaths, omissionReason} from './revision.js';
import {canRate} from './feedback.js';
import {resultSearch, reviewSearchText} from './reviewsearch.js';
import {discussionStatus} from './outcome.js';

const baseFilters = [
  ['all','All'], ['active','Active'], ['rules','Rules'], ['checks','Merge checks'],
  ['high','High / critical'], ['incomplete','Incomplete']
];
const orders = [['priority','Priority'],['newest','Newest first'],['oldest','Oldest first']];
const pageSize = 4;
// Reuse one formatter while grouping the full retained history.
const fmt = new Intl.NumberFormat('en-US').format;
const statuses = new Map([['failed','Review failed'],['partial','Partial review'],['skipped','Skipped'],
  ['canceled','Review canceled'],['cancelled','Review canceled']]);

// Keep one row per PR. A clean or counts-only rerun cannot establish that
// GitHub conversations from an earlier review have been resolved.
export function latestReviews(ctx) {
  const tracked = ctx.system?.pullStatus === true;
  const visible = new Map(ctx.projects.map(project => [project.id,project.repo]));
  const latest = new Map();
  const discussions = new Map();
  for (const run of ctx.runs) {
    if (!Number.isSafeInteger(run.number) || run.number < 1 || !visible.has(run.projectId) ||
        visible.get(run.projectId) !== run.repo) continue;
    if (tracked && (run.pullState === 'merged' || run.pullState === 'closed')) continue;
    const key = run.projectId + '#' + run.number;
    const requested = Date.parse(run.createdAt);
    const newer = prior => !prior || Number.isFinite(requested) && (!Number.isFinite(prior.requested) || requested > prior.requested);
    if ((!tracked || run.pullState !== 'outdated') && newer(latest.get(key))) {
      latest.set(key,{run,requested,unknown:tracked && run.pullState!=='open' && run.pullState!=='checking'});
    }
    // An older revision can still have open discussions on the current PR.
    const threads = run.githubReport?.threads;
    if (Array.isArray(threads) && threads.length && newer(discussions.get(key))) discussions.set(key,{run,requested});
  }
  for (const [key,item] of latest) {
    const {run} = item;
    const discussion = discussions.get(key);
    if (!discussion || discussion.requested > item.requested || run.githubReport?.threads?.length) continue;
    const prior = discussion.run;
    if (prior.id === run.id) continue;
    const report = prior.githubReport;
    const pending = !Number.isFinite(Date.parse(report.syncedAt)) || report.threads.some(thread => !thread?.resolved);
    if (pending || run.status !== 'completed' || run.githubReport?.failed || run.githubReport?.threadFailure) {
      item.previous = {run:prior,reasons:discussionReasons(report)};
    }
  }
  return [...latest.values()];
}

function discussionReasons(report,includeResolved=true) {
  const reasons = [];
  const add = (label,tone,action) => reasons.push({key:'discussions',label,tone,action});
  if (report?.failed || report?.threadFailure) {
    add(report.failed ? 'GitHub delivery unconfirmed' : 'Some discussions unconfirmed','amber',
      'Check GitHub before retrying delivery.');
  }
  const threads = report?.threads;
  if (!Array.isArray(threads) || !threads.length) return reasons;
  if (!Number.isFinite(Date.parse(report.syncedAt)) || threads.some(t => !t)) {
    add('Discussions unsynced','neutral','Sync discussions in the report to check replies and resolution.');
  } else {
    // The API omits false flags. They have meaning only after a successful sync.
    const resolved = threads.filter(t => t.resolved).length;
    const outdated = threads.filter(t => t.outdated).length;
    const open = threads.length - resolved;
    const counts = [open && fmt(open)+' open',resolved && fmt(resolved)+' resolved',outdated && fmt(outdated)+' outdated'];
    if (open || includeResolved || reasons.length) add('Last sync · '+counts.filter(Boolean).join(' · '),open ? 'blue' : 'neutral',
      'Check GitHub for replies and changes since the last sync.');
  }
  return reasons;
}

// The merge check covers the entire PR. A later sync only covers the
// discussions linked to this report and cannot clear a check requirement.
function discussionRequirement(gate) {
  if (!gate) return null;
  const {blocked,unavailable}=discussionStatus(gate);
  if (!blocked) return null;
  if (unavailable) return {label:'Threads unverified',action:'Check GitHub access and report delivery, then rerun the review.'};
  const {open,missingReasons:n}=gate;
  const counts=[open && fmt(open)+' open',n && fmt(n)+(n===1?' missing reason':' missing reasons')];
  let action='Resolve open threads. Argus rechecks automatically.';
  if (n && open) action='Reply with a reason and resolve open threads. Argus rechecks automatically.';
  else if (n) action='Reply in each thread with a reason. Argus rechecks automatically.';
  return {label:'At check · '+counts.filter(Boolean).join(' · '),action};
}

// Only fixed labels and counts determine priority and the open PR groups.
export function reviewTasks({run,requested,previous,unknown}) {
  const reasons = [];
  const add = (key,label,tone,action) => reasons.push({key,label,tone,action});
  const active = run.status === 'running' || run.status === 'queued';
  const rules = run.policyFailures?.length;
  if (rules) add('rules',fmt(rules) + (rules === 1 ? ' unmet rule' : ' unmet rules'),'orange',
    'Inspect the project rules and the changes they require.');
  const safeguard=reasons[0]?.action;
  const check=recordedCheck(run);
  const problem=checkProblem(run);
  if (problem) add('checks',problem.label,'amber',problem.action);
  if (run.gateConclusion === 'failure') add('checks',check?.reason==='finding'?check.label:'Check failed','red',safeguard ||
    (run.findings?.length ? 'Check the confirmed findings against this commit.' :
      'Review the failed check and confirm the branch rules.'));
  const requirement=discussionRequirement(run.discussionGate);
  if (run.gateConclusion === 'action_required') {
    let label='Action required';
    let action=safeguard || requirement?.action;
    if (!check && run.status==='partial') action='Check coverage before retrying this revision.';
    else if (!check && run.status==='failed') action='Check the run error before retrying.';
    else if (check?.reason==='strict') {
      label=check.label;
      action='Inspect the unconfirmed concerns and rerun the review.';
    } else if (check?.reason==='discussions' || check?.reason==='discussion_access') {
      label=check.reason==='discussion_access'?'Action required':check.label;
      action=requirement?.action || 'Check the Argus discussions and rerun the review.';
    } else if (!action && oldBuildCheck(run)) {
      label='Earlier check';
      action='Run the review again. Argus now checks dependency and build files automatically.';
    }
    else if (!action && run.status==='completed' && Number.isSafeInteger(run.unresolved) && run.unresolved>0) {
      label+=' · '+fmt(run.unresolved)+' unconfirmed';
      action='Resolving discussions alone cannot clear this check. Inspect the unconfirmed concerns.';
    }
    add('checks',label,'amber',action || 'Inspect the check and resolve the reported issue.');
  }
  // Same outcome set as the Reviews page's "Latest check issues" filter.
  const attention = reasons.length > 0;
  const critical = run.findings?.filter(f => f.severity === 'critical').length || 0;
  const high = run.findings?.filter(f => f.severity === 'high').length || 0;
  if (critical || high) add('high',[critical && fmt(critical) + ' critical',high && fmt(high) + ' high'].filter(Boolean).join(' · '),
    critical ? 'red' : 'orange','Inspect the findings against the reviewed revision.');
  if (run.gateConclusion==='neutral') {
    add('incomplete',run.status==='partial'?'Partial · Not blocking':'Failed · Not blocking','amber',
      run.status==='partial'?'Inspect the unverified changes. No rerun is required.':'See why this review stopped. No rerun is required.');
  } else if (finishedWithGaps(run)) {
    const missing=run.coverage.paths-run.coverage.verified;
    add('incomplete',fmt(missing)+(missing===1?' path unverified':' paths unverified'),'amber',
      'All passes finished. Inspect the omitted files in the coverage report.');
  } else if (!active && run.status !== 'completed') add('incomplete',statuses.get(run.status) || 'Status unavailable','amber',
    'Read the run details before deciding whether to retry.');
  if (run.gateConclusion === 'cancelled') add('incomplete','Check canceled','amber',
    'Confirm whether the revision needs another check.');
  if (active) add('active',run.status === 'running' ? 'Running' : 'Queued','blue',
    'Wait for this run to finish before acting on its results.');
  if (requirement) add('discussions',requirement.label,'amber',requirement.action);
  reasons.push(...discussionReasons(run.githubReport,reasons.length>0));
  if (previous && !reasons.length) add('latest','Latest review completed','neutral',
    'This review recorded no inline discussions. Check the earlier review below.');
  // A missing GitHub status does not create work on an otherwise clean PR.
  if (unknown && reasons.length) add('unknown','PR status unknown','neutral','Check the latest commit on GitHub.');
  const priority = active ? 4 : critical ? 0 : attention ? 1 : high ? 2 : 3;
  return {run,requested,reasons,attention,priority,previous};
}

function queuedTasks(latest) {
  return latest.filter(({run})=>run.pullState!=='checking' || ['running','queued'].includes(run.status))
    .map(reviewTasks).filter(item=>item.reasons.length);
}

function statusMessage(latest) {
  const checking=latest.some(({run})=>run.pullState==='checking');
  const n=latest.filter(item=>item.unknown).length;
  return [checking && 'Checking GitHub…', n>0 && 'GitHub status unavailable for '+fmt(n)+(n===1?' PR.':' PRs.')+
    ' Saved issues stay visible until Argus can check again.'].filter(Boolean).join(' ');
}

// Describe the selected task with the same evidence as the report. Never
// infer a blocker from today's settings, an unconfirmed concern or a message.
function taskSummary(run,next) {
  const check=recordedCheck(run);
  if (next.key==='high' || (next.key==='checks' && check?.reason==='finding')) {
    for (const level of ['critical','high','medium','low']) {
      if (next.key==='high' ? !['critical','high'].includes(level) : !check.includes(level)) continue;
      const finding=run.findings?.find((f,index)=>f.severity===level && canRate(run,index));
      if (finding) return h('bdi','',finding.title);
    }
  }
  if ((next.key==='rules' || next.key==='checks') && check?.reason==='rules') {
    const rule=run.policyFailures?.[0]?.name;
    if (typeof rule==='string' && rule.trim()) return h('bdi','',rule);
  }
  if (next.key==='incomplete' && run.status==='partial') {
    const {paths,verified}=run.coverage || {};
    if (Number.isSafeInteger(paths) && Number.isSafeInteger(verified) && verified>=0 && paths>verified) {
      const items=omittedPaths(run.coverage);
      if (paths-verified===1 && items.length===1) {
        return [h('bdi','',items[0].path),' · ',omissionReason(items[0])];
      }
      return fmt(verified)+' of '+fmt(paths)+' files verified. Check the remaining changes.';
    }
  }
  return next.action;
}

function reportLink({run,reasons,priority},filter,remember,previous=false) {
  const focus = filter === 'all' && priority === 0 && !recordedCheck(run) ? 'high' : filter;
  const next = reasons.find(r => r.key === 'active') || reasons.find(r => r.key === focus) || reasons[0];
  const sha = typeof run.head === 'string' && /^[0-9a-f]{7,64}$/i.test(run.head) && run.head.slice(0,8);
  const title=!previous && run.pullTitle;
  const link = anchor('reviews/' + encodeURIComponent(run.id),[
    h('span','triage-id',
      title && h('strong',{class:'triage-title',title},h('bdi','',title)),
      h(title?'span':'strong','triage-reference',previous ? 'Earlier discussions' : [h('bdi','',run.repo),' #' + run.number]),
      h('small','inline',sha && h('code','',sha),sha && '·',relative(run.createdAt))),
    h('span','triage-task',h('span','inline',reasons.map(r => badge(r.label,r.tone,false))),
      h('small','',taskSummary(run,next))),
    h('span','triage-link',h('span','',previous ? 'Earlier review' : 'Report'),icon('right',16))
  ],'triage-report');
  remember(link,run.id);
  return link;
}

// Keep just the chosen view in memory. Rebuild neighbors from the current
// snapshot so a newly closed PR or an old revision cannot re-enter the queue.
function scopeRows(rows,view,cache=new Map()) {
  const search=resultSearch(view.query || '',cache,(run,row)=>
    [reviewSearchText(run),...row.reasons.map(reason=>reason.label)].join(' '));
  return rows.filter(row=>(!view.project || row.run.projectId===view.project) && search(row.run,row));
}

const inCategory=(row,key)=>key==='all' || (key==='discussions' && !!row.previous) ||
  row.reasons.some(reason=>reason.key===key);

function ordered(rows,view) {
  const matches = rows.filter(row=>inCategory(row,view.filter));
  return matches.sort((a,b) => {
    if (view.order === 'priority' && a.priority !== b.priority) return a.priority-b.priority;
    if (!Number.isFinite(a.requested) || !Number.isFinite(b.requested)) {
      return Number.isFinite(b.requested) - Number.isFinite(a.requested);
    }
    return view.order === 'oldest' ? a.requested-b.requested : b.requested-a.requested;
  });
}

const primaryClick = event => !event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;
const position = (items,id) => items.findIndex(row=>row.run.id===id || row.previous?.run.id===id);

export function queueNavigation(ctx,id,latest) {
  const queue = ctx.navigationState?.queue;
  if (!queue?.visited.has(id)) return null;
  queue.id=id;
  const items = ordered(scopeRows(queuedTasks(latest),queue.options),queue.options);
  const index = position(items,id);
  const step = (offset,label,glyph) => {
    const item = items[index+offset];
    if (!item) return null;
    const link = anchor('reviews/'+encodeURIComponent(item.run.id),label,'button small',glyph);
    link.title = [item.run.repo+' #'+item.run.number,item.run.pullTitle].filter(Boolean).join(' · ');
    link.addEventListener('click',event=>{
      if (primaryClick(event)) queue.visited.add(item.run.id);
    });
    return link;
  };
  return h('div',{class:'queue-nav',role:'group','aria-label':'Queue navigation'},
    anchor(queue.origin,'Review queue','back','left'),
    index>=0 && items.length>1 && h('div','actions',step(-1,'Previous PR','left'),
      h('span','muted',fmt(index+1)+' of '+fmt(items.length)),step(1,'Next PR','right')));
}

export function safeguardsOverview(ctx,latest = latestReviews(ctx)) {
  const tracked = ctx.system?.pullStatus === true;
  if (!ctx.projects.length || (!latest.length && (!tracked || !ctx.runs.some(run => run.number > 0)))) return null;
  const rows = queuedTasks(latest);
  const section = h('section',{class:'panel triage','aria-labelledby':'triage-title'});
  const title = h('h2',{id:'triage-title'},'Review queue');
  const count = fmt(latest.length) + (latest.length === 1 ? ' PR' : ' PRs');
  if (!rows.length && !ctx.view.triage?.query) {
    const status=statusMessage(latest);
    if(status) {
      section.append(h('div','panel-top',title,anchor('reviews?scope=all','Review history','text-link')),
        h('p',{class:'panel-copy',role:'status'},status));
      return section;
    }
    const summary = latest.length ? 'No queue entries · ' + count : 'No current PR reviews';
    const detail = !latest.length ? ['Open ',anchor('reviews?scope=all','review history','text-link'),
      ' for merged or closed PRs and earlier revisions.'] :
      tracked ? 'No items to review on the current revisions. Check branch rules on GitHub before merging.' :
        'Only the most recent run per PR is considered. Confirm current status and branch rules on GitHub.';
    section.append(h('div','panel-top',title,h('small','',summary)),h('p','panel-copy',detail));
    return section;
  }
  const view = ctx.view.triage ||= {filter:'all',order:'priority',page:0};
  if (!ctx.projects.some(project=>project.id===view.project)) view.project='';
  const showDiscussions = rows.some(row => row.previous || row.reasons.some(r => r.key === 'discussions'));
  const filters = showDiscussions ? [...baseFilters,['discussions','Discussions']] : baseFilters;
  if (!showDiscussions && view.filter === 'discussions') view.filter = 'all';
  const sort = select('Sort review queue',orders,view.order,event => {
    view.order = event.target.value;
    draw(0);
  }, {title:'Priority puts critical findings first, then safeguards and checks, high findings, incomplete reviews and active jobs.'});
  const project = ctx.projects.length>1 && select('Filter queue by project',
    [['','All projects'],...ctx.projects.map(p=>[p.id,p.repo])],view.project,event=>{
      view.project=event.target.value;
      draw(0);
    });
  const controls = filters.map(([key,label]) => h('button',{
    type:'button',id:'triage-' + key,onclick:() => { view.filter = key; draw(0); }
  },label,h('span')));
  const origin='overview'+(ctx.view.days?'?days='+ctx.view.days:'');
  function remember(link,id) {
    link.addEventListener('click',event=>{
      if (primaryClick(event)) ctx.navigationState.queue = {
        id,visited:new Set([id]),options:{...view},origin
      };
    });
  }
  const list = h('ul',{id:'triage-list','aria-label':'Matching PR reports',class:'triage-list'});
  const cache = new Map();
  const hint='Search the queue by PR title, #number, GitHub link, project, target branch, commit, finding or file.';
  const input=h('input',{type:'search',id:'triage-search','aria-label':'Search review queue',
    'aria-controls':list.id,'aria-description':hint,title:hint,placeholder:'Title, PR, finding or file','data-pull-search':true,
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',value:view.query || ''});
  function clearQuery() {
    input.value=view.query='';
    draw(0);
    input.focus();
  }
  const clear=iconButton('close','Clear queue search',clearQuery);
  const reset=button('Clear queue filters',()=>{
    view.filter='all';
    view.project='';
    if (project) project.value='';
    clearQuery();
  },'close','quiet small');
  input.addEventListener('input',()=>{view.query=input.value;draw(0);});
  input.addEventListener('keydown',event=>{
    if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
    if (event.key==='Escape' && input.value) {
      event.preventDefault();
      clearQuery();
    } else if (event.key==='Enter' || event.key==='ArrowDown') {
      const first=list.querySelector('.triage-report');
      if (!first) return;
      event.preventDefault();
      if (event.key==='Enter' && list.childElementCount===1) first.click();
      else first.focus();
    }
  });
  const empty = h('p','panel-copy');
  const showing = h('small');
  const info = h('span',{role:'status','aria-atomic':'true'});
  const previous = iconButton('left','Previous queue page',() => draw(view.page-1));
  const next = iconButton('right','Next queue page',() => draw(view.page+1));
  const attention = rows.filter(item => item.attention).length;
  const link = attention > 0 && anchor('reviews?focus=attention',fmt(attention) +
    (attention === 1 ? ' PR needs' : ' PRs need') + ' attention before merging','text-link');
  const path=tracked?'reviews?scope=all':'reviews';
  const history=anchor(path,'Search all reviews','text-link','search');
  history.addEventListener('click',event=>{
    if (primaryClick(event)) ctx.navigationState.list={path,query:view.query,
      fromQueue:{origin,options:{...view}}};
  });
  const explanation = h('p',{id:'triage-scope',class:'triage-scope',hidden:!view.help},
    'Latest review per PR across all dates. Categories overlap. Paste a GitHub PR link or search by title, file or finding. ',
    tracked ? 'Find merged and closed PRs and earlier revisions in review history.' :
      'Check GitHub for current PR status and branch rules.',
    showDiscussions && ' “At check” covers all revisions. “Last sync” covers the linked discussions in one report.');
  const help = iconButton('info','How the review queue works',()=>{
    view.help=!view.help;
    explanation.hidden=!view.help;
    help.setAttribute('aria-expanded',String(view.help));
  });
  help.setAttribute('aria-expanded',String(Boolean(view.help)));
  help.setAttribute('aria-controls',explanation.id);
  const status = h('p',{class:'triage-scope',role:'status'});
  section.append(
    h('div','panel-top',h('div','inline',title,showing,help),reset),
    explanation,status,
    h('div','queue-tools',h('div','queue-search',icon('search',16),input,clear),project,sort),
    h('div',{role:'group','aria-label':'Filter review queue',class:'triage-filters'},controls),
    list,empty,h('div','triage-footer',link,history,h('div','triage-pager',info,previous,next)));

  function draw(page) {
    const scoped = scopeRows(rows,view,cache);
    const selected = view.project ? latest.filter(item=>item.run.projectId===view.project) : latest;
    const total = selected.length;
    showing.textContent = fmt(scoped.length)+' of '+fmt(total)+(total===1?' PR':' PRs');
    const searching=!!view.query?.trim();
    if (link) link.hidden=Boolean(view.project || searching);
    clear.hidden=!view.query;
    history.hidden=!searching;
    reset.hidden=!view.project && view.filter==='all';
    const matches = ordered(scoped,view);
    status.textContent=statusMessage(selected);
    status.hidden=!status.textContent;
    controls.forEach((control,i) => {
      const key = filters[i][0];
      const n = key==='all' ? scoped.length : scoped.filter(row=>inCategory(row,key)).length;
      control.setAttribute('aria-pressed',String(key===view.filter));
      control.lastChild.textContent=fmt(n);
    });
    if (view.restore) {
      const index = position(matches,view.restore);
      if (index>=0) page=Math.floor(index/pageSize);
      delete view.restore;
    }
    empty.textContent = searching ? (scoped.length ?
      'Matches found in other categories. Choose All to see them.' :
      'No matching PRs in this queue. Try a different search or include review history.') : view.project ?
      'This filter matches no PRs. Try All projects or a different category.' :
      'This filter matches no PRs. Choose another category or select All.';
    view.page = Math.max(0,Math.min(page,Math.ceil(matches.length/pageSize)-1));
    const offset = view.page*pageSize;
    const end = Math.min(offset+pageSize,matches.length);
    list.replaceChildren(...matches.slice(offset,end).map(row => h('li','',reportLink(row,view.filter,remember),
      row.previous && reportLink(row.previous,'discussions',remember,true))));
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
