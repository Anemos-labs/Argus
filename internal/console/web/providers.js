import {h, icon, anchor, button, badge, field, modal, note, date, capitalize} from './ui.js';

const openUrl = '/auth/chatgpt';
const keysUrl = 'https://staging.heimdallm.com/account?tab=keys';
const external = {target:'_blank',rel:'noopener noreferrer',referrerpolicy:'no-referrer'};
const localOrigin = () => location.protocol === 'http:' && location.hostname === '127.0.0.1' &&
  Number(location.port) >= 1024 && Number(location.port) <= 65535;
const active = new Set(['starting','authorize','exchanging','confirm','saving']);
const ready = new Set(['idle','failed','complete']);
const validID = value => typeof value === 'string' && !!value.trim();
const expired = state => state.expiresAt != null && !(Date.parse(state.expiresAt) > Date.now());
const changed = 'Provider setup changed. Review its latest status before trying again.';
const transitions = {
  start:['chatgpt/start','Starting sign-in…','Sign-in requested'],
  confirm:['chatgpt/confirm','Confirming the account…','Account confirmation submitted'],
  cancel:['chatgpt/cancel','Canceling sign-in…','Sign-in canceled'],
  key:['heimdallm/save','Checking the key with Heimdallm…','Heimdallm key checked and saved'],
  chatgpt:['chatgpt/disconnect','Disconnecting ChatGPT…','ChatGPT disconnected locally'],
  heimdallm:['heimdallm/disconnect','Disconnecting Heimdallm…','Heimdallm disconnected locally']
};

// Only a transient operation label survives navigation. No form values,
// identity, login URL or provider response are part of the view state.
let pending;

export function managedProviders(ctx) {
  const s = ctx.system;
  return !ctx.demo && s.offline === false && s.runtime === 'file-only' && s.providerSetup?.managed === true;
}

function validState(state) {
  return state?.managed === true && validID(state.revision) && typeof state.busy === 'boolean' &&
    typeof state.chatgpt === 'boolean' && typeof state.heimdallm === 'boolean' &&
    (active.has(state.phase) || ready.has(state.phase) || state.phase === 'busy');
}

// Polling may replace the snapshot while a confirmation dialog is open.
// Never retarget an approval to a different session, revision or login flow.
function permitted(ctx,action) {
  if (ctx.failure || (pending && pending.epoch === ctx.sessionEpoch) || !managedProviders(ctx)) return false;
  const before = ctx.system.providerSetup;
  const current = ctx.currentProviderSetup?.();
  const system = ctx.currentSystem?.();
  if (system?.offline !== false || system.runtime !== 'file-only' || !validState(before) || !validState(current) ||
      before.revision !== current.revision || before.phase !== current.phase ||
      before.chatgpt !== current.chatgpt || before.heimdallm !== current.heimdallm) return false;
  if (action === 'cancel' || action === 'open' || action === 'confirm') {
    if (!active.has(current.phase) || current.phase === 'saving' ||
        !validID(current.flowId) || current.flowId !== before.flowId) return false;
    // Busy protects new writes. The operator must still be able to finish
    // or abandon the flow which holds the lock.
    return action === 'cancel' || (localOrigin() && !expired(current) &&
      current.phase === (action === 'open' ? 'authorize' : 'confirm'));
  }
  return ready.has(current.phase) && !current.busy && !before.busy &&
    (action !== 'start' || localOrigin()) &&
    (action !== 'chatgpt' && action !== 'heimdallm' || current[action]);
}

// Project setup should only advertise a specific action when the console
// could also offer it in Settings for this operator right now.
export function providerAction(ctx,provider) {
  if (!managedProviders(ctx)) return '';
  const state = ctx.system.providerSetup;
  if (provider === 'heimdallm' && !state.heimdallm && permitted(ctx,'key')) return 'key';
  if ((provider === 'astra' || provider === 'chatgpt') && !state.chatgpt && permitted(ctx,'start')) return 'start';
  return '';
}

function safeError(status,action) {
  switch (status) {
    case 400: return action === 'key' ? 'The key format was not accepted. Use a new Heimdallm inference key.' :
      action === 'confirm' ? 'Check the email for the intended ChatGPT account and enter it again.' :
      'The request was not accepted. Check the sign-in step and try again.';
    case 409: return changed + ' Another operation may be in progress.';
    case 422: return action === 'key' ? 'Heimdallm could not validate this key. Check your key in Heimdallm before trying again.' :
      'The account could not be confirmed. Check the email for the intended ChatGPT account.';
    case 429: return 'Too many attempts. Wait before trying again.';
    case 503: return 'Provider setup is temporarily unavailable. Check the current status before trying again.';
    default: return 'Argus could not confirm the change. Refresh and check the current status before trying again.';
  }
}

async function change(ctx,action,data,dialog) {
  const state = ctx.system.providerSetup;
  const valid = permitted(ctx,action);
  if (!valid) {
    delete data.key;
    delete data.email;
    dialog?.close();
    if (!pending && ctx.currentProviderSetup()) {
      ctx.view.providerError = changed;
      await ctx.refreshState();
    }
    return;
  }
  const [path,progress,success] = transitions[action];
  const operation = pending = {epoch:ctx.sessionEpoch,progress};
  delete ctx.view.providerError;
  if (action === 'cancel' || action === 'confirm') data.flowId = state.flowId;
  else data.revision = state.revision;
  ctx.update({});
  try {
    await ctx.change('providers/' + path,data,success);
  } catch (error) {
    if (operation !== pending || error.status === 401) return;
    ctx.view.providerError = safeError(error.status,action);
    // A rejected or lost response may have consumed the login flow.
    // Read its state again, without ever replaying a mutation.
    await ctx.refreshState();
  } finally {
    delete data.key;
    delete data.email;
    if (dialog?.open) dialog.close();
    if (operation === pending) {
      pending = undefined;
      operation.redraw?.();
    }
  }
}

function prompt(ctx,action) {
  const state = ctx.system.providerSetup;
  const key = action === 'key';
  const account = action === 'confirm';
  const replacing = action === 'start';
  const disconnect = action === 'chatgpt' || action === 'heimdallm';
  const name = action === 'heimdallm' ? 'Heimdallm' : 'ChatGPT';
  const title = key ? (state.heimdallm ? 'Replace Heimdallm key' : 'Add Heimdallm key') :
    account ? 'Confirm ChatGPT account' : replacing ? 'Replace ChatGPT login?' : 'Disconnect ' + name + '?';
  const label = key ? (state.heimdallm ? 'Replace key' : 'Save key') :
    account ? 'Confirm account' : replacing ? 'Start replacement' : 'Disconnect locally';
  // No form serialization, credential names, value attributes or reveal controls.
  const input = (key || account) && h('input',{type:'password',autocomplete:'off',autocapitalize:'off',
    autocorrect:'off',spellcheck:'false',required:true,inputmode:key ? 'text' : 'email',
    'aria-label':key ? 'Heimdallm API key' : 'Account email'});
  const agree = (key || replacing) && h('input',{type:'checkbox',autocomplete:'off'});
  const warning = h('small',{class:'provider-alert',role:'status',hidden:true});
  const confirm = button(label,submit,null,disconnect ? 'danger' : 'primary');
  const cancel = button('Cancel',() => dialog.close());
  const text = key ? [
    h('p','','Create a dedicated inference key in Heimdallm. Argus sends it to Heimdallm over HTTPS for validation when you save. This check makes no model request.'),
    h('a',{...external,class:'text-link',href:keysUrl},'Manage Heimdallm keys',icon('external',15)),
    state.heimdallm && note('A successful save replaces the key for every project using Heimdallm.','amber'),
    field('Heimdallm API key',input,'Use the complete sk-hd-v1- key. Argus keeps it on the server and never displays it here.'),
    h('label','check-field',agree,h('span','','I approve paid external processing of code for projects configured to use Heimdallm.'))
  ] : account ? [
    h('p','','Enter the email of the dedicated ChatGPT account you intended to connect. Argus checks it against this sign-in before saving the login.'),
    field('Account email',input,'The email stays masked. Never enter a password, login code or session token.'),
    state.chatgpt && note('Confirming a match replaces the login for every project using ChatGPT.','amber')
  ] : replacing ? [
    h('p','','The new login will be shared across all organizations using ChatGPT, including Astra evaluations. Sign in with a dedicated account.'),
    h('label','check-field',agree,h('span','','I approve replacing the current login after I confirm the new account.'))
  ] : [
    h('p','','Remove the saved ' + (action === 'chatgpt' ? 'login' : 'key') + ' from Argus for all organizations. ' +
      (action === 'chatgpt' ? 'Astra reviews and evaluations' : 'Heimdallm reviews') + ' will be unavailable until you reconnect.'),
    note(action === 'chatgpt' ? 'This only disconnects Argus. Manage account access separately in ChatGPT.' :
      'This only disconnects Argus. Revoke the key in Heimdallm to stop its use elsewhere.','amber')
  ];
  const dialog = modal(title,h('div','',h('div','dialog-content',text,warning),
    h('div','dialog-actions',cancel,confirm)),'provider-dialog');
  function clear() {
    if (input) input.value = '';
    if (agree) agree.checked = false;
  }
  function validate() {
    const value = input && input.value;
    const valid = !input || (key ? value.length <= 4096 && /^sk-hd-v1-[!-~]{6,}$/.test(value) :
      value.length <= 254 && /^[!-~]+$/.test(value) && /^[^@]+@[^@]+$/.test(value));
    confirm.disabled = !valid || (agree && !agree.checked);
    warning.hidden = !value || valid;
    warning.textContent = warning.hidden ? '' : key ?
      'Enter a complete inference key of up to 4,096 characters without spaces.' :
      'Enter an account email of up to 254 ASCII characters without spaces.';
  }
  function submit() {
    if (!dialog.open || !confirm.isConnected || dialog.hasAttribute('aria-busy')) return;
    validate();
    if (confirm.disabled) return;
    const data = key ? {key:input.value} : account ? {email:input.value} : {};
    clear();
    dialog.setAttribute('aria-busy','true');
    for (const control of dialog.querySelectorAll('input,button')) control.disabled = true;
    confirm.textContent = 'Working…';
    change(ctx,action,data,dialog);
  }
  function leave() {
    clear();
    if (dialog.open) dialog.close();
  }
  window.addEventListener('pagehide',leave);
  window.addEventListener('hashchange',leave);
  dialog.addEventListener('close',() => {
    clear();
    window.removeEventListener('pagehide',leave);
    window.removeEventListener('hashchange',leave);
  },{once:true});
  if (input) {
    input.addEventListener('input',validate);
    input.focus();
  }
  if (agree) agree.addEventListener('change',validate);
  validate();
}

function control(ctx,action,label,glyph,style='') {
  const item = button(label,() => {
    if (!item.isConnected || item.disabled || document.querySelector('dialog[open]')) return;
    if (action === 'cancel' || (action === 'start' && !ctx.system.providerSetup.chatgpt)) {
      change(ctx,action,{});
    } else if (permitted(ctx,action)) prompt(ctx,action);
    else {
      ctx.view.providerError = changed;
      ctx.refreshState();
    }
  },glyph,style);
  item.id = 'provider-' + action;
  item.disabled = !permitted(ctx,action);
  return item;
}

// Connect a deliberate click to one new tab. This is a throwaway local
// channel name, unrelated to the provider state or the admin session.
// Browsers without BroadcastChannel use a second explicit click instead.
function authorizeTab(ctx,link) {
  let channel;
  const cleanup = () => {
    channel?.close();
    window.removeEventListener('pagehide',cleanup);
  };
  try {
    const bytes = crypto.getRandomValues(new Uint8Array(16));
    const id = Array.from(bytes,b => b.toString(16).padStart(2,'0')).join('');
    channel = new BroadcastChannel('argus-login-' + id);
    const deadline = performance.now() + 4000;
    channel.onmessage = event => {
      if (event.data === 'ready' && event.origin === location.origin &&
          performance.now() < deadline && permitted(ctx,'open')) channel.postMessage('continue');
      cleanup();
    };
    window.addEventListener('pagehide',cleanup,{once:true});
    setTimeout(cleanup,4000);
    link.href = openUrl + '#' + id;
    setTimeout(() => { link.href = openUrl; },0);
  } catch {
    cleanup();
  }
}

function signInFlow(ctx,state) {
  const {phase} = state;
  const step = phase === 'starting' ? 0 : phase === 'authorize' || phase === 'exchanging' ? 1 : 2;
  const messages = {
    starting:['Preparing sign-in','Sleipnir is preparing a secure browser sign-in.'],
    authorize:['Sign in outside Argus','Open ChatGPT in a new tab, choose the dedicated account, then return here to confirm the email.'],
    exchanging:['Waiting for ChatGPT','Return here when sign-in finishes. Argus will update this step automatically.'],
    confirm:['Confirm the intended account','Enter the intended account email in Argus to finish connecting.'],
    saving:['Saving the login','Keep this page open while Argus finishes saving.']
  };
  const invalid = phase !== 'saving' && (expired(state) || !validID(state.flowId));
  const [title,detail] = invalid ? ['Sign-in unavailable','Refresh the status or cancel this attempt before starting again.'] : messages[phase];
  const open = permitted(ctx,'open') && h('a',{...external,href:openUrl,class:'button primary',onclick:event => {
    if (!event.isTrusted || !event.currentTarget.isConnected || !permitted(ctx,'open')) {
      event.preventDefault();
      ctx.refreshState();
    } else authorizeTab(ctx,event.currentTarget);
  }},'Open ChatGPT',icon('external',15));
  return [
    h('div','provider-flow',
      h('ol',{'aria-label':'ChatGPT sign-in progress',class:'provider-progress'},
        ['Start','Sign in','Confirm'].map((label,i) => h('li',{class:i<step?'past':'','aria-current':i===step?'step':null},label))),
      h('strong',{role:'status'},title),h('p','',detail),
      !invalid && phase !== 'saving' && state.expiresAt && h('small','','Expires ' + date(state.expiresAt))),
    phase !== 'saving' && h('div','panel-actions',open,
      phase === 'confirm' && !invalid && control(ctx,'confirm','Confirm email','check','primary'),
      control(ctx,'cancel','Cancel sign-in','close','quiet'))
  ];
}

function providerCard(ctx,guide,chat) {
  const s = ctx.system;
  const state = s.providerSetup;
  const managed = managedProviders(ctx) && validState(state);
  const online = !s.offline && s.runtime !== 'offline';
  const enabled = chat ? s.engine : s.heimdallm;
  const saved = managed && (chat ? state.chatgpt : state.heimdallm);
  const flow = managed && chat && active.has(state.phase);
  const name = chat ? 'ChatGPT' : 'Heimdallm';
  const title = chat ? 'chatgpt-title' : 'heimdallm-title';
  const presence = !managed ? null : saved ? badge(chat ? 'Login saved' : 'Key saved','blue') :
    badge(chat ? 'No login' : 'No key','neutral');
  const check = !online ? badge('Offline') : enabled ? badge('Local checks passed','green') :
    badge(saved ? 'Recheck runtime' : 'Unavailable',saved ? 'amber' : 'neutral');
  const model = ['astra6.3','chatgpt/gpt-6.3-astra'].includes(s.model) ? 'Astra 6.3' : s.model || 'Astra';
  const buttons = !managed ? null : flow ? signInFlow(ctx,state) : h('div','panel-actions',
    chat ? localOrigin() && control(ctx,'start',saved?'Replace login':'Sign in with ChatGPT','key',saved?'':'primary') :
      control(ctx,'key',saved?'Replace API key':'Add API key','key'),
    saved && control(ctx,chat?'chatgpt':'heimdallm','Disconnect ' + name,'logout','quiet'));
  return h('article',{class:'provider-card','aria-labelledby':title},
    h('header','',h('h3',{id:title},h('span','mini-icon',icon(chat?'engine':'branch',18)),name),presence),
    h('p','setup-copy',chat ? model + ' · ' + capitalize(s.effort) + ' effort. Reviews and evaluations use your plan.' :
      'Optional paid models for selected projects. Review context is shared with the external provider.'),
    (!managed || saved || enabled) && h('dl','settings-list',h('div','setting',h('dt','',chat ? 'Astra login' : 'Heimdallm key'),h('dd','',check))),
    managed && chat && !localOrigin() && h('p','setup-copy','To sign in, open Argus at ',
      h('code','','http://127.0.0.1:PORT'),' using this console’s local port (1024–65535), then return to Settings.'),
    managed && chat && state.phase === 'failed' && h('p',{class:'setup-copy',role:'status'},'The sign-in did not finish. Start again with the intended account.'),
    managed && chat && state.phase === 'complete' && state.chatgpt &&
      h('p',{class:'setup-copy',role:'status'},'Account confirmed. Project settings determine which reviews use this login.'),
    buttons,
    chat && !flow && !ctx.demo && online && s.engine && s.benchmark && !s.modelPause?.paused &&
      h('p','provider-secondary',anchor('evaluations','Open evaluations','text-link','evaluations'),'Uses Astra capacity when started.'),
    chat ? guide(ctx,'provider-guide','How ChatGPT sign-in works',
      'Use a dedicated account approved for every organization that uses Astra. When connections are editable, choose Sign in with ChatGPT to start a browser sign-in through Sleipnir.',
      'Open ChatGPT, sign in there and return to Argus. Enter the email you intended to use so Argus can confirm the account. Keep passwords, session files and login codes out of Argus.',
      'After connecting, use an approved manual review or a small evaluation to verify model access. Subscription limits still apply.') :
      guide(ctx,'key-guide','How to use Heimdallm',
        'Use a dedicated inference key from the Keys page in your Heimdallm account. Only enter the key in the masked Heimdallm form.',
        'Argus checks the key with Heimdallm when you save. This does not verify access to any particular model.',
        'In Projects, edit the review provider and choose models for each approved repository. Evaluations always use Astra.'));
}

export function reviewProviders(ctx,guide) {
  if (pending && pending.epoch !== ctx.sessionEpoch) pending = undefined;
  const s = ctx.system;
  const state = s.providerSetup;
  const managed = managedProviders(ctx);
  const online = !s.offline && s.runtime !== 'offline';
  const blocked = managed && !validState(state);
  const mode = ctx.demo ? 'Sample data' : !online ? 'Offline' : !managed ? 'Read-only' : blocked ? 'Unavailable' : 'Console setup';
  const explanation = ctx.demo ? 'These examples use sample data. Account changes are unavailable.' :
    !online ? 'Provider connections and live reviews are unavailable offline.' :
    !managed ? 'Provider credentials are read-only in this console. Projects can use providers that pass local checks.' :
    'Shared across organizations. Changing credentials clears pending review approvals and evaluation previews.';
  const status = !managed ? null :
    pending ? h('p',{class:'setup-copy',role:'status'},pending.progress) :
    ctx.failure ? note('Reconnect to Argus before changing a provider.','amber') :
    blocked ? note('Provider status is incomplete. Refresh the console before making changes.','amber') :
    ctx.view.providerError ? h('p',{class:'provider-alert',role:'alert'},ctx.view.providerError) :
    (state.phase === 'busy' || state.busy && !active.has(state.phase)) ?
      note('Wait for active work or another setup session to finish before changing credentials.') : null;
  const section = h('section',{id:'providers',class:'panel providers',tabindex:-1,'aria-labelledby':'providers-title'},
    h('div','panel-top',h('h2',{id:'providers-title'},icon('key',18),'Review providers'),(!managed || blocked) && badge(mode,'neutral',false)),
    h('p','setup-copy',explanation),status,
    h('div','provider-columns',providerCard(ctx,guide,true),providerCard(ctx,guide,false)),
    online && h('p','panel-copy','Recheck runtime inspects local configuration only. Login validity, quota and model access remain unverified by that check.'));
  if (pending) pending.redraw = () => {
    if (!section.isConnected) return;
    ctx.update({});
    if (document.activeElement === document.body) document.getElementById('providers')?.focus({preventScroll:true});
  };
  return section;
}
