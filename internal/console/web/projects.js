import {h, icon, anchor, button, actions, heading, panel, badge, empty, note, field, select, table,
  muted, hash, capitalize, date, relative, fmt, formDialog, modal, runtimeLabel, fileOnlyInfo} from './ui.js';
import {feedbackSummary} from './feedback.js';
import {previewReview} from './revision.js';

const projectPath = project => 'projects/' + encodeURIComponent(project.id);
const setting = (label, value) => h('div', 'setting', h('dt', '', label), h('dd', '', value));
const ready = (state, yes, no) => state ? badge(yes, 'green') : badge(no, 'amber');
const checkbox = (name, label, text, checked, required = false) =>
  h('label', 'check-field', h('input', {name, type:'checkbox', checked, required}),
    h('span', '', h('strong', '', label), h('small', '', text)));
const numberField = (title, name, value, min, max, step = 1) =>
  field(title, h('input', {name, type:'number', value, min, max, step, required:true, inputmode: step < 1 ? 'decimal' : 'numeric'}));

export function reviewerAvailable(system, p) {
  return p.models?.length ? Boolean(system.heimdallm) : Boolean(system.engine);
}

function workersAt(team, count, index) {
  return Math.floor(team/count) + (index < team % count ? 1 : 0);
}

export function modelList(p) {
  if (!p.models?.length) return h('span', '', 'Astra 6.3 · Medium');
  return h('ul', 'model-list', p.models.map((id, i) => {
    const count = workersAt(p.team, p.models.length, i);
    return h('li', '', h('code', '', id), muted(count + (count === 1 ? ' worker' : ' workers')));
  }));
}

const validModelID = value => typeof value === 'string' && value.length <= 200 &&
  /^heimdallm\/[a-z0-9]+([._-][a-z0-9]+)*\/[a-z0-9]+([._-][a-z0-9]+)*$/.test(value);

// Loading public metadata is opt-in. Searching, filtering and paging the
// snapshot stay local, as does editing a roster until Save settings.
async function pickModels(ctx, existing, choose) {
  if (ctx.demo || ctx.system.offline || !ctx.system.heimdallm) return;
  const status = h('small', {role:'status'}, 'Loading the Heimdallm catalog…');
  const content = h('div', 'dialog-content', status);
  const picker = modal('Heimdallm models', content, 'model-picker');
  let snapshot;
  try {
    snapshot = await ctx.get('models/heimdallm');
  } catch (err) {
    if (!picker.open) return;
    status.replaceChildren(note(err.message, 'red'));
    content.append(button('Enter an ID manually', () => picker.close(), 'left'));
    return;
  }
  if (!picker.open) return;
  const models = (snapshot.models || []).filter(model => validModelID(model.id));
  const search = h('input', {type:'search', 'aria-label':'Search models', placeholder:'Search model IDs or names',
    autocomplete:'off', spellcheck:'false', oninput:() => render()});
  const tools = h('input', {type:'checkbox', onchange:() => render()});
  const list = h('div', 'picker-list');
  const previous = button('Previous', () => render(page-1), 'left', 'small');
  const next = button('Next', () => render(page+1), 'right', 'small');
  const paging = actions(previous,next);
  const selected = new Set();
  const limit = 8 - existing.length;
  const counter = h('small', {role:'status'});
  const clear = button('Clear', () => {selected.clear(); sync();}, null, 'small quiet');
  const accept = button('Add to team', () => {
    picker.close();
    choose([...selected]);
  }, 'check', 'primary');
  const size = 40;
  let page = 0;
  function sync() {
    counter.textContent = selected.size + ' of ' + limit + ' selected';
    clear.disabled = accept.disabled = !selected.size;
    const ids = [...selected];
    for (const item of list.querySelectorAll('[data-model]')) {
      const index = ids.indexOf(item.dataset.model);
      item.disabled = index < 0 && selected.size >= limit;
      item.setAttribute('aria-pressed', String(index >= 0));
      item.querySelector('.model-index').replaceChildren(index < 0 ? icon('plus') : badge('#' + (index+1),'green',false));
    }
  }
  function row(model) {
    const used = existing.includes(model.id);
    const toolInfo = model.tools === true ? 'Tools listed' : model.tools === false ? 'Tools not listed' : 'Tool support unknown';
    return h('button', {type:'button',class:'picker-item model-choice','data-model':used ? null : model.id,disabled:used,onclick:() => {
      if (selected.has(model.id)) selected.delete(model.id);
      else if (selected.size < limit) selected.add(model.id);
      sync();
    }}, h('span','stack', model.title && h('strong','', h('bdi', '', model.title)), h('code','',model.id),
      h('small','', toolInfo, model.contextWindow > 0 && ' · Up to ' + fmt(model.contextWindow) + ' context tokens')),
      used ? badge('In team','green',false) : h('span',{'aria-hidden':'true',class:'model-index'}));
  }
  function render(index = 0) {
    const query = search.value.trim().toLowerCase();
    const matches = models.filter(model => (!tools.checked || model.tools === true) &&
      [model.id,model.title].join(' ').toLowerCase().includes(query));
    page = Math.max(0,Math.min(index,Math.ceil(matches.length/size)-1));
    const start = page*size;
    const end = Math.min(start+size,matches.length);
    status.textContent = matches.length ? fmt(start+1) + '–' + fmt(end) + ' of ' + fmt(matches.length) :
      models.length ? 'No matching models.' : 'No compatible model IDs. Enter an ID manually.';
    paging.hidden = matches.length <= size;
    previous.disabled = !page;
    next.disabled = end >= matches.length;
    list.replaceChildren(...matches.slice(start,end).map(row));
    sync();
    list.scrollTop = 0;
  }
  const stale = snapshot.status === 'stale';
  content.replaceChildren(
    h('small', '', 'Heimdallm reports tool support and maximum context. These hints do not guarantee compatibility or account access.'),
    h('div','inline', badge(stale ? 'Stale catalog' : 'Current catalog',stale ? 'amber' : 'neutral'),
      h('small','', 'Fetched ',date(snapshot.fetchedAt))),
    h('div','catalog-search',search,h('label','inline',tools,'Tools listed')),
    h('div','catalog-range',status,paging), list);
  if (snapshot.truncated) list.before(note('The catalog is truncated. Search covers the loaded IDs only.', 'amber'));
  picker.append(h('div','dialog-actions catalog-actions',counter,clear,accept));
  render();
  search.focus();
}

function providers(ctx, project, team) {
  const provider = select('Review provider',
    [['astra','Astra 6.3 · Medium (ChatGPT)'],['heimdallm','Heimdallm · custom models']],
    project.models?.length ? 'heimdallm' : 'astra', update, {name:'provider'});
  const rows = h('div', 'model-inputs');
  const add = button('Add model', () => append(''), 'plus', 'small');
  const browse = !ctx.demo && !ctx.system.offline && ctx.system.heimdallm &&
    button('Browse models', () => {
      const inputs = [...rows.querySelectorAll('input')];
      const blank = inputs.filter(input => !input.value.trim());
      pickModels(ctx, inputs.map(input => input.value.trim()).filter(Boolean), values => {
        let first;
        for (const value of values) {
          const field = blank.shift() || append(value);
          field.value = value;
          first ||= field;
        }
        update();
        first?.focus();
      });
    }, 'search','small');
  const subscription = h('small', '', 'All workers use Astra 6.3 at medium effort. The timeout limits subscription use. Dollar caps do not apply.');
  const external = h('div', 'model-settings',
    !ctx.system.heimdallm && note('Heimdallm is unavailable. Configure its key and access on the host before saving these models.', 'red'),
    note('Heimdallm receives review context, including code and eligible memories. Model usage can incur external charges.', 'amber'),
    h('small', '', 'Add 1–8 unique model IDs. Each model has a coordinator and uses its default effort. Workers are split evenly, with extras assigned from the top.'),
    rows, actions(add,browse));
  const input = team.querySelector('input');
  function update() {
    const selected = provider.value === 'heimdallm';
    subscription.hidden = selected;
    external.hidden = !selected;
    if (selected && !rows.childElementCount) append('');
    const size = rows.childElementCount;
    const total = input.valueAsNumber;
    for (const [index, row] of [...rows.children].entries()) {
      row.querySelector('input').disabled = !selected;
      row.querySelector('button').disabled = size === 1;
      const count = workersAt(total,size,index);
      row.querySelector('small').textContent = input.validity.valid ? count + (count === 1 ? ' worker' : ' workers') : '—';
    }
    add.disabled = size >= 8;
    if (browse) browse.disabled = size >= 8 && [...rows.querySelectorAll('input')].every(id => id.value.trim());
  }
  function append(value) {
    if (rows.childElementCount >= 8) return;
    const id = h('input', {type:'text', name:'model', value, required:true, maxlength:200, 'aria-label':'Heimdallm model ID',
      placeholder:'heimdallm/author/model', spellcheck:'false', autocomplete:'off', autocapitalize:'off'});
    const remove = button('Remove', () => {row.remove();update();add.focus();}, null, 'quiet small danger-text');
    const row = h('div','model-row', id, h('small',''), remove);
    rows.append(row);
    update();
    if (!value) id.focus();
    return id;
  }
  for (const id of project.models || []) append(id);
  input.addEventListener('input', update);
  rows.addEventListener('input', update);
  update();
  return h('div', 'model-settings', field('Review provider',provider), subscription, external);
}

function readModels(ctx, data) {
  if (data.get('provider') === 'astra') return [];
  if (!ctx.system.heimdallm) throw new Error('Heimdallm must be configured on the host before saving this provider.');
  const models = data.getAll('model').map(value => value.trim());
  if (!models.length || models.length > 8 || new Set(models).size !== models.length ||
      !models.every(validModelID)) {
    throw new Error('Use 1–8 distinct lowercase model IDs in the form heimdallm/author/model.');
  }
  return models;
}

// Explain why an action is unavailable where the operator would take it.
function blocked(ctx, action, project) {
  if (ctx.demo) return 'Leave sample data to make changes.';
  if (ctx.system.offline) return 'This server is offline. GitHub access must be enabled on the host.';
  if (!ctx.system.github) return 'Connect a GitHub App in Settings first.';
  if (action === 'review' && !(project ? reviewerAvailable(ctx.system, project) :
      ctx.projects.some(p => p.enabled && reviewerAvailable(ctx.system, p)))) {
    return 'The configured provider is unavailable. Check the service status in Settings.';
  }
  if (project && !project.enabled) return 'Enable this project in its review settings first.';
  return '';
}

function guarded(label, glyph, run, reason, cls = 'primary') {
  const control = button(label, run, glyph, cls);
  if (!reason) return control;
  control.disabled = true;
  const wrap = h('span', {class: 'disabled-control', title: reason, tabindex: 0, 'aria-label': reason},
    control, h('span', 'explanation', reason));
  return wrap;
}

export const projectSelector = (ctx, current, page) =>
  h('span', {class:'select-frame',title:current?.repo}, select('Project', ctx.projects.map(project => [project.id, project.repo]), current?.id,
    event => ctx.go(page + '/' + encodeURIComponent(event.target.value)), {class:'project-selector'}));

export function connectButton(ctx, cls = 'primary') {
  if (ctx.demo) return button('Exit sample data', ctx.toggleDemo, 'close', cls);
  if (!ctx.system.github && !ctx.system.setupLocked) return button('Connect GitHub', () => setup(ctx), 'plus', cls);
  if (ctx.system.offline || !ctx.system.github) return anchor('settings', 'View settings', 'button ' + cls, 'settings');
  return button('Add project', () => discover(ctx), 'plus', cls);
}

export function runControl(ctx, project, map = false, cls = 'primary') {
  if (!ctx.projects.length) return connectButton(ctx, cls);
  if (ctx.demo) return null;
  const disabled = blocked(ctx, map ? 'map' : 'review', project) ||
    (!ctx.projects.some(p => p.enabled) ? 'Enable a project in Projects first.' : '');
  return guarded(map ? 'Build code map' : 'Run review', map ? 'map' : 'play',
    () => runDialog(ctx, project, map), disabled, cls);
}

function pullSummary(pull) {
  return h('span', 'pull-summary',
    h('span', 'pull-title', h('code', '', '#' + pull.number), h('bdi', '', pull.title || 'Untitled pull request')),
    h('span', 'pull-details', pull.draft && badge('Draft', 'neutral', false),
      pull.baseRef && h('span', 'inline', icon('branch',14), h('bdi', '', pull.baseRef)),
      pull.head && hash(pull.head), pull.updatedAt && relative(pull.updatedAt)));
}

// Opening this picker is the only action that asks GitHub for open PRs.
// Keep its search outside the review form so Enter cannot start a review.
async function pickPull(ctx, project, selectPull) {
  if (blocked(ctx, 'review', project)) return;
  const list = h('div', 'picker-list');
  const status = h('small', {role:'status'}, 'Loading open pull requests…');
  const search = h('input', {type:'search', 'aria-label':'Search open pull requests',
    placeholder:'Filter by number, title, branch or commit', autocomplete:'off', disabled:true});
  const content = h('div', 'dialog-content', h('strong', 'inline', icon('projects'), project.repo), search, status, list);
  const picker = modal('Open pull requests', content, 'pull-picker');
  try {
    const {pulls,partial} = await ctx.get(projectPath(project) + '/pulls');
    if (!picker.open) return;
    const rows = (pulls || []).map(pull => ({
      terms: ['#' + pull.number, pull.title, pull.baseRef, pull.head, pull.draft && 'draft'].filter(Boolean).join(' ').toLowerCase(),
      element: h('button', {type:'button', class:'picker-item pull-item', onclick: () => {
        picker.close();
        selectPull(pull);
      }}, pullSummary(pull), icon('right'))
    }));
    if (partial) status.before(note('GitHub returned a partial list. Enter the PR number manually if it is missing.', 'amber'));
    if (!rows.length) {
      status.textContent = partial ? 'No pull requests in this response.' : 'No open pull requests in this project.';
      return;
    }
    function filter() {
      const query = search.value.trim().toLowerCase();
      const matches = rows.filter(row => row.terms.includes(query));
      status.textContent = matches.length ? 'Showing ' + matches.length + ' of ' + rows.length + ' · Most recent first' : 'No matching pull requests.';
      list.replaceChildren(...matches.map(row => row.element));
      list.scrollTop = 0;
    }
    search.disabled = false;
    search.addEventListener('input', filter);
    filter();
    search.focus();
  } catch (err) {
    if (!picker.open) return;
    status.replaceChildren(note(err.message, 'red'));
    content.append(button('Enter a number manually', () => picker.close(), 'left'));
  }
}

export function runDialog(ctx, project, map = false, number = null, previous = null) {
  const options = ctx.projects.filter(p => p.enabled && (map || reviewerAvailable(ctx.system,p)));
  if (!options.length) return;
  const summary = h('div', 'run-info');
  const preview = h('div', {class:'pull-preview', 'aria-live':'polite'});
  function clearChoice() {
    previous = null;
    preview.replaceChildren();
  }
  const pr = h('input', {type:'number', name:'number', min:1, max:2147483647, placeholder:'e.g. 42', required:true,
    value:number, autofocus:true, inputmode:'numeric', oninput:clearChoice});
  const choose = select('Project', options.map(p => [p.id, p.repo]), project?.id || options[0].id, () => {
    pr.value = '';
    clearChoice();
    summarize();
  }, {name:'project'});
  function browse() {
    const current = options.find(p => p.id === choose.value);
    if (current) pickPull(ctx, current, pull => {
      if (current.id !== choose.value) return;
      pr.value = pull.number;
      previous = {head:pull.head,base:pull.base,baseRef:pull.baseRef};
      preview.replaceChildren(pullSummary(pull));
      pr.focus();
    });
  }
  function summarize() {
    const selected = options.find(p => p.id === choose.value);
    if (!selected) return;
    summary.replaceChildren(
      h('strong', 'inline', icon(map ? 'branch' : 'engine'), map ? selected.branch : selected.panel ? 'Independent panel review' : capitalize(selected.depth) + ' review'),
      h('p', '', map ? 'Index the default branch and check memory evidence at its current commit. No PR comments are posted.' :
        selected.team + ' workers · ' + selected.timeoutMinutes + ' min timeout'));
    if (!map) summary.append(modelList(selected), h('small', '', selected.models?.length ?
      'External processing through Heimdallm · $' + fmt(selected.budget) + ' budget' :
      'ChatGPT subscription · dollar caps do not apply'));
    if (!map && ctx.system.runtime === 'file-only') summary.append(h('small','', 'File-only · ',fileOnlyInfo));
  }
  summarize();
  const dialog = formDialog(map ? 'Build code map' : 'Run review', [
    field('Project', choose),
    !map && h('div', 'pull-field', h('div','pull-input', field('Pull request number', pr),
      button('Browse open PRs', browse, 'reviews')), preview),
    summary,
    !map && note('Preview the exact commits before approving a review. Eligible private reviews can publish comments on GitHub.', 'amber')
  ], map ? 'Start indexing' : 'Preview revision', async data => {
    const selected = options.find(p => p.id === data.get('project'));
    if (!map) return previewReview(ctx,selected,Number(data.get('number')),dialog,previous);
    await ctx.change(projectPath(selected) + '/run', {number:0},'Code map queued','reviews');
  });
}

function setup(ctx) {
  const replacing = ctx.system.github;
  const key = h('input', {type:'file', accept:'.pem,.key', required:true, name:'key'});
  const secret = h('input', {type:'password', name:'secret', required:true, autocomplete:'new-password',
    minlength:32, maxlength:512, placeholder:'At least 32 characters'});
  formDialog(replacing ? 'Replace GitHub App credentials' : 'Connect GitHub App', [
    h('p', '', 'Use a GitHub App you administer. Installation access controls which repositories Argus can discover.'),
    ctx.system.offline && note('This offline server can save credentials. GitHub connectivity must be enabled before discovery.', 'amber'),
    field('Numeric App ID', h('input', {name:'appId', type:'number', min:1, max:Number.MAX_SAFE_INTEGER,
      placeholder:'GitHub App ID', required:true, inputmode:'numeric'}), 'Use the App ID from the app settings page.'),
    field('Private key', key, 'Choose the GitHub PEM file with one RSA key of at least 2048 bits.'),
    field('Webhook secret', secret, 'Use 32–512 bytes without leading or trailing spaces. Enter the same secret in GitHub.'),
    replacing && checkbox('confirm', 'Replace the stored credentials', 'This can affect every connected project.', false, true),
    h('small', 'privacy', icon('lock', 15), 'Credentials are sent to this Argus server only.')
  ], replacing ? 'Replace credentials' : 'Save credentials', async data => {
    const file = data.get('key');
    if (!file.size || file.size > 65536) throw new Error('Select a valid PEM file up to 64 KB.');
    const privateKey = await file.text();
    if (!/^-----BEGIN (RSA )?PRIVATE KEY-----/m.test(privateKey)) throw new Error('This file is missing a PEM private key header.');
    const webhookSecret = String(data.get('secret'));
    if (webhookSecret.trim() !== webhookSecret || new TextEncoder().encode(webhookSecret).length > 512) throw new Error('Use 32–512 bytes without leading or trailing spaces.');
    secret.value = '';
    key.value = '';
    await ctx.change('setup', {appId: Number(data.get('appId')), privateKey, webhookSecret},
      'GitHub App credentials saved', 'settings');
  });
}

async function discover(ctx) {
  const waiting = modal('Discover projects', h('div', 'dialog-content', h('p', 'inline', icon('refresh'), 'Reading GitHub App installations…')));
  let found;
  try {
    found = (await ctx.post('discover', {})).projects || [];
  } catch (err) {
    if (!waiting.open) return;
    waiting.close();
    modal('Discovery failed', h('div', 'dialog-content', note(err.message, 'red'),
      anchor('settings', 'Review GitHub settings', 'button', 'settings'))).querySelector('a').addEventListener('click', event => event.target.closest('dialog').close());
    return;
  }
  if (!waiting.open) return;
  waiting.close();
  const available = found.filter(item => !ctx.data.projects.some(p =>
    p.installation === item.installation && p.repo.toLowerCase() === item.repo.toLowerCase()));
  if (!available.length) {
    modal('Add project', empty('projects', 'No new repositories',
      'Check that the GitHub App is installed and has access to the repositories you want to add.'));
    return;
  }
  available.sort((a,b) => a.repo.localeCompare(b.repo));
  const search = h('input', {type:'search', 'aria-label':'Filter repositories', placeholder:'Filter by owner or repository', autofocus:true});
  const list = h('select', {name:'index', required:true, size:Math.min(8, Math.max(3, available.length))});
  const count = h('small', {role: 'status'});
  const filter = () => {
    const term = search.value.toLowerCase().trim();
    list.replaceChildren(...available.flatMap((p, i) => p.repo.toLowerCase().includes(term) ?
      [h('option', {value:i}, p.repo + (p.private ? ' · Private' : ''))] : []));
    count.textContent = list.length + ' available. Select a repository to add it.';
  };
  search.addEventListener('input', filter);
  filter();
  formDialog('Add project', [search, field('GitHub repositories', list), count], 'Add project', async data => {
    const project = available[Number(data.get('index'))];
    if (!project) throw new Error('Select a repository first.');
    await ctx.change('projects', {installation: project.installation, repo: project.repo}, 'Project added');
    ctx.chooseScope(project.repo.split('/')[0], 'projects');
  });
}

const gates = [
  ['off','Off'],
  ['high','Critical and high findings'],
  ['all','Any confirmed finding']
];

function ruleEditor(project) {
  const rows = h('div', 'rule-list');
  const add = button('Add rule', () => append(), 'plus','small');
  const title = h('span', 'field-name');
  function count() {
    title.textContent = 'Safeguards · ' + rows.childElementCount + ' / 16';
    add.disabled = rows.childElementCount >= 16;
  }
  function append(rule) {
    if (rows.childElementCount >= 16) return;
    const input = (label, name, value, placeholder) => field(label, h('input', {
      type:'text', name, value:value || '', placeholder, required:name !== 'require',
      maxlength:name === 'name' ? 160 : 256, spellcheck:'false', autocomplete:'off'
    }));
    const remove = button('Remove', () => {row.remove(); count(); add.focus();}, 'close', 'small quiet danger-text');
    const row = h('fieldset', 'rule',
      h('legend', '', 'Path safeguard'),
      input('Rule name', 'name', rule?.name, 'Require tests for service changes'),
      h('div', 'fields',
        input('When this changes', 'when', rule?.when, 'service/**'),
        input('Require a separate change', 'require', rule?.require, 'tests/**')),
      remove);
    rows.append(row);
    count();
    if (!rule) row.querySelector('input').focus();
  }
  for (const rule of project.rules || []) append(rule);
  count();
  return h('section', 'rule-editor',
    h('div', 'rule-header', title, add),
    h('small', '', 'Use case-sensitive repository paths. * and ? match within one path segment. ** matches across directories. Leave the required path empty to flag changes for manual review.'),
    rows);
}

function readRules(data) {
  const names = new Set();
  const when = data.getAll('when');
  const require = data.getAll('require');
  const validPath = path => path.trim() === path && new TextEncoder().encode(path).length <= 256 && !path.includes('\\') &&
    path.split('/').every(part => part && part !== '.' && part !== '..' && (!part.includes('**') || part === '**'));
  return data.getAll('name').map((raw, index) => {
    const name = raw.trim();
    if (!name || [...name].length > 80 || names.has(name.toLowerCase())) {
      throw new Error('Rule names must be unique and contain 1–80 characters.');
    }
    names.add(name.toLowerCase());
    if (!validPath(when[index]) || (require[index] && !validPath(require[index]))) {
      throw new Error('Check the relative paths in “' + name + '”. Each pattern must fit in 256 bytes.');
    }
    return {name, when:when[index], require:require[index]};
  });
}

function editProject(ctx, project) {
  const team = numberField('Workers per review', 'team', project.team, 8, 32);
  const depth = select('Review depth', [['survey','Survey'],['standard','Standard'],['deep','Deep']],
    project.depth, null, {name:'depth'});
  const initial = h('div', {class:'inline', tabindex:-1}, icon('projects'), h('strong', '', project.repo));
  const models = providers(ctx, project, team);
  const independent = checkbox('panel', 'Independent reviewer sessions', '', Boolean(project.panel));
  const panelToggle = independent.querySelector('input');
  const sessionHelp = independent.querySelector('small');
  const provider = models.querySelector('select[name=provider]');
  function explainSessions() {
    const eligible = provider.value === 'astra' && depth.value === 'standard';
    panelToggle.disabled = !eligible;
    if (!eligible) panelToggle.checked = false;
    sessionHelp.textContent = eligible
      ? 'Experimental. Run up to eight sessions at once, then a separate coordinator. Each worker gets its own review focus and selected code excerpts.'
      : 'Available only with Astra at standard depth. The current settings use delegated workers.';
  }
  depth.addEventListener('change', explainSessions);
  provider.addEventListener('change', explainSessions);
  explainSessions();
  const check = field('GitHub merge check', select('GitHub merge check', gates, project.gate || 'off', null, {name:'gate'}));
  const dialog = formDialog('Review settings', [
    initial,
    checkbox('enabled', 'Enable project', 'Turning this off stops queued and active project jobs.', project.enabled),
    checkbox('automatic', 'Automatic PR reviews', 'Only eligible private, same-repository PRs from trusted users can run automatically. Public, forked, bot or unverified contributions require manual review.', project.automatic),
    h('div', 'fields',
      field('Review depth', depth),
      team,
      numberField('Budget (USD)', 'budget', project.budget, 0.1, 100, 0.01),
      numberField('Timeout (minutes)', 'timeoutMinutes', project.timeoutMinutes, 1, 240),
      numberField('Memory life (days)', 'memoryDays', project.memoryDays, 1, 90)),
    h('small', '', 'Choose 8–32 workers, $0.10–100 per review, a 1–240 minute timeout and a 1–90 day memory lifetime.'),
    models, independent, check,
    h('p', 'policy-help', 'Enabled checks fail on incomplete reviews, safeguard failures and confirmed findings at the selected severity. Give the App Checks write permission and require ', h('strong', '', 'Argus / review'), ' in GitHub branch rules to enforce the result.'),
    ruleEditor(project)
  ], 'Save settings', data => ctx.change(projectPath(project) + '/settings', {
    enabled: data.has('enabled'), automatic: data.has('automatic'), depth: data.get('depth'),
    team: Number(data.get('team')), budget: Number(data.get('budget')),
    timeoutMinutes: Number(data.get('timeoutMinutes')), memoryDays: Number(data.get('memoryDays')),
    gate: data.get('gate'), rules: readRules(data), models:readModels(ctx,data),
    ...(data.has('panel') || project.panel ? {panel:data.has('panel')} : {})
  }, 'Review settings saved'), {cls:'policy-dialog'});
  const jump = (text, target) => button(text, () => {
    const focus = target.querySelector('select') || target;
    target.scrollIntoView({block:'start'});
    focus.focus({preventScroll:true});
  }, null, 'small quiet');
  dialog.querySelector('h2').after(h('div', 'policy-sections',
    jump('Review', initial), jump('Models', models), jump('Safeguards', check)));

}

function removeProject(ctx, project) {
  const confirmation = h('input', {type:'text', name:'repo', required:true, autocomplete:'off',
    autocapitalize:'off', spellcheck:'false', autofocus:true});
  const dialog = formDialog('Remove project', [
    note('This permanently deletes local settings, the code map, review history and project memories for ' + project.repo + '.', 'red'),
    h('p', '', 'Shared organization policies and the repository on GitHub will stay in place.'),
    field(['Type ',h('strong','',project.repo),' to confirm'],confirmation)
  ], 'Remove project', data => {
    if (data.get('repo') !== project.repo) throw new Error('Enter the exact repository name.');
    return ctx.change(projectPath(project) + '/remove', {repo:project.repo, confirm:true}, 'Project removed', 'projects');
  }, {danger:true});
  const submit = dialog.querySelector('button[type=submit]');
  submit.disabled = true;
  confirmation.addEventListener('input', () => submit.disabled = confirmation.value !== project.repo);
}

function projectDetail(ctx, p) {
  const runs = ctx.runs.filter(item => item.projectId === p.id);
  const recent = runs.find(item => item.number);
  const active = runs.filter(item => item.status === 'queued' || item.status === 'running');
  const goTo = target => { ctx.go(target + '/' + encodeURIComponent(p.id)); };
  return [
    anchor('projects', 'Projects', 'back', 'left'),
    heading(p.repo, h('span', 'inline', icon('branch', 14), p.branch || 'Default branch',
      p.private && badge('Private', 'neutral', false)),
      !ctx.demo && button('Edit settings', () => editProject(ctx, p), 'settings'), runControl(ctx, p)),
    h('div', 'split',
      panel('Review policy', ready(p.enabled, 'Enabled', 'Paused'),
        h('dl', 'settings-list', setting('Automatic reviews', p.automatic ? 'On' : 'Off'),
          setting('Review depth', capitalize(p.depth)), setting('Workers', fmt(p.team)),
          setting('Sessions', p.panel ? 'Independent panel' : 'Delegated'),
          setting('Models', modelList(p)),
          setting('Budget per review', '$' + fmt(p.budget)), setting('Timeout', p.timeoutMinutes + ' min'),
          setting('Memory lifetime', p.memoryDays + ' days'),
          setting('Merge check', gates.find(([id]) => id === p.gate)?.[1] || 'Off'))),
      panel('Project context', null, h('dl', 'settings-list',
        setting('Last PR review', recent ? anchor('reviews/' + encodeURIComponent(recent.id), '#' + recent.number, 'text-link') : 'No reviews'),
        setting('Code map', p.mapAt ? relative(p.mapAt) : 'Not built'), setting('Indexed commit', hash(p.map?.base)),
        setting('Files indexed', fmt(p.map?.files)), setting('Memories', fmt(p.memories?.length || 0))),
        h('div', 'panel-actions', button('Code map', () => goTo('map'), 'map'), button('Memory', () => goTo('memory'), 'memory')))),
    panel('Path safeguards', muted(fmt(p.rules?.length || 0)),
      p.rules?.length ? table(['Name', 'When this changes', 'Requirement'], p.rules.map(rule => [
        rule.name, h('code', '', rule.when), rule.require ? h('code', '', rule.require) : 'Manual review'
      ])) : h('p', 'panel-copy', 'No path rules configured. Use review settings to require companion changes.')),
    feedbackSummary(p,runs),
    panel('GitHub installation', null, h('dl', 'settings-list',
      setting('Installation ID', String(p.installation)), setting('Repository ID', String(p.repositoryId)))),
    !ctx.demo && h('section', 'memory-info',
      h('div', 'stack', h('strong', '', 'Remove this project'),
        active.length ? muted('Cancel active jobs first. ', anchor('reviews/' + encodeURIComponent(active[0].id), 'View active run', 'text-link')) :
          muted('Delete local project data. GitHub and shared organization policies are unaffected.')),
      guarded('Remove project', null, () => removeProject(ctx, p), active.length ? 'Cancel all queued and running jobs first.' : '', 'danger')),
  ];
}

export function projects(ctx, id) {
  const project = ctx.projects.find(p => p.id === id);
  if (project) return projectDetail(ctx, project);
  const search = h('input', {type:'search', placeholder:'Filter projects', 'aria-label':'Filter projects', value:ctx.view.filter || ''});
  const list = h('div', '');
  const render = () => {
    ctx.view.filter = search.value;
    const term = search.value.trim().toLowerCase();
    const filtered = ctx.projects.filter(p => p.repo.toLowerCase().includes(term));
    list.replaceChildren(filtered.length ? table(['Repository', 'Status', 'Reviews', 'Policy', 'Code map', 'Memory', ''],
      filtered.map(p => [
        h('div', 'stack', anchor(projectPath(p), p.repo, 'row-link'), h('small', 'inline', icon('branch', 13), p.branch)),
        ready(p.enabled, 'Enabled', 'Paused'), p.automatic ? 'Automatic' : 'Manual',
        h('div', 'stack', capitalize(p.depth), h('small', '', p.team + ' workers · ' + (p.models?.length ? 'Heimdallm' : 'Astra'))),
        p.mapAt ? relative(p.mapAt) : muted('Not built'), fmt(p.memories?.length || 0),
        ctx.demo ? anchor(projectPath(p), 'Details', 'text-link') :
          button('Edit', () => editProject(ctx, p), 'settings', 'small')
      ]), 'projects-table') : empty('search', 'No matching projects', 'Try another repository or organization.'));
  };
  render();
  return [
    heading('Projects', 'Manage repositories and choose how each one is reviewed.', !ctx.demo && ctx.projects.length > 0 && connectButton(ctx)),
    ctx.projects.length ? panel('Repositories · ' + ctx.projects.length, search, list) :
      panel(null, null, empty('projects', 'Add your first project',
        'Connect a GitHub App to choose repositories, set review policies and build code maps.', connectButton(ctx)))
  ];
}

function appInstructions() {
  return h('details', 'guide', h('summary', '', 'GitHub App setup guide'),
    h('ol', '',
      h('li', '', 'Create a GitHub App under your organization’s developer settings.'),
      h('li', '', 'Grant read access to Contents and Metadata. Grant read and write access to Pull requests and Issues. Enable Checks write permission for merge checks.'),
      h('li', '', 'Subscribe to Pull request, Issue comment and Push events. Route the public HTTPS webhook to ',
        h('code', '', '/webhook'), '. Keep the console and its API private.'),
      h('li', '', 'Generate a private key, choose a webhook secret of at least 32 characters and save both here with the App ID.'),
      h('li', '', 'Install the App on selected repositories. Return to Projects and choose Add project.'),
      h('li', '', 'To enforce an enabled merge check, require Argus / review in the repository’s branch rules.')));
}

export function settings(ctx) {
  const s = ctx.system;
  return [
    heading('Settings', 'Manage the GitHub App and inspect the review service across all organizations.'),
    s.offline && note('This server is offline. Credentials can be stored, but discovery, indexing and PR reviews require host connectivity.', 'amber'),
    h('div', 'split',
      panel('GitHub App', ready(s.github, 'Configured', 'Setup required'),
        h('dl', 'settings-list', setting('App', s.appName || '—'), setting('Bot mention', s.bot ? '@' + s.bot : '—'),
          setting('Webhook', s.webhook ? 'Configured' : 'Not configured'), setting('Endpoint', h('code', '', '/webhook'))),
        h('div', 'panel-actions', s.setupLocked ? muted('Credentials are managed on the host.') :
          !ctx.demo && button(s.github ? 'Replace credentials' : 'Connect GitHub', () => setup(ctx), s.github ? 'key' : 'plus', s.github ? '' : 'primary')),
        appInstructions()),
      panel('Sleipnir', ready(s.engine || s.heimdallm, 'Available', 'Unavailable'),
        h('dl', 'settings-list', setting('Review runtime',runtimeLabel(s.offline ? 'offline' : s.runtime)),
          setting('Astra subscription', ready(s.engine, 'Available', 'Unavailable')),
          setting('Heimdallm', ready(s.heimdallm, 'Available', 'Unavailable')),
          setting('Default model', s.model || '—'), setting('Reasoning effort', capitalize(s.effort)),
          setting('Review workers', fmt(s.workers)), setting('Active jobs', fmt(s.active)), setting('Waiting jobs', fmt(s.waiting))),
        s.runtime === 'file-only' && h('p','panel-copy',fileOnlyInfo),
        s.engineStatus && h('p', 'panel-copy', s.engineStatus),
        !ctx.demo && !s.offline && s.runtime !== 'offline' && h('div','panel-actions',
          h('a',{href:'/api/licenses/sleipnir',class:'text-link',target:'_blank',rel:'noopener noreferrer'},
            icon('file',15),'Sleipnir v1.22.2 license')))),
    panel('Console', null, h('dl', 'settings-list', setting('Version', s.version || '—'),
      setting('GitHub network access', s.offline ? 'Offline' : 'Enabled'),
      setting('Review policies', anchor('projects', 'Manage projects', 'text-link', 'projects')),
      setting('Last map', date(ctx.data.projects.map(p => p.mapAt).filter(Boolean).sort().at(-1))))),
  ];
}
