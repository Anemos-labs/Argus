import {h, icon, button, anchor, heading, panel, badge, note, muted, date, fmt,
  runtimeLabel, fileOnlyInfo} from './ui.js';
import {connectButton, organizationButton, setup, reviewerAvailable} from './projects.js';
import {registrationButton} from './registration.js';
import {emergencyPause} from './pause.js';
import {reviewProviders, managedProviders} from './providers.js';

const setting = (name, value) => h('div', 'setting', h('dt', '', name), h('dd', '', value));
const code = value => h('code', '', value);
const live = s => !s.offline && s.runtime !== 'offline';
const provider = s => live(s) && (s.engine || s.heimdallm);
const workerMode = s => runtimeLabel(live(s) ? s.runtime : 'offline');
const mode = s => live(s) ? badge('Live profile','blue') : badge('Offline','neutral');
const configured = s => s.github ? badge('Configured','green') : badge('Needs setup','amber');
const handler = s => live(s) && s.webhook ? badge('Configured','blue') : badge('Inactive','neutral');
const local = (s, enabled, fallback) => !live(s) ? badge('Offline') : enabled ?
  badge('Local checks passed','green') : badge(fallback, fallback === 'Unavailable' ? 'neutral' : 'amber');

export function serviceStatus(ctx) {
  const s = ctx.system;
  return panel('Service status', anchor('settings', 'View setup', 'text-link', 'settings'),
    h('dl', 'settings-list',
      setting('GitHub App', configured(s)), setting('Worker mode',workerMode(s)),
      setting('ChatGPT',s.providerSetup?.managed && !s.providerSetup.chatgpt ? muted('Not connected') : local(s,s.engine,'Check setup')),
      setting('Heimdallm',s.providerSetup?.managed && !s.providerSetup.heimdallm ? muted('Not connected') : local(s,s.heimdallm,'Unavailable')),
      setting('Webhook handler',handler(s))),
    h('p', 'panel-copy', live(s) ?
      'Local configuration checks cannot confirm model access or webhook delivery.' :
      'Live reviews are unavailable offline. You can explore sample data.'));
}

// Keep expanded instructions open through the state refresh after a recheck.
function guide(ctx, id, title, ...steps) {
  const open = ctx.view.guides ||= {};
  return h('details', {id,class:'guide',open:open[id],
    ontoggle:event => { open[id] = event.currentTarget.open; }},
    h('summary',id === 'app-guide' ? {role:'button','aria-label':'Setup guide'} : '',title), h('ol', '', steps.map(step => h('li', '', step))));
}

function application(ctx) {
  const s = ctx.system;
  const editable = !ctx.demo && !s.setupLocked;
  return h('section',{id:'github-access',class:'panel app-access','aria-label':'GitHub App'},
    h('div','app-row',
      h('div','stack',
        h('div','inline',h('h2','inline',icon('org',18),'GitHub App'),configured(s)),
        h('p','',s.setupLocked ? 'App credentials are read-only in this console. ' : '',
          s.github ? [h('strong','',s.appName || 'GitHub'), s.bot ? ' · @'+s.bot : '', ' · Applies to all organizations'] :
            'Use an App installed on selected repositories.')),
      h('div','actions',
        !s.github && editable && [connectButton(ctx),registrationButton(ctx)],
        s.github && editable && button('Replace credentials',()=>setup(ctx),'key'),
        organizationButton(ctx),
        s.github && !ctx.demo && live(s) && connectButton(ctx,'outline'))),
    guide(ctx, 'app-guide', 'GitHub App setup guide',
      'A GitHub admin creates an App with read access to Metadata and Contents, plus read and write access to Pull requests.',
      'Grant Issues write access for command reactions and Checks write access for merge checks. To enforce a check, require Argus / review in the branch rules.',
      'Clear Active under Webhook on GitHub. No webhook URL or secret is needed for outbound checks. Generate an RSA private key and install the App on selected repositories.',
      s.setupLocked ? 'The App credentials for this installation are read-only.' :
        'Use Connect GitHub to save the App ID, PEM key and delivery option. Argus stores these credentials in a private, unencrypted file.',
      'For another organization, choose Add organization to install the connected App on selected repositories.',
      'With the live profile enabled, choose Add project in Projects. Confirm the repository and build its first code map.'));
}

function isolation(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('shield',19),'Worker isolation'), badge(workerMode(s),live(s) ? 'blue' : 'neutral',false),
    h('p','setup-copy', !live(s) ? 'Offline mode disables GitHub access and live reviews.' :
      s.runtime === 'file-only' ? fileOnlyInfo : 'This profile uses Docker review workers.'),
    s.engineStatus && h('p','engine-status',s.engineStatus),
    !ctx.demo && live(s) && h('div','panel-actions',
      h('a',{href:'/api/licenses/sleipnir',class:'text-link',target:'_blank',rel:'noopener noreferrer'},
        icon('file',15),'Sleipnir v1.22.2 license')),
    guide(ctx, 'isolation-guide', 'How review isolation works',
      'Public and private PRs use the same isolated workspace. Argus reads the commits and supplies the evidence. Reviewers have no direct checkout access.',
      'Your project’s provider receives code. Recheck runtime checks the local setup only. It cannot verify the provider or network isolation.',
      'Public PRs, forks, bots and unverified authors need a file-only worker and approval for each revision. Argus excludes saved notes from these reviews.'));
}

function webhooks(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('activity',19),'Webhook delivery'), muted('Optional'),
    h('dl', 'settings-list', setting('Local handler',handler(s)),setting('Endpoint',code('/webhook'))),
    h('p','setup-copy','Delivery is unverified here. Webhooks support immediate reviews, push updates and comment commands. Outbound PR checks work without public ingress.'),
    guide(ctx, 'webhook-guide', 'Verify signed deliveries',
      ['For webhook delivery, use your approved public HTTPS endpoint ending in ',code('/webhook'),'. Keep the console address private. Without a webhook URL, choose outbound checks or manual reviews.'],
      'A GitHub admin sets the matching secret and subscribes to Pull request, Issue comment and Push events on the App.',
      'In GitHub App settings, check recent deliveries for a successful signed ping. Confirm the intended endpoint responded before enabling automatic reviews in a project.',
      'Only eligible private, same-repository pull requests from trusted human contributors qualify for automatic reviews.'));
}

function checkControl(ctx) {
  if (ctx.demo || !live(ctx.system)) return null;
  const checking = Boolean(ctx.runtimeCheck?.busy);
  const control = button(checking ? 'Checking runtime…' : 'Recheck runtime',ctx.recheckRuntime,'refresh');
  control.id = 'runtime-recheck';
  control.disabled = checking || Boolean(ctx.failure);
  if (checking) control.setAttribute('aria-busy','true');
  return control;
}

function checkNotice(ctx) {
  const check = ctx.runtimeCheck;
  if (ctx.demo || !check || !live(ctx.system)) return null;
  const problem = check.status === 409 ? 'A runtime or provider operation is already running. Try again when it finishes.' :
    check.status === 503 ? 'Runtime requirements failed. Check the latest local status below.' :
      'Argus could not confirm the runtime check. Refresh and try again.';
  const banner = check.busy ? note('Checking the local Sleipnir runtime and provider files. This can take up to 35 seconds.') :
    check.error ? note(['Last attempt · ',date(check.finished),' · ',problem],'red') :
    ctx.failure ? note('The check finished, but the updated state is unavailable. Reconnect to see the result.', 'amber') :
    note(['Local check completed ',date(check.finished),'. ',
      provider(ctx.system) ? 'Use an approved test run to verify provider access.' : 'No provider passed local checks. Review the provider status below.'],
    provider(ctx.system) ? 'blue' : 'amber');
  banner.setAttribute('role', check.error ? 'alert' : 'status');
  return banner;
}

export function settings(ctx) {
  const s = ctx.system;
  const paused = s.modelPause?.paused;
  const runtime = h('section',{id:'runtime',class:'split setup-panels','aria-label':'Runtime and delivery'},
    webhooks(ctx),isolation(ctx));
  return [
    heading('Settings', 'Connections and review controls for all organizations.',checkControl(ctx)),
    !live(s) && h('div','setup-next',h('div','stack',h('h2','','This deployment is offline'),
      h('p','','You can save GitHub App settings. Live reviews are disabled.'))),
    paused && emergencyPause(ctx),checkNotice(ctx),
    application(ctx),
    reviewProviders(ctx,guide),
    !paused && emergencyPause(ctx),
    runtime,
    h('div','console-strip',
      h('strong','inline',icon('engine',16),'Argus',s.version || '—'),mode(s),
      muted(fmt(s.workers)+' review '+(s.workers===1?'worker':'workers')),
      muted(fmt(s.active)+' active · '+fmt(s.waiting)+' waiting'),
      muted('Last map · ',date(ctx.data.projects.map(p => p.mapAt).filter(Boolean).sort().at(-1))),
      anchor('projects','Manage projects','text-link','projects'))
  ];
}
