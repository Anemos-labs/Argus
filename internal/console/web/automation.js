import {h, icon, svg, badge, date, fmt} from './ui.js';

const defaultLimit = 4;
const validLimit = value => Number.isInteger(value) && value >= 1 && value <= 100;
export const savedLimit = project => validLimit(project.dailyLimit) ? project.dailyLimit : defaultLimit;
const canRefresh = (system, project) => project.private === true && system?.offline === false &&
  system.github === true && ['docker','file-only'].includes(system.runtime);
const isCount = value => Number.isSafeInteger(value) && value >= 0;
const command = system => '@' + (system.bot || 'argus') + ' review';
const acceptsComments = system => system.webhook === true && system.offline === false;
const capHelp = 'Each started automatic or command review counts, even if it fails. Manual console reviews and maps are excluded.';
const mapHelp = 'Check the default branch and project memory evidence daily without model calls. Checks never extend memory expiration dates.';

// An existing setting may be unavailable after a deployment change. Preserve
// the saved choice until the operator explicitly clears it.
function option(name, label, help, saved, available) {
  const input = h('input',{name,type:'checkbox',autocomplete:'off',checked:saved === true,disabled:!available && !saved});
  const warning = !available && saved && h('small','amber','Clear this unavailable option before saving changes.');
  if (warning) input.addEventListener('change',() => {
    if (!input.checked) {
      input.disabled = true;
      warning.remove();
    }
  });
  return h('label','check-field',input,h('span','',h('strong','',label),h('small','',help),warning));
}

export function automationFields(ctx, project) {
  const s = ctx.system;
  const privateRepo = project.private === true;
  const available = canRefresh(s,project);
  const commandHelp = !privateRepo ? 'Requires a private project.' :
    'Trusted users can request reviews on eligible private PRs, including drafts. ' +
    (acceptsComments(s) ? 'Requires signed comment deliveries.' : 'Signed comment delivery is inactive.');
  const refreshHelp = !privateRepo ? 'Requires a private project.' : !available ?
    'Requires a live GitHub connection.' : mapHelp;
  const limit = h('input',{type:'number',min:1,max:100,step:1,inputmode:'numeric',required:true,
    name:'dailyLimit',value:savedLimit(project),'aria-label':'Daily start limit','aria-describedby':'daily-start-help'});
  const allowance = h('div','daily-start-field',h('label','',h('span','field-name','Daily start limit'),limit),
    h('small',{id:'daily-start-help'},'1–100 starts per project. Resets at 00:00 UTC. ',capHelp));
  return {
    element:h('div','automation-fields',
      option('allowCommands','Allow ' + command(s) + ' commands',commandHelp,project.allowCommands,privateRepo),
      allowance),
    map:option('mapRefresh','Check the code map daily',refreshHelp,project.mapRefresh,available),
    showLimit(on) {
      allowance.hidden = limit.disabled = !on;
    }
  };
}

// A project can allow commands before comment delivery is enabled.
export function commandStatus(system, project, compact = false) {
  if (!project.allowCommands) return compact ? null : 'Off';
  const delivery = acceptsComments(system);
  if (compact) return h('small',delivery ? '' : 'amber',delivery ? 'Commands allowed' : 'Commands · Delivery off');
  return h('span','stack',h('span','',command(system)),!delivery && h('small','amber','Delivery off'));
}

// Omit untouched defaults for older settings requests. An explicit false or
// a return to four starts must still reach the server for a saved policy.
export function readAutomation(ctx, project, data) {
  const commands = data.has('allowCommands');
  const refresh = data.has('mapRefresh');
  const limit = data.has('dailyLimit') ? Number(data.get('dailyLimit')) : savedLimit(project);
  if (!validLimit(limit)) throw new Error('Choose a daily start limit from 1 to 100.');
  if (commands && project.private !== true) throw new Error('Review commands require a private project.');
  if (refresh && !canRefresh(ctx.currentSystem(),project)) {
    throw new Error('Daily map checks require a private project and a live GitHub connection.');
  }
  return {
    ...(limit !== defaultLimit || validLimit(project.dailyLimit) ? {dailyLimit:limit} : {}),
    ...(commands || project.allowCommands ? {allowCommands:commands} : {}),
    ...(refresh || project.mapRefresh ? {mapRefresh:refresh} : {})
  };
}

// The Go zero time means no window. Validate the UTC time and calendar
// date without assuming the browser's own clock matches the service.
function validReset(value) {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T00:00:00(?:\.0+)?(?:Z|\+00:00)$/.test(value)) return false;
  const day = value.slice(0,10);
  const parsed = Date.parse(value);
  return day > '0001-01-01' && Number.isFinite(parsed) && new Date(parsed).toISOString().slice(0,10) === day;
}

// Only the server knows which UTC window is active. Never grant capacity
// based on the browser clock, or assume every queued attempt will start.
export function automaticUsage(project) {
  if (project.automatic !== true && project.allowCommands !== true) return null;
  const u = project.automaticUsage;
  if (!u || !isCount(u.used) || u.used > 100 || !isCount(u.pending) || !validLimit(u.limit) ||
      typeof u.blocked !== 'boolean' || !validReset(u.resetAt)) return null;
  return u;
}

export function automaticQuotaLabel({used,pending,limit,blocked}) {
  if (!blocked) return '';
  return used >= limit ? 'Limit reached' : pending >= limit - used ? 'Fully reserved' : 'Starts blocked';
}

// A review in progress also makes provider settings busy. Only a pending
// change prevents the service from accepting new review requests.
export function providerChanging(system) {
  const setup=system.providerSetup;
  return setup?.busy && !['idle','complete','failed'].includes(setup.phase);
}

export function reviewerAvailable(system, p) {
  return !system.modelPause?.paused && !providerChanging(system) &&
    (p.models?.length ? Boolean(system.heimdallm) : Boolean(system.engine));
}

// Project configuration and verified delivery are separate signals. A handler
// can be ready while GitHub has never delivered a single event to it.
export function projectDelivery(ctx, p) {
  const s = ctx.system;
  const now = Date.now();
  const last = Date.parse(p.watchStatus?.lastSuccess);
  const deadline = last+15*60*1000;
  if (p.polling && deadline > now) ctx.view.revalidateAt = Math.min(ctx.view.revalidateAt ?? Infinity,deadline);
  if (!p.enabled) return ['Paused','neutral'];
  if (s.offline || !s.github) return ['GitHub unavailable','amber'];
  if (s.modelPause?.paused) return ['Model work paused','amber'];
  if (providerChanging(s)) return ['Provider setup','amber'];
  if (!reviewerAvailable(s,p)) return ['Provider needed','amber'];
  if (!p.private) return s.runtime==='file-only' ? ['Approval required','neutral'] : ['File-only needed','amber'];
  if (!p.automatic && !p.allowCommands) return ['Manual','neutral'];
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
  if (deadline <= now) return ['Check overdue','amber','overdue'];
  if (watch?.reason === 'limited') return ['More pending','blue'];
  if (watch?.reason === 'busy') return ['Project busy','blue'];
  if (watch?.baseline === false) return ['Baseline pending','blue'];
  if (!Number.isFinite(last) || last > now+60000) return ['Waiting for check','neutral'];
  if (!['current','baseline','queued'].includes(watch.reason)) return ['Status unavailable','neutral'];
  return ['Watching','green'];
}

export function startUsage(project, compact = false) {
  const u = automaticUsage(project);
  if (!u) return null;
  const {used,pending,limit} = u;
  const label = automaticQuotaLabel(u);
  if (compact) return h('small',label ? 'amber' : '',fmt(used) + '/' + fmt(limit) + ' starts',
    pending ? ' · ' + fmt(pending) + ' pending' : '',label === 'Starts blocked' ? ' · Blocked' : '');
  // A lowered limit may be less than today's actual starts. Clamp only
  // the drawing. The text always shows both reported counts in full.
  const filled = Math.min(limit,used);
  const held = Math.min(limit-filled,pending);
  const segment = (x,width,cls) => svg('rect',{x,width,y:0,height:1,class:cls});
  return h('section',{class:'start-usage','aria-label':'Daily review starts'},
    h('div','watch-heading',h('h3','inline',icon('activity',16),'Daily review starts'),label && badge(label,'amber')),
    h('div','start-counts',h('span','',h('strong','',fmt(used) + ' of ' + fmt(limit)),' started'),
      h('span','',fmt(pending) + ' pending')),
    svg('svg',{class:'start-meter',viewBox:'0 0 ' + limit + ' 1',preserveAspectRatio:'none','aria-hidden':'true'},
      segment(0,filled,'used'),segment(filled,held,'pending')),
    h('small','','Resets ' + u.resetAt.slice(0,10) + ' at 00:00 UTC. ',pending > 0 && 'Pending jobs reserve starts.'),
    h('small','',capHelp));
}

const mapReasons = new Map([
  ['current',['Current','green','The map matched the checked default branch.']],
  ['refreshed',['Refreshed','green','The code map was updated.']],
  ['busy',['Busy','blue','Waiting for project work or queue capacity.']],
  ['queued',['Queued','blue','A code map update is queued.']],
  ['canceled',['Canceled','neutral','The map update was canceled. The next automatic check is scheduled 24 hours after cancellation.']],
  ['unavailable',['Unavailable','amber','Argus could not check the repository. Check GitHub access in Settings.']],
  ['incomplete',['Incomplete','amber','The last check could not verify the full map.']],
  ['storage',['Save failed','red','Argus could not save the check result.']]
]);

export function mapStatus(ctx,project,compact = false) {
  if (!project.mapRefresh) return null;
  const status = project.mapCheck || {};
  const active = project.enabled && canRefresh(ctx.system,project);
  const [label,tone,text] = !project.enabled ? ['Paused','amber','The project is paused.'] :
    !active ? ['Unavailable','amber','Daily checks require a private project and live GitHub access.'] :
    mapReasons.get(status.reason) || (status.reason ? ['Unknown','neutral','Refresh to check the latest status.'] :
      ['Waiting','neutral','Waiting for the first complete check.']);
  if (compact) return h('small',tone === 'neutral' ? '' : tone,'Daily · ' + label);
  const metric = (title,value) => h('div','',h('dt','',title),h('dd','',value));
  return h('section',{class:'daily-map','aria-label':'Daily code map'},
    h('div','watch-heading',h('h3','inline',icon('map',16),'Daily code map'),badge(label,tone)),
    h('p','',text),
    h('small','','Next check · ',active ? date(status.nextDue) : '—'),
    h('details','',h('summary','','Check history'),
      h('dl','',metric('Last check',date(status.lastCheck)),metric('Last success',date(status.lastSuccess)),
        metric('Failures',isCount(status.failures) ? fmt(status.failures) : '—')),
      h('small','',mapHelp)));
}
