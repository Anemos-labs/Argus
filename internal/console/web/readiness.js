import {h, icon, button, anchor, heading, panel, badge, eyebrow, note, muted, date, fmt,
  capitalize, runtimeLabel, fileOnlyInfo} from './ui.js';
import {connectButton, setup, reviewerAvailable} from './projects.js';
import {registrationButton} from './registration.js';
import {emergencyPause} from './pause.js';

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
      setting('Astra login',local(s,s.engine,'Check setup')),
      setting('Heimdallm key',local(s,s.heimdallm,'Unavailable')),
      setting('Webhook handler',handler(s))),
    h('p', 'panel-copy', live(s) ?
      'Local checks cover configuration. Provider access and webhook delivery need separate tests.' :
      'Host setup is required for live reviews. You can explore sample data and import reports offline.'));
}

// Keep expanded instructions open through the state refresh after a recheck.
function guide(ctx, id, title, ...steps) {
  const open = ctx.view.guides ||= {};
  return h('details', {id,class:'guide',open:open[id],
    ontoggle:event => { open[id] = event.currentTarget.open; }},
    h('summary', '', title), h('ol', '', steps.map(step => h('li', '', step))));
}

function guideLink(id, label) {
  return button(label, () => {
    const target = document.getElementById(id);
    if (!target) return;
    target.open = true;
    target.querySelector('summary').focus({preventScroll:true});
    target.scrollIntoView({block:'nearest'});
  },'down');
}

function application(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('key',19),'GitHub App'), configured(s),
    h('dl', 'settings-list',
      setting('App', s.appName || '—'),
      setting('Bot mention', s.bot ? '@' + s.bot : '—'),
      setting('Credentials', s.setupLocked ? 'Host-managed' : 'Console-managed')),
    h('p','setup-copy', s.setupLocked ? 'Credentials are managed on the host. ' :
      'App credentials apply to all organizations. ',
      live(s) ? 'Discover projects to check access to installed repositories.' :
        'Repository access can be checked after the host goes live.'),
    !ctx.demo && !s.setupLocked && h('div', 'panel-actions',
      s.github ? button('Replace credentials', () => setup(ctx), 'key') : [connectButton(ctx),registrationButton(ctx)]),
    guide(ctx, 'app-guide', 'GitHub App setup guide',
      'A GitHub admin creates an App with read access to Metadata and Contents, plus read and write access to Pull requests.',
      'Grant Issues write access for command reactions and Checks write access for merge checks. To enforce a check, require Argus / review in the branch rules.',
      'Generate an RSA private key and install the App on selected repositories. Choose a private 32–512 byte webhook secret for Argus even if deliveries are off.',
      s.setupLocked ? 'Ask the host admin to install the App ID, private key and matching webhook secret in the deployment.' :
        'Use Connect GitHub to save the App ID, PEM key and matching webhook secret. Keep the host state volume private. App credentials are stored without encryption.',
      'With the live profile enabled, choose Add project in Projects. Confirm the repository and build its first code map.'));
}

function providers(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('engine',19),'Review providers'), muted('Host admin'),
    h('dl', 'settings-list', setting('Astra login',local(s,s.engine,'Check setup')),
      setting('Heimdallm key',local(s,s.heimdallm,'Unavailable')),
      setting('Astra model', (s.model || '—') + ' · ' + capitalize(s.effort))),
    h('p','setup-copy',live(s) ? 'Recheck inspects local files and runtime requirements. It sends no model request. Login validity, quota and model access remain unverified.' :
      'The host admin must enable live workers before Argus can check local provider files. Keep provider logins on the host.'),
    !ctx.demo && live(s) && s.engine && s.benchmark && h('div','panel-actions',
      anchor('evaluations','Open evaluations','button','evaluations'), muted('Uses Astra capacity when started.')),
    guide(ctx, 'provider-guide', 'Provision a dedicated login',
      ['As the service account, create a private Sleipnir profile outside every checkout. Set ', code('HOME'),
        ' and ',code('SLEIPNIR_HOME'),' to dedicated profile locations. Run ',code('sleipnir login chatgpt'),
        ' and complete the interactive sign-in for Argus.'],
      ['For an isolated deployment, use ',code('$ARGUS_HOME/auth/chatgpt.json'),
        ' with mode 0600 in a service-owned directory with mode 0700. Grant the service directory write access for login renewal.'],
      'Keep personal sessions separate. Never paste provider credentials in the console, a command line, a message or a support report.',
      'After any mount or network changes, redeploy the isolated profile. Then choose Recheck runtime. Use a small synthetic evaluation to verify Astra access.'),
    guide(ctx, 'key-guide', 'Enable optional Heimdallm teams',
      ['The host admin configures a dedicated secret file outside the repository and the Astra login directory. Use a service-owned file with mode 0400 or 0600 and set ',code('HEIMDALLM_API_KEY_FILE'),' to its mounted path.'],
      ['Enable the provider overlay and approved outbound access to ',code('api-staging.heimdallm.com'),
        '. Recheck runtime after the host changes.'],
      'A project admin chooses models in project settings. Confirm the organization allows external processing and charges before testing a review on approved code. Evaluations always use Astra.'));
}

function isolation(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('shield',19),'Worker isolation'), badge(workerMode(s),live(s) ? 'blue' : 'neutral',false),
    h('p','setup-copy', !live(s) ? 'Offline mode disables GitHub access, live reviews and live evaluations.' :
      s.runtime === 'file-only' ? fileOnlyInfo : 'Docker reviews require a dedicated worker and a restricted sandbox gateway.'),
    s.engineStatus && h('p','engine-status',s.engineStatus),
    !ctx.demo && live(s) && h('div','panel-actions',
      h('a',{href:'/api/licenses/sleipnir',class:'text-link',target:'_blank',rel:'noopener noreferrer'},
        icon('file',15),'Sleipnir v1.22.2 license')),
    guide(ctx, 'isolation-guide', 'Host isolation checklist',
      'The host admin selects the deployment profile, limits network access to approved destinations, and verifies that workers cannot reach the local network. This page cannot certify firewall rules.',
      'Keep the admin listener private. Use the packaged file-only worker or a dedicated sandbox gateway. Never mount a host Docker socket in Argus.',
      'Restricted pull requests require the file-only runtime and manual approval for each revision. Workers receive supplied evidence in an empty workspace.'));
}

function webhooks(ctx) {
  const s = ctx.system;
  return panel(h('span','inline',icon('activity',19),'Webhook delivery'), muted('Optional'),
    h('dl', 'settings-list', setting('Local handler',handler(s)),setting('Endpoint',code('/webhook'))),
    h('p','setup-copy','Delivery is unverified here. Manual reviews and code maps work without public ingress. Automatic reviews, push refreshes and comment commands need signed events.'),
    guide(ctx, 'webhook-guide', 'Verify signed deliveries',
      ['The host admin routes public HTTPS only for ',code('/webhook'),' to the separate webhook socket. Preserve the original body and signature headers. Keep the console and API private.'],
      'A GitHub admin sets the matching secret and subscribes to Pull request, Issue comment and Push events on the App.',
      'In GitHub App settings, check recent deliveries for a successful signed ping. Confirm the intended endpoint responded before enabling automatic reviews in a project.',
      'Only eligible private, same-repository pull requests from trusted human contributors qualify for automatic reviews.'));
}

function nextStep(ctx) {
  const s = ctx.system;
  function step(owner, title, detail, action) {
    return h('section','setup-next',h('div','stack',eyebrow(owner),h('h2','',title),h('p','',detail)),action);
  }
  if (ctx.demo) return null;
  if (!live(s)) return step('Host admin','This deployment is offline',
    'Enable an isolated live profile before connecting to GitHub or running reviews. Saved App settings and imported reports remain local.',
    guideLink('isolation-guide','Host checklist'));
  if (!s.github) return step(s.setupLocked ? 'Host admin' : 'GitHub admin · Console','Set up the GitHub App',
    s.setupLocked ? 'Ask the host admin to provision the App credentials, then select a repository.' :
      'Install the App on selected repositories, then save its credentials below. Start with manual reviews.',
    guideLink('app-guide','Setup guide'));
  if (!ctx.data.projects.length) return step('Console','Add your first repository',
    provider(s) ? 'Choose an installation, build the code map and test a known pull request. Manual reviews need no webhook.' :
      'You can build a code map while the host admin provisions a review provider.',connectButton(ctx));
  if (!provider(s)) return step('Host admin','Set up a review provider',
    'Provision the dedicated Astra login or an approved Heimdallm key. Run the local check again after setup.',
    guideLink('provider-guide','Login guide'));
  if (s.modelPause?.paused) return null;
  const active = ctx.data.projects.filter(project => project.enabled);
  if (!active.some(project => reviewerAvailable(s,project))) return step('Console','Check project settings',
    'Enable a project whose selected provider passes local checks. Review the organization’s data-sharing policy before changing providers.',
    anchor('projects','Manage projects','button','projects'));
  return step('Console','Test a manual review',
    'Pick an approved pull request and confirm its exact revision. Check the result and worker responses to verify access. Eligible reviews can publish to GitHub.',
    anchor('reviews','Open reviews','button','reviews'));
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
  const banner = check.busy ? note('Checking the local Sleipnir runtime and provider files. This can take up to 35 seconds.') :
    check.error ? note(['Last attempt · ',date(check.finished),' · ',check.error],'red') :
    ctx.failure ? note('The check finished, but the updated state is unavailable. Reconnect to see the result.', 'amber') :
    note(['Local check completed ',date(check.finished),'. ',
      provider(ctx.system) ? 'Use an approved test run to verify provider access.' : 'No provider passed local checks. Review host setup below.'],
    provider(ctx.system) ? 'blue' : 'amber');
  banner.setAttribute('role', check.error ? 'alert' : 'status');
  return banner;
}

export function settings(ctx) {
  const s = ctx.system;
  return [
    heading('Settings', 'Shared integrations and review infrastructure for all organizations.',checkControl(ctx)),
    emergencyPause(ctx), checkNotice(ctx), nextStep(ctx),
    h('div','split setup-panels',application(ctx),providers(ctx),isolation(ctx),webhooks(ctx)),
    panel('Console', mode(s),
      h('dl','settings-list console-stats',setting('Version',s.version || '—'),setting('Review workers',fmt(s.workers)),
        setting('Active jobs',fmt(s.active)),setting('Waiting jobs',fmt(s.waiting)),
        setting('Review policies',anchor('projects','Manage projects','text-link','projects')),
        setting('Last map',date(ctx.data.projects.map(p => p.mapAt).filter(Boolean).sort().at(-1))))),
  ];
}
