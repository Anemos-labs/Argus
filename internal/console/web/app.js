import {h, icon, anchor, button, iconButton, field, modal, toast, tick} from './ui.js';
import {pages,pageLoader} from './pages.js';
import {reviewFilters, reviewsPath, inboxPath, openPath} from './reviewfilters.js';
import {sample} from './sample.js';
import {exampleFor, exampleGuide} from './examples.js';
import {themeControl, sidebarControl} from './appearance.js';

const root = document.querySelector('#app');
// Keep a live region mounted across page refreshes. Only the open run's
// stage can update it. Timers and model counters change every second.
const stageNotice=h('div',{id:'stage-notice',role:'status','aria-atomic':'true'});
document.body.append(stageNotice);
const loader = pageLoader(loadingPage,render,missingPage);
let live;

let snapshot;
let initialVersion;
let stateTag = '';
let activityTag = '';
let sampling = false;
const standalone = document.documentElement.hasAttribute('data-argus-sample');
let demo = standalone ? sample() : undefined;
let scope = '';
let view = {};
let navigationState = {};
let sequence = 0;
let sessionEpoch = 0;
let fetched = '';
let failure = '';
let updating = false;
let pending = false;
let drawer;
let runtimeCheck;
// This short-lived view is for triage only. Every approval and publication
// still verifies its own head, base and GitHub permissions on the server.
const pullViews = new Map();
function pullState(run) {
  if (!run.number || run.pullState) return run;
  const item=pullViews.get(run.projectId);
  const pr=item?.repo===run.repo && item.pulls?.get(run.number);
  const stale=pr?.state==='open' && ((run.head && run.head!==pr.head) ||
    (run.base && run.base!==pr.base) || (run.baseRef && run.baseRef!==pr.baseRef));
  // The label describes the PR on GitHub today, including on older reports.
  // Keep it on this view only, outside the saved run and any review request.
  // The activity feed replaces run.live between full dashboard refreshes.
  return {...run,get live(){return run.live;},pullTitle:pr?.title,
    pullState:stale?'outdated':pr?.state || (item?.checking?'checking':'unknown')};
}

function syncPullStates() {
  if (!snapshot?.system?.pullStatus || demo) {
    pullViews.clear();
    return;
  }
  const projects=snapshot.projects.filter(p=>p.enabled && (!scope || owner(p.repo)===scope));
  const available=new Map(projects.map(p=>[p.id,p]));
  for (const [id,record] of pullViews) {
    const p=available.get(id);
    if (!p || p.repo!==record.repo || p.policyRevision!==record.revision) pullViews.delete(id);
  }
  if (failure || document.hidden) return;
  const current=location.hash.split('?')[0].split('/')[1] || 'overview';
  if (current!=='overview' && current!=='reviews') return;
  const requested=new Map();
  for(const run of snapshot.runs){
    if(!run.number || run.pullState) continue;
    if(!requested.has(run.projectId)) requested.set(run.projectId,new Map());
    const targets=requested.get(run.projectId);
    if(!targets.has(run.number)) targets.set(run.number,run.id);
  }
  for(const id of pullViews.keys()) if(!requested.has(id)) pullViews.delete(id);
  for(const p of projects) {
    const targets=requested.get(p.id);
    if(!targets) continue;
    const prior=pullViews.get(p.id);
    const revision=p.policyRevision;
    const same=prior && prior.targets.size===targets.size &&
      [...targets].every(([n,id])=>prior.targets.get(n)===id);
    if(same && (prior.pending || Date.now()<prior.refreshAt)) continue;
    // A new attempt invalidates only its own PR. Keep other rows stable
    // while refreshing. Never inherit an earlier attempt's observation.
    const pulls=new Map();
    if(prior) for(const [n,row] of prior.pulls) {
      if(targets.has(n) && prior.targets.get(n)===targets.get(n)) pulls.set(n,row);
    }
    const record={repo:p.repo,revision,targets,pending:true,checking:!same,pulls};
    pullViews.set(p.id,record);
    const epoch=sessionEpoch;
    request('projects/'+encodeURIComponent(p.id)+'/pull-status').then(data=>{
      if(!Array.isArray(data?.pulls)) return [];
      return data.pulls.filter(pr=>targets.has(pr?.number) && Number.isSafeInteger(pr?.number) && pr.number>0 &&
        ['open','merged','closed'].includes(pr.state) && /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/i.test(pr.head) &&
        /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/i.test(pr.base) && typeof pr.baseRef==='string')
        .map(({number,state,head,base,baseRef,title})=>({number,state,head,base,baseRef,
          title:typeof title==='string' && title.length<=1024 ? title.replace(/[\s\p{Cc}\p{Bidi_Control}]+/gu,' ').trim() : ''}));
    }).catch(()=>[]).then(rows=>{
      if(epoch!==sessionEpoch || pullViews.get(p.id)!==record) return;
      const key=JSON.stringify(rows);
      record.pending=record.checking=false;
      record.refreshAt=Date.now()+20000;
      record.pulls=new Map(rows.map(row=>[row.number,row]));
      record.key=key;
      if(demo || !snapshot || (same && prior.key===key)) return;
      refreshPullResults();
    });
  }
}

// A first GitHub reply can arrive after the first keystroke. Don't leave
// the results empty until the reader leaves the search field. Keep normal
// edit forms and in-progress input method composition undisturbed.
function refreshPullResults() {
  const focused=document.activeElement;
  const dialog=document.querySelector('dialog[open]');
  if (document.hidden || dialog) {
    pending=true;
    if (!document.hidden && dialog?.matches('.search-dialog')) dialog.dispatchEvent(new Event('pull-status'));
  } else if (focused.matches('[data-pull-search]') && !focused.hasAttribute('data-composing')) {
    const {selectionStart,selectionEnd,selectionDirection}=focused;
    render();
    const next=document.activeElement;
    if (next.matches('[data-pull-search]') && next.value===focused.value) {
      next.setSelectionRange(selectionStart,selectionEnd,selectionDirection);
    }
  } else if (focused.matches('input, textarea, select:not(.orbit select)')) pending=true;
  else render();
}

document.addEventListener('compositionstart',({target})=>{
  if (target.matches('[data-pull-search]')) target.setAttribute('data-composing','');
});
document.addEventListener('compositionend',({target})=>{
  if (!target.matches('[data-pull-search]')) return;
  target.removeAttribute('data-composing');
  setTimeout(()=>{if (pending && target===document.activeElement) refreshPullResults();},0);
});

const logo = () => h('div', 'brand', h('img', {src: new URL('./icon.svg',import.meta.url), width: 31, height: 31, alt: ''}), h('span','','Argus'));
const owner = repo => repo.split('/')[0];
const organizations = projects => [...new Set(projects.map(project => owner(project.repo)))].sort();

async function request(path, data, tag = '', cancel) {
  const write = data !== undefined;
  // Discover can paginate across installations for up to two minutes.
  // A PR list can use eight seconds to obtain a grant and twenty to read GitHub.
  const timeout = path === 'discover' ? 130000 : write ? 65000 : path.endsWith('/pulls') ? 32000 : 15000;
  const deadline = AbortSignal.timeout(timeout);
  const res = await fetch('/api/' + path, {
    method: write ? 'POST' : 'GET',
    headers: write ? {'Content-Type': 'application/json', 'X-Argus': '1'} : tag ? {'If-None-Match':tag} : {},
    body: write ? (data instanceof ArrayBuffer ? data : JSON.stringify(data)) : undefined,
    signal: cancel && AbortSignal.any ? AbortSignal.any([deadline,cancel]) : deadline,
    cache: 'no-store', credentials: 'same-origin', redirect: 'error', mode: 'same-origin'
  });
  if (res.status === 304 && (path === 'state' || path === 'activity') && tag) return {unchanged:true, tag};
  if (!res.ok) {
    const reason = (await res.json().catch(() => null))?.error;
    const err = new Error(res.status === 429 ?
      'Too many requests. Try again in ' + (Number(res.headers.get('Retry-After')) || 60) + ' seconds.' :
      reason || 'The server returned HTTP ' + res.status + '.');
    err.status = res.status;
    throw err;
  }
  if (path === 'activity') return {data:await res.json(),tag:res.headers.get('ETag') || ''};
  if (path === 'state') {
    const data = await res.json();
    const observed = res.headers.get('X-Argus-Observed-At');
    if (observed) for (const p of data.projects || []) p.memoryHealthAsOf = observed;
    return {data, tag:res.headers.get('ETag') || ''};
  }
  return res.json();
}

function resetView() {
  view.openPulls?.job?.abort();
  stageNotice.replaceChildren();
  view = {};
}

// The access token is exchanged for an HttpOnly session through a same-origin
// request. Neither the credential nor any review data goes to browser storage.
function signIn(message = '') {
  loader.cancel();
  live = undefined;
  sessionEpoch++;
  pullViews.clear();
  sequence++;
  snapshot = demo = runtimeCheck = undefined;
  fetched = failure = scope = activityTag = stateTag = '';
  pending = updating = false;
  resetView();
  navigationState = {};
  drawer = undefined;
  document.querySelectorAll('dialog').forEach(el => el.close());
  document.querySelector('#notices').replaceChildren();
  if (location.hash) history.replaceState(null, '', location.pathname);
  document.title = 'Sign in · Argus';
  const error = h('div', {role: 'alert', class: 'form-error', hidden: !message}, message);
  const input = h('input', {type: 'password', autocomplete: 'off', required: true,
    autocapitalize: 'off', spellcheck: 'false', placeholder: 'Enter your access token'});
  const submit = h('button', {class: 'button primary', type: 'submit'}, 'Sign in', icon('arrow'));
  const fileState = h('small', {role:'status',hidden:true});
  const file = h('input', {type:'file',accept:'.token',hidden:true,'aria-label':'Admin token file'});
  const selectFile = h('button',{type:'button',class:'button token-file',onclick:() => file.click()},icon('file',16),'Choose token file');
  const preview = button('Explore sample data', () => {
    clear();
    toggleDemo();
  }, 'eye', 'outline');
  const controls = [input, submit, selectFile, file, preview];
  const busy = loading => controls.forEach(el => el.disabled = loading);
  const clear = () => {
    input.value = '';
    input.type = 'password';
    fileState.hidden = true;
    fileState.textContent = '';
  };
  input.addEventListener('input',() => {fileState.hidden = true;});
  file.addEventListener('change', async () => {
    const selected = file.files?.[0];
    file.value = '';
    if (!selected || file.disabled) return;
    clear();
    error.hidden = true;
    busy(true);
    try {
      if (selected.size < 32 || selected.size > 1024) throw new Error();
      const data = await selected.arrayBuffer();
      const token = new TextDecoder('utf-8',{fatal:true,ignoreBOM:true}).decode(data).trim();
      if (!/^[!-~]{32,512}$/.test(token)) throw new Error();
      if (!form.isConnected) return;
      input.value = token;
      fileState.textContent = 'Token loaded locally. Select Sign in to continue.';
      fileState.hidden = false;
    } catch {
      error.textContent = 'Choose a small text file containing only your Argus admin token.';
      error.hidden = false;
    } finally {
      busy(false);
      if (form.isConnected) (input.value ? submit : selectFile).focus();
    }
  });
  const help = h('details', 'token-help',
    h('summary', '', 'Where do I find my token?'),
    h('div', 'stack',
      h('span', '', 'If you have a private copy on this computer, choose this file'),
      h('code', '', '~/.local/share/argus-reviewer/admin.token'),
      h('span', '', 'The default location on the host running Argus is'),
      h('code', '', '~/.local/share/argus/admin.token'),
      h('span', '', 'Keep your token out of chat and URLs.')));
  const form = h('form', {method: 'post', class: 'signin-form'},
    h('h1', '', 'Sign in to Argus'),
    h('p', '', 'Enter your administrator token or choose its file.'),
    h('div', 'token-entry',
      h('div', 'token-field',field('Console access token',input)),
      h('div','token-source',selectFile,file,fileState)),
    error, submit, help, h('div', 'privacy', icon('lock', 15), 'Your browser reads the file locally. Only Sign in sends the token to this server.'));
  form.addEventListener('submit', async event => {
    event.preventDefault();
    if (submit.disabled) return;
    const token = input.value.trim();
    clear();
    busy(true);
    error.hidden = true;
    submit.textContent = 'Signing in…';
    try {
      await request('login', {token});
      await refresh();
    } catch (err) {
      error.textContent = err.status === 401 ? 'That token was not accepted. Check it and try again.' : err.message;
      error.hidden = false;
    } finally {
      busy(false);
      submit.replaceChildren('Sign in', icon('arrow'));
      if (form.isConnected) input.focus();
    }
  });
  root.replaceChildren(h('main', 'signin', h('div', 'signin-box',
    h('div','signin-art',logo(),
      h('img',{src:new URL('./illustration.svg',import.meta.url),width:500,height:340,alt:''}),
      h('div','signin-story',h('strong','','Pull request reviews'),
        h('p','','Follow independent reviewers, check their evidence and decide what needs a closer look.'))),
    h('div', 'credentials', h('div','signin-tools',logo(),themeControl()),form,
      h('div','guest-preview',preview,h('small','','Read-only · No account needed'))))));
  input.focus({preventScroll:true});
}

async function logout() {
  try {
    await request('logout', {});
    signIn();
  } catch (err) {
    if (err.status === 401) signIn();
    else modal('Sign out failed', h('div', 'dialog-content',
      h('p', '', 'Your session may still be active. Check the connection and try again.'),
      button('Retry sign out', logout, 'logout', 'primary')));
  }
}

function unavailable() {
  root.replaceChildren(h('main', 'loading', logo(), h('h1', '', 'Console unavailable'),
    h('p', '', 'Argus could not load its state. Check the connection to the server.'),
    button('Retry', () => refresh(), 'refresh', 'primary')));
}

async function refresh(manual = false) {
  if (demo) return;
  const current = ++sequence;
  updating = true;
  document.querySelector('#refresh')?.setAttribute('aria-busy', 'true');
  try {
    const result = await request('state', undefined, snapshot ? stateTag : '');
    if (current !== sequence) return;
    let changed = !snapshot || Boolean(failure);
    if (!result.unchanged) {
      const next = result.data;
      if (!next?.system) throw new Error('Missing system status');
      if (next.system.version) initialVersion ??= next.system.version;
      next.projects ||= [];
      next.runs ||= [];
      changed ||= result.tag ? result.tag !== stateTag : JSON.stringify(next) !== JSON.stringify(snapshot);
      activityTag = '';
      snapshot = next;
      stateTag = result.tag;
    }
    failure = '';
    fetched = new Date().toLocaleTimeString([], {hour: '2-digit', minute:'2-digit'});
    // A 304 can still cross a local calendar boundary or the overdue
    // threshold of a project that has stopped checking GitHub.
    if (manual || changed || Date.now() >= view.revalidateAt) {
      // A background update must not disrupt an editor, search box or dialog.
      if (!manual && (document.querySelector('dialog[open]') || document.activeElement.matches('input, textarea, select:not(.orbit select)'))) {
        pending = true;
      } else render();
    }
    tick();
    syncPullStates();
    const stamp = document.querySelector('#last-sync');
    if (stamp) stamp.textContent = 'Synced ' + fetched;
  } catch (err) {
    if (current !== sequence) return;
    if (err.status === 401) signIn(snapshot ? 'Session expired. Sign in again to continue.' : '');
    else if (!snapshot) unavailable();
    else {
      const wasDown = Boolean(failure);
      failure = 'Connection lost. Showing the last sync at ' + fetched + '.';
      if (!wasDown || manual) render();
    }
  } finally {
    if (current === sequence) {
      updating = false;
      document.querySelector('#refresh')?.removeAttribute('aria-busy');
    }
  }
}

async function access(path, data, cancel) {
  if (demo) throw new Error('Sample data is read-only.');
  if (failure) throw new Error('Reconnect to Argus and try again.');
  const epoch = sessionEpoch;
  let value;
  try {
    value = await request(path, data, '', cancel);
  } catch (err) {
    // A late result from a closed session must never replace the current UI
    // or sign out a different operator who has already signed in again.
    if (epoch !== sessionEpoch) throw new Error('Session changed.');
    if (err.status === 401) signIn('Session expired. Sign in again to continue.');
    if (!err.status && data === undefined) throw new Error('Could not retrieve data. Check the connection and try again.');
    if (!err.status) throw new Error('Could not confirm the request. Refresh to check its status before retrying.');
    throw err;
  }
  if (epoch !== sessionEpoch) throw new Error('Session changed.');
  return value;
}

async function change(path, data, message, route) {
  await access(path, data);
  await refresh(true);
  if (!snapshot) return;
  if (route) go(route);
  toast(message);
}

async function recheckRuntime() {
  if (!snapshot || demo || snapshot.system.offline || runtimeCheck?.busy) return;
  const focused = document.activeElement.id === 'runtime-recheck';
  const check = runtimeCheck = {busy:true};
  render();
  try {
    const result = await access('engine/refresh', {});
    if (result?.ok !== true) throw new Error('Argus could not confirm the runtime check.');
  } catch (err) {
    check.error = true;
    check.status = err.status || 0;
  }
  // A failed worker check can disable providers.
  // Authentication changes discard the old request and its result.
  if (runtimeCheck !== check) return;
  check.busy = false;
  check.finished = new Date().toISOString();
  await refresh(true);
  if (focused && document.activeElement === document.body && runtimeCheck === check) {
    document.getElementById('runtime-recheck')?.focus({preventScroll:true});
  }
}

function go(path) {
  if (location.hash === '#/' + path) render();
  else location.hash = '/' + path;
}

function chooseScope(org, target) {
  drawer?.close();
  navigationState = {};
  scope = org;
  const current = location.hash.split('?')[0].split('/')[1] || 'overview';
  const list = current === 'reviews' ? reviewsPath(view) : current === 'overview' && view.days ?
    'overview?days=' + view.days : current;
  resetView();
  go(target || list);
}

function toggleDemo() {
  loader.cancel();
  drawer?.close();
  navigationState = {};
  sequence++;
  updating = false;
  demo = !demo || standalone ? sample() : undefined;
  scope = '';
  resetView();
  if (!demo && !snapshot) return signIn();
  history.replaceState(null, '', '#/overview');
  render(true);
  if (!demo) refresh(true);
}

function context() {
  const data = demo || snapshot;
  const epoch = sessionEpoch;
  if (!data) return;
  const orgs = organizations(data.projects);
  if (scope && !orgs.includes(scope)) {
    scope = '';
    navigationState = {};
    resetView();
  }
  const inScope = item => !scope || scope === owner(item.repo);
  const projects = data.projects.filter(inScope);
  const runs = data.runs.filter(inScope).map(run=>data.system.pullStatus && !demo ? pullState(run) : run).sort((a,b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
  return {scope, orgs, projects, runs, data, system: data.system, demo: Boolean(demo), view, navigationState, go,
    get: (path,cancel) => access(path,undefined,cancel), post: access, change,
    chooseScope, toggleDemo, standalone, runtimeCheck, recheckRuntime, failure, sessionEpoch,
    refreshState: () => epoch === sessionEpoch && refresh(true),
    currentSystem: () => !demo && !failure && epoch === sessionEpoch ? snapshot?.system : null,
    currentProjects: () => !demo && !failure && epoch === sessionEpoch ? snapshot?.projects : null,
    currentProviderSetup: () => !demo && !failure && epoch === sessionEpoch ? snapshot?.system?.providerSetup : null,
    currentModelPause: () => !demo && !failure && epoch === sessionEpoch ? snapshot?.system?.modelPause : null,
    update: patch => { Object.assign(view, patch); render(); }};
}

function organizationMenu(ctx) {
  return h('div', 'org-select', icon('org', 16), h('span', 'ellipsis', scope || 'All organizations'), icon('caret', 14),
    h('select', {'aria-label':'Organization', onchange: event => chooseScope(event.target.value)},
      h('option', {value: '', selected: !scope}, 'All organizations'),
      ctx.orgs.map(org => h('option', {value:org, selected:scope === org}, org))));
}

function navigation(ctx, current) {
  const active = ctx.runs.filter(item => item.status === 'running' || item.status === 'queued').length;
  const attention = ctx.projects.some(project => project.memoryHealth?.verificationDue || project.memoryHealth?.expiringSoon ||
    project.memories?.some(m => m.status === 'stale' || m.status === 'expired'));
  const link = id => h('a', {href:'#/' + id, 'aria-current':current === id ? 'page' : null, title:pages[id][0],
    onclick:() => drawer?.close()}, icon(id,18), h('span','nav-label',pages[id][0]),
    id === 'reviews' && active > 0 && h('span', 'count', active),
    id === 'memory' && attention && h('span', {class:'attention-dot', title:'Memory needs attention','aria-label':'Needs attention'}));
  return h('nav', {'aria-label':'Main',class:'main-nav'},
    h('span','nav-group','Workspace'),['overview','reviews','projects','operations'].map(link),
    h('span','nav-group','Repository context'),['scan','map','memory'].map(link),
    h('span','nav-group','Administration'),link('settings'));
}

function header(ctx, current) {
  const search = button('Search', palette, 'search', 'search-trigger');
  search.setAttribute('aria-keyshortcuts','Control+K Meta+K');
  search.append(h('kbd', '', /mac/i.test(navigator.platform) ? '⌘ K' : 'Ctrl K'));
  const refreshButton = iconButton('refresh', 'Refresh state', () => refresh(true));
  refreshButton.id = 'refresh';
  const utility = (label,action,glyph) => h('button',{type:'button',class:'button quiet',onclick:action,title:label},icon(glyph),label);
  const preview = () => standalone ? utility('Restart demo',toggleDemo,'refresh') :
    ctx.demo ? utility('Exit sample data', toggleDemo, 'close') :
    utility('Explore sample data', toggleDemo, 'eye');
  const firstRun = current === 'overview' && !ctx.projects.length && !ctx.runs.length && !ctx.demo;
  const mobile = () => {
    drawer = modal('Navigation', h('div','rail-content',
      organizationMenu(ctx), navigation(ctx,current),
      h('div','rail-bottom',themeControl(),preview(),snapshot && button('Sign out',logout,'logout','quiet'))), 'drawer');
  };
  return h('header', 'site-header',
    h('div',{id:'sidebar',class:'sidebar'},
      h('div','sidebar-brand',h('a',{href:'#/overview','aria-label':'Argus home'},logo())),
      navigation(ctx,current),
      h('div','rail-bottom',!firstRun && preview(),snapshot && utility('Sign out',logout,'logout'))),
    h('div','topbar', iconButton('menu','Open navigation',mobile,'mobile-menu'),
      h('a',{class:'mobile-brand',href:'#/overview','aria-label':'Argus home'},logo()),
      h('div','desktop-scope',sidebarControl(),organizationMenu(ctx)),
      ctx.scope ? h('button',{type:'button',class:'mobile-scope ellipsis',onclick:mobile,
        'aria-label':'Open navigation for '+ctx.scope},ctx.scope) :
        h('div','mobile-page',pages[current][0]),
      h('div', 'top-actions',
        !ctx.demo && h('div','sync', h('span','dot ' + (failure ? 'red' : 'green')),
          h('span', {id:'last-sync'},failure ? 'Disconnected' : 'Synced ' + fetched)),
        !ctx.demo && refreshButton, search, h('div','session-actions',themeControl()))));
}

async function palette() {
  if (document.querySelector('dialog[open]')) return;
  const epoch=sessionEpoch, path=location.hash, sample=Boolean(demo);
  const current=()=>epoch===sessionEpoch && Boolean(demo)===sample && path===location.hash && !document.querySelector('dialog[open]');
  let search;
  try {
    search=await import('./search.js');
  } catch {
    if (current()) toast('Could not load search. Reload the dashboard to try again.');
    return;
  }
  if (current()) search.searchConsole(context,pages);
}

// Keep navigation usable on slow connections. A transition must remove
// the previous page's actions before a new route can accept input.
function transition(name,failed,...children) {
  live=undefined;
  const title=pages[name][0];
  document.title=title+' · Argus';
  const last=root.querySelector('.workspace > main');
  const symbol=last?h('span','page-symbol',icon(failed?'warning':name,24)):logo();
  const main=h('main',{class:'loading page-transition',id:'main',tabindex:-1},symbol,children);
  if (!last) return root.replaceChildren(main);
  const next=header(context(),name);
  if (!failed) next.querySelector('.main-nav [aria-current]')?.removeAttribute('aria-current');
  root.querySelector('.site-header').replaceWith(next);
  last.replaceWith(main);
}

function loadingPage(name) {
  window.scrollTo(0,0);
  transition(name,false,h('p',{role:'status'},'Opening '+pages[name][0]+'…'));
}

function missingPage(name) {
  transition(name,true,h('h1','','Could not open '+pages[name][0]),
    h('p',{role:'alert'},'The connection may have dropped or Argus may have been updated. Reload this page to try again.'),
    button('Reload dashboard',()=>location.reload(),'refresh','primary'),
    demo && !standalone && !root.querySelector('.workspace') && button('Exit preview',toggleDemo,'close'),
    !demo && !root.querySelector('.workspace') && button('Sign out',logout,'logout'));
  document.getElementById('main').focus();
}

function render(navigated = false) {
  syncPullStates();
  const ctx = context();
  if (!ctx) return;
  const [fragment, query] = location.hash.split('?');
  const [, requested, id] = fragment.split('/');
  const current = Object.hasOwn(pages, requested) ? requested : 'overview';
  if (requested && current !== requested) history.replaceState(null, '', '#/overview');
  pending = false;
  if (requested === 'reviews' && !id && view.focus === undefined) {
    Object.assign(view,reviewFilters(query));
    if (new URLSearchParams(query).get('view')==='findings') view.inbox ||= {};
    if (requested+'?'+query===openPath) view.openPulls ||= {};
  } else if (requested === 'overview' && view.days === undefined) {
    view.days = reviewFilters(query).days;
  }
  let detail = '';
  try { detail = decodeURIComponent(id || ''); } catch { /* Invalid fragment opens the list. */ }
  const showTimes=current==='reviews' && detail && query==='timing=stages';
  if (showTimes && view.timedRun===undefined) view.timedRun=detail;
  const [title] = pages[current];
  const page=loader.select(current,navigated);
  if (!page) return;
  live=page.live;
  if (ctx.demo && !ctx.scope) ctx.example = exampleFor(current,detail,query);
  if (ctx.example) demo.exampleID=ctx.example.id;
  document.title = (demo ? 'Sample · ' : '') + (view.openPulls?'Open PRs':view.inbox?'Findings':title) + ' · Argus';
  const focused = document.activeElement;
  const firstView = !root.querySelector('main[data-page]');
  const focusKey = focused?.getAttribute('aria-label') || focused?.id;
  const orbit = root.querySelector('.orbit');
  const content = page.build(ctx,detail,query);
  const main = h('main', {id:'main', 'data-page':current, tabindex: -1},
    ctx.example && exampleGuide(ctx.example),content);
  const skip = button('Skip to content', () => document.getElementById('main')?.focus(), null, 'skip');
  const workspace = h('div', 'workspace', header(ctx, current),
      demo && h('div', 'banner sample', icon('eye'), 'Sample data · Read-only',
        (current!=='overview' || scope) && button('Examples',()=>chooseScope('','overview'),'overview','quiet'),
        !standalone && button('Exit preview', toggleDemo, 'close', 'quiet')),
      !demo && initialVersion && ctx.system.version && initialVersion !== ctx.system.version &&
        h('div',{class:'banner',role:'status'},icon('refresh'),
          'Argus has been updated. Reload to use the latest dashboard. Reviews will continue.',
          button('Reload dashboard', () => location.reload(), 'refresh','quiet')),
      !demo && ctx.system.modelPause?.paused && h('div', {class:'banner disconnected', role:'status'}, icon('stop'),
        ctx.system.modelPause.persisted ? 'Model work paused for all organizations.' :
          'Model work paused in memory only. Retry saving before a restart.',
        anchor('settings','Manage pause','text-link')),
      !demo && failure && h('div', {class:'banner disconnected', role:'alert'}, icon('warning'), failure,
        button('Retry', () => refresh(true), 'refresh', 'quiet')),
      main);
  const slot = main.querySelector('[data-orbit-slot]');
  if (slot && orbit) {
    const previous = [...root.childNodes];
    root.append(skip,workspace);
    slot.parentElement.moveBefore(orbit,slot);
    slot.remove();
    previous.forEach(el=>el.remove());
  } else root.replaceChildren(skip,workspace);
  const target=main.querySelector(showTimes?'.stage-toggle':'[data-focused-finding]');
  if (navigated || firstView && target) {
    window.scrollTo(0, 0);
    main.focus({preventScroll:true});
    target?.focus({preventScroll:true});
    target?.scrollIntoView({block:showTimes?'start':'center'});
    if (current === 'settings' && detail === 'providers') {
      const section = main.querySelector('#providers');
      section?.focus({preventScroll:true});
      section?.scrollIntoView({block:'start'});
    }
  } else if (focusKey && !focused.isConnected) {
    const matching = [...root.querySelectorAll('[aria-label], [id]')].find(el =>
      (el.getAttribute('aria-label') === focusKey || el.id === focusKey) && el.matches('select, button, input, a[href]') && el.getClientRects().length);
    matching?.focus({preventScroll:true});
  }
}

window.addEventListener('hashchange', event => {
  if (event.newURL && event.newURL!==location.href) return;
  // History traversal has no link click. Keep the directory for a direct
  // trip into a project, including Forward after returning with Back.
  const priorDirectory = event.oldURL?.endsWith('#/projects') && view.directory;
  const path = location.hash.slice(2) || 'overview';
  // Keep private searches in this tab for the direct round trip only.
  const priorInbox = view.inbox && event.oldURL?.endsWith('#/'+inboxPath) &&
    /^reviews\/[^/?]+\?finding=[1-9][0-9]*$/.test(path) && {to:path,options:view.inbox};
  const priorOpen = view.openPulls && event.oldURL?.endsWith('#/'+openPath) &&
    /^reviews\/[^/?]+$/.test(path) && {to:path,options:view.openPulls};
  const priorList = view.returnToRun && event.oldURL?.endsWith('#/'+reviewsPath(view)) &&
    location.hash==='#/reviews/'+encodeURIComponent(view.returnToRun) &&
    {id:view.returnToRun,path:reviewsPath(view),query:view.query,index:view.index,filtersOpen:view.filtersOpen};
  // Keep only the stage selection for the round trip. Performance must
  // reload the current measurements when the reader returns.
  const ops=view.operations;
  const timing=ops && event.oldURL?.endsWith('#/operations') && /^reviews\/[^/?]+\?timing=stages$/.test(path) &&
    {to:path,group:ops.group,demo:ops.demo,scope:ops.scope,project:ops.project,
      expanded:ops.expanded,sourceStage:ops.sourceStage,stagesOpen:ops.stagesOpen};
  resetView();
  const {queue,list,directory,inbox,openPulls} = navigationState;
  const fromInbox = inbox && path===inboxPath && event.oldURL?.endsWith('#/'+inbox.to);
  const fromOpen = openPulls && path===openPath && event.oldURL?.endsWith('#/'+openPulls.to);
  const fromQueue = path===queue?.origin;
  const fromList = path===list?.path;
  const fromDirectory = directory && path==='projects';
  if (fromDirectory) view.directory = directory.options;
  if (fromInbox) view.inbox = {...inbox.options,restore:inbox.to};
  if (fromOpen) view.openPulls = openPulls.options;
  if (fromQueue) view.triage = {...queue.options,restore:queue.id};
  if (fromList) view = {query:list.query,index:list.index,restore:list.id,returnToRun:list.id,filtersOpen:list.filtersOpen};
  if (navigationState.timing && path==='operations' && event.oldURL?.endsWith('#/'+navigationState.timing.to)) {
    view.operations={...navigationState.timing,restoreTiming:true};
  }
  if (timing) navigationState={timing};
  else if (fromList && list.fromQueue) navigationState={queue:{...list.fromQueue,id:'',visited:new Set()}};
  else if (priorOpen) navigationState={openPulls:priorOpen};
  else if (priorInbox) navigationState={inbox:priorInbox};
  else if (priorDirectory && /^projects\/[^/?]+$/.test(path)) navigationState = {directory:{path,options:priorDirectory}};
  else if (priorList) navigationState = {list:priorList};
  else if (inbox || openPulls || directory || navigationState.timing || !path.startsWith('reviews/') || (list && path!=='reviews/'+encodeURIComponent(list.id))) navigationState = {};
  render(true);
  if (fromOpen) {
    const destination = [...root.querySelectorAll('.pull-queue-row a')].find(el=>el.hash==='#/'+openPulls.to)
      || root.querySelector('#open-search');
    destination?.focus({preventScroll:true});
    destination?.scrollIntoView({block:'nearest'});
  }
  if (fromInbox) {
    const destination = [...root.querySelectorAll('.inbox-title')].find(el=>el.hash==='#/'+inbox.to)
      || root.querySelector('#inbox-search');
    destination?.focus({preventScroll:true});
    destination?.scrollIntoView({block:'nearest'});
  }
  if (fromDirectory) {
    const destination = [...root.querySelectorAll('.projects-table .row-link')].find(el=>el.hash==='#/'+directory.path)
      || root.querySelector('.directory-filters input');
    destination?.focus({preventScroll:true});
    destination?.scrollIntoView({block:'nearest'});
  }
  if (fromQueue || fromList) {
    const hash = '#/reviews/'+encodeURIComponent(fromQueue ? queue.id : list.id);
    const destination = [...root.querySelectorAll(fromQueue?'.triage-report':'.row-link')].find(el=>el.hash===hash)
      || root.querySelector(fromQueue ? (queue.id?'#triage-all':'#triage-search') : '.review-filters input');
    destination?.focus({preventScroll:true});
    destination?.scrollIntoView({block:'nearest'});
  }
});
document.addEventListener('keydown', event => {
  if ((!snapshot && !demo) || event.isComposing || event.defaultPrevented) return;
  if (((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') ||
      (event.key === '/' && !event.target.matches('input, select, textarea'))) {
    event.preventDefault();
    palette();
  }
});
document.addEventListener('close', () => { if (pending && !document.querySelector('dialog[open]')) render(); }, true);
function poll() {
  if (document.hidden || demo || !snapshot || updating) return;
  if (pending && !document.querySelector('dialog[open]') && !document.activeElement.matches('input, textarea, select:not(.orbit select)')) render();
  refresh();
}
// Check once when returning from a discussion opened in this view.
// Background polling and route changes never initiate GitHub thread reads.
document.addEventListener('visibilitychange', () => {
  if (document.hidden) return;
  const id=view.returnFromDiscussion;
  delete view.returnFromDiscussion;
  const sync=id && document.querySelector('[data-discussion-sync]');
  if (!demo && snapshot && sync && sync.dataset.discussionSync===id && !sync.disabled &&
      !document.querySelector('dialog[open]')) sync.click();
  else poll();
});
setInterval(poll, 15000);
setInterval(() => { if (!document.hidden && !demo) live?.tickLive(Date.now()); }, 1000);
// Fetch only the transient counters in between catalog refreshes. A new
// stage, pass or run requires a matching coverage and project snapshot.
async function sampleActivity() {
  if (document.hidden || demo || !snapshot || updating || sampling ||
      !document.querySelector('.live-board')) return;
  const active = snapshot.runs.filter(run => run.status === 'running');
  if (!active.length && !snapshot.runs.some(run=>run.status==='queued')) return;
  if (!snapshot.system.activityFeed || failure || !active.length) {
    poll();
    return;
  }
  if (document.querySelector('dialog[open]')) return;
  const current = sequence;
  sampling = true;
  try {
    const result = await request('activity',undefined,activityTag);
    if (current !== sequence || result.unchanged || demo) return;
    const updates = result.data?.runs;
    if (!updates || Object.keys(updates).length !== active.length ||
        active.some(r => !Object.hasOwn(updates,r.id) || !r.live || updates[r.id].since !== r.live.since ||
          (updates[r.id].reuseGraph && r.live.graph?.phase !== 'complete'))) {
      poll();
      return;
    }
    activityTag = result.tag;
    for (const run of active) {
      const update = updates[run.id];
      if (update.reuseGraph) update.graph = run.live.graph;
      run.live = update;
    }
    if (document.querySelector('dialog[open]') || document.activeElement.matches('input,textarea,select:not(.orbit select)')) {
      pending = true;
    } else live?.updateActivity();
  } catch (err) {
    if (current !== sequence) return;
    if (err.status === 401) signIn('Session expired. Sign in again to continue.');
    else poll();
  } finally { sampling = false; }
}
setInterval(sampleActivity, 1000);
// Refresh the local console only, while the operator is in the short
// browser sign-in flow. Polling never contacts a provider.
setInterval(() => {
  if (['starting','authorize','exchanging','confirm','saving','busy'].includes(snapshot?.system.providerSetup?.phase)) poll();
}, 1800);
if (standalone) render(true);
else refresh();
