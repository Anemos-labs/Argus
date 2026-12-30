import {h, icon, anchor, badge, date, duration, fmt} from './ui.js';
import {activityScene} from './constellation.js';
import {stageNames as stages} from './stagehistory.js';
import {explanations,stageBreakdown,tickStageTimes} from './stagetimes.js';
import {queueMS} from './usage.js';

const preparing = stage => ['access','github','checkout','map','inventory'].includes(stage);
const stageLabel = run => run.status==='queued' ? 'Queued' :
  Object.hasOwn(stages,run.live?.stage) ? stages[run.live.stage] : 'In progress';
const finishing={
  verify:'Checking the revision and review settings again before publishing.',
  publish:'Sending results to GitHub.',
  finalize:'Updating the GitHub check. A completed review can still need action.'
};
const count = value => Number.isSafeInteger(value) && value >= 0;
// A replacement retires one scheduled pass. Its replacement work is
// already in planned. Older runs have splits but no deletionRetries.
export function replacementPasses(coverage) {
  const {planned, repacked = 0, deletionRetries = 0, completed = 0, partialPasses = 0, rejected = 0} = coverage || {};
  const unavailable = {effective:null, splits:0, deletionLabel:''};
  if (!count(planned) || !count(repacked) || repacked > planned) return unavailable;
  const effective = planned - repacked;
  if (!count(completed) || completed > effective || !count(partialPasses) ||
      partialPasses > effective - completed || !count(rejected) || rejected > effective - completed - partialPasses) return unavailable;

  // A missing breakdown must not invalidate an independently known total.
  if (!count(deletionRetries) || deletionRetries > repacked) {
    return {effective, splits:0, deletionLabel:''};
  }
  const deletionLabel = deletionRetries === 0 ? '' :
    fmt(deletionRetries) + (deletionRetries === 1 ? ' deletion retry' : ' deletion retries');
  return {effective, splits:repacked - deletionRetries, deletionLabel};
}
const ratio = (n, total) => fmt(n) + ' of ' + fmt(total);
const path = run => 'reviews/' + encodeURIComponent(run.id);

// The queue and worker clocks start at different times. Never estimate a
// start time from the order of the reviews list or from reviewer capacity.
export function queueTime(run) {
  const ms=queueMS(run);
  return ms===null ? '' : ms<1000 ? 'under 1s' : duration(ms/1000);
}

function queueHint(ctx,run) {
  const {active,workers}=ctx.system;
  const full=!ctx.failure && count(workers) && workers>0 && active===workers;
  const reason=full ? workers===1 ? 'Another job is using the only slot.' : 'All '+fmt(workers)+' job slots are busy.' :
    'Waiting for a job slot.';
  return reason+(run.number?' This review hasn’t started.':' Mapping hasn’t started.');
}

function clockText(at, kind, now) {
  const seconds = (now - at) / 1000;
  if (kind === 'deadline') return seconds >= 0 ? 'Deadline reached' : duration(Math.ceil(-seconds)) + ' left';
  if (seconds < 0) return '—';
  return duration(seconds) + (kind === 'age' ? ' ago' : '');
}

// Only clocks advance between snapshots. All progress comes from the runner.
export function tickLive(nowMs, root=document) {
  tickStageTimes(nowMs,root);
  for (const el of root.querySelectorAll('[data-live-at]')) {
    const next = clockText(Number(el.dataset.liveAt), el.dataset.liveClock, nowMs);
    if (el.textContent !== next) el.textContent = next;
  }
}

function clock(iso, kind = 'elapsed') {
  const at = Date.parse(iso);
  if (!Number.isFinite(at) || at <= 0) return null;
  return h('span',{'data-live-at':at,'data-live-clock':kind,title:date(iso)},clockText(at,kind,Date.now()));
}

const metric = (label, value, extra) => h('div','live-metric',h('dt','',label),h('dd','',value,extra));
const observed = n => n > 0 ? fmt(n) : 'Pending';
const verification = 'Across all passes, a path counts as verified once every piece has had a complete independent review. Indexed paths can still be pending.';
const hasPaths = coverage => count(coverage?.paths) && coverage.paths > 0 &&
  count(coverage.verified) && coverage.verified <= coverage.paths;
const hasDispatch = group => count(group.started) && group.started <= group.expected &&
  count(group.active) && group.active <= group.started && (!group.done || group.active === 0);

function workerCount(group, parallel) {
  const {workers,expected} = group;
  if (!count(expected) || !count(workers)) return '—';
  if (!parallel && !workers && !group.done) return fmt(expected) + ' expected';
  return ratio(workers,expected);
}

// Count all groups, even those collapsed on the overview. Delegated reviewers
// report participation only. A dispatch can finish without producing a reply.
function groupTally(groups, parallel) {
  const participants = groups.filter(g => g.expected > 0);
  if (!participants.length || !participants.every(g => count(g.expected) && count(g.workers))) return null;
  const sum = key => participants.reduce((total,g)=>total+g[key],0);
  const dispatch = parallel && participants.every(hasDispatch);
  return {expected:sum('expected'),workers:sum('workers'),done:participants.every(g=>g.done),
    active:dispatch ? sum('active') : null,started:dispatch ? sum('started') : null};
}

function groupCard(group, detail, parallel, leads) {
  const age = clock(group.lastEvent,'age');
  const person = leads ? 'lead' : 'worker';
  const unit = parallel ? (group.expected===1 ? 'reply' : 'replies') : person + (group.expected===1 ? '' : 's');
  const reply = group.expected > 0 && h('span','',parallel || group.workers || group.done ?
    workerCount(group,parallel) + ' ' + unit : fmt(group.expected) + ' ' + unit + ' expected');
  const events = (parallel || detail) && group.events > 0;
  return h('li','live-group',
    h('div','live-group-heading',h('bdi','',group.label || (group.expected === 0 ? 'Coordinator' : leads ? 'Lead group' : 'Worker group')),
      group.done && h('span','live-finished',icon('check',13),'Finished')),
    parallel && group.expected > 0 && hasDispatch(group) && h('div','live-group-numbers',
      h('strong','',fmt(group.active)+' active'),group.retrying > 0 && h('span','',fmt(group.retrying)+' retried'),h('span','',ratio(group.started,group.expected)+' dispatched')),
    h('div','live-group-numbers',reply,
      group.responses > 0 ? h('strong','',fmt(group.responses) + (group.responses === 1 ? ' turn' : ' turns')) :
        h('span','',group.done ? 'No turns reported' : 'Awaiting turns')),
    (age || events) && h('small','live-group-numbers',
      events && h('span','',fmt(group.events) + (group.events === 1 ? ' event' : ' events')),
      age && h('span','','Last event ',age)));
}

function dispatchStats(tally, live, leads) {
  const searching=live.stage==='search';
  if (!tally && !searching && live.stage !== 'review' && !leads) return null;
  const reported = tally && count(tally.active);
  return h('dl','live-stats live-dispatch',
    metric(searching ? 'Active searches' : leads ? 'Active leads' : 'Active workers',reported ? fmt(tally.active) : 'Pending'),
    metric(searching ? 'Searches dispatched' : leads ? 'Leads dispatched' : 'Workers dispatched',reported ? ratio(tally.started,tally.expected) : 'Pending'),
    metric(searching ? 'Search replies' : leads ? 'Lead replies' : 'Worker replies',tally ? workerCount(tally,true) : 'Pending'));
}

function stats(run, live, groups, detail, delegated, leads) {
  const coverage = run.coverage;
  const verified = hasPaths(coverage);
  const turns = groups.length > 0 || live.responses > 0 || live.inputTokens > 0 || live.outputTokens > 0;
  if (!verified && !turns && !live.events && !live.lastEvent) return null;
  return h('dl','live-stats',
    verified && metric('Paths verified',ratio(coverage.verified,coverage.paths),
      h('progress',{value:coverage.verified,max:coverage.paths,'aria-label':'Paths verified','aria-description':verification,
        'aria-valuetext':ratio(coverage.verified,coverage.paths)})),
    delegated && metric(leads ? 'Lead replies' : 'Worker replies',workerCount(delegated,false)),
    turns && metric('Provider turns',observed(live.responses)),
    (live.inputTokens > 0 || detail && turns) && metric('Input tokens',observed(live.inputTokens)),
    (live.outputTokens > 0 || detail && turns) && metric('Response tokens',observed(live.outputTokens)),
    live.events > 0 && metric('Events',fmt(live.events)),
    live.lastEvent && metric('Last event',clock(live.lastEvent,'age') || '—'));
}

// Only the dispatcher knows the roster for this wave. A model can still
// have an unknown allocation while a different model is already replying.
function replyProgress(ctx, run, tally, live, title, breakdown) {
  const labels = {review:'Reviewer replies',search:'Search replies',synthesis:'Verification replies'};
  if (!Object.hasOwn(labels,live.stage) || !count(tally?.active) ||
      !live.groups.every(g=>g?.expected>0 && g.workers+g.active<=g.started)) return null;

  const {workers,expected,started,active}=tally;
  const coverage=run.coverage;
  const next=live.stage==='search' ? 'Argus looks up supporting code before the review.' :
    live.stage==='synthesis' ? 'Argus is checking the reviewers’ evidence against the changes.' :
    'Argus checks the replies before marking files verified.';
  const path=coverage.paths===1 && Array.isArray(live.targets) && live.targets.length===1 && live.targets[0];
  const retries=live.groups.reduce((total,g)=>total+(count(g.retrying) && g.retrying<=g.expected?g.retrying:0),0);
  const age=clock(live.lastEvent,'age');
  const open=ctx.view.liveUsage ||= new Set();
  const id='usage-'+encodeURIComponent(run.id);
  const content=h('div',{id,class:'live-breakout',hidden:!open.has(run.id)},breakdown);
  const toggle=h('button',{type:'button','aria-label':'Usage and assignments for '+title,
    'aria-expanded':String(!content.hidden),'aria-controls':id,onclick:()=>{
      content.hidden=!content.hidden;
      if (content.hidden) open.delete(run.id);
      else open.add(run.id);
      toggle.setAttribute('aria-expanded',String(!content.hidden));
    }},icon('right',14),'Usage and assignments');
  return h('div','live-replies',
    h('div','reply-heading',
      h('strong','',labels[live.stage],' ',h('span','',ratio(workers,expected))),
      active>0 && h('span','',fmt(active)+' active'),
      !tally.done && started<expected && h('span','',fmt(expected-started)+' waiting to start'),
      retries>0 && h('span','',fmt(retries)+' retried'),
      tally.done && workers<expected && h('span','',fmt(expected-workers)+' missing'),
      age && h('span','reply-age','Last event ',age)),
    h('progress',{value:workers,max:expected,'aria-label':labels[live.stage],
      'aria-valuetext':ratio(workers,expected)}),
    h('div','reply-explanation',path && h('bdi','',path),h('span','',next)),
    h('div','reply-options',toggle,
      live.responses>0 && h('span','',fmt(live.responses)+(live.responses===1?' provider turn':' provider turns')),
      hasPaths(coverage) && h('span','',coverage.paths===1 ? (coverage.verified?'1 file verified':'1 file unverified') :
        ratio(coverage.verified,coverage.paths)+' files verified')),
    content);
}

function job(ctx, run, detail, first, current) {
  const queued = run.status === 'queued';
  const live = !queued && run.live || {};
  const groups = Array.isArray(live.groups) ? live.groups.filter(Boolean) : [];
  const {started,planned,binary,excluded,batch} = run.coverage || {};
  const {effective,splits,deletionLabel} = replacementPasses(run.coverage);
  const parallel = !queued && run.coverage?.parallel === true;
  const leads = live.stage === 'synthesis';
  const searching=live.stage==='search';
  const tally = groupTally(groups,parallel);
  const stage = stageLabel(run);
  const closing=Object.hasOwn(finishing,live.stage) && finishing[live.stage];
  // At this point the last dispatch group may still be in the snapshot.
  // Show settled totals instead of labelling old replies as active work.
  const settled=closing && parallel ? {
    responses:run.providerTurns,inputTokens:run.inputTokens,outputTokens:run.outputTokens
  } : live;
  const repeated=Array.isArray(live.stageTimes) && live.stageTimes.some(row=>row?.stage===live.stage && count(row.visits) && row.visits>1);
  const title = run.repo + (run.number ? ' #' + run.number : ' · Code map');
  const pulse = !ctx.demo && !ctx.failure && !queued;
  const pass = !queued && count(started) && count(planned) && planned > 0 && planned >= started && (parallel || started > 0);
  const elapsed = clock(queued ? run.createdAt : run.startedAt);
  const waited = detail && !queued && queueTime(run);
  const since = clock(live.since);
  const deadline = detail && clock(live.deadline,'deadline');
  const shown = detail ? groups : groups.slice(0,4);
  const singlePass=parallel && pass && planned===1 && started===1 && batch===1;
  const header = h('div','live-line',
      !detail && h('a',{class:'live-link',href:'#/'+path(run),'aria-label':'Open live run for '+title},
        icon(run.number ? 'reviews' : 'map',16),h('span','live-reference',h('bdi','',title),
          run.pullTitle && h('bdi',{class:'ellipsis',title:run.pullTitle},run.pullTitle)),icon('right',14)),
      h('strong','live-stage',h('span',{class:pulse ? 'live-dot pulsing' : 'live-dot','aria-hidden':'true'}),stage),
      !closing && pass && !singlePass && h('span','live-pass',(parallel ? 'Passes started ' : 'Pass ')+ratio(started,planned)),
      !closing && parallel && !singlePass && count(batch) && batch > 0 && h('span','live-wave',
        fmt(batch)+(batch===1 ? ' pass' : ' passes')+' scheduled in this wave'),
      h('div','live-times',
        waited && h('span','','Waited ',waited),
        since && h('span','',repeated?'This round ':'Stage ',since),
        elapsed && h('span','',queued ? 'Waiting ' : 'Elapsed ',elapsed),
        deadline && h('span','','Deadline · ',deadline)));
  const scene = first && !queued && !ctx.demo && !ctx.failure && activityScene(run);
  const wrapper = scene && (current?.querySelector('details.live-map') ||
    h('details',{class:'live-map',open:Boolean(document.querySelector('.live-map[open]') && scene.hasAttribute('data-orbit-slot'))},
      h('summary','',icon('map',15),'Dependency map',h('span','','Explore file relationships')),scene));
  const filling=parallel && !searching && !leads && count(tally?.started) && count(run.team) && tally.expected>run.team;
  const oneModel = parallel && groups.length===1 && tally && count(tally.active);
  const solo=groups[0];
  const statsSoFar = parallel && (live.stage==='review' || leads || searching) ? {...live,
    inputTokens:(run.inputTokens || 0)+(live.inputTokens || 0),
    outputTokens:(run.outputTokens || 0)+(live.outputTokens || 0),
    responses:(run.providerTurns || 0)+(live.responses || 0)} : live;
  const breakdown = [
    filling && h('div','pool-status',
      h('span','',fmt(run.team)+' concurrent slots'),
      h('progress',{max:tally.expected,value:tally.workers,'aria-label':'Assignments returned'}),
      h('span','',fmt(tally.expected-tally.started)+' queued')),
    searching && h('p','live-hint','The model can request related source before review. Search replies do not count as reviewer votes.'),
    parallel && dispatchStats(tally,live,leads),
    !queued && stats(run,statsSoFar,groups,detail,!parallel && tally,leads),
    oneModel && h('div','pool-owner',
      h('bdi','',solo.label || 'Review group'),
      solo.retrying>0 && h('strong','',fmt(solo.retrying)+' retried'),
      h('span','',leads?'Leads check completed worker responses':filling && tally.started===tally.expected ?
        'All assignments dispatched · Waiting for final replies' : 'Turns and tokens include prior rounds')),
    groups.length > 0 && !oneModel && h('div','live-breakdown',
      h('ul',{role:'list','aria-label':parallel ? 'Current wave groups' : 'Current pass groups',class:'live-groups'},
        shown.map(group=>groupCard(group,detail,parallel,leads))),
      groups.length > shown.length && anchor(path(run),'View all '+fmt(groups.length)+' groups','text-link')),
    !oneModel && !filling && tally && h('p','live-hint',parallel ?
      (leads ? 'Leads check completed worker responses. ' : '')+'Active requests are dispatches awaiting a finished response in this wave.' :
      'Replies count distinct participants observed in this pass with a finished response. They may have worked at different times.',
      detail && ' Provider turns include coordinator and tool activity.'),
    !queued && hasPaths(run.coverage) && h('p','live-hint live-verification',filling?'Verification follows the current assignments. Paths count when all pieces pass.':verification),
    detail && !queued && (binary > 0 || excluded > 0) && h('p','live-hint',
      [binary > 0 && fmt(binary)+' binary paths',excluded > 0 && fmt(excluded)+' excluded paths'].filter(Boolean).join(' · '))];
  const summary=parallel && replyProgress(ctx,run,tally,statsSoFar,title,breakdown);
  const metrics = [
    queued && h('p','live-hint',queueHint(ctx,run)),
    !groups.length && preparing(live.stage) && h('p','live-hint',explanations[live.stage]),
    run.coverage?.fixtures>0 && h('p','live-hint',fmt(run.coverage.fixtures)+' fixture paths outside model scope'),
    parallel && splits>0 && h('p','live-hint',
      fmt(splits)+(splits===1?' incomplete pass was':' incomplete passes were')+
      ' split into smaller groups. Each still requires independent checks.'),
    parallel && effective!==null && run.coverage?.partialPasses>0 &&
      h('p','live-hint','Argus kept the verified work. Only the remaining changes need review.'),
    parallel && deletionLabel && h('p','live-hint',deletionLabel+'. Each inconclusive single-file deletion gets at most one more review.'),
    ...(closing ? [h('p','live-hint',closing),stats(run,settled,[],detail,false,false)] : summary ? [summary] : breakdown),
    detail && !queued && stageBreakdown(ctx,run)];
  // Moving the canvas to a detached replacement row releases pointer capture
  // during a drag. Leave it mounted and change just the surrounding controls.
  if (current && scene && scene.parentNode === wrapper && wrapper.parentNode === current) {
    current.firstElementChild.replaceWith(header);
    while (wrapper.previousSibling!==header) wrapper.previousSibling.remove();
    wrapper.before(...metrics.filter(Boolean));
    return current;
  }
  return h('div','live-job' + (queued ? ' live-queued' : ''),header,metrics,wrapper);
}

// Patch only the job rows for counter-only updates. This leaves the page,
// editor focus, historical charts and review list untouched.
const boards = new WeakMap();
export function updateActivity() {
  const board = document.querySelector('.live-board');
  boards.get(board)?.();
}

function board(ctx, runs, detail, extra) {
  const label = detail ? 'Run progress' : 'Live activity';
  const section = h('section',{class:'panel live-board','aria-label':label},
    h('div','panel-top',h('div','inline',icon('activity',17),h('h2','',label),
      ctx.demo ? badge('Sample snapshot','neutral',false) : ctx.failure && badge('Last sync','amber',false)),extra),
    runs.map((run,index)=>job(ctx,run,detail,index===0)));
  if (ctx.demo) tickLive(ctx.data.sampledAt,section);
  boards.set(section,()=>{
    const focused = document.activeElement;
    const label = focused.getAttribute('aria-label');
    runs.forEach((run,i)=>{
      if (run.status!=='running') return;
      const row = section.children[i+1];
      const next = job(ctx,run,detail,i===0,row);
      if (row!==next) row.replaceWith(next);
    });
    if (focused.isConnected && document.activeElement!==focused) focused.focus({preventScroll:true});
    else if (!focused.isConnected && label) {
      [...section.querySelectorAll('a[aria-label],button[aria-label]')].find(el=>el.getAttribute('aria-label')===label)?.focus({preventScroll:true});
    }
  });
  return section;
}

export function liveActivity(ctx) {
  const running = ctx.runs.filter(r=>r.status==='running');
  const queued = ctx.runs.filter(r=>r.status==='queued');
  const total = running.length + queued.length;
  if (!total) return null;
  const shown = [...running.slice(0,2),...queued.slice(0,2)];
  return board(ctx,shown,false,anchor('reviews?status=active',
    total > shown.length ? 'View all '+fmt(total)+' jobs' : 'Active jobs','text-link'));
}

export function runProgress(ctx, run) {
  const active=['running','queued'].includes(run.status);
  if (!ctx.demo && !ctx.failure) {
    const label=active?stageLabel(run):'Finished. Check the outcome.';
    const last=ctx.view.stageNotice;
    if (last?.id===run.id && last.label!==label) {
      document.getElementById('stage-notice').textContent=(run.number?'Review · ':'Code map · ')+label;
    }
    ctx.view.stageNotice={id:run.id,label};
  }
  return active && board(ctx,[run],true);
}
