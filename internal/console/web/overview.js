import {h, svg, icon, anchor, button, actions, panel, heading, note, empty, badge, select, muted, fmt, duration, relative} from './ui.js';
import {connectButton, runControl, reviewNotice, reviewerAvailable} from './projects.js';
import {registrationButton} from './registration.js';
import {serviceStatus} from './readiness.js';
import {reviewTable} from './reviews.js';
import {safeguardsOverview} from './triage.js';

const localDay = ms => new Date(ms).toLocaleDateString(undefined,{month:'short',day:'numeric'});
const compact = new Intl.NumberFormat('en-US',{notation:'compact',maximumFractionDigits:1});
const plural = (n,unit) => fmt(n) + ' ' + unit + (n === 1 ? '' : 's');

function onboarding(ctx) {
  const s = ctx.system;
  const provider = !s.offline && Boolean(s.engine || s.heimdallm);
  const github = Boolean(s.github);
  const available = !s.offline && github;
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
        'Connect an existing App or register one for your organization. Choose which repositories it can access on GitHub.') :
    available ? s.appName || 'App credentials saved.' : 'Repository discovery is unavailable offline.';
  return [
    heading('Set up Argus','Connect your accounts, then decide which projects Argus should review automatically.',
      button('Explore sample data',ctx.toggleDemo,'eye','outline')),
    h('div','onboarding',
      h('section',{class:'intro','aria-label':'Set up reviews'},
        h('div','setup-progress', h('strong','', 'Getting started'), h('span','inline',muted(count + ' of 4 complete'),
          h('progress',{max:4,value:count,'aria-label':'Setup progress'}))),
        h('ol','steps',
          step(1,github,app,appInfo,!github && connectButton(ctx),!github && registrationButton(ctx)),
          step(2,provider,signingIn ? 'Finish connecting ChatGPT' : provider ? 'Review provider configured' : 'Choose a review provider',
            s.offline ? 'Live reviews are unavailable offline.' :
            provider ? [s.engine && 'ChatGPT',s.heimdallm && 'Heimdallm'].filter(Boolean).join(' and ') + ' passed local checks.' :
            setup?.managed ? 'Sign in with ChatGPT through Sleipnir or add a Heimdallm inference key.' : 'Check ChatGPT or Heimdallm availability in Settings.',
            !s.offline && !provider && anchor('settings/providers',signingIn ? 'Continue sign-in' : setup?.managed ? 'Connect provider' : 'Check providers','button','engine')),
          step(3,false,available ? 'Choose a repository' : 'Add your first project',
            'Argus maps the default branch and keeps project memory separate.',available && connectButton(ctx)),
          step(4,false,'Turn on automatic reviews','New projects start in manual mode. Choose how Argus should receive new PRs in each project’s settings.'))),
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
  if (!p.automatic) return ['Manual','neutral'];
  if (s.offline || !s.github) return ['GitHub unavailable','amber'];
  if (s.modelPause?.paused) return ['Model work paused','amber'];
  if (s.providerSetup?.busy && s.providerSetup.phase !== 'idle' &&
      !['complete','failed'].includes(s.providerSetup.phase)) return ['Provider setup','amber'];
  if (!reviewerAvailable(s,p)) return ['Provider needed','amber'];
  if (!p.polling) return s.webhook ? ['Webhooks','blue'] : ['Delivery off','amber'];
  const watch = p.watchStatus;
  if (['unavailable','incomplete','capacity','storage'].includes(watch?.reason)) return ['Check failed','amber'];
  if (watch?.reason === 'limited') return ['Limit reached','amber'];
  if (watch?.inFlight) return ['Checking','blue'];
  const age = Date.now() - Date.parse(watch?.lastSuccess);
  if (!Number.isFinite(age) || age < -60000) return ['Waiting for check','neutral'];
  return age > 900000 ? ['Check overdue','amber'] : ['Watching','green'];
}

function delivery(ctx) {
  const ordered = ctx.projects.map(p => ({p,state:projectDelivery(ctx.system,p)}));
  const auto = ordered.filter(({p}) => p.enabled && p.private && p.automatic);
  const problem = ordered.filter(row=>row.state[1]==='amber');
  const first = [...problem,...ordered.filter(row=>row.state[1]!=='amber')].slice(0,5);
  return h('section',{class:'panel delivery','aria-label':'Automatic reviews'},
    h('div','panel-top',h('h2','','Automatic reviews'),anchor('projects','Manage projects','text-link')),
    h('div','delivery-count',h('strong','',fmt(auto.length)),muted('of ' + plural(ordered.length,'project') + ' enabled'),
      problem.length>0 && badge(fmt(problem.length)+' need attention','amber',false)),
    h('div','delivery-list',first.map(({p,state}) =>
      anchor('projects/'+encodeURIComponent(p.id),[
        icon('projects',15),h('bdi',{class:'ellipsis',title:p.repo},p.repo),
        badge(...state),icon('right',14)
      ],'delivery-row'))),
    !ordered.length && h('p','panel-copy','No projects in this organization.'),
    ordered.length>first.length && anchor('projects','View all ' + plural(ordered.length,'project'),'text-link delivery-more'),
    auto.some(({p}) => !p.polling) && h('p','delivery-tip','Webhook delivery is unverified. Check recent deliveries in GitHub.'),
    !auto.length && ordered.length>0 && h('p','delivery-tip','Open a private project to configure automatic reviews.'));
}

function usage(reviews) {
  const billed = reviews.filter(run=>run.models?.length && run.costUsd>0 && Number.isFinite(run.costUsd));
  const measured = reviews.filter(run=>Number.isSafeInteger(run.inputTokens) && Number.isSafeInteger(run.outputTokens) &&
    run.inputTokens>=0 && run.outputTokens>=0 && run.inputTokens + run.outputTokens>0);
  const tokens = measured.reduce((sum,r)=>sum+r.inputTokens+r.outputTokens,0);
  if (!billed.length) return [tokens ? compact.format(tokens) : '—',
    tokens ? 'Reported by ' + plural(measured.length,'run') : 'No usage reported'];
  const cost = billed.reduce((sum,r)=>sum+r.costUsd,0);
  return [tokens ? compact.format(tokens) : '—', (cost < 0.01 ? '<$0.01' : '$'+cost.toFixed(2)) +
    ' from ' + plural(billed.length,'paid run')];
}

export function overview(ctx) {
  if (!ctx.projects.length && !ctx.runs.length && !ctx.demo) return onboarding(ctx);
  const range = ctx.view.days || 14;
  const start = new Date();
  start.setHours(0,0,0,0);
  start.setDate(start.getDate()-range+1);
  const reviews = ctx.runs.filter(run=>run.number && Date.parse(run.createdAt)>=start.getTime());
  const done = reviews.filter(run=>run.status==='completed');
  const findings = reviews.flatMap(run=>run.findings||[]);
  const urgent = findings.filter(f=>f.severity==='critical' || f.severity==='high').length;
  const times = done.map(run=>(Date.parse(run.finishedAt)-Date.parse(run.startedAt))/1000)
    .filter(n=>Number.isFinite(n)&&n>=0).sort((a,b)=>a-b);
  const median = times.length ? (times[Math.floor((times.length-1)/2)]+times[Math.floor(times.length/2)])/2 : NaN;
  const active = ctx.runs.filter(run=>run.status==='running').length;
  const waiting = ctx.runs.filter(run=>run.status==='queued').length;
  const [tokens,cost] = usage(reviews);
  const metric = (name,value,sub,glyph,route) => anchor(route,[
    h('div','inline',icon(glyph,15),name),h('strong','',value),h('small','',sub)
  ],'pipeline-stat');
  return [
    heading('Security overview',(ctx.scope||'All organizations')+' · '+plural(ctx.projects.length,'project')+' · Retained reviews',
      select('Date range',[[7,'Last 7 days'],[14,'Last 14 days'],[30,'Last 30 days']],range,
        event=>ctx.update({days:Number(event.target.value)})),runControl(ctx,undefined,false,'outline')),
    reviewNotice(ctx),
    h('section',{class:'pipeline','aria-label':'Review metrics'},
      metric('PR reviews',fmt(reviews.length),fmt(done.length)+' completed','reviews','reviews'),
      metric('Findings',fmt(findings.length),fmt(urgent)+' high or critical','shield','reviews?focus=critical'),
      metric('Median time',duration(median),'Completed reviews','clock','operations'),
      metric('Tokens',tokens,cost,'engine','operations'),
      metric('Live jobs',fmt(active+waiting),active+' running · '+waiting+' waiting','activity','reviews')),
    h('div','operations-grid',
      panel('Review activity',anchor('operations','View performance','text-link','operations'),
        reviews.length ? historyChart(reviews,range) :
          empty('activity','No reviews in this period','Review activity appears here after the first PR run.')),
      delivery(ctx)),
    memoryAttention(ctx),
    safeguardsOverview(ctx),
    ctx.runs.length!==0 && panel('Recent runs',anchor('reviews','View all','text-link'),reviewTable(ctx.runs.slice(0,6)))
  ];
}
