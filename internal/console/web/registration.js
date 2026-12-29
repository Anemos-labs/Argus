import {h, button, icon, field, modal, badge, note} from './ui.js';

// This helper only opens GitHub's organization registration form. It never
// looks up a handle, reads a project or sends credentials to another origin.
function eligible(ctx) {
  const s = ctx.system;
  return !ctx.demo && !ctx.failure && s.offline === false && ['docker','file-only'].includes(s.runtime) &&
    !s.setupLocked && s.github === false;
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

function registrationDialog(ctx, launch) {
  const owner = h('input', {type:'text', required:true, autocomplete:'off', autocapitalize:'off', autocorrect:'off',
    spellcheck:'false', placeholder:'example-org', 'aria-label':'GitHub organization', 'aria-describedby':'registration-hint'});
  const hint = h('span', {id:'registration-hint',role:'status'});
  const open = button('Open GitHub', event => {
    if (!event.isTrusted || !dialog.open) return;
    if (!launch.isConnected || !eligible(ctx)) {
      open.disabled = true;
      hint.className = 'form-error';
      hint.textContent = 'Setup changed. Close this dialog and check Settings again.';
      return;
    }
    // Build the destination only on an explicit click. An external link in
    // the DOM could cause speculative requests while the operator is typing.
    const target = registrationURL(owner.value);
    if (target) window.open(target, '_blank', 'noopener,noreferrer');
  }, 'external', 'primary');
  function update() {
    const value = owner.value;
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
      h('p', '', 'Prepare a private App for manual reviews. Choose a unique name and confirm the settings on GitHub.'),
      field('GitHub organization', owner, hint),
      h('div', 'run-info',
        h('strong', 'inline', icon('shield'), 'Permissions', badge('Private App', 'blue', false)),
        h('dl', '', row('Contents and metadata', 'Read'), row('Pull requests', 'Read and write')),
        h('p', '', 'Only this organization can install the App. Webhooks, OAuth and merge checks stay off.')),
      note(['Install on selected repositories only. Generate a private key, then return to ',
        h('strong', '', 'Connect GitHub'), '. Argus also needs a private webhook secret, even with delivery off.'])),
    h('div', 'dialog-actions', button('Close', () => dialog.close()), open)));
  owner.focus();
}
