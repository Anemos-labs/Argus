import {h, svg, icon, anchor, button, actions, panel, heading, note, badge, select, muted, fmt, duration, relative} from './ui.js';
import {connectButton, runControl, reviewNotice, reviewerAvailable} from './projects.js';
import {automaticUsage, automaticQuotaLabel} from './automation.js';
import {registrationButton} from './registration.js';
import {serviceStatus} from './readiness.js';
import {reviewTable, reviewRanges, reviewPeriod, reviewsPath, measuredTokens, reportedCost} from './reviews.js';
import {latestReviews, safeguardsOverview} from './triage.js';
import {finishedWithGaps} from './revision.js';
import {liveActivity} from './live.js';

const localDay = ms => new Date(ms).toLocaleDateString(undefined,{month:'short',day:'numeric'});
const compact = new Intl.NumberFormat('en-US',{notation:'compact',maximumFractionDigits:1});
const plural = (n,unit) => fmt(n) + ' ' + unit + (n === 1 ? '' : 's');
const overdueAfter = 15*60*1000;

function onboarding(ctx) {
  const s = ctx.system;
  const provider = !s.offline && Boolean(s.engine || s.heimdallm);
  const github = Boolean(s.github);
  const available = !s.offline && github;
  const register = !github && registrationButton(ctx);
  const setup = s.providerSetup;
  const signingIn = setup?.managed && ['starting','authorize','exchanging','saving','confirm'].includes(setup.phase);
  const count = Number(github) + Number(provider);
  const step = (index, done, title, text, ...controls) => h('li', done ? 'done' : '',
    h('span','step-index',done ? icon('check',16) : index),
    h('div','step-body',h('h2','',title),h('p','',text),controls.some(Boolean) && actions(controls)));
  const app = !github ?
    (s.setupLocked ? 'GitHub connection unavailable' : 'Connect your GitHub App') :
    (available ? 'GitHub App connected' : 'GitHub credentials saved');
  const appInfo = !github ?
    (s.setupLocked ? 'GitHub credentials are managed externally. View the connection in Settings.' :
      s.offline ? 'Save App credentials now. Repository discovery is unavailable offline.' :
        register ? 'Have an App ID and private key? Use Connect GitHub. To create a new GitHub App, choose Register App.' :
          'Use your GitHub App ID and private key. Choose which repositories the App can access on GitHub.') :
    available ? s.appName || 'App credentials saved.' : 'Repository discovery is unavailable offline.';
  return [
    heading('Set up Argus','Connect your accounts and add a project. Choose automatic reviews separately for each repository.',
      button('Explore sample data',ctx.toggleDemo,'eye','outline')),
    h('div','onboarding',
      h('section',{class:'intro','aria-label':'Set up reviews'},
        h('div','setup-progress', h('strong','', 'Getting started'), h('span','inline',muted(count + ' of 3 complete'),
          h('progress',{max:3,value:count,'aria-label':'Setup progress'}))),
        h('ol','steps',
          step(1,github,app,appInfo,!github && connectButton(ctx),register),
          step(2,provider,signingIn ? 'Finish connecting ChatGPT' : provider ? 'Review provider configured' : 'Choose a review provider',
            s.offline ? 'Live reviews are unavailable offline.' :
            signingIn ? 'Return to Settings to finish or cancel this sign-in.' :
            provider ? [s.engine && 'ChatGPT',s.heimdallm && 'Heimdallm'].filter(Boolean).join(' and ') + ' passed local checks.' :
            setup?.managed ? 'Sign in with ChatGPT through Sleipnir or add a Heimdallm inference key.' : 'Check ChatGPT or Heimdallm availability in Settings.',
            !s.offline && (signingIn || !provider) && anchor('settings/providers',signingIn ? 'Continue sign-in' : setup?.managed ? 'Connect provider' : 'Check providers',
              github ? 'button primary' : 'button','engine')),
          step(3,false,available ? 'Choose a repository' : 'Add your first project',
            'New projects start in manual mode. Use project settings to review eligible PRs automatically.',
            available && connectButton(ctx,provider && !signingIn ? 'primary' : 'outline')))),
      h('aside','setup-aside',serviceStatus(ctx),
        h('div','access-note',icon('shield',18),h('div','stack',h('strong','','Automatic review limits'),
          h('p','','Only trusted human changes within one private repository can run automatically. Public PRs, forks and bots need approval for each revision.')))))
  ];
}

function memoryAttention(ctx) {
  const projects = ctx.projects.filter(p => p.memories?.some(m => ['stale','expired'].includes(m.status)));
  const due = ctx.projects.filter(p => p.memoryHealth?.verificationDue || p.memoryHealth?.expiringSoon);
  if (!projects.length && !due.length) return null;
  return note(h('div', 'attention',
    projects.length > 0 && anchor('memory/' + encodeURIComponent(projects[0].id),
      projects.length + (projects.length === 1 ? ' project has' : ' projects have') + ' stale or expired memory', 'text-link'),
    !projects.length && due.length > 0 && anchor('memory/' + encodeURIComponent(due[0].id),
      due.length + (due.length === 1 ? ' project needs' : ' projects need') + ' a memory check', 'text-link')
  ), 'amber');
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

// Project configuration and verified delivery are separate signals. A handler
// can be ready while GitHub has never delivered a single event to it.
export function projectDelivery(s, p) {
  if (!p.enabled) return ['Paused','neutral'];
  if (!p.private) return ['Approval required','neutral'];
  if (!p.automatic && !p.allowCommands) return ['Manual','neutral'];
  if (s.offline || !s.github) return ['GitHub unavailable','amber'];
  if (s.modelPause?.paused) return ['Model work paused','amber'];
  if (s.providerSetup?.busy && s.providerSetup.phase !== 'idle' &&
      !['complete','failed'].includes(s.providerSetup.phase)) return ['Provider setup','amber'];
  if (!reviewerAvailable(s,p)) return ['Provider needed','amber'];
  if (p.polling && s.runtime !== 'file-only') return ['Mode unavailable','amber'];
  if (!p.polling && !s.webhook) return ['Delivery off','amber'];
  const watch = p.polling && p.watchStatus;
  if (!watch?.inFlight && watch?.reason === 'capacity') return ['History full','amber'];
  if (!watch?.inFlight && ['unavailable','incomplete','storage'].includes(watch?.reason)) return ['Check failed','amber'];
  const usage = automaticUsage(p);
  if (usage?.blocked) return [automaticQuotaLabel(usage),'amber','quota'];
  if (!p.polling) return [p.automatic ? 'Webhooks' : 'Commands only','blue'];
  if (watch?.inFlight) return ['Checking','blue'];
  if (watch?.reason === 'stale') return ['Policy changed','blue'];
  const age = Date.now() - Date.parse(watch?.lastSuccess);
  if (age >= overdueAfter) return ['Check overdue','amber'];
  if (watch?.reason === 'limited') return ['More pending','blue'];
  if (watch?.reason === 'busy') return ['Project busy','blue'];
  if (watch?.baseline === false) return ['Baseline pending','blue'];
  if (!Number.isFinite(age) || age < -60000) return ['Waiting for check','neutral'];
  if (!['current','baseline','queued'].includes(watch.reason)) return ['Status unavailable','neutral'];
  return ['Watching','green'];
}

function deliveryDetail(p) {
  if (!p.enabled || !p.private || !(p.automatic || p.allowCommands)) return null;
  const usage = automaticUsage(p);
  if (usage?.blocked) {
    return h('small','delivery-detail','Daily cap · ',fmt(usage.used),' used + ',fmt(usage.pending),
      ' pending of ',fmt(usage.limit),' · Resets ',usage.resetAt.slice(0,10),' at 00:00 UTC');
  }
  const last = p.watchStatus?.lastSuccess;
  return p.polling && Number.isFinite(Date.parse(last)) && h('small','delivery-detail','Last successful check · ',relative(last));
}

function delivery(ctx) {
  const ordered = ctx.projects.map(p => {
    const [label,tone,reason] = projectDelivery(ctx.system,p);
    const deadline = Date.parse(p.watchStatus?.lastSuccess)+overdueAfter;
    if (p.polling && deadline > Date.now()) ctx.view.revalidateAt = Math.min(ctx.view.revalidateAt,deadline);
    return {p,label,tone,reason};
  });
  const auto = ordered.filter(({p}) => p.enabled && p.private && p.automatic);
  // A normal daily reset needs no operator intervention. Keep delivery
  // errors first, including when a project also has no starts left.
  const problem = ordered.filter(row=>row.tone==='amber' && row.reason!=='quota');
  const blocked = ordered.filter(row=>row.reason==='quota');
  const first = [...problem,...blocked,...ordered.filter(row=>row.tone!=='amber')].slice(0,5);
  const project = ordered.length === 1 && ordered[0].p;
  const offer = !ctx.demo && !ctx.system.offline && ctx.system.github && project && project.enabled &&
    project.private && !project.automatic && !project.allowCommands && !ctx.runs.some(r=>r.number);
  return h('section',{class:'panel delivery','aria-label':'Automatic reviews'},
    h('div','panel-top',h('h2','','Automatic reviews'),anchor('projects','Manage projects','text-link')),
    h('div','delivery-count',h('strong','',fmt(auto.length)),muted('of ' + plural(ordered.length,'project') + ' configured'),
      problem.length>0 && badge(fmt(problem.length)+(problem.length===1?' needs':' need')+' attention','amber',false),
      blocked.length>0 && badge(fmt(blocked.length)+' capped','amber',false)),
    h('div','delivery-list',first.map(({p,label,tone}) =>
      anchor('projects/'+encodeURIComponent(p.id),[
        icon('projects',15),h('bdi',{class:'ellipsis',title:p.repo},p.repo),
        badge(label,tone),icon('right',14),deliveryDetail(p)
      ],'delivery-row'))),
    !ordered.length && h('p','panel-copy','No projects in this organization.'),
    ordered.length>first.length && anchor('projects','View all ' + plural(ordered.length,'project'),'text-link delivery-more'),
    ordered.some(({p}) => p.enabled && p.private && (p.automatic && !p.polling || p.allowCommands)) &&
      h('p','delivery-tip','Webhook delivery is unverified. Check recent deliveries in GitHub.'),
    offer && h('div','delivery-next',
      h('p','','Keep manual approval or choose automatic reviews in ',h('strong','','Edit settings'),'.'),
      anchor('projects/'+encodeURIComponent(project.id),'Configure reviews','button small','settings')));
}

// Keep provider input and output distinguishable even when only some runs
// reported usage. Never infer a zero from a missing measurement.
function usage(reviews, pending) {
  const billed = reviews.filter(reportedCost);
  const measured = reviews.filter(measuredTokens);
  const token = (field,label) => {
    const count = measured.reduce((sum,r)=>sum+r[field],0);
    return h('span',{title:fmt(count)+' '+label+' tokens'},
      compact.format(count), h('span','token-unit', label === 'input' ? 'in' : 'out'));
  };
  const tokens = measured.length ? h('span','token-split',token('inputTokens','input'),token('outputTokens','output')) : '—';
  if (!billed.length) return [tokens, measured.length ? 'Reported by ' + plural(measured.length,'run') :
    pending ? 'Awaiting usage' : 'No usage reported'];
  const cost = billed.reduce((sum,r)=>sum+r.costUsd,0);
  return [tokens, (cost < 0.01 ? '<$0.01' : '$'+cost.toFixed(2)) +
    ' from ' + plural(billed.length,'paid run')];
}

// Only the newest request for a visible PR can lead the dashboard. Keep
// raw model messages, filenames and the finding text in the report.
function interruptedReview(ctx,runs) {
  const projects = new Map(ctx.projects.map(p=>[p.id,p.repo]));
  let latest;
  for (const run of runs) {
    if (!run.number || !run.id || projects.get(run.projectId)!==run.repo ||
        !Number.isFinite(Date.parse(run.createdAt))) continue;
    if (!latest || Date.parse(run.createdAt)>Date.parse(latest.createdAt)) latest = run;
  }
  if (!latest || !['failed','partial'].includes(latest.status)) return null;
  const {coverage,teams = []} = latest;
  const failed = latest.status==='failed';
  const count = n=>Number.isSafeInteger(n) && n>=0;
  const verified = coverage?.paths>0 && count(coverage.verified) && coverage.verified<=coverage.paths;
  const measured = teams?.length && teams.every(t=>count(t.requested) && count(t.responded) && count(t.usable) &&
    t.usable<=t.responded && t.responded<=t.requested);
  const total = key => teams.reduce((sum,t)=>sum+t[key],0);
  const requested = measured ? total('requested') : 0;
  const fact = (label,value) => h('div','',h('dt','',label),h('dd','',value));
  return h('section',{class:'latest-interruption'+(failed?' failed':''),'aria-label':'Latest PR review'},
    h('div','interruption-identity',
      h('div','inline',icon('warning',15),failed ? 'Latest review failed' : finishedWithGaps(latest) ? 'All passes finished · Partial coverage' : 'Latest review incomplete',
        relative(latest.finishedAt || latest.createdAt),
        ctx.system.pullStatus === true && latest.pullState!=='open' && badge('PR status unknown','neutral',false)),
      h('h2','',h('bdi','',latest.repo),' #'+latest.number)),
    (verified || requested>0) && h('dl','interruption-counts',
      verified && fact('Paths verified',fmt(coverage.verified)+' of '+fmt(coverage.paths)),
      requested>0 && fact('Replies',fmt(total('responded'))+' of '+fmt(requested)),
      requested>0 && fact('Usable replies',fmt(total('usable')))),
    anchor('reviews/'+encodeURIComponent(latest.id), [failed ? 'Inspect failure' : 'Inspect coverage',icon('arrow',15)],'button primary'));
}

function firstReview(ctx,control) {
  const {offline, github, modelPause} = ctx.system;
  const enabled = ctx.projects.some(p=>p.enabled);
  const help = offline || !github ? 'Check the GitHub connection in Settings to load open pull requests.' :
    !enabled ? ['All projects are paused. Enable a project in ',anchor('projects','Projects','text-link'),' to review a pull request.'] :
    modelPause?.paused ? 'Review requests are on hold while model work is paused.' :
    !ctx.projects.some(p=>p.enabled && reviewerAvailable(ctx.system,p)) ?
      'Connect the provider selected in your project settings to start a review.' :
      'Choose an open PR to check the commits and publication settings. Reviews use your provider plan or credits and can post comments on GitHub.';
  return h('section',{class:'panel first-review','aria-labelledby':'first-title'},
    h('div','first-copy',h('h2',{id:'first-title'},'Review a pull request'),h('p','',help),
      actions(control)),
    svg('svg',{viewBox:'0 0 190 150','aria-hidden':true,fill:'none',stroke:'currentColor','stroke-width':2},
      svg('path',{d:'M0 106h190M35 106C70 106 58 44 94 44h96',stroke:'var(--border)'}),
      svg('path',{d:'M117 44c35 0 21 62 58 62',stroke:'var(--mint)','stroke-dasharray':'5 5'}),
      [35,89,157].map(cx=>svg('circle',{cx,cy:106,r:6,fill:'var(--panel)',stroke:'var(--muted)'})),
      svg('circle',{cx:110,cy:44,r:32,fill:'var(--gold-bg)',stroke:'var(--border)'}),
      svg('path',{d:'M90 44q20-28 40 0-20 28-40 0ZM110 23v4m-15 1 3 3m27-3-3 3'}),
      svg('circle',{cx:110,cy:44,r:7})));
}

function workQueue(ctx,latest,initialControl) {
  const queue = initialControl ? firstReview(ctx,initialControl) : safeguardsOverview(ctx,latest);
  const projects = h('div','overview-projects',delivery(ctx),memoryAttention(ctx));
  if (queue) return h('div','work-queue',queue,projects);
  return projects;
}

export function overview(ctx) {
  if (!ctx.projects.length && !ctx.runs.length && !ctx.demo) return onboarding(ctx);
  const days = ctx.view.days || '14';
  const period = reviewPeriod(days);
  ctx.view.revalidateAt = period.until;
  const latest = latestReviews(ctx);
  const current = ctx.system.pullStatus === true && new Set(latest.map(item=>item.run));
  const first = !ctx.demo && ctx.projects.length>0 && !ctx.runs.length;
  // The snapshot is newest first. Keep maps and a single review per current
  // PR here, but count every review in the selected activity period.
  const recent = current ? ctx.runs.filter(run=>!run.number || current.has(run)) : ctx.runs;
  const reviews = ctx.runs.filter(run=>run.number && period.includes(run));
  const reports = filters => reviewsPath({type:'review',days,scope:current?'all':'',...filters});
  const done = reviews.filter(run=>run.status==='completed' || finishedWithGaps(run));
  const pending = reviews.filter(run=>run.status==='running' || run.status==='queued').length;
  const gaps = done.filter(finishedWithGaps).length;
  const finished = gaps ? fmt(done.length)+' finished · '+fmt(gaps)+' partial' :
    !done.length && pending ? fmt(pending)+' in progress' : fmt(done.length)+' completed';
  const findings = reviews.flatMap(run=>run.findings||[]);
  const urgent = findings.filter(f=>f.severity==='critical' || f.severity==='high').length;
  const times = done.map(run=>(Date.parse(run.finishedAt)-Date.parse(run.startedAt))/1000)
    .filter(n=>Number.isFinite(n)&&n>=0).sort((a,b)=>a-b);
  const median = times.length ? (times[Math.floor((times.length-1)/2)]+times[Math.floor(times.length/2)])/2 : NaN;
  const active = ctx.runs.filter(run=>run.status==='running').length;
  const waiting = ctx.runs.filter(run=>run.status==='queued').length;
  const noResults = reviews.length>0 && !done.length && !findings.length;
  const jobCounts = [active > 0 && fmt(active)+' running',waiting > 0 && fmt(waiting)+' waiting'].filter(Boolean);
  const [tokens,cost] = usage(reviews,pending);
  const metric = (name,value,sub,route) => anchor(route,[
    h('div','inline',name,icon('right',13)),h('strong','',value),h('small','',sub)
  ],'pipeline-stat');
  const live = liveActivity(ctx);
  const stopped = !live && interruptedReview(ctx,recent);
  const start = runControl(ctx,undefined,false,stopped || live ? 'outline' : 'primary');
  const range = select('Date range',reviewRanges,days,event=>{
    const days = event.target.value;
    history.replaceState(null,'','#/overview?days='+days);
    ctx.update({days});
  });
  return [
    heading('Review overview',(ctx.scope || 'All organizations')+' · '+plural(ctx.projects.length,'project'),
      !first && start),
    reviewNotice(ctx),
    live || stopped,
    workQueue(ctx,latest,first && start),
    !first && h('section',{class:'panel review-activity','aria-label':'Review activity'},
      h('div','panel-top',h('div','stack',h('h2','','Review activity'),
        current && h('small','','Includes closed PRs and earlier revisions.')),h('div','actions',
        anchor('operations','View performance','text-link','operations'),range)),
      h('section',{class:'pipeline','aria-label':'Review metrics'},
        metric('PR reviews',fmt(reviews.length),finished,reports()),
        metric('Findings',noResults ? '—' : fmt(findings.length),noResults ? pending ? 'Awaiting results' : 'No completed reviews' :
          fmt(urgent)+' high or critical',reports({focus:'findings'})),
        metric('Median time',duration(median),!done.length && pending ? 'Awaiting completion' : gaps ? 'All passes finished' : 'Completed reviews',reports({status:gaps?'finished':'completed'})),
        metric('Tokens',tokens,cost,reports({focus:'usage'})),
        metric('Live jobs',fmt(active+waiting),jobCounts.join(' · ') || 'No active jobs',reviewsPath({status:'active'}))),
      reviews.length ? historyChart(reviews,Number(days)) :
        h('p','panel-copy','No PR reviews in this period.')),
    ctx.runs.length!==0 && panel('Recent runs',
      anchor(current?'reviews?scope=all':'reviews',current?'View all history':'View all','text-link'),
      recent.length ? reviewTable(recent.slice(0,6),ctx,current) :
        h('p','panel-copy','No current PR reviews or code maps to show.'))
  ];
}
