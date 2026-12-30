import {h, icon, anchor, button, actions, heading, panel, badge, empty, note, field, select, table,
  muted, hash, capitalize, date, relative, fmt, formDialog, modal, fileOnlyInfo} from './ui.js';
import {feedbackSummary} from './feedback.js';
import {previewReview, validFixturePaths} from './revision.js';
import {setup, registrationButton} from './registration.js';
import {managedProviders, providerAction} from './providers.js';
import {automationFields, readAutomation, automaticUsage, automaticQuotaLabel, commandStatus, startUsage, mapStatus} from './automation.js';

export {setup};

const projectPath = project => 'projects/' + encodeURIComponent(project.id);
const setting = (label, value) => h('div', 'setting', h('dt', '', label), h('dd', '', value));
const ready = (state, yes, no) => state ? badge(yes, 'green') : badge(no, 'amber');
const checkbox = (name, label, text, checked, required = false) =>
  h('label', 'check-field', h('input', {name, type:'checkbox', checked, required}),
    h('span', '', h('strong', '', label), h('small', '', text)));
const numberField = (title, name, value, min, max, step = 1) =>
  field(title, h('input', {name, type:'number', value, min, max, step, required:true, inputmode: step < 1 ? 'decimal' : 'numeric'}));

export function reviewerAvailable(system, p) {
  return !system.modelPause?.paused && (p.models?.length ? Boolean(system.heimdallm) : Boolean(system.engine));
}

export function providerHelp(ctx, provider = '', editing = false) {
  const s = ctx.system;
  const managed = managedProviders(ctx);
  const available = providerAction(ctx,provider);
  const who = provider === 'heimdallm' ? 'Heimdallm' : provider === 'astra' ? 'Astra' : 'The review provider';
  const message = s.offline ? 'Live reviews are unavailable offline.' :
    managed ? who + ' is unavailable.' : who + ' is unavailable. Accounts are managed externally.';
  const action = !managed ? 'View provider status in Settings' :
    available === 'key' ? 'Add a Heimdallm key in Settings' :
    available === 'start' ? 'Sign in with ChatGPT in Settings' : 'Review providers in Settings';
  const link = anchor('settings',action,'text-link');
  if (editing) link.addEventListener('click', event => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const dialog = link.closest('dialog');
    if (dialog?.hasAttribute('aria-busy')) event.preventDefault();
    else dialog?.close();
  });
  return h('span','',message,' ',link,editing && '. Leaving discards unsaved edits.');
}

// A paused project can also have a missing provider. If no projects are
// enabled, explain both requirements. Otherwise consider only usable choices.
function reviewTargets(ctx,project) {
  const projects = project ? [project] : ctx.projects;
  const enabled = projects.filter(p => p.enabled);
  const choices = enabled.length ? enabled : projects;
  return {paused:!enabled.length,choices,available:choices.some(p=>reviewerAvailable(ctx.system,p))};
}

export function reviewNotice(ctx, project) {
  if (ctx.demo || !ctx.projects.length) return null;
  const s = ctx.system;
  if (s.offline) return note(['Repository discovery, code maps and reviews are unavailable offline. ',
    anchor('settings','View service status','text-link')],'amber');
  if (!s.github) return note([s.setupLocked ? 'GitHub access is managed externally. ' : 'A GitHub App is required. ',
    anchor('settings','View GitHub settings','text-link')],'amber');
  const {choices,available} = reviewTargets(ctx,project);
  if (s.modelPause?.paused || available) return null;
  const providers = new Set(choices.map(p => p.models?.length ? 'heimdallm' : 'astra'));
  return note(providerHelp(ctx,providers.size === 1 ? [...providers][0] : ''),'amber');
}

function workersAt(team, count, index) {
  return Math.floor(team/count) + (index < team % count ? 1 : 0);
}

const workerLimit = external => external ? 256 : 32;
function workerError(total, external) {
  const limit = workerLimit(external);
  if (Number.isInteger(total) && total >= 8 && total <= limit) return '';
  return (external ? 'Heimdallm' : 'Astra') + ' supports 8–' + limit +
    ' workers. Enter a whole number in this range before saving.';
}

function readWorkers(data) {
  const total = Number(data.get('team'));
  const error = workerError(total,data.get('provider') === 'heimdallm');
  if (error) throw new Error(error);
  return total;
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

function providers(ctx, project, team, range) {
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
  const allocation = h('small', {id:'worker-allocation',role:'status','aria-atomic':'true'});
  const subscription = h('div', 'model-settings',
    (!ctx.system.engine || ctx.system.offline) && note(providerHelp(ctx,'astra',true),'amber'),
    h('small', '', 'All workers use Astra 6.3 at medium effort. The timeout limits subscription use. Dollar caps do not apply.'));
  const external = h('div', 'model-settings',
    (!ctx.system.heimdallm || ctx.system.offline) && note(providerHelp(ctx,'heimdallm',true),'amber'),
    note('Heimdallm receives review context, including code and eligible memories. Model usage can incur external charges.', 'amber'),
    h('small', '', 'Add 1–8 unique model IDs. Each model uses its default effort. Workers split evenly, with extras assigned from the top.'),
    h('small', '', 'On restricted file-only reviews this sets concurrent slots. Each free slot takes the next assignment. Small changes may need fewer workers. All models share one timeout and one budget per review. Larger teams can spend the budget faster.'),
    rows, actions(add,browse));
  const input = team.querySelector('input');
  input.setAttribute('aria-describedby',range.id+' '+allocation.id);
  function update() {
    const selected = provider.value === 'heimdallm';
    subscription.hidden = selected;
    external.hidden = !selected;
    if (selected && !rows.childElementCount) append('');
    const size = rows.childElementCount;
    const total = input.valueAsNumber;
    // Changing provider changes validity only. Keep the operator's requested
    // total intact until they explicitly edit it or restore the roster.
    input.max = String(workerLimit(selected));
    const error = workerError(total,selected);
    input.setAttribute('aria-invalid',String(Boolean(error)));
    range.textContent = (selected ? 'Heimdallm' : 'Astra') + ' · 8–' + input.max + ' total';
    range.className = allocation.className = error ? 'red' : '';
    const description = error || (selected ? fmt(total)+' workers '+
      (size === 1 ? 'on one model' : 'across '+size+' models') : '');
    allocation.hidden = !error && !selected;
    // Editing an ID also updates availability. Announce only a changed split.
    if (allocation.textContent !== description) allocation.textContent = description;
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
  return h('div', 'model-settings', field('Review provider',provider), allocation, subscription, external);
}

function readModels(ctx, project, data) {
  if (data.get('provider') === 'astra') return [];
  const models = data.getAll('model').map(value => value.trim());
  const preserved = !data.has('enabled') && models.length === project.models?.length &&
    models.every((model,i) => model === project.models[i]);
  if (!ctx.currentSystem()?.heimdallm && !preserved) {
    throw new Error('Heimdallm is unavailable. Check Review providers in Settings before saving these models.');
  }
  if (!models.length || models.length > 8 || new Set(models).size !== models.length ||
      !models.every(validModelID)) {
    throw new Error('Use 1–8 distinct lowercase model IDs in the form heimdallm/author/model.');
  }
  return models;
}

// Explain why an action is unavailable where the operator would take it.
function blocked(ctx, action, project) {
  if (ctx.demo) return 'Leave sample data to make changes.';
  if (action === 'review' && ctx.system.modelPause?.paused) return 'Model work is paused for all organizations. See Settings.';
  if (ctx.system.offline) return 'This deployment is offline. GitHub actions are unavailable.';
  if (!ctx.system.github) return ctx.system.setupLocked ? 'GitHub access is managed externally. See Settings.' :
    'Connect a GitHub App in Settings first.';
  const {paused,available} = reviewTargets(ctx,project);
  const reasons = [];
  if (paused) reasons.push(project ? 'Enable this project in its review settings first.' : 'Enable a project in Projects first.');
  if (action === 'review' && !available) reasons.push('The configured provider is unavailable. Check Settings.');
  return reasons.join(' ');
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
  return button('Add project', event => {
    if (event.currentTarget.isConnected) discover(ctx);
  }, 'plus', cls);
}

// Installing the connected App elsewhere does not require credential edits.
// A state poll can replace the connection while a dialog is still open.
function connectedApp(ctx) {
  const current = ctx.currentSystem();
  return !ctx.demo && current?.github === true && current.offline === false && current.runtime !== 'offline' &&
    ['github','appName','bot','offline','runtime'].every(key => current[key] === ctx.system[key]);
}

function watchDiscovery(ctx, dialog) {
  const route = location.hash;
  let left = false;
  const leave = () => {
    left = true;
    if (!dialog.hasAttribute('aria-busy')) dialog.close();
  };
  window.addEventListener('hashchange',leave);
  window.addEventListener('pagehide',leave);
  dialog.addEventListener('close',() => {
    window.removeEventListener('hashchange',leave);
    window.removeEventListener('pagehide',leave);
  },{once:true});
  return () => {
    if (!dialog.isConnected || !dialog.open || left) return false;
    if (location.hash === route && connectedApp(ctx)) return true;
    leave();
    return false;
  };
}

export function organizationButton(ctx) {
  if (!connectedApp(ctx)) return null;
  const route = location.hash;
  return button('Add organization', event => {
    const trigger = event.currentTarget;
    const source = trigger.closest('dialog');
    if (!trigger.isConnected || source !== document.querySelector('dialog[open]') ||
        source?.hasAttribute('aria-busy') || location.hash !== route || !connectedApp(ctx)) return;
    source?.close();
    installOrganization(ctx);
  }, 'org');
}

function installOrganization(ctx) {
  const content = h('div','dialog-content');
  const cancel = button('Cancel',() => dialog.close());
  const controls = h('div','dialog-actions',cancel);
  const dialog = modal('Add organization',h('div','',content,controls));
  const current = watchDiscovery(ctx,dialog);
  function githubLink(label,path,primary) {
    const guard = event => {
      if (!event.currentTarget.isConnected || !current()) event.preventDefault();
    };
    return h('a',{href:'https://github.com'+path, target:'_blank', rel:'noopener noreferrer',
      class:primary?'button primary':'button', onclick:guard, onauxclick:guard},label,icon('external',15));
  }
  async function load() {
    if (!current()) return;
    controls.replaceChildren(cancel);
    content.replaceChildren(h('p',{role:'status',class:'inline'},icon('refresh'),'Checking the connected GitHub App…'));
    let app, conflict = false;
    try {
      app = await ctx.post('github/install',{});
    } catch (err) {
      // Do not show raw GitHub responses or credential details.
      conflict = err.status === 409;
    }
    if (!current()) return;
    const {slug,owner,ownerType,visibility} = app || {};
    const named = owner !== undefined && owner !== '';
    if (typeof slug !== 'string' || !/^[a-zA-Z0-9_-]{1,100}$/.test(slug) ||
        !['private','public','unknown'].includes(visibility) ||
        named && (typeof owner !== 'string' || owner.length>39 || !/^[a-zA-Z0-9]+(?:-[a-zA-Z0-9]+)*$/.test(owner) ||
          owner.toLowerCase()==='localhost' || !['Organization','User'].includes(ownerType))) {
      const message = conflict ? 'Could not verify the connected GitHub App. Recheck Settings. For GitHub Enterprise Server, install the App there and return to Add project.' :
        'Could not verify the connected GitHub App. Check GitHub access in Settings and try again.';
      content.replaceChildren(h('div',{role:'alert'},note(message,'red')));
      controls.append(button('Try again',event => {
        if (event.currentTarget.isConnected) load();
      },'refresh','primary'));
      return;
    }
    const settings = ownerType==='Organization' ? '/organizations/'+owner+'/settings/apps/' : '/settings/apps/';
    content.replaceChildren(
      h('div','stack',h('strong','inline',icon('org',16),h('bdi','',slug),badge('Connected','green')),
        h('small','',named ? ['Owned by ',h('bdi','',owner),' · '] : '', 'Use the same App for each organization.')),
      visibility==='private' ?
        note([h('strong','','This App appears private. '),'Only the App owner can install a private App. ',
          'To allow other organizations, first check App settings and choose ',h('strong','','Advanced → Make public'),
          '. Anyone can then install the App. Argus never changes visibility.'],'amber') :
        visibility==='unknown' ?
          note('GitHub App visibility is unknown. If the App is private, only the owner can install it. Check App settings before adding another organization.','amber') :
          h('p','','This public App can be installed by other organizations.'),
      actions(githubLink('Install on GitHub','/apps/'+slug+'/installations/new',true),
        named && githubLink('App settings',settings+slug)),
      h('div','run-info',h('strong','','On GitHub'),h('p','','Choose the organization, then ',h('strong','','Only select repositories'),
        '. Pick the repositories you need and install the App or request approval from an organization owner.')),
      h('p','','After installation, refresh repositories here and choose a project to add.'));
    controls.append(button('Refresh repositories',event => {
      if (!event.currentTarget.isConnected || !current()) return;
      dialog.close();
      discover(ctx);
    },'refresh'));
  }
  load();
}

export function runControl(ctx, project, map = false, cls = 'primary') {
  if (!ctx.projects.length) return connectButton(ctx, cls);
  if (ctx.demo) return null;
  const disabled = blocked(ctx, map ? 'map' : 'review', project);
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

// Loading, filtering and selecting a PR never request a preview. Only the
// separate review form can start the commit-bound approval flow.
function openPulls(ctx, choose, selectPull) {
  const list = h('div','picker-list');
  const status = h('div',{class:'pull-status',role:'status'});
  const search = h('input',{type:'search','aria-label':'Search open pull requests',
    placeholder:'Filter by number, title, branch or commit', autocomplete:'off',
    onkeydown:event => {
      if (event.key === 'Enter') event.preventDefault();
    }});
  const partial = h('div','pull-partial');
  const refreshLabel = h('span','','Refresh list');
  const refresh = button(refreshLabel,() => load(false),'refresh','quiet small');
  const section = h('section',{class:'open-pulls','aria-label':'Open pull requests'},
    h('div','pull-heading',h('h3','inline',icon('reviews',16),'Open pull requests'),refresh),
    search,status,partial,list);
  let request = 0, rows = [], selected;
  function clear() {
    selected?.setAttribute('aria-pressed','false');
    selected = null;
  }
  function filter() {
    if (!rows.length) return;
    const query = search.value.trim().toLowerCase();
    const matches = rows.filter(row => row.terms.includes(query));
    status.textContent = matches.length ? 'Showing ' + matches.length + ' of ' + rows.length + ' · Most recent first' :
      'No matching pull requests.';
    list.replaceChildren(...matches.map(row => row.element));
    list.scrollTop = 0;
  }
  search.addEventListener('input',filter);
  async function load(reset = true) {
    const dialog = section.closest('dialog');
    if (!dialog?.open || dialog.hasAttribute('aria-busy')) return;
    const id = choose.value;
    const current = ++request;
    // Check the request as well as the project. A → B → A can leave an
    // earlier request for A in flight long after a newer list has arrived.
    const live = () => dialog.open && section.isConnected && request === current && choose.value === id;
    clear();
    rows = [];
    if (reset) search.value = '';
    list.replaceChildren();
    partial.replaceChildren();
    refresh.disabled = true;
    refreshLabel.textContent = 'Refresh list';
    status.textContent = 'Loading open pull requests…';
    list.setAttribute('aria-busy','true');
    try {
      const result = await ctx.get(projectPath({id}) + '/pulls');
      if (!live()) return;
      const pulls = result?.pulls;
      if (pulls !== null && !Array.isArray(pulls)) throw new Error('Could not read the open pull request list.');
      rows = (pulls || []).map(pull => {
        const element = h('button',{type:'button',class:'picker-item pull-item','aria-pressed':'false',
          onclick:() => {
            if (!live() || !element.isConnected || dialog.hasAttribute('aria-busy')) return;
            clear();
            selected = element;
            element.setAttribute('aria-pressed','true');
            selectPull(pull);
          }},pullSummary(pull),icon('right'));
        const terms = ['#' + pull.number,pull.title,pull.baseRef,pull.head,pull.draft && 'draft']
          .filter(Boolean).join(' ').toLowerCase();
        return {terms,element};
      });
      if (result.partial) partial.append(note('GitHub returned a partial list. Enter the PR number manually if it is missing.','amber'));
      if (rows.length) filter();
      else status.textContent = result.partial ? 'No pull requests in this response.' : 'No open pull requests in this project.';
    } catch (err) {
      if (!live()) return;
      status.replaceChildren(note(err.message,'red'));
      refreshLabel.textContent = 'Retry';
    } finally {
      if (live()) {
        list.removeAttribute('aria-busy');
        refresh.disabled = false;
      }
    }
  }
  return {section,load,clear};
}

export function runDialog(ctx, project, map = false, number = null, previous = null) {
  const options = ctx.projects.filter(p => p.enabled && (map || reviewerAvailable(ctx.system,p)));
  if (!options.length || ctx.demo) return;
  const summary = h('div', 'run-info');
  const preview = h('div', {class:'pull-preview', 'aria-live':'polite',tabindex:-1});
  function clearChoice() {
    previous = null;
    preview.replaceChildren();
    pulls?.clear();
  }
  const pr = h('input', {type:'number', name:'number', min:1, max:2147483647, placeholder:'e.g. 42', required:true,
    value:number, autofocus:!!number, inputmode:'numeric', autocomplete:'off', oninput:clearChoice});
  const choose = select('Project', options.map(p => [p.id, p.repo]), project?.id || options[0].id, () => {
    pr.value = '';
    clearChoice();
    summarize();
    pulls?.load();
  }, {name:'project'});
  const pulls = map ? null : openPulls(ctx,choose,pull => {
    pr.value = pull.number;
    previous = {head:pull.head,base:pull.base,baseRef:pull.baseRef};
    preview.replaceChildren(pullSummary(pull));
    preview.focus();
  });
  function summarize() {
    const selected = options.find(p => p.id === choose.value);
    if (!selected) return;
    summary.replaceChildren(
      h('strong', 'inline', icon(map ? 'branch' : 'engine'), map ? selected.branch : selected.panel ? 'Independent panel review' : capitalize(selected.depth) + ' review'),
      h('p', '', map ? 'Index the default branch and check memory evidence at its current commit. No PR comments are posted.' :
        selected.team + ' workers · ' + selected.timeoutMinutes + ' min timeout'));
    if (!map) summary.append(modelList(selected), h('small', '', selected.models?.length ?
      'External processing through Heimdallm · All models share the timeout and $' + fmt(selected.budget) + ' budget.' :
      'ChatGPT subscription · dollar caps do not apply'));
    if (!map && ctx.system.runtime === 'file-only') summary.append(h('small','', 'File-only · ',fileOnlyInfo));
    if (!map && ctx.system.githubReports && selected.githubReports) {
      summary.append(h('small','',ctx.system.githubThreads ?
        'Approving a restricted review also authorizes a GitHub summary and inline discussions.' :
        'Manually approved restricted reviews also update a report on the GitHub PR.'));
    }
  }
  summarize();
  const dialog = formDialog(map ? 'Build code map' : 'Run review', [
    field('Project', choose),
    pulls?.section,
    !map && h('div','pull-input',field('Pull request number',pr),
      h('small','','Select a PR above or enter its number directly.'),preview),
    summary,
    !map && note('Preview the exact commits before approving a review. Eligible private reviews can publish comments on GitHub.', 'amber')
  ], map ? 'Start indexing' : 'Preview revision', async data => {
    const selected = options.find(p => p.id === data.get('project'));
    if (!map) return previewReview(ctx,selected,Number(data.get('number')),dialog,previous);
    await ctx.change(projectPath(selected) + '/run', {number:0},'Code map queued','reviews');
  }, {cls:map ? '' : 'pull-dialog'});
  if (pulls) {
    const leave = () => dialog.close();
    window.addEventListener('hashchange',leave);
    window.addEventListener('pagehide',leave);
    dialog.addEventListener('close',() => {
      window.removeEventListener('hashchange',leave);
      window.removeEventListener('pagehide',leave);
    },{once:true});
    pulls.load();
  }
}

async function discover(ctx) {
  if (!connectedApp(ctx) || document.querySelector('dialog[open]')) return;
  const waiting = modal('Discover projects', h('div', 'dialog-content',
    h('p', {class:'inline',role:'status'}, icon('refresh'), 'Reading GitHub App installations…')));
  const current = watchDiscovery(ctx,waiting);
  let found;
  try {
    found = (await ctx.post('discover', {})).projects || [];
    if (!Array.isArray(found) || found.some(item => typeof item?.repo !== 'string' || !item.repo ||
        !Number.isSafeInteger(item.installation) || item.installation < 1)) throw new Error();
  } catch {
    if (!current()) return;
    waiting.close();
    const settings = anchor('settings', 'Review GitHub settings', 'button', 'settings');
    const failed = modal('Discovery failed', h('div', 'dialog-content',
      h('div',{role:'alert'},note('Could not read GitHub App installations. Check repository access or install the App in another organization.', 'red')),
      actions(settings,organizationButton(ctx))));
    watchDiscovery(ctx,failed);
    settings.addEventListener('click',() => failed.close());
    return;
  }
  if (!current()) return;
  waiting.close();
  const available = found.filter(item => !ctx.data.projects.some(p =>
    p.installation === item.installation && p.repo.toLowerCase() === item.repo.toLowerCase()));
  if (!available.length) {
    watchDiscovery(ctx,modal('Add project', empty('projects', 'No new repositories',
      'Check that the GitHub App is installed and has access to the repositories you want to add.',organizationButton(ctx))));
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
  const dialog = formDialog('Add project', [search, field('GitHub repositories', list), count,
    actions(organizationButton(ctx)),
    h('p','policy-help','New projects start in Manual mode. You can keep choosing PRs yourself or use Edit settings to enable automatic reviews for a private project.')
  ], 'Add project', async data => {
    if (!active()) throw new Error('GitHub access changed. Close this dialog and refresh the project list.');
    const project = available[Number(data.get('index'))];
    if (!project) throw new Error('Select a repository first.');
    await ctx.change('projects', {installation: project.installation, repo: project.repo}, 'Project added');
    if (active()) ctx.chooseScope(project.repo.split('/')[0], project.id ? projectPath(project) : 'projects');
  });
  const active = watchDiscovery(ctx,dialog);
}

// Discovery supplies a preview only. A refresh can never register a replacement
// project or copy policy defaults from an installation inventory.
async function refreshProject(ctx, project) {
  const connected = () => {
    const system = ctx.currentSystem();
    return system?.github === true && system.offline === false;
  };
  if (ctx.demo || !connected()) return;
  const route = location.hash;
  const content = h('div','dialog-content',h('p',{role:'status'},'Checking GitHub App access…'));
  const controls = h('div','dialog-actions');
  const dialog = modal('Refresh from GitHub',h('div','',content,controls));
  const close = button('Cancel',() => dialog.close());
  controls.append(close);
  const leave = () => { if (!dialog.hasAttribute('aria-busy')) dialog.close(); };
  window.addEventListener('hashchange',leave);
  window.addEventListener('pagehide',leave);
  dialog.addEventListener('close',() => {
    window.removeEventListener('hashchange',leave);
    window.removeEventListener('pagehide',leave);
  },{once:true});
  const current = () => dialog.open && location.hash === route && connected();
  const unavailable = 'Argus could not verify this repository through its saved installation. Check GitHub App access and whether the repository was renamed, archived or moved.';
  const stale = 'The project, installation or settings changed, or a job is active. Close this dialog, refresh the dashboard and check again.';
  function finish(message, failed = true) {
    if (!dialog.open) return;
    close.textContent = 'Close';
    controls.replaceChildren(close);
    content.replaceChildren(h('strong','',h('bdi','',project.repo)),
      h('div',{role:failed ? 'alert' : 'status'},note(message,failed ? 'amber' : 'blue')));
    close.focus();
  }

  let inventory;
  try {
    inventory = (await ctx.post('discover',{})).projects;
  } catch {
    return finish('Could not read the GitHub App installations. Check the connection and repository access in Settings. No project changes were requested.');
  }
  if (!current()) return finish(stale);
  const matches = Array.isArray(inventory) ? inventory.filter(item => item?.id === project.id) : [];
  const remote = matches[0];
  if (matches.length !== 1 || remote.installation !== project.installation || remote.repositoryId !== project.repositoryId ||
      typeof remote.repo !== 'string' || remote.repo.toLowerCase() !== project.repo.toLowerCase() ||
      typeof remote.branch !== 'string' || !remote.branch.trim() || typeof remote.private !== 'boolean') {
    return finish(unavailable + ' No project changes were requested.');
  }
  const branchChanged = remote.branch !== project.branch;
  const visibilityChanged = remote.private !== project.private;
  if (!branchChanged && !visibilityChanged) return finish('The saved default branch and visibility match GitHub. No changes needed.',false);

  const visibility = privateRepo => privateRepo ? 'Private' : 'Public';
  content.replaceChildren(h('strong','',h('bdi','',project.repo)),
    h('dl','run-info',setting('Saved branch',h('bdi','',project.branch)),
      setting('GitHub branch',h('bdi','',remote.branch)),setting('Saved visibility',visibility(project.private)),
      setting('GitHub visibility',visibility(remote.private))),
    h('p','','Only Argus changes. Review history, project memories and unrelated settings stay in place.'));
  if (branchChanged) content.append(note('Changing the default branch clears the saved code map. Build a new map to recheck memory evidence.'));
  if (project.polling && remote.private) content.append(note('Outbound checks will record a fresh baseline and skip PRs already open at that check.'));
  const confirm = h('input',{type:'checkbox',autocomplete:'off',required:true});
  const apply = button('Apply changes',save,'check','primary');
  if (visibilityChanged) {
    content.append(
      note('Restricted GitHub reports will turn off. ' + (remote.private ?
        'You can enable private automation in Edit settings after the refresh.' :
        'Automatic reviews, signed review commands and daily map checks will turn off.'),'amber'),
      h('label','check-field',confirm,h('strong','','I confirm the visibility change from ' +
        visibility(project.private) + ' to ' + visibility(remote.private) + ' in Argus.')));
    apply.disabled = true;
    confirm.addEventListener('change',() => { apply.disabled = !confirm.checked; });
  }
  controls.append(apply);
  (visibilityChanged ? confirm : close).focus({preventScroll:true});

  async function save() {
    if (!apply.isConnected || dialog.hasAttribute('aria-busy') || visibilityChanged && !confirm.checked) return;
    if (!current()) return finish(stale);
    dialog.setAttribute('aria-busy','true');
    close.disabled = confirm.disabled = apply.disabled = true;
    try {
      await ctx.change(projectPath(project)+'/refresh',{
        policyRevision:project.policyRevision,branch:remote.branch,private:remote.private
      },'Project refreshed');
      dialog.close();
    } catch (err) {
      close.disabled = false;
      if ([403,404,422,502].includes(err.status)) return finish(unavailable);
      if (err.status === 409) return finish(stale);
      finish('Could not confirm the update. Refresh the dashboard and check the saved project before trying again.');
    } finally {
      dialog.removeAttribute('aria-busy');
    }
  }
}

const gates = [
  ['off','Off'],
  ['high','Critical and high findings'],
  ['all','Any confirmed finding']
];

const thresholdOf = gate => (gate || 'off').replace(/-strict$/,'');
const strictGate = gate => gate === 'high-strict' || gate === 'all-strict';
function gateLabel(gate) {
  const choice = gates.find(([id]) => id === thresholdOf(gate));
  return (choice?.[1] || 'Unknown') + (strictGate(gate) ? ' · Strict' : '');
}
function readGate(data) {
  const gate = data.get('gate');
  if (!gates.some(([id]) => id === gate)) throw new Error('Choose a GitHub merge check.');
  return gate !== 'off' && data.has('strictGate') ? gate + '-strict' : gate;
}

function mergeCheck(project) {
  const effect = h('p',{class:'policy-help',role:'status',id:'gate-effect'});
  const threshold = select('GitHub merge check', gates, thresholdOf(project.gate), null,
    {name:'gate','aria-describedby':'gate-effect gate-setup'});
  const strict = checkbox('strictGate','Also block on unconfirmed concerns',
    'Strict mode requires a new review if a concern reaches the selected severity. Resolving GitHub threads alone cannot clear it.',
    strictGate(project.gate));
  const toggle = strict.querySelector('input');
  const explain = () => {
    strict.hidden = toggle.disabled = threshold.value === 'off';
    const thresholdText = threshold.value==='high' ? 'Critical and high findings fail the check once confirmed.' :
      'Any confirmed finding fails the check.';
    effect.textContent = strict.hidden ? 'Off sends no check to GitHub. If the branch requires Argus, merges will wait for a result.' :
      thresholdText + (toggle.checked ? ' Unconfirmed concerns at this severity also require action.' :
        ' Unconfirmed concerns are advisory. They stay visible in Argus.');
  };
  threshold.addEventListener('change',explain);
  toggle.addEventListener('change',explain);
  explain();
  return h('section',{class:'automation-fields','aria-label':'Merge policy'},
    field('GitHub merge check',threshold),
    effect,strict,
    h('div','stack',
      h('p',{class:'policy-help',id:'gate-setup'},
        'An enabled check sends a status separately from PR comments. To block merges, grant the App ',
        h('strong','','Checks write'),' permission and require ',h('strong','','Argus / review'),
        ' in GitHub branch rules. Argus cannot change those rules.')),
    h('details','',
      h('summary','','What else can stop the check from passing?'),
      h('div','mode-detail',
        h('p','','Both thresholds require a complete review, passing project rules and any required dependency or build verification.'),
        h('p','','Every Argus discussion, including those on earlier revisions, needs a maintainer reply explaining the decision. Start with ',
          h('code','','Fixed:'),', ',h('code','','Intentional:'),', ',h('code','','False positive:'),' or ',h('code','','Not applicable:'),
          ' and give at least three meaningful words. Mark the discussion resolved and run the review again.'))));
}

function reportSettings(project, threads) {
  const scope = project.private === true ?
    'In this private repository, forks, bots such as Dependabot, and outside or unverified contributors need manual approval. Other private PRs are unchanged.' :
    project.private === false ? 'Every PR in this public repository needs manual approval.' :
      'Public PRs and contributions from forks, bots or unverified authors need manual approval.';
  const audience = project.private === true ? 'People with repository access can read the report.' :
    project.private === false ? 'Anyone can read the report.' : 'Anyone can read reports on public PRs.';
  return h('section',{class:'automation-fields','aria-labelledby':'report-scope'},
    h('div','stack',h('h3',{id:'report-scope'},'PRs that need manual approval'),
      h('p',{class:'policy-help',id:'report-approval'},scope,
        ' Approve the exact commits for each review. Argus only reads files. Project memory is excluded.')),
    h('label','check-field',
      h('input',{name:'githubReports',type:'checkbox',checked:project.githubReports === true,autocomplete:'off',
        'aria-labelledby':'report-title','aria-describedby':'report-approval report-help'}),
      h('strong',{id:'report-title'},threads ? 'Post a summary and inline comments on GitHub' : 'Post a summary on GitHub')),
    h('div',{class:'mode-detail',id:'report-help'},
      h('p','',h('strong','','Off · '),'Findings stay in Argus unless you post a saved report yourself. The merge check can still run.'),
      h('p','',h('strong','','On · '),'Approving the review also lets Argus update one PR summary',
        threads ? ' and add inline comments on eligible changed lines.' : '.',
        ' ',h('strong','',audience)),
      h('p','','Reports include screened finding titles and file links. They flag partial coverage and exclude private feedback, source code and raw model responses.')));
}

const canSetFixtures = system => system?.fixturePaths === true && system.runtime === 'file-only' && system.offline === false;

function fixtureEditor(project) {
  const title = 'Synthetic fixture directories';
  return field(title,h('textarea',{name:'fixturePaths',rows:3,class:'mono',autocomplete:'off',autocapitalize:'off',
    spellcheck:'false','aria-label':title,'aria-describedby':'fixture-help',placeholder:'benchmarks/*/*/head/**'},
    (project.fixturePaths || []).join('\n')),
    h('span',{id:'fixture-help',class:'stack'},
      h('span','','Leave blank to exclude nothing. List only intentional examples. Matching files are excluded from model coverage only for manually approved restricted reviews. The full inventory, project rules and supply-chain checks still apply.'),
      h('span','','One pattern per line, up to 16. Start with a literal folder, use ',h('code','','*'),
        ' for one subfolder and end with ',h('code','','/**'),'. GitHub reports omit these patterns.')));
}

function readFixturePaths(ctx,project,data) {
  if (!data.has('fixturePaths')) return {};
  const fixturePaths = data.get('fixturePaths').split(/\r?\n/).filter(line=>line.trim());
  if (!fixturePaths.length && !project.fixturePaths?.length) return {};
  if (!canSetFixtures(ctx.currentSystem())) {
    throw new Error('Fixture exclusions require a live file-only worker. Refresh the dashboard and check the project settings.');
  }
  if (!validFixturePaths(fixturePaths)) {
    throw new Error('Use up to 16 fixture patterns of 256 characters each. Use letters A–Z or a–z, digits, dots, underscores and hyphens in folder names. Start with a literal folder, use * for a whole subfolder and end with /**.');
  }
  return {fixturePaths};
}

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

const reviewModes = {manual:'Manual', polling:'Check GitHub automatically', signed:'Signed webhooks'};
const savedMode = project => project.automatic ? (project.polling ? 'polling' : 'signed') : 'manual';
const canPoll = (system, project) => project.private === true && system?.runtime === 'file-only' && system.offline === false;
const cadence = 'About every 3 minutes, Argus checks up to 100 open PRs and can queue one new eligible revision for this project.';
const baselineHelp = 'The first complete check records eligible open PRs without reviewing them. Re-enabling checks, the project or models repeats this step, as does a policy change or reaching the daily limit.';
const eligibleHelp = 'Only trusted, non-draft PRs in the same private repository qualify. Public, forked, bot and unverified PRs never run automatically.';
const signedHelp = 'Signed commands are optional and require signed comment deliveries.';

const watchResults = new Map([
  ['baseline', ['Baseline saved','blue','Argus recorded the eligible open PRs without queuing reviews.']],
  ['current', ['No new revisions','green','The last check found no new eligible revision.']],
  ['queued', ['Review queued','green','One new revision was queued for review.']],
  ['limited', ['More pending','blue','One revision was queued. More eligible revisions are waiting for a later check.']],
  ['incomplete', ['Incomplete check','amber','Argus could not check the full list of open PRs. It retries with a delay. Check for more than 100 open PRs.']],
  ['capacity', ['History full','amber','The revision history has reached its limit. Use manual reviews for new PRs.']],
  ['unavailable', ['Check failed','red','GitHub or the account is unavailable. Check access in Settings. Failed requests retry with a delay.']],
  ['storage', ['Save failed','red','Argus could not save the check result. Review pending PRs manually and check the service status.']],
  ['stale', ['Policy changed','amber','The project policy changed during the check. Wait for another check.']],
  ['busy', ['Project busy','blue','Work is already active for this project or the review queue is full. Argus will check again later.']]
]);

// Show the last reported outcome, never infer that all open PRs were reviewed.
function watchState(ctx, project) {
  const s = ctx.system;
  const status = project.watchStatus;
  if (!project.enabled) return ['Project paused','amber','Enable the project to resume automatic checks.'];
  if (s.modelPause?.paused) return ['Reviews paused','amber','Model work is paused for every project.'];
  if (!canPoll(s,project)) return ['Unavailable','amber','Automatic GitHub checks require a private project on a live file-only deployment.'];
  if (!s.github || !reviewerAvailable(s,project)) return ['Setup needed','amber','Review GitHub and provider availability in Settings.'];
  const usage = automaticUsage(project);
  if (usage?.blocked) {
    const detail = usage.used >= usage.limit ?
      'Checks pause until the daily reset. The next baseline skips changes that arrived during the pause. Review those PRs manually.' :
      usage.pending >= usage.limit - usage.used ?
        'Pending reviews reserve all remaining starts. Canceling a pending review releases its reservation.' :
        'Argus has blocked new automatic starts for this project. Check service status in Settings.';
    return [automaticQuotaLabel(usage),'amber',detail];
  }
  if (status?.inFlight) return ['Checking GitHub','blue','A check is in progress. The recorded times below reflect previous activity.'];
  if (watchResults.has(status?.reason)) return watchResults.get(status.reason);
  if (typeof status?.baseline !== 'boolean' || status.reason) return ['Status unavailable','neutral','Refresh the console to check the latest status.'];
  return status.baseline ? ['Waiting','neutral','Waiting for the next GitHub check.'] :
    ['Baseline pending','blue','Argus is waiting for the first complete list of open PRs.'];
}

function watchSummary(ctx, project, compact = false) {
  const [label,tone,description] = watchState(ctx,project);
  const status = project.watchStatus || {};
  const usage = automaticUsage(project);
  const paused = !project.enabled || ctx.system.modelPause?.paused || (usage?.blocked && usage.used >= usage.limit);
  const receipts = Number.isInteger(status.seen) && status.limit > 0 ? fmt(status.seen) + ' of ' + fmt(status.limit) : '—';
  const metric = (name,value) => h('div','',h('dt','',name),h('dd','',value));
  const checks = h(compact ? 'summary' : 'div','watch-heading',
    h(compact ? 'strong' : 'h2','inline',icon('refresh',17),compact ? 'Saved check status' : 'Outbound PR checks'),
    badge(label,tone),compact && icon('down',16));
  const details = h('dl','watch-metrics',
    metric('Last check',date(status.lastCheck)),metric('Last success',date(status.lastSuccess)),
    metric('Next due',paused ? 'Paused' : date(status.nextDue)),
    metric('Baseline',status.baseline === true ? 'Saved' : status.baseline === false ? 'Pending' : '—'),
    metric('Revisions recorded',receipts),metric('Consecutive failures',fmt(status.failures)));
  if (compact) return h('details','watch-compact',checks,h('p','',description),details);
  return h('section',{class:'panel project-watch','aria-label':'Outbound PR checks'},
    checks,h('p','watch-message',description),details,
    h('details','guide',h('summary','','How automatic checks work'),
      h('div','watch-help',h('p','',cadence,' ',baselineHelp),h('p','',eligibleHelp),
        h('p','','Argus keeps up to 1,024 revision records per project. A record can mark a skipped or queued revision. ',
          'See ',anchor('reviews','Reviews','text-link'),' for actual results. ',signedHelp))));
}

function reviewMode(ctx, project) {
  const initial = savedMode(project);
  const isPrivate = project.private === true;
  const polling = canPoll(ctx.system,project);
  const detail = h('div',{class:'mode-detail','aria-live':'polite'});
  const descriptions = {
    manual:'Choose a PR and approve its revision.',
    polling:!isPrivate ? 'Requires a private project.' : !polling ? 'Requires a live file-only deployment.' :
      'No public webhook needed.',
    signed:!isPrivate ? 'Requires a private project.' : 'Start reviews from signed PR events.'
  };
  const choices = Object.entries(reviewModes).map(([value,label]) => {
    const disabled = value === 'polling' ? !polling : value === 'signed' && !isPrivate;
    const id = 'mode-' + value;
    const control = h('input',{type:'radio',name:'reviewMode',value,disabled,checked:value === initial,
      autocomplete:'off','aria-label':label,'aria-describedby':id,onchange:() => describe(value)});
    return h('label','mode-choice',control,h('span','stack',h('strong','',label),h('small',{id},descriptions[value])));
  });
  function describe(value) {
    detail.replaceChildren();
    if (value === 'manual') return;
    if (!isPrivate || (value === 'polling' && !polling)) {
      detail.append(note('The saved mode is unavailable here. Select a different review mode to save changes.','amber'));
      return;
    }
    if (value === 'polling') {
      detail.append(h('p','',cadence),h('p','',baselineHelp),
        h('p','','This replaces automatic webhook scheduling. ',signedHelp));
    } else {
      detail.append(h('p','',ctx.system.webhook && !ctx.system.offline ?
        'The webhook handler is active. GitHub must deliver signed pull request events for reviews to start.' :
        'The webhook handler is inactive. Automatic reviews need an active handler and signed pull request deliveries.'));
    }
    detail.append(h('p','',eligibleHelp));
    if (value === 'polling' && initial === 'polling') detail.append(watchSummary(ctx,project,true));
  }
  describe(initial);
  return h('fieldset','review-mode',h('legend','','Review mode'),h('div','mode-choices',choices),detail);
}

function readMode(ctx, project, data) {
  const value = data.get('reviewMode');
  if (!Object.hasOwn(reviewModes,value) || (value !== 'manual' && project.private !== true) ||
      (value === 'polling' && !canPoll(ctx.currentSystem(),project))) {
    throw new Error('This review mode is unavailable. Choose a supported mode or refresh the project.');
  }
  const polling = value === 'polling';
  return {automatic:value !== 'manual',...(polling || project.polling ? {polling} : {})};
}

function modeCell(ctx, project) {
  const mode = savedMode(project);
  const polling = mode === 'polling';
  return h('div','stack watch-cell',h('span','',polling ? 'Checks GitHub' : reviewModes[mode]),
    polling && badge(...watchState(ctx,project).slice(0,2)),
    commandStatus(ctx.system,project,true),startUsage(project,true));
}

function editProject(ctx, project) {
  const team = numberField('Workers per review', 'team', project.team, 8, workerLimit(Boolean(project.models?.length)));
  const range = h('small',{id:'worker-range'});
  const depth = select('Review depth', [['survey','Survey'],['standard','Standard'],['deep','Deep']],
    project.depth, null, {name:'depth'});
  const initial = h('div', {class:'inline', tabindex:-1}, icon('projects'), h('strong', '', project.repo));
  const models = providers(ctx, project, team, range);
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
  const check = mergeCheck(project);
  const automation = automationFields(ctx,project);
  // Keep the effect of the selected mode next to Save, including on a phone
  // when the operator has scrolled past the scheduling controls.
  const warningCopy = h('span','');
  const warning = h('div',{class:'review-activation',id:'review-activation',role:'status',hidden:true},
    icon('warning',16),warningCopy);
  const dialog = formDialog('Review settings', [
    initial,
    checkbox('enabled', 'Enable project', 'Turning this off stops queued and active project jobs.', project.enabled),
    reviewMode(ctx,project), automation.element,
    h('div', 'fields',
      field('Review depth', depth),
      h('div','stack',team,range),
      numberField('Heimdallm budget (USD)', 'budget', project.budget, 0.1, 100, 0.01),
      numberField('Timeout (minutes)', 'timeoutMinutes', project.timeoutMinutes, 1, 240),
      numberField('Memory life (days)', 'memoryDays', project.memoryDays, 1, 90)),
    h('small', '', 'Choose a 1–240 minute timeout and a 1–90 day memory lifetime. The $0.10–100 budget applies to Heimdallm reviews only.'),
    models, independent, check,
    ctx.system.githubReports && reportSettings(project,ctx.system.githubThreads),
    canSetFixtures(ctx.system) && fixtureEditor(project),
    ruleEditor(project)
  ], 'Save settings', data => ctx.change(projectPath(project) + '/settings', {
    enabled: data.has('enabled'), ...readMode(ctx,project,data), ...readAutomation(ctx,project,data), depth: data.get('depth'),
    team: readWorkers(data), budget: Number(data.get('budget')),
    timeoutMinutes: Number(data.get('timeoutMinutes')), memoryDays: Number(data.get('memoryDays')),
    gate: readGate(data), rules: readRules(data), models:readModels(ctx,project,data),
    ...readFixturePaths(ctx,project,data),
    ...(data.has('panel') || project.panel ? {panel:data.has('panel')} : {}),
    ...(ctx.system.githubReports && (data.has('githubReports') || project.githubReports)
      ? {githubReports:data.has('githubReports')} : {}),
    // Keep the revision from when the editor opened. The server checks it
    // atomically and returns refresh guidance on a conflicting save.
    ...(project.policyRevision != null ? {policyRevision:project.policyRevision} : {})
  }, 'Review settings saved'), {cls:'policy-dialog'});
  dialog.querySelector('.dialog-actions').prepend(warning);
  const save = dialog.querySelector('button[type=submit]');
  function describeSave() {
    const mode = dialog.querySelector('input[name=reviewMode]:checked:enabled');
    const automatic = mode && mode.value !== 'manual';
    const commands = dialog.querySelector('[name=allowCommands]').checked;
    warning.hidden = !automatic && !commands;
    automation.showLimit(!warning.hidden);
    const source = commands ? (automatic ? 'Automatic reviews and signed commands' : 'Signed commands') : 'Automatic reviews';
    warningCopy.textContent = source + ' can use your provider plan, incur charges and publish on GitHub without further approval.';
    if (warning.hidden) save.removeAttribute('aria-describedby');
    else save.setAttribute('aria-describedby',warning.id);
  }
  dialog.addEventListener('change',event => {
    if (event.target.name === 'reviewMode' || event.target.name === 'allowCommands') describeSave();
  });
  describeSave();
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
    heading(p.repo, h('span', 'inline', icon('branch', 14), h('bdi','',p.branch || 'Default branch'),
      typeof p.private === 'boolean' && badge(p.private ? 'Private' : 'Public','neutral',false)),
      !ctx.demo && button('Edit settings', () => editProject(ctx, p), 'settings'), runControl(ctx, p)),
    reviewNotice(ctx,p),
    savedMode(p) === 'polling' && watchSummary(ctx,p),
    h('div', 'split',
      panel('Review policy', ready(p.enabled, 'Enabled', 'Paused'),
        startUsage(p),
        h('dl', 'settings-list', setting('Review mode', reviewModes[savedMode(p)]),
          setting('Signed commands', commandStatus(ctx.system,p)),
          setting('Review depth', capitalize(p.depth)), setting('Workers', fmt(p.team)),
          setting('Sessions', p.panel ? 'Independent panel' : 'Delegated'),
          setting('Models', modelList(p)),
          p.models?.length ? setting('Budget per review', '$' + fmt(p.budget)) : setting('Billing', 'ChatGPT subscription'),
          setting('Timeout', p.timeoutMinutes + ' min'),
          setting('Memory lifetime', p.memoryDays + ' days'),
          ctx.system.githubReports && setting('PRs that need manual approval', !p.githubReports ? 'Local findings' :
            ctx.system.githubThreads ? 'Summary and inline discussions' : 'GitHub report'),
          canSetFixtures(ctx.system) && p.fixturePaths?.length > 0 &&
            setting('Fixture exclusions', fmt(p.fixturePaths.length)+(p.fixturePaths.length===1?' pattern':' patterns')),
          setting('Merge check', gateLabel(p.gate)))),
      panel('Project context', null, mapStatus(ctx,p), h('dl', 'settings-list',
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
      setting('Installation ID', String(p.installation)), setting('Repository ID', String(p.repositoryId))),
      !ctx.demo && ctx.system.github && !ctx.system.offline && h('div','panel-actions',
        guarded('Refresh from GitHub','refresh',() => refreshProject(ctx,p),
          active.length ? 'Wait for this project’s jobs to finish.' :
          !p.policyRevision ? 'Refresh the dashboard to load current project settings.' : '', 'small'),
        muted('Check the default branch and visibility.'))),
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
        ready(p.enabled, 'Enabled', 'Paused'), modeCell(ctx,p),
        h('div', 'stack', capitalize(p.depth), h('small', '', p.team + ' workers · ' + (p.models?.length ? 'Heimdallm' : 'Astra')),
          h('small','','Merge check · '+gateLabel(p.gate))),
        h('div','stack',p.mapAt ? relative(p.mapAt) : muted('Not built'),mapStatus(ctx,p,true)), fmt(p.memories?.length || 0),
        ctx.demo ? anchor(projectPath(p), 'Details', 'text-link') :
          button('Edit', () => editProject(ctx, p), 'settings', 'small')
      ]), 'projects-table') : empty('search', 'No matching projects', 'Try another repository or organization.'));
  };
  render();
  return [
    heading('Projects', 'Manage repositories and choose how each one is reviewed.',
      organizationButton(ctx),!ctx.demo && ctx.projects.length > 0 && connectButton(ctx)),
    reviewNotice(ctx),
    ctx.projects.length ? panel('Repositories · ' + ctx.projects.length, search, list) :
      panel(null, null, empty('projects', 'Add your first project',
        ctx.system.offline ? 'Repository discovery is unavailable offline.' :
          !ctx.system.github && ctx.system.setupLocked ? 'GitHub credentials are managed externally. Check their status in Settings.' :
          ctx.system.github ? 'Choose a repository from your GitHub App installation.' :
          'Connect a GitHub App to choose repositories, set review policies and build code maps.', connectButton(ctx),registrationButton(ctx)))
  ];
}
