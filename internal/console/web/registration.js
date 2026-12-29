import {h, button, icon, field, modal, formDialog, badge, note} from './ui.js';

// Polls update the system snapshot while a native dialog is open. Never
// turn an original connection into an unconfirmed replacement.
function editable(ctx) {
  const initial = ctx.system;
  const current = ctx.currentSystem();
  return !ctx.demo && !ctx.failure && current && !current.setupLocked && !initial.setupLocked &&
    typeof initial.github === 'boolean' && ['github','appName','bot','offline','runtime'].every(
      key => initial[key] === current[key]);
}

function eligible(ctx) {
  const s = ctx.system;
  return editable(ctx) && s.offline === false && ['docker','file-only'].includes(s.runtime) && s.github === false;
}

// Clear local inputs on every exit, including session expiry, browser
// navigation and a page moved to the back/forward cache.
function watch(dialog, discard) {
  const route = location.hash;
  let left = false;
  function leave() {
    left = true;
    discard();
    if (!dialog.hasAttribute('aria-busy')) dialog.close();
  }
  window.addEventListener('hashchange',leave);
  window.addEventListener('pagehide',leave);
  dialog.addEventListener('close',() => {
    discard();
    window.removeEventListener('hashchange',leave);
    window.removeEventListener('pagehide',leave);
  },{once:true});
  return () => !left && dialog.open && dialog.isConnected && location.hash === route;
}

function validOwner(value) {
  return value.length <= 39 && /^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$/.test(value) && value.toLowerCase() !== 'localhost';
}

function registrationURL(owner) {
  if (!validOwner(owner)) return null;
  const url = new URL('https://github.com/organizations/' + owner + '/settings/apps/new');
  url.search = new URLSearchParams({
    url:'https://github.com/' + owner,
    public:'false', webhook_active:'false', request_oauth_on_install:'false',
    contents:'read', pull_requests:'write'
  }).toString();
  return url.href;
}

export function registrationButton(ctx) {
  if (!eligible(ctx)) return null;
  const launch = button('Register App', () => {
    if (launch.isConnected && eligible(ctx)) registrationDialog(ctx, launch);
  }, 'org');
  return launch;
}

const changed = 'Setup changed. Close this dialog and check Settings again.';

function registrationDialog(ctx, launch) {
  const owner = h('input', {type:'text', required:true, autocomplete:'off', autocapitalize:'off', autocorrect:'off',
    spellcheck:'false', placeholder:'example-org', 'aria-label':'GitHub organization', 'aria-describedby':'registration-hint'});
  const hint = h('span', {id:'registration-hint',role:'status'});
  let openedFor = '';
  function active() {
    if (current() && launch.isConnected && eligible(ctx)) return true;
    owner.value = openedFor = '';
    next.hidden = open.disabled = owner.disabled = true;
    hint.className = 'form-error';
    hint.textContent = changed;
    return false;
  }
  const open = button('Open GitHub', event => {
    if (!event.isTrusted || !active()) return;
    // Build the destination only on an explicit click. An external link in
    // the DOM could cause speculative requests while the operator is typing.
    const target = registrationURL(owner.value);
    if (!target) return;
    window.open(target, '_blank', 'noopener,noreferrer');
    openedFor = owner.value;
    next.hidden = false;
    open.classList.remove('primary');
    hint.textContent = 'Finish registration on GitHub, then return here with the App ID and PEM file.';
    next.focus();
  }, 'external', 'primary');
  const next = button('Continue to credentials', event => {
    if (!event.isTrusted || !active() || !validOwner(owner.value) || owner.value !== openedFor) return;
    dialog.close();
    setup(ctx);
  }, 'arrow', 'primary');
  function update() {
    const value = owner.value;
    openedFor = '';
    next.hidden = true;
    open.classList.add('primary');
    open.disabled = !validOwner(value);
    owner.setAttribute('aria-invalid', String(Boolean(value) && open.disabled));
    hint.className = value && open.disabled ? 'form-error' : '';
    hint.textContent = !value ? 'Enter the organization handle only. GitHub will open in a new tab.' :
      value.toLowerCase() === 'localhost' ? 'Enter an organization handle from github.com.' :
      open.disabled ? 'Use 1–39 letters or digits with single hyphens between them.' :
      'App owner and homepage · github.com/' + value;
  }
  owner.addEventListener('input', update);
  update();
  const row = (name, value) => h('div', 'setting', h('dt', '', name), h('dd', '', value));
  const dialog = modal('Register a GitHub App', h('div', '',
    h('div', 'dialog-content',
      h('p', '', 'Create a private App for manual reviews. On GitHub, choose a unique name and confirm the suggested permissions.'),
      field('GitHub organization', owner, hint),
      h('div', 'run-info',
        h('strong', 'inline', icon('shield'), 'Permissions', badge('Private App', 'blue', false)),
        h('dl', '', row('Contents and metadata', 'Read'), row('Pull requests', 'Read and write')),
        h('p', '', 'Only this organization can install the App. Webhooks, OAuth and merge checks stay off.')),
      note('Install on selected repositories. In the GitHub App settings, copy the numeric App ID and generate a private key. Keep the downloaded PEM file for the next step.'),
      next),
    h('div', 'dialog-actions', button('Close', () => dialog.close()), open)));
  const current = watch(dialog,() => { owner.value = openedFor = hint.textContent = ''; });
  owner.focus();
}

// Only the service validates the RSA key itself. Check the file envelope
// here to avoid sending a different file or multiple PEM blocks by mistake.
async function readKey(file) {
  if (!(file instanceof File) || !file.size || file.size > 16 * 1024) throw new Error('Select a PEM file up to 16 KiB.');
  let key;
  try { key = await file.text(); }
  catch { throw new Error('Could not read the PEM file. Choose the file again.'); }
  if (!/^-----BEGIN (RSA PRIVATE KEY|PRIVATE KEY)-----\r?\n[A-Za-z0-9+/=\s]+\r?\n-----END \1-----$/.test(key.trim())) {
    throw new Error('Choose one unencrypted RSA private key in PEM format.');
  }
  return key;
}

// A setup failure may involve privileged fields. Do not render a response
// body or a browser file error, even in a text node.
const saveErrors = {
  400:'Check the numeric App ID, RSA key and webhook secret. Enter the credentials again.',
  409:'Refresh Settings. Use the existing App ID for registered projects and wait for active work to finish.',
  422:'GitHub could not verify the App. Check the App ID and matching private key before trying again.'
};

export function setup(ctx) {
  if (!editable(ctx)) return;
  const replacing = ctx.system.github;
  const id = h('input', {name:'appId', type:'number', min:1, max:Number.MAX_SAFE_INTEGER, autocomplete:'off',
    placeholder:'GitHub App ID', required:true, inputmode:'numeric'});
  const key = h('input', {type:'file', accept:'.pem,.key', required:true, name:'key', autocomplete:'off'});
  const secret = h('input', {type:'password', name:'secret', required:true, autocomplete:'new-password',
    spellcheck:'false', autocapitalize:'off', autocorrect:'off', maxlength:512, placeholder:'32–512 bytes'});
  const confirm = replacing && h('input',{name:'confirm',type:'checkbox',required:true,autocomplete:'off'});
  function discard() {
    id.value = key.value = secret.value = '';
    if (confirm) confirm.checked = false;
  }
  const dialog = formDialog(replacing ? 'Replace GitHub App credentials' : 'Connect GitHub App', [
    h('p', '', replacing ? 'Use the existing App ID for registered projects. Replacement affects every organization.' :
      'Use an App you administer. Install it on the repositories you want Argus to discover.'),
    ctx.system.offline && note('You can save credentials offline. GitHub verification, repository discovery and reviews are unavailable in this deployment.', 'amber'),
    field('Numeric App ID', id, 'Find the App ID in the GitHub App settings.'),
    field('Private key', key, 'Choose the PEM file downloaded from GitHub. Use one RSA key of at least 2048 bits, up to 16 KiB.'),
    field('Webhook secret', secret, 'Choose a private 32–512 byte value even for manual reviews. If deliveries are enabled, use the same secret in GitHub.'),
    replacing && h('label','check-field',confirm,h('span','','Replace the stored credentials for all connected projects.')),
    h('small','','Argus stores App credentials in a private, unencrypted file. Saved keys and secrets cannot be viewed here.')
  ], replacing ? 'Replace credentials' : 'Save credentials', async data => {
    discard();
    if (!current() || !editable(ctx)) throw new Error(changed);
    if (replacing && !data.has('confirm')) throw new Error('Confirm replacement before saving.');
    const appId = Number(data.get('appId'));
    if (!/^\d+$/.test(data.get('appId')) || !Number.isSafeInteger(appId) || appId <= 0) {
      throw new Error('Enter the positive numeric GitHub App ID.');
    }
    const webhookSecret = String(data.get('secret'));
    const bytes = new TextEncoder().encode(webhookSecret).length;
    if (bytes < 32 || bytes > 512 || webhookSecret.trim() !== webhookSecret || /\p{Cc}/u.test(webhookSecret)) {
      throw new Error('Use 32–512 bytes without surrounding spaces or control characters.');
    }
    let privateKey;
    try { privateKey = await readKey(data.get('key')); }
    catch (err) {
      if (!current()) return dialog.close();
      throw err;
    }
    if (!current()) return dialog.close();
    if (!editable(ctx)) throw new Error(changed);
    try {
      await ctx.change('setup', {appId,privateKey,webhookSecret}, 'GitHub App credentials saved');
      if (current()) ctx.go('settings');
    } catch (err) {
      if (!current()) return dialog.close();
      throw new Error(saveErrors[err.status] || 'Could not confirm the save. Refresh Settings before trying again.');
    }
  });
  const current = watch(dialog,discard);
}
