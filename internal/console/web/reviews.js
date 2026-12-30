import {h, svg, icon, anchor, button, actions, heading, panel, badge, empty, note, select, table,
  muted, hash, capitalize, date, relative, fmt, duration, formDialog, modal, sourceURL, reportLink} from './ui.js';
import {runControl, runDialog, reviewerAvailable, modelList, reviewNotice, teamSummary} from './projects.js';
import {findingActions, followUpFindings} from './feedback.js';
import {fileHistory} from './filehistory.js';
import {findingFilters, findingLevel, severity} from './findings.js';
import {discussionStatus, replyShortfall, reviewOutcome} from './outcome.js';
import {checkThreads,replyHelp} from './threadcheck.js';
import {reviewDelta} from './reviewdelta.js';
import {projectNoteButton} from './knowledge.js';
import {reviewSafety, replacementReport, pendingSupply, finishedWithGaps, coverageOmissions, checkLabel} from './revision.js';
import {latestReviews, queueNavigation} from './triage.js';
import {queueTime, replacementPasses, runProgress} from './live.js';
import {matchesRepo, pullReference} from './pullpicker.js';
import {measuredTokens, reportedCost, dollars, observedCost} from './usage.js';
import {attemptsButton} from './prusage.js';
import {fixPlan} from './fixplan.js';
import {relatedEdits} from './patterns.js';

const tone = {running:'blue', queued:'amber', completed:'green', failed:'red', partial:'amber',
  critical:'red', high:'orange', medium:'amber', low:'blue'};
const state = status => badge(capitalize(status), tone[status] || 'neutral');
const runPath = run => 'reviews/' + encodeURIComponent(run.id);
const running = run => run.status === 'running' || run.status === 'queued';
function elapsed(run,ctx) {
  if (!run.startedAt || (!run.finishedAt && run.status!=='running')) return NaN;
  const end=run.finishedAt ? Date.parse(run.finishedAt) : ctx?.demo ? ctx.data.sampledAt : Date.now();
  return (end-Date.parse(run.startedAt))/1000;
}
function runDuration(run,ctx) {
  const text=duration(elapsed(run,ctx));
  return run.status==='running' && run.startedAt && !ctx?.demo ?
    h('time', {datetime:run.startedAt,'data-timer':true}, text) : text;
}
const cost = run => run.models?.length ? dollars(observedCost(run),true) : 'Subscription · no estimate';
const runName = run => run.number ? '#' + run.number : 'Code map';
const triggerNames = new Map([
  ['manual','Manual'],['poll','Automatic PR check'],['command','PR comment'],
  ['push','Branch update'],['map_refresh','Scheduled map refresh'],['opened','PR opened'],
  ['reopened','PR reopened'],['synchronize','PR updated'],['ready_for_review','PR ready for review']
]);

// The dashboard and its drill-downs use the same local calendar days, even
// when a daylight saving change makes the interval longer or shorter.
export const reviewRanges = ['7','14','30'].map(days=>[days,'Last '+days+' days']);
export function reviewPeriod(days) {
  if (!reviewRanges.some(([value])=>value===days)) return {until:Infinity,includes:()=>true};
  const end = new Date();
  end.setHours(24,0,0,0);
  const start = new Date(end);
  start.setDate(start.getDate()-Number(days));
  const includes = run => {
    const requested = Date.parse(run.createdAt);
    return requested>=start && requested<end;
  };
  return {until:end.getTime(),includes};
}

// Only known filter choices belong in the fragment. Search text can include
// private paths or findings and stays in the current view.
const filters = {
  scope:[['','Current'],['all','All history'],['closed','Closed & merged'],['followups','Follow-ups']],
  type:[['','All runs'],['review','PR reviews'],['map','Code maps']],
  days:[['','All dates'],...reviewRanges],
  status:[['','All statuses'],['active','Running or queued'],['finished','All passes finished'],
    ...['queued','running','completed','failed','partial','canceled','skipped'].map(x=>[x,capitalize(x)])],
  focus:[['','All outcomes'],['attention','Latest check issues'],['supply','Latest supply issues'],
    ['action','Action required'],['failed','Check failed'],['passed','Check passed'],['rules','Safeguard failures'],
    ['critical','High or critical'],['findings','Any findings'],['unconfirmed','Unconfirmed concerns'],['usage','Reported usage']]
};

function validFilter(key,value) {
  return filters[key].some(([choice])=>choice===value) ? value : '';
}

export function reviewFilters(query) {
  const params = new URLSearchParams(query);
  return Object.fromEntries(Object.keys(filters).map(key=>[key,validFilter(key,params.get(key))]));
}

export function reviewsPath(view) {
  const params = new URLSearchParams();
  for (const key of Object.keys(filters)) {
    const value = validFilter(key,view[key]);
    if (value) params.set(key,value);
  }
  const query = params.toString();
  return 'reviews' + (query ? '?'+query : '');
}

function needsAttention(run) {
  return run.gateConclusion === 'failure' || run.gateConclusion === 'action_required' ||
    run.policyFailures?.length > 0 || pendingSupply(run);
}

const closedPR = run => run.number > 0 && ['merged','closed'].includes(run.pullState);
const archived = run => closedPR(run) || (run.number > 0 && run.pullState === 'outdated');

// Select current PR runs before applying search or date filters. A filter
// must never turn a superseded failure into the current result.
const latestSet = ctx => new Set(latestReviews(ctx).map(item=>item.run));
function latestFailures(latest) {
  return new Set([...latest].filter(run=>!archived(run) && needsAttention(run)));
}

function pullLabel(run,latest) {
  if (!latest || !run.number) return null;
  const label = {open:'PR open',closed:'PR closed',merged:'PR merged',outdated:'Outdated revision'};
  const earlier = !running(run) && !archived(run) && !latest.has(run);
  return h('span','pr-state',earlier && 'Earlier run · ',
    Object.hasOwn(label,run.pullState) ? label[run.pullState] : 'PR status unknown');
}

function canDelete(ctx,run) {
  return ctx?.system.runDeletion === true && !ctx.demo && Boolean(run.projectId && run.id) &&
    ['completed','partial','failed','skipped','canceled'].includes(run.status) &&
    typeof run.finishedAt === 'string' && Number.isFinite(Date.parse(run.finishedAt));
}

function deleteRun(ctx,run,returnTo) {
  const commit = run.head || run.map?.head || run.base || run.map?.base;
  const path = 'projects/'+encodeURIComponent(run.projectId)+'/runs/'+encodeURIComponent(run.id)+'/delete';
  formDialog('Delete run?',[
    h('div','stack',h('strong','',run.repo+' '+runName(run)),
      h('span','','Requested '+date(run.createdAt)+' · '+capitalize(run.status)),
      commit && h('span','',run.number?'Head ':'Commit ',h('code','',commit))),
    h('p','','This permanently deletes the local run, findings and feedback. GitHub comments and checks, project memory and code maps stay in place.')
  ],'Delete run',()=>ctx.change(path,{confirm:run.id},'Run deleted',returnTo),{danger:true});
}

function deleteButton(ctx,run) {
  return h('button',{type:'button',class:'icon-button delete-run',title:'Delete run',
    'aria-label':'Delete run for '+run.repo+' '+runName(run)+' requested '+date(run.createdAt),
    onclick:()=>deleteRun(ctx,run)},
    svg('svg',{viewBox:'0 0 24 24',width:16,height:16,fill:'none',stroke:'currentColor','stroke-width':1.75,
      'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':'true'},
      svg('path',{d:'M4 6h16M9 6V3h6v3M6 6l1 14q0 1 1 1h8q1 0 1-1l1-14M10 10v7m4-7v7'})));
}

// Keep the search term in this tab only, outside the URL and browser storage.
// The list and the selected report can restore each other on Back and Forward.
function rememberList(ctx,run,links) {
  if (!ctx?.navigationState || ctx.view?.focus === undefined) return;
  for (const link of links) link.addEventListener('click',event=>{
    if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const {query,index,filtersOpen}=ctx.view;
    ctx.navigationState.list={id:run.id,path:reviewsPath(ctx.view),query,index,filtersOpen};
  });
}

function runBadge(run) {
  // Completion only describes execution. Reserve green for a passing check.
  if (finishedWithGaps(run)) return badge('Partial coverage','amber');
  if (run.number>0 && run.status==='completed') return badge('Completed','neutral');
  return state(run.status);
}

function runState(run,earlier) {
  const check = checkLabel(run);
  if ((archived(run) || earlier) && !running(run)) {
    return h('div','run-state',runBadge(run),check && h('small','muted',check));
  }
  if (check && needsAttention(run) && run.status==='completed') {
    return h('div','run-state',badge(check,run.gateConclusion==='failure'?'red':'amber'),muted('Completed'));
  }
  return h('div', 'run-state', runBadge(run), check && h('small', needsAttention(run) ? 'red' :
    run.gateConclusion === 'success' ? 'green' : 'muted', check));
}

function findingCount(run,marked) {
  if (!run.number || running(run)) return muted('—');
  if (marked?.length) {
    const highest=findingLevel(marked[0]);
    return h('div','run-evidence',badge(capitalize(highest),tone[highest],false),
      h('small','',fmt(marked.length)+(marked.length===1?' follow-up':' follow-ups')));
  }
  const saved=run.findings || [];
  const worst=severity.find(key=>saved.some(f=>findingLevel(f)===key));
  const extra=run.unsavedFindings>0;
  const known=Array.isArray(run.findings) && (run.status==='completed' || saved.length || extra);
  const text=fmt(saved.length)+(extra?' saved':run.unresolved>0?' confirmed':'');
  const total=worst ? badge(text+' · '+capitalize(worst),tone[worst],false) : muted(known?text:'—');
  const followUps=followUpFindings(run).length;
  if (!extra && !run.unresolved && !followUps) return total;
  return h('div','run-evidence',total,extra && h('small','',fmt(run.unsavedFindings)+' more'),
    run.unresolved>0 && h('small','',fmt(run.unresolved)+' unconfirmed'),
    followUps>0 && h('small','inline',icon('lock',12),fmt(followUps)+(followUps===1?' follow-up':' follow-ups')));
}

export function reviewTable(runs,ctx,latest = ctx?.system.pullStatus === true ? latestSet(ctx) : null,followUps) {
  const rows = runs.map(run => {
    const marked=followUps?.get(run);
    const label = run.repo + ' ' + runName(run);
    const link = anchor(runPath(run),label,'row-link');
    const view = h('a',{class:'icon-button',href:'#/'+runPath(run),'aria-label':'View '+label},h('span','','View'),icon('right'));
    rememberList(ctx,run,[link,view]);
    return [
      h('div', 'run-label', h('span', 'mini-icon', icon(run.number ? 'reviews' : 'map')),
        h('div', 'stack',
          link,
          marked && h('small','marked-finding',marked[0].title),
          h('small', 'inline', run.number ? (run.panel ? 'Panel' : capitalize(run.depth)) : 'Index',
            run.head && h('span', 'inline', icon('commit', 13), hash(run.head)),pullLabel(run,latest)))),
      runState(run,latest && run.number>0 && !latest.has(run)),
      findingCount(run,marked),
      runDuration(run,ctx), relative(run.createdAt),
      canDelete(ctx,run) ? h('div','run-actions',deleteButton(ctx,run),view) : view
    ];
  });
  return table(['Run', 'Status', followUps?'Follow-ups':'Findings', 'Duration', 'Requested', ''], rows, 'runs-table');
}

// A concern is a location, never a confirmed finding or a discussion.
// Its file and line refer to the exact head checked by this run.
function unconfirmedLocations(run,url) {
  if (!(run.unresolved>0)) return null;
  const rows=run.unconfirmed || [];
  function location({path,line}) {
    const text=h('code','',path+':'+line);
    const href=url && sourceURL(run.repo,run.head,path,line ?? 0);
    return href ? h('a',{class:'text-link',target:'_blank',rel:'noopener noreferrer',href},text,icon('external',13)) : text;
  }
  return h('details',{class:'panel discussion-details unconfirmed',open:run.gateConclusion==='action_required' && !pendingSupply(run)},
    h('summary','',rows.length?'Unconfirmed locations · '+fmt(rows.length)+' shown':'Unconfirmed concerns · '+fmt(run.unresolved)),
    h('p','panel-copy','Reviewers lacked independent agreement. These are separate from GitHub discussions. ',
      rows.length ? 'Check the cited lines in the reviewed revision.' : 'No locations were retained. Check the full diff for this revision.',
      rows.length>0 && rows.length<run.unresolved && ' Some locations were omitted.'),
    rows.length>0 && h('ul',{class:'revision-categories','aria-label':'Unconfirmed locations'},
      rows.map(item=>h('li','',location(item),
        h('span','',capitalize(item.severity)+' · '+fmt(item.confirms)+(item.confirms===1?' confirmation':' confirmations'))))));
}

function teams(run) {
  const rows = run.teams || [];
  if (!rows.length) return null;
  return panel('Review teams', run.unresolved > 0 ? badge(fmt(run.unresolved) + ' unconfirmed','amber') : null,
    table(['Model and focus','Requested','Responded','Usable','Nominated','Corroborated','Input tokens','Response tokens','Cost'],
      rows.map(team => [
        h('div', 'stack', h('code','',team.model), h('small','',team.focus)),
        fmt(team.requested),fmt(team.responded),fmt(team.usable),fmt(team.nominated),fmt(team.corroborated),
        fmt(team.inputTokens),fmt(team.outputTokens),
        team.model?.startsWith('heimdallm/') ? dollars(team.costUsd>0 ? team.costUsd : null,true) : 'Plan'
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

function searchText(run,marked) {
  const terms=[run.repo,runName(run),run.head,run.base,
    ...(marked || run.findings || []).map(f=>[f.title,f.path,f.category].join(' '))];
  if (!marked) terms.push(
    ...(run.unconfirmed || []).map(item=>item.path+':'+item.line),
    ...(run.policyFailures || []).map(f=>[f.name,f.path].join(' ')),
    ...(run.supplyChain || []).map(f=>[f.name,f.path].join(' ')));
  return terms.join(' ').toLowerCase();
}

// Hash-prefixed numbers and GitHub references identify exactly one PR number.
// Plain numbers still match commit fragments and path names.
function searchRuns(term,cache) {
  if (!term) return ()=>true;
  const tests=term.split(/\s+/).map(word=>{
    const ref=pullReference(word);
    if (ref && (ref.repo || word.startsWith('#'))) return run=>ref.number===run.number && matchesRepo(ref,run);
    return (run,marked)=>{
      const key=marked || run;
      if (!cache.has(key)) cache.set(key,searchText(run,marked));
      return cache.get(key).includes(word);
    };
  });
  return (run,marked)=>tests.every(test=>test(run,marked));
}

export function reviews(ctx) {
  const view = ctx.view;
  const historyEnabled = ctx.system.pullStatus === true;
  if (!historyEnabled && view.scope!=='followups') view.scope='';
  const followUps=new Map();
  for (const run of ctx.runs) {
    const marked=followUpFindings(run);
    if (marked.length) followUps.set(run,marked.sort((a,b)=>severity.indexOf(findingLevel(a))-severity.indexOf(findingLevel(b))));
  }
  const showFollowUps=followUps.size>0 || view.scope==='followups';
  const latest = latestSet(ctx);
  const hint='Search by repository, #number, PR link, commit, finding or file.';
  const search = h('input', {type:'search', placeholder:'PR, commit or file', 'aria-label':'Search runs',
    'aria-description':hint,title:hint,
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',value:view.query || ''});
  const cache=new Map();
  const failed = latestFailures(latest);
  function choose(key,value) {
    view[key] = value;
    history.replaceState(null,'','#/'+reviewsPath(view));
    filter();
  }
  const control = (key,label) => select(label,filters[key],view[key],event=>choose(key,event.target.value));
  const scopeOptions=filters.scope.filter(([key])=>key==='followups'?showFollowUps:!key || historyEnabled);
  const scopes = scopeOptions.length>1 && h('div',{class:'review-scopes',role:'group','aria-label':'Review history'},
    scopeOptions.map(([value,label])=>h('button',{type:'button',value,onclick:()=>choose('scope',value)},
      value==='followups' && icon('lock',13),!value && !historyEnabled?'All runs':label,
      h('span',{class:'scope-count','aria-hidden':'true'}))));
  const clear = button('Clear filters',()=>{
    const reset=reviewFilters();
    if (view.scope==='followups') reset.scope=view.scope;
    history.replaceState(null,'','#/'+reviewsPath(reset));
    ctx.update({...reset,query:'',index:0});
    document.querySelector('.review-filters input')?.focus({preventScroll:true});
  },'close','small quiet');
  const controls = {days:control('days','Date range'),type:control('type','Run type'),
    status:control('status','Status'),focus:control('focus','Outcome')};
  const count=h('span',{'aria-hidden':'true'});
  const toggle=button(['Filters',count],()=>{
    view.filtersOpen=!view.filtersOpen;
    toggle.setAttribute('aria-expanded',String(view.filtersOpen));
  },'settings','run-filter-toggle');
  toggle.setAttribute('aria-expanded',String(Boolean(view.filtersOpen)));
  toggle.setAttribute('aria-controls','run-filters');
  const applied=h('div','run-filter-tags');
  const resultCount=h('small',{role:'status'});
  const toolbar=h('div','filters review-filters',search,toggle,
    h('div',{id:'run-filters'},Object.values(controls)),applied,h('div','run-filter-result',resultCount,clear));
  function updateFilters() {
    const keys=Object.keys(controls).filter(key=>view[key]);
    count.textContent=keys.length || '';
    applied.replaceChildren(...keys.map(key=>{
      const label=controls[key].selectedOptions[0].textContent;
      const remove=button(label,()=>{
        controls[key].value='';
        choose(key,'');
        toggle.focus();
      },'close','small');
      remove.setAttribute('aria-label','Remove '+label);
      return remove;
    }));
    clear.hidden=!view.query && (!view.scope || view.scope==='followups') && !keys.length;
  }
  function matches(run,findings=run.findings) {
    switch (view.focus) {
      case 'attention': return failed.has(run);
      case 'passed': return run.gateConclusion==='success';
      case 'failed': return run.gateConclusion==='failure';
      case 'action': return run.gateConclusion==='action_required';
      case 'rules': return run.policyFailures?.length > 0 || pendingSupply(run);
      case 'supply': return failed.has(run) && pendingSupply(run);
      case 'critical': return findings?.some(f => ['high','critical'].includes(f.severity));
      case 'findings': return run.findings?.length > 0 || run.unsavedFindings>0;
      case 'unconfirmed': return run.unresolved>0;
      case 'usage': return measuredTokens(run) || reportedCost(run);
      default: return true;
    }
  }
  const description=h('span');
  const list = h('div', '');
  const size = 15;
  function filter(page = 0) {
    view.query = search.value;
    const searched=searchRuns(search.value.trim().toLowerCase(),cache);
    updateFilters();
    const period = reviewPeriod(view.days);
    view.revalidateAt = period.until;
    let items = ctx.runs.filter(run => period.includes(run) && matches(run) &&
      (view.status==='active' ? running(run) : view.status==='finished' ? run.status==='completed' || finishedWithGaps(run) : !view.status || view.status===run.status) &&
      (!view.type || (run.number ? 'review' : 'map') === view.type) &&
      searched(run));
    const inHistory=items.length;
    if (scopes) {
      // Even an earlier or closed revision may still have a job to cancel.
      const subsets = {'':historyEnabled?items.filter(run=>!run.number || running(run) || latest.has(run)):items,
        all:items,closed:items.filter(closedPR),followups:items.filter(run=>{
          const marked=followUps.get(run);
          return marked && matches(run,marked) && searched(run,marked);
        })};
      for (const tab of scopes.children) {
        tab.setAttribute('aria-pressed',String(tab.value===view.scope));
        tab.lastChild.textContent=fmt(subsets[tab.value].length);
      }
      items=subsets[view.scope];
    }
    const scopeDescription=view.scope==='followups' ? 'Private to Argus administrators. Open a review to see marked findings, including those on older revisions.' :
      !historyEnabled ? 'Pull request reviews and code map builds.' :
      view.scope==='closed' ? 'PRs marked closed or merged on GitHub.' :
      view.scope==='all' ? 'Includes older revisions and closed PRs.' :
      'Latest reviews for open PRs and PRs with unknown status, plus active jobs and code maps.';
    if (description.textContent!==scopeDescription) description.textContent=scopeDescription;
    const summary=clear.hidden ? '' : fmt(items.length)+(items.length===1?' matching run':' matching runs');
    if (resultCount.textContent!==summary) resultCount.textContent=summary;
    if (view.restore) {
      const index = items.findIndex(run=>run.id===view.restore);
      if (index>=0) page=Math.floor(index/size);
      delete view.restore;
    }
    view.index = Math.min(Math.max(0, Math.ceil(items.length / size) - 1), page);
    const start = view.index * size;
    if (!items.length) {
      list.replaceChildren(view.scope==='followups' && !followUps.size ?
        empty('reviews','No follow-ups','Choose Rate finding → Follow-up in a report to return to it here.',
          button(historyEnabled?'View all history':'View all runs',()=>choose('scope',historyEnabled?'all':''),'clock','small')) :
        historyEnabled && inHistory && view.scope!=='followups' ?
        empty('reviews',clear.hidden?'No current runs':'No matching runs here',
          fmt(inHistory)+(inHistory===1?' run matches':' runs match')+' in All history.',
          button('View all history',()=>choose('scope','all'),'clock','small')) :
        ctx.runs.length ? empty('search', 'No matching runs', 'Try another search term or clear the filters.') :
        empty('reviews', 'No runs yet', 'Your queued reviews, completed scans and code maps will appear here.'));
      return;
    }
    const previous = button('Previous', () => filter(view.index - 1), 'left', 'small');
    const next = button('Next', () => filter(view.index + 1), 'right', 'small');
    previous.disabled = !start;
    next.disabled = start + size >= items.length;
    list.replaceChildren(reviewTable(items.slice(start, start + size),ctx,historyEnabled && latest,
      view.scope==='followups'?followUps:null), h('div', 'pager',
      muted(items.length>size ? (start + 1) + '–' + Math.min(start+size, items.length) + ' of ' : '',
        fmt(items.length),items.length===1 ? ' run' : ' runs'),
      items.length > size && actions(previous, next)));
  }
  search.addEventListener('input', () => filter());
  filter(view.index);
  return [
    heading('Reviews',description,runControl(ctx)),
    reviewNotice(ctx),
    panel(null, null, scopes, toolbar, list)
  ];
}

function cancel(ctx, run) {
  formDialog('Cancel run?', h('p', '', 'Stop the current run for ', h('strong', '', run.repo + ' ' + runName(run)),
    '? Any comments already published on GitHub will remain.'), 'Cancel run',
    () => ctx.change('runs/' + encodeURIComponent(run.id) + '/cancel', {}, 'Cancellation requested'), {danger:true});
}

// Use fixed explanations for known categories. The raw response and the
// names requested by the model are never part of this report.
const searchIssues=new Map([
  ['format','The reply did not fit the required format or size.'],
  ['shape','The reply used unsupported fields.'],
  ['review','Argus ignored review votes submitted during search.'],
  ['missing','The reply had no lookup list.'],
  ['limit','The model requested more than four lookups in a pass.'],
  ['provider','The provider did not complete the search.']
]);

function searchSummary({searchPlans:plans,searchUnavailable:failed=0,searchIssue:issue,lookups=0,matched=0,skippedLookups:skipped=0}) {
  if (![plans,failed,lookups,matched,skipped].every(validCount) || !plans || failed>plans ||
      matched>lookups || lookups+skipped>4*plans) return null;
  const result=lookups ? 'Model requests returned new excerpts for '+fmt(matched)+' of '+fmt(lookups)+(lookups===1?' lookup.':' lookups.') :
    failed===plans || skipped ? 'Argus used the automatic selection alone.' : 'The model requested no additional excerpts.';
  return h('p','result-reasons',result,
    failed>0 && ' No usable search response for '+fmt(failed)+(failed===1?' pass.':' passes.'),
    failed>0 && searchIssues.has(issue) && ' '+searchIssues.get(issue),
    skipped>0 && ' Argus skipped '+fmt(skipped)+(skipped===1?' unsupported request.':' unsupported requests.'));
}

// Only saved counts can describe the context prepared for this revision.
// The map can include many more files and says nothing about provider input.
function reviewSources(run) {
  const {sources:s,number}=run;
  if (!number || !s || !validCount(s.searchable)) return null;
  if ([s.changed,s.source,s.tests,s.docs,s.guidance].some(n=>n!==undefined && !validCount(n))) return null;
  const groups=[['Edited code',s.changed],['Related code',s.source],['Tests',s.tests],['Documentation',(s.docs||0)+(s.guidance||0)]];
  const total=groups.reduce((sum,[,n])=>sum+(n||0),0);
  if (!validCount(total)) return null;
  return h('section',{class:'review-result panel','aria-label':'Supporting context'},
    h('div','result-heading',h('h2','','Supporting context'),
      h('span','',fmt(s.searchable)+(s.searchable===1?' searchable file':' searchable files'))),
    total>0 && h('dl',{'class':'result-numbers','aria-label':'Excerpts by source'},
      groups.map(([label,n])=>h('div','',h('dt','',label),h('dd','',fmt(n||0))))),
    h('p','result-reasons',total>0 ?
      fmt(total)+(total===1?' excerpt prepared':' excerpts prepared')+' from the PR revision. Counts can repeat across passes. Only verified changes count toward coverage.' :
      'Argus prepared no extra excerpts from the PR revision.',
      s.limited===true && ' Some files exceeded search limits.',
      s.clipped===true && ' Only a selection fit alongside the changes.'),
    validCount(s.together) && s.together>0 && s.together<=(s.source||0)+(s.tests||0) && h('p','result-reasons',
      'Current code includes '+fmt(s.together)+(s.together===1?' excerpt':' excerpts')+
      ' from files often edited alongside this change.'),
    relatedEdits(run),
    s.guidance>0 && h('p','result-reasons',
      'Documentation includes '+fmt(s.guidance)+(s.guidance===1?' excerpt':' excerpts')+
      ' from project guidance near the edits. These describe expected behavior. They cannot change the merge rules.'),
    s.earlierEnabled===true && (s.earlier===undefined || validCount(s.earlier)) && h('p','result-reasons',
      s.earlier>0 ? 'Source history added '+fmt(s.earlier)+(s.earlier===1?' earlier excerpt.':' earlier excerpts.') :
        'Source history was on. No earlier excerpts were included.',
      s.earlierLimited===true && ' The history search reached its limit.'),
    s.discussionEnabled===true && (s.decisions===undefined || validCount(s.decisions)) &&
      h('p','result-reasons',s.discussionUnavailable===true ?
        'Argus couldn’t check previous discussions. The review continued without them.' :
        s.decisions>0 ? 'Argus included '+fmt(s.decisions)+(s.decisions===1?' maintainer reply':' maintainer replies')+' from resolved discussions on this PR.' :
        'Discussion context was on. No replies were included.',
        s.discussionLimited===true && ' Some replies exceeded the context limit.'),
    searchSummary(s));
}

function reviewProgressSummary(run) {
  const c=run.coverage;
  if (!c || running(run)) return null;
  const trimmed = validCount(c.contextTrimmed) && c.contextTrimmed > 0 && ['completed','partial'].includes(run.status) &&
    'Argus omitted optional surrounding lines for ' + fmt(c.contextTrimmed) +
      (c.contextTrimmed === 1 ? ' path.' : ' paths.') + ' All changed lines remained required.';
  if (!c.parallel) return trimmed && h('p','panel panel-copy',trimmed);
  const teams=run.teams||[];
  const sum=key=>teams.reduce((n,t)=>n+(t[key]||0),0);
  const b=c.ballots;
  const {effective,splits,deletionLabel}=replacementPasses(c);
  const metric=(label,value)=>h('div','',h('dt','',label),h('dd','',value));
  const blocked=run.status==='failed' || run.status==='partial';
  const partial=run.status==='partial' && c.completed>0 && c.completed===effective;
  const title=partial?'Partial coverage':blocked?'Review incomplete':run.status==='completed'?'Review complete':'Review stopped';
  const ratio=(n,total)=>fmt(n)+' / '+fmt(total);
  return h('section',{class:'review-result panel','aria-label':'Review coverage'},
    h('div','result-heading',h('h2','',title),
      h('span','',runDuration(run))),
    h('dl','result-numbers',
      metric(c.fixtures?'Verified in scope':'Verified paths',ratio(c.verified,c.paths)),
      b ? metric('Passes verified', effective===null ? 'Unavailable' : ratio(c.completed??0,effective)) :
        metric('Passes started',ratio(c.started,c.planned)),
      teams.length>0 && metric('Worker replies',ratio(sum('responded'),sum('requested'))),
      teams.length>0 && metric(b?'Validated answers':'Parsed answers',fmt(b?.valid??sum('usable')))),
    h('progress',{'aria-label':'Verified paths',value:c.verified,max:c.paths||1}),
    trimmed && h('p','result-reasons',trimmed),
    c.fixtures>0 && h('p','result-reasons',fmt(c.paths+c.fixtures)+' changed paths · '+fmt(c.fixtures)+' fixture paths outside model scope'),
    (splits>0 || deletionLabel) && h('p','result-reasons',
      [splits>0 && fmt(splits)+(splits===1?' pass split':' passes split')+' for a second review',deletionLabel].filter(Boolean).join(' · ')),
    b && h('p','result-reasons',
      [c.rejected && fmt(c.rejected)+(c.rejected===1?' pass':' passes')+' below requirements', b.missing && fmt(b.missing)+' missing answers',
        b.malformed && fmt(b.malformed)+' invalid formats',b.unanchored && fmt(b.unanchored)+' invalid line references',
        b.incomplete && fmt(b.incomplete)+' without assigned paths', c.binary && fmt(c.binary)+' binary paths',
        c.excluded && fmt(c.excluded)+' excluded changes'].filter(Boolean).join(' · ')),
    blocked && !b && sum('usable')>0 && h('p','result-reasons','Parsed answers still need independent reviewers and valid changed lines. This earlier run did not record individual rejection reasons.'));
}

const reportModes = [['findings','Findings and counts'],['summary','Counts only']];
const validCount = value => Number.isSafeInteger(value) && value >= 0;
const validRevision = sha => typeof sha === 'string' && /^[0-9a-f]{40}([0-9a-f]{24})?$/i.test(sha);

function pullURL({repo,number}) {
  if (typeof repo!=='string' || !/^[a-z0-9_-]+\/[a-z0-9_.-]+$/i.test(repo) ||
      ['.','..'].includes(repo.split('/')[1]) || !validCount(number) || number===0) return null;
  return 'https://github.com/'+repo+'/pull/'+number;
}

// This check covers the whole PR at review time. Syncing the individual
// discussions linked to this run's findings cannot update its verdict.
function discussionRequirements(ctx,project,run,url) {
  const gate=run.discussionGate;
  if (!gate) return null;
  const {total,open,missingReasons}=gate;
  const {unavailable,blocked}=discussionStatus(gate);
  return h('section',{class:'panel discussion-check','aria-label':'PR discussion requirements'},
    h('div','panel-top',h('h2','','PR discussion requirements'),badge(blocked?'Blocked':'Passed',blocked?'red':'green')),
    h('p','panel-copy',unavailable ?
      'Argus could not verify all GitHub review threads across all revisions at check time. Check GitHub access and run the review again.' :
      fmt(total)+(total===1?' thread':' threads')+' across all revisions at check time · '+fmt(open)+' open · '+
        fmt(missingReasons)+' missing a valid reason.'+(open && missingReasons?' A thread can count in both groups.':'')),
    blocked && !unavailable && h('div','panel-copy',
      missingReasons>0 && replyHelp(),
      h('p','',open ? 'Resolve each open thread and run the review again.' :
        'Run the review again after adding the missing '+(missingReasons===1?'reason.':'reasons.'))),
    blocked && h('div','panel-actions',checkThreads(ctx,project,run,url),
      url && h('a',{href:url+'/files',target:'_blank',rel:'noopener noreferrer',class:'text-link'},
        'View changed files on GitHub',icon('external',14))));
}

function reportCounts(report) {
  if (report.mode==='summary') return 'Counts only';
  const label=report.mode==='threads' ? (report.shown===1?' discussion':' discussions') :
    (report.shown===1?' finding shown':' findings shown');
  return fmt(report.shown)+label+' · '+fmt(report.withheld)+' withheld';
}

// The index is the original finding position, independent of severity sorting.
function reportDiscussions(ctx,run) {
  const report=run.githubReport;
  const entries=new Map();
  const synced=Number.isFinite(Date.parse(report?.syncedAt));
  let open=0, resolved=0, outdated=0;
  const threads=Array.isArray(report?.threads)?report.threads:[];
  for (const thread of threads) {
    if (!validCount(thread?.index) || !run.findings?.[thread.index] || entries.has(thread.index)) continue;
    const link=reportLink(run,thread.url,true);
    if (!link) continue;
    link.addEventListener('click',()=>{ ctx.view.returnFromDiscussion=run.id; });
    const replies=thread.replies ?? 0;
    if (synced) {
      if (thread.resolved) resolved++;
      else open++;
      if (thread.outdated) outdated++;
    }
    const content=h('div','github-discussion',link,
      !synced ? badge('Unsynced','neutral',false) :
        thread.resolved ? badge('Resolved','green') : badge('Open','blue'),
      synced && thread.outdated && badge('Outdated','amber',false),
      synced && validCount(replies) && muted(fmt(replies)+(replies===1?' reply':' replies')));
    entries.set(thread.index,{content,url:thread.url,resolved:!!thread.resolved,outdated:!!thread.outdated});
  }
  return {entries,synced,open,resolved,outdated,incomplete:entries.size!==threads.length};
}

function syncDiscussions(ctx,run) {
  const error=h('span',{role:'alert',class:'form-error',hidden:true});
  const sync=button('Sync discussions',async ()=>{
    delete ctx.view.returnFromDiscussion;
    sync.disabled=true;
    sync.textContent='Syncing…';
    error.hidden=true;
    try {
      await ctx.change('runs/'+encodeURIComponent(run.id)+'/report/sync',{},'GitHub discussions synced');
    } catch {
      error.textContent='Sync failed. Check GitHub access and try again.';
      error.hidden=false;
    } finally {
      sync.disabled=false;
      sync.replaceChildren(icon('refresh'),'Sync discussions');
    }
  },'refresh','small');
  sync.dataset.discussionSync=run.id;
  return h('div','github-sync',sync,error);
}

function reportDelivery(ctx,run,discussions,jump) {
  const report=run.githubReport;
  if (!report && (!run.restricted || running(run))) return null;
  const {entries,synced,open,resolved,outdated,incomplete}=discussions;
  const issue=report?.threadFailure || incomplete;
  const label=report?.failed?'Delivery unconfirmed':issue?'Check discussions':report?'Report posted':run.gateConclusion?'Merge check only':'Local only';
  const summary=report?.failed?'Check the PR for an existing comment before trying again.':
    issue?fmt(entries.size)+' confirmed discussion links':report?reportCounts(report):run.gateConclusion?'GitHub received the check result. The review stayed in Argus.':
      'Argus has no record of a report posted to this PR.';
  const canSync=ctx.system.github && ctx.system.githubThreads && !ctx.system.offline && !ctx.demo;
  return h('section',{class:'panel github-delivery','aria-label':'GitHub delivery'},
    h('div','stack',h('strong','inline',icon('reviews',15),'GitHub',badge(label,report?.failed || issue?'amber':report?'green':'neutral',false)),
      h('p','',summary)),
    !ctx.demo && report && !report.failed && reportLink(run,report.url),
    issue && h('p','github-issue','Argus could not confirm every discussion. Check Files changed on GitHub before retrying.'),
    entries.size>0 && h('div','github-discussions',
      h('div','inline',synced ? [
        badge(fmt(open)+' open','blue'),badge(fmt(resolved)+' resolved','green'),badge(fmt(outdated)+' outdated','amber',false),
        h('small','','Synced ',relative(report.syncedAt))
      ] : [badge('Unsynced','neutral',false),h('small','','Sync to check replies and resolution.')]),
      actions(jump,canSync && syncDiscussions(ctx,run)),
      h('p','','Open a discussion below to ',h('strong','','Reply'),' or ',h('strong','','Resolve conversation'),
        ' on GitHub. Finding ratings stay in Argus.')));
}

function validReportText(text,permit) {
  return typeof text==='string' && text.trim() && !text.includes(permit);
}

function validThreadPreview(run,result) {
  if (!result.shown) return !result.reviewBody &&
    (result.threads==null || (Array.isArray(result.threads) && !result.threads.length));
  if (!Array.isArray(result.threads) || result.threads.length!==result.shown ||
      !validReportText(result.reviewBody,result.permit)) return false;
  const seen=new Set();
  for (const draft of result.threads) {
    if (!validCount(draft?.index) || seen.has(draft.index) || !validCount(draft.line) || !draft.line ||
        !validReportText(draft.path,result.permit) || !validReportText(draft.body,result.permit)) return false;
    const finding=run.findings?.[draft.index];
    if (finding?.path!==draft.path || finding.line!==draft.line) return false;
    seen.add(draft.index);
  }
  return true;
}

function previewContents(result) {
  const block=(label,body)=>h('div','github-block',h('strong','',label),h('pre','',body));
  const parts=[block('PR comment',result.body)];
  if (result.mode==='threads' && result.shown) {
    parts.push(block('Review introduction',result.reviewBody));
    result.threads.forEach(({path,line,body},i)=>{
      parts.push(block([h('span','','Inline '+(i+1)),h('code','',path+':'+line)],body));
    });
  }
  return parts;
}

function previewReport(ctx,project,run) {
  const path='runs/'+encodeURIComponent(run.id)+'/report';
  const modes=ctx.system.githubThreads ? [['threads','Inline discussions'],...reportModes] : reportModes;
  const mode=select('Report contents',modes,modes[0][0],load);
  const guidance=h('small','');
  const body=h('div',{class:'github-body',tabindex:0,role:'region','aria-label':'Comment text',hidden:true});
  const counts=h('span',{class:'muted',role:'status'});
  const error=h('p',{class:'form-error',role:'alert',hidden:true});
  const approval=h('input',{type:'checkbox',autocomplete:'off',disabled:true,onchange:validate});
  const publish=button('Post to GitHub',submit,'reviews','primary');
  const cancel=button('Cancel',()=>dialog.close());
  const reload=button('Refresh preview',load,'refresh','small');
  const destination=run.repo+' #'+run.number;
  const dialog=modal('Preview GitHub report',h('div','',
    h('div','dialog-content',
      h('div','stack',h('strong','inline',icon('reviews'),destination),
        h('small','inline','Base',hash(run.base),icon('right',13),'Head',hash(run.head),
          run.status==='partial' && badge('Partial review','amber',false))),
      note(project.private===true?'Anyone with access to this private repository can read the report and comments.':
        'This report will be publicly visible on GitHub. Check the preview for private information.','amber'),
      h('div','stack',h('div','github-contents',mode,counts),guidance),
      body,error,
      h('label','check-field',approval,h('strong','','I approve posting this preview to '+destination+'.'))),
    h('div','dialog-actions',cancel,reload,publish)),'github-preview');
  let permit='',approvedMode='',generation=0;
  dialog.addEventListener('close',()=>{generation++;clear();},{once:true});
  load();

  function validate() {
    publish.disabled=!(dialog.open && permit && mode.value===approvedMode && approval.checked && !approval.disabled);
  }

  function clear() {
    permit=approvedMode='';
    approval.checked=false;
    approval.disabled=publish.disabled=true;
    counts.textContent=body.textContent=error.textContent='';
    body.hidden=reload.hidden=error.hidden=true;
  }

  function unavailable(message) {
    clear();
    error.textContent=message;
    error.hidden=reload.hidden=false;
  }

  async function load() {
    if (!dialog.open || dialog.hasAttribute('aria-busy')) return;
    const current=++generation;
    const requested=mode.value;
    clear();
    guidance.textContent=requested==='threads' ?
      'Argus opens one discussion per eligible finding and reuses matches. Links in the PR comment replace placeholders once GitHub assigns them. Switching modes keeps existing discussions and replies.' :
      'Argus creates or updates one PR comment. Switching modes keeps existing discussions and replies.';
    counts.textContent='Checking the current revision…';
    try {
      const result=await ctx.post(path+'/preview',{mode:requested});
      if (!dialog.open || current!==generation) return;
      if (result?.repo!==run.repo || result.number!==run.number || !validRevision(result.head) || !validRevision(result.base) ||
          result.head!==run.head || result.base!==run.base || result.mode!==requested ||
          !validCount(result.shown) || !validCount(result.withheld) ||
          typeof result.permit!=='string' || !result.permit.trim() ||
          !validReportText(result.body,result.permit) || (requested==='threads' && !validThreadPreview(run,result))) {
        unavailable('The preview does not match this saved review. Refresh the run and check both commits.');
        return;
      }
      permit=result.permit;
      approvedMode=requested;
      counts.textContent=reportCounts(result);
      if (requested==='threads' && !result.shown) {
        guidance.textContent='No finding is eligible for an inline discussion. Argus will update only the PR comment and keep existing discussions.';
      }
      body.replaceChildren(...previewContents(result));
      body.hidden=false;
      body.scrollTop=0;
      approval.disabled=false;
    } catch {
      if (dialog.open && current===generation) unavailable('Preview unavailable. Check repository access and confirm that this PR still has the same head and base.');
    }
  }

  async function submit() {
    validate();
    if (publish.disabled || dialog.hasAttribute('aria-busy')) return;
    const data={permit,mode:approvedMode};
    permit='';
    publish.disabled=cancel.disabled=approval.disabled=mode.disabled=true;
    dialog.setAttribute('aria-busy','true');
    publish.textContent='Posting…';
    try {
      await ctx.change(path,data,'GitHub report submitted');
      dialog.close();
    } catch {
      if (dialog.open) unavailable('Delivery could not be confirmed. Check the PR before requesting another preview.');
    } finally {
      data.permit='';
      dialog.removeAttribute('aria-busy');
      mode.disabled=cancel.disabled=false;
      publish.textContent='Post to GitHub';
    }
  }
}

export function reviewDetail(ctx, id) {
  const run = ctx.runs.find(r => r.id === id);
  const current = latestReviews(ctx);
  const latest = ctx.system.pullStatus === true ? new Set(current.map(item=>item.run)) : null;
  const queue = queueNavigation(ctx,id,current);
  const listOrigin = ctx.navigationState?.list;
  const origin = queue ? ctx.navigationState.queue.origin : listOrigin?.id===id ? listOrigin.path :
    latest && run?.number && !latest.has(run) && !running(run) ? 'reviews?scope=all' : 'reviews';
  const fromFollowUps=listOrigin?.id===id && reviewFilters(origin.split('?')[1]).scope==='followups';
  const back = queue || anchor(origin,fromFollowUps?'Follow-ups':'All runs','back','left');
  if (!run) return [back, empty('search', 'Run unavailable', 'Check the selected organization and refresh the review list.')];
  const project = ctx.projects.find(p => p.id === run.projectId);
  const canRerun = !closedPR(run) && !ctx.demo && ctx.system.github && !ctx.system.offline && project?.enabled && (!run.number || reviewerAvailable(ctx.system,project));
  const canReport=!archived(run) && !ctx.demo && ctx.system.github && ctx.system.githubReports && !ctx.system.offline && project?.enabled &&
    run.restricted && run.number>0 && run.coverage?.verified>0 && run.reason==='manual' && ['completed','partial'].includes(run.status);
  const url = !ctx.demo && pullURL(run);
  const gitLink = url && h('a', {href:url, target:'_blank', rel:'noopener noreferrer', class:'button'}, 'GitHub', icon('external'));
  // Feedback addresses the stored finding index, even when display order differs.
  const findings = (run.findings || []).map((finding,index) => ({finding,index}))
    .sort((a,b) => severity.indexOf(findingLevel(a.finding)) - severity.indexOf(findingLevel(b.finding)));
  const discussions=reportDiscussions(ctx,run);
  const active = running(run);
  const comparison = active ? null : reviewDelta(ctx,run);
  const history = fileHistory(ctx,project,run);
  for (const item of findings) {
    const {finding:f,index}=item;
    const thread=discussions.entries.get(index)?.content;
    const title=h('strong','',f.title || f.category || 'Finding');
    const location=h('small','',f.category && f.category + ' · ', f.path && h('code','',f.path+(f.line?':'+f.line:'')));
    const feedback=findingActions(ctx,project,run,index,!run.restricted && projectNoteButton(ctx,project,f.path),history(f));
    item.row=thread ?
      h('li','discussion-row',state(findingLevel(f)),
        h('div','stack',title,location,comparison?.markers[index],findingEvidence(f)),thread,feedback) :
      h('li','',state(findingLevel(f)),h('div','stack',title,location,comparison?.markers[index],findingEvidence(f),feedback));
  }
  if (fromFollowUps) {
    const saved=ctx.view.findingFilters ||= {rating:'follow_up'};
    if (saved.rating==='follow_up' && !followUpFindings(run).length) saved.rating='';
  }
  const plan=fixPlan(ctx,run,findings,discussions,archived(run));
  const filter=findingFilters(ctx,run,findings,discussions,comparison,plan);
  const priorUsage = run.workers > 0 || run.inputTokens > 0 || run.outputTokens > 0 || run.costUsd > 0;
  const hasMemory = run.memory && Object.values(run.memory).some(n=>n>0);
  const waiting = active && !findings.length;
  const usageCount = n => active && !n ? '—' : fmt(n);
  const item = (name, value) => h('div', 'setting', h('dt', '', name), h('dd', '', value));
  const shortfall=run.number>0 && replyShortfall(run);
  const queuedHint=run.status==='queued' && run.message==='Waiting for an available worker.';
  const message=run.message && !shortfall && !queuedHint && !(active && run.coverage?.parallel) &&
    note(run.message, run.status === 'failed' ? 'red' : run.status === 'partial' ? 'amber' : 'blue');
  const waited=queueTime(run);
  const seconds=elapsed(run,ctx);
  const timing=!active && waited && seconds>=0 && h('small','outcome-timing',
    'Time in queue '+waited+' · Review time '+(seconds<1?'under 1s':duration(seconds)));
  // Saved runs can predate the current allocation rules. Use the recorded
  // assignments across passes, never an estimate from today’s project.
  const assignments=!active && run.teams?.length && run.teams.every(team=>validCount(team?.requested)) ?
    run.teams.reduce((sum,team)=>sum+team.requested,0) : null;
  const details=h('div', 'split',
      panel('Run details', null, h('dl', 'settings-list',
        item('Trigger', triggerNames.get(run.reason) || run.reason || '—'),
        run.startedAt && item('Started', date(run.startedAt)), run.finishedAt && item('Finished', date(run.finishedAt)),
        seconds>=0 && item('Duration', runDuration(run,ctx)),
        run.number > 0 && item('Review policy', run.panel ? 'Independent panel' : capitalize(run.depth)),
        run.number>0 && active && run.team>0 && item('Reviewer limit',teamSummary(ctx.system,run)),
        run.number>0 && validCount(assignments) && item('Reviewer assignments',fmt(assignments)),
        run.number>0 && !active && run.coverage?.parallel && run.team>0 && item('Concurrent slots',fmt(run.team)))),
      panel('Revision and map', run.map && anchor('map/' + encodeURIComponent('run:' + run.id), 'Explore map', 'text-link'),
        h('dl', 'settings-list', run.baseRef && item('Base branch', h('bdi','',run.baseRef)),
          item('Base', hash(run.base || run.map?.base)), item('Head', hash(run.head || run.map?.head)),
          !active && run.coverage && !run.coverage.parallel && item('Paths verified',fmt(run.coverage.verified) + ' of ' + fmt(run.coverage.paths)),
          !active && run.coverage && !run.coverage.parallel && item('Passes started',fmt(run.coverage.started) + ' of ' + fmt(run.coverage.planned)),
          item(run.number ? 'Base files' : 'Indexed files', fmt(run.map?.files)),
          run.map?.pr_index && item(run.map.pr_index.overlay ? 'Base with PR changes' : 'PR head index',
            fmt(run.map.pr_index.files)+' files · '+fmt(run.map.pr_index.edges)+' links'),
          run.number > 0 && item('Changed files', fmt(run.map?.changed)), run.number > 0 && item('Impacted files', fmt(run.map?.impacted)))));
  const check=run.gateConclusion && panel('Merge check', badge(capitalize(run.gateConclusion.replaceAll('_', ' ')),
      run.gateConclusion === 'success' ? 'green' : run.gateConclusion === 'failure' ? 'red' : 'amber'),
      h('p', 'panel-copy', 'GitHub enforces this result only when Argus / review is required by branch rules.'));
  const replacement=replacementReport(ctx.runs,run);
  const safety=run.number > 0 && reviewSafety(ctx,run,replacement);
  const rules=run.policyFailures?.length > 0 && panel('Safeguard failures', badge(fmt(run.policyFailures.length),'red'),
      h('ul', 'findings', run.policyFailures.map(rule => h('li','', icon('warning'),
        h('div', 'stack', h('strong','', rule.name), h('code','',rule.path), h('p','',rule.reason))))));
  const usage=[
    run.number > 0 && h('div', 'split',
      panel('Sleipnir usage', active ? muted(priorUsage ? 'Earlier passes' : 'Pending') :
        attemptsButton(ctx,project,run), h('dl', 'settings-list',
        item('Models', modelList(run)),
        (!active || priorUsage) && [item(run.coverage?.parallel?'Worker replies':'Workers observed', usageCount(run.workers)), item('Input tokens', usageCount(run.inputTokens)),
          item('Response tokens', usageCount(run.outputTokens)),
          run.providerTurns>0 && [item('Reported reasoning tokens',fmt(run.reasoningTokens||0)),item('Provider turns',fmt(run.providerTurns)),item('Output limit reached',fmt(run.cutoffs||0))],
          item('Reported cost', cost(run))],
        (!active || run.posted > 0) && (discussions.entries.size ? item('Linked discussions',fmt(discussions.entries.size)) : item('Comments posted',fmt(run.posted)))),
        active && !priorUsage && h('p','panel-copy','Usage totals appear when a review pass finishes.'),
        run.coverage?.parallel && priorUsage && h('p','panel-copy',run.providerTurns?
          'Output includes reported reasoning and discarded replies. Input includes cache reads and repeated context across assignments.':
          'This earlier run recorded total output including reasoning. A separate reasoning count is unavailable.')),
      run.restricted ? panel('Review memory',badge('Excluded','neutral',false),
        h('p','panel-copy','Argus leaves out saved notes when a PR’s origin requires approval.')) :
      panel('Review memory', project && anchor('memory/' + encodeURIComponent(project.id), 'View memory', 'text-link'),
        active && !hasMemory ? h('p','panel-copy','No memory use reported yet.') :
        h('dl', 'settings-list', item('Included', fmt(run.memory?.included)), item('Active', fmt(run.memory?.active)),
          item('Pending', fmt(run.memory?.pending)), item('Stale or expired', run.memory ? fmt(run.memory.stale + run.memory.expired) : '—')))),
    run.number > 0 && teams(run),
  ];
  const unknownCount=!findings.length && (run.status!=='completed' || !Array.isArray(run.findings));
  const findingCount=muted(waiting?'Pending':unknownCount?'Unknown':fmt(findings.length));
  const findingList=run.number > 0 && panel('Findings', plan || comparison && !waiting ?
      h('div','delta-toolbar',findingCount,plan?.button,comparison && !waiting && comparison.toggle) : findingCount,
      run.unsavedFindings>0 && note(fmt(run.unsavedFindings)+' additional confirmed findings exceeded the saved report limit. The list shows the highest severity findings first.','amber'),
      comparison?.content, filter.control,
      findings.length ? [
        h('ol', {id:'saved-findings',class:'findings'}, findings.map(item=>item.row)),
        filter.empty
      ] :
        waiting ? h('p','panel-copy','Awaiting review results.') :
        empty('shield', 'No findings recorded', unknownCount && run.status==='completed' ?
          'The finding count is unavailable for this run.' : run.unresolved>0 ? 'Check the unconfirmed concerns separately.' :
          run.status === 'completed' ? 'This run returned no findings.' :
          'An unfinished review cannot establish that a pull request is clear.'));
  const concerns=!active && run.number>0 && unconfirmedLocations(run,url);
  const coverage=reviewProgressSummary(run);
  const sources=reviewSources(run);
  const omissions=!active && coverageOmissions(run);
  const gate=run.number>0 && discussionRequirements(ctx,project,run,url);
  const delivery=run.number>0 && reportDelivery(ctx,run,discussions,filter.jump);
  const newer = !active && run.number>0 && !closedPR(run) &&
    (current.find(({run:item})=>item.id!==run.id && item.repo===run.repo &&
      item.projectId===run.projectId && item.number===run.number)?.run || replacement);
  const disclosure = discussions.entries.size>0 && h('details','panel discussion-details',
    h('summary','', 'Review details, code context and usage'),details,usage);
  const outcome = !active && run.number>0 && reviewOutcome(run,newer,{
    findings:findingList, concerns, rules, safety, gate, check, shortfall, canRerun, timing,
    omissions,sources,coverage:run.coverage?.parallel && coverage, details:disclosure || details
  },ctx.view);
  const sections = !outcome ? [coverage,omissions,gate,delivery,message,sources,details,check,safety,rules,usage,findingList] :
    [outcome,message,delivery,concerns,findingList,rules,gate,safety,check,coverage,omissions,sources,disclosure || [details,usage]];
  return [
    back,
    heading(run.repo + ' ' + runName(run), h('span', 'inline', runBadge(run), pullLabel(run,latest), 'Requested ' + date(run.createdAt)),
      !ctx.demo && gitLink,
      canDelete(ctx,run) && button('Delete run',()=>deleteRun(ctx,run,origin),null,'quiet danger-text'),
      canReport && button('Preview GitHub report',()=>previewReport(ctx,project,run),'eye'),
      !ctx.demo && running(run) && button('Cancel run', () => cancel(ctx, run), 'stop', 'danger'),
      !running(run) && canRerun && button(run.number ? 'Run again' : 'Rebuild map',
        () => runDialog(ctx, project, !run.number, run.number, {head:run.head,base:run.base,baseRef:run.baseRef}), 'refresh', 'primary')),
    runProgress(ctx,run),
    sections
  ];
}
