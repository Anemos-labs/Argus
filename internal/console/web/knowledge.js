import {activityScene} from './constellation.js';
import {h, svg, icon, anchor, button, heading, panel, badge, empty, note, field, select, muted, hash,
  capitalize, date, relative, fmt, formDialog} from './ui.js';
import {connectButton, runControl, projectSelector} from './projects.js';
import {instant, memoryHealth} from './memoryhealth.js';
import {traceExplorer} from './trace.js';

const getProject = (ctx, id) => id ? ctx.projects.find(p => p.id === id) : ctx.projects[0];
const noProject = page => empty('projects','Project unavailable','Select a project from the current organization.',
  anchor(page, 'Choose a project', 'button', 'projects'));
const memoryPath = project => 'projects/' + encodeURIComponent(project.id) + '/memory';
const numBytes = text => new TextEncoder().encode(text).length;
const statuses = {active:'green', pending:'blue', stale:'amber', expired:'red'};
const wrapPath = path => path.split('/').map((part,i) => i ? ['/', h('wbr'), part] : part);

const validEvidence = path => typeof path === 'string' && numBytes(path) <= 256 && !/[\\\u0000-\u001f\u007f]/.test(path) &&
  path.split('/').every(part => part && part !== '.' && part !== '..');

// Deliberately accept only a path. An operator must write a fresh note,
// verify the file on the default branch and save it for this project.
export function projectNoteButton(ctx, project, path, beforeOpen) {
  if (ctx.demo || !project || !validEvidence(path)) return null;
  return button('Write project memory', () => {
    beforeOpen?.();
    addMemory(ctx,project,path,true);
  },'memory','small quiet');
}

function addMemory(ctx, project, path = '', projectOnly = false) {
  const owner = project.repo.split('/')[0];
  const text = h('textarea', {name:'text', rows:4, maxlength:1024, required:true, autofocus:true,
    placeholder:'State one review convention and when it applies.'});
  const paths = h('textarea', {name:'paths', rows:3, required:true, placeholder:'src/handler.go', spellcheck:'false', class:'mono'}, path);
  const evidence = field('Evidence files', paths, 'One exact, repository-relative path per line. Use 1–8 regular files on the default branch.');
  const prompt = note('This policy applies to every project in the same GitHub App installation for ' + owner +
    '. It becomes active immediately and requires periodic human renewal.', 'amber');
  const explain = note('A project note stays pending until Argus checks its files on the default branch. Changed evidence makes it stale.');
  const scope = select('Scope', [['project','Project · ' + project.repo],['org','Organization · ' + owner]], 'project', () => {
    const org = scope.value === 'org';
    evidence.hidden = paths.disabled = explain.hidden = org;
    prompt.hidden = !org;
  }, {name:'scope'});
  prompt.hidden = true;
  const bytes = h('small', '', '0 / 1,024 bytes');
  text.addEventListener('input', () => bytes.textContent = fmt(numBytes(text.value)) + ' / 1,024 bytes');
  formDialog('Add memory', [
    projectOnly ? h('div','stack',h('strong','inline',icon('projects'),project.repo),
      h('small','','Only the file path was copied. Check the default branch and write a project note in your own words. The review provider can receive this note once verified.')) :
      field('Scope', scope),
    !projectOnly && prompt, explain,
    field('Review note', text, bytes), evidence,
    field('Expires after (days)', h('input', {type:'number', name:'ttlDays', min:1, max:90, required:true, value:project.memoryDays}))],
    'Save memory', async data => {
      const org = !projectOnly && data.get('scope') === 'org';
      const text = data.get('text').trim();
      if (!text || numBytes(text) > 1024) throw new Error('Enter 1–1,024 UTF-8 bytes of text.');
      const paths = org ? [] : data.get('paths').split(/\r?\n/).filter(line => line.length);
      if (!org && (!paths.length || paths.length > 8 || new Set(paths).size !== paths.length ||
          !paths.every(validEvidence))) {
        throw new Error('Enter 1–8 distinct, repository-relative file paths of at most 256 bytes each.');
      }
      await ctx.change(memoryPath(project), {text, org, paths, ttlDays:Number(data.get('ttlDays'))}, 'Memory saved');
    });
}

function modifyMemory(ctx, project, entry, revoke) {
  const action = revoke ? 'Revoke' : 'Reconfirm';
  const owner = project.repo.split('/')[0];
  const scope = entry.org ? 'all ' + owner + ' projects in this installation' : project.repo;
  const info = revoke ? 'Remove this memory from ' + scope + '?' :
    entry.org ? 'Renew this policy for ' + scope + ' for ' + entry.ttlDays + ' days.' :
    'Reconfirmation clears prior evidence. This note will stay pending until a fresh default-branch check. If the claim or paths changed, revoke it and add a replacement.';
  formDialog(action + ' memory', [
    h('blockquote', '', entry.text), h('p', '', info),
    !entry.org && !revoke && evidenceList(entry),
    !revoke && h('label', 'check-field', h('input', {type:'checkbox', required:true}),
      entry.org ? 'I verified this policy is still current.' : 'I checked the current default branch and these files still support the note.')
  ], action + ' memory', () => ctx.change(memoryPath(project) + '/' + encodeURIComponent(entry.id) +
      (revoke ? '/revoke' : '/reconfirm'), {}, revoke ? 'Memory revoked' : 'Memory reconfirmed'), {danger:revoke});
}

function evidenceList(entry) {
  return h('ul', 'file-list', (entry.paths || []).map(path => {
    const item = entry.evidence?.find(e => e.path === path);
    return h('li', '', icon('file', 15), h('code', '', wrapPath(path)),
      entry.changedPaths?.includes(path) && badge('Check file', 'amber'), item && muted(item.mode + ' · ', hash(item.blob)));
  }));
}

function memoryRow(ctx, project, entry) {
  const open = ctx.view.openNotes ||= new Set();
  const changed = entry.changedPaths?.length || 0;
  const hasExpiry = instant(entry.expiresAt) !== null;
  const guidance = entry.org ? 'Renewal applies to all ' + project.repo.split('/')[0] + ' projects in this installation.' :
    entry.status === 'pending' ? 'The next trusted default-branch check will look for all listed files.' :
    entry.status === 'stale' || entry.status === 'expired' ?
      'Check the claim and every path on the default branch. Reconfirm only if they still apply. Otherwise, revoke the note and replace it.' :
      'Changed or missing evidence makes the whole note stale. File checks do not extend its expiry.';
  const details = h('details', {class:'memory-details',open:open.has(entry.id),ontoggle:event => {
    if (!event.currentTarget.isConnected) return;
    if (event.currentTarget.open) open.add(entry.id);
    else open.delete(entry.id);
  }},
    h('summary', '', entry.org ? 'Policy dates' : 'Evidence · ' + (entry.paths?.length || 0) +
      (entry.paths?.length === 1 ? ' file' : ' files') + (changed ? ' · ' + fmt(changed) + ' to check' : '')),
    h('small','evidence-guide',guidance),
    entry.reason && h('small','evidence-guide',entry.reason),
    !entry.org && evidenceList(entry),
    h('div', 'memory-dates',
      h('span', '', 'Confirmed ', date(entry.confirmedAt || entry.createdAt)),
      !entry.org && instant(entry.verifiedAt) !== null && h('span', '', 'Verified ', date(entry.verifiedAt), entry.baseSHA && [' · ',hash(entry.baseSHA)]),
      entry.checkedSHA && h('span', '', 'Invalidated at ', hash(entry.checkedSHA)),
      h('span', '', hasExpiry ? 'Expires ' + date(entry.expiresAt) : 'Expiry unavailable')));
  return h('li', 'memory-entry',
    h('div', 'memory-content',
      h('div', 'inline', badge(capitalize(entry.status), statuses[entry.status] || 'neutral'),
        h('small', 'inline', icon(entry.org ? 'org' : 'projects', 14), entry.org ? 'Organization policy' : 'Project'),
        hasExpiry && h('small', '', entry.status === 'expired' ? 'Expired ' : 'Expires ', relative(entry.expiresAt))),
      h('p', '', entry.text), details),
    !ctx.demo && h('div', 'actions', button('Reconfirm', () => modifyMemory(ctx, project, entry, false), 'refresh','small'),
      button('Revoke', () => modifyMemory(ctx, project, entry, true), null, 'small quiet danger-text')));
}

function health(ctx, project, counts) {
  const info = project.memoryHealth;
  const overdue = info?.verificationDue > 0;
  const renewal = info?.expiringSoon > 0;
  const waiting = counts.pending || info?.pending;
  const human = counts.stale || counts.expired;
  const update = latestUpdate(ctx,project);
  const underway = update?.status === 'queued' || update?.status === 'running';
  return h('div', 'knowledge-checks', h('div', 'stack', h('h2', '', 'Evidence checks'),
    h('p','',underway ? 'A code map update is ' + update.status + '. Check these counts again when it finishes.' :
      overdue || waiting ? 'Build the code map to check pending and active notes on the default branch.' :
      human ? 'Inspect stale and expired memories before renewing or revoking them.' :
      'Only active memories can reach a review. Project evidence is checked against the default branch.'),
    info && h('small', 'health-detail', fmt(info.evidencePaths) + (info.evidencePaths === 1 ? ' evidence path · ' : ' evidence paths · ') + fmt(info.shared) + (info.shared === 1 ? ' shared policy' : ' shared policies')),
    overdue && h('small', 'amber', fmt(info.verificationDue) +
      (info.verificationDue === 1 ? ' project note' : ' project notes') + ' last checked at least seven days ago.'),
    renewal && h('small', 'amber', fmt(info.expiringSoon) + (info.expiringSoon === 1 ? ' memory' : ' memories') + ' nearing expiry. Verify before reconfirming.')),
    underway ? anchor('reviews/' + encodeURIComponent(update.id),'View update','button','right') :
      runControl(ctx, project, true, overdue || waiting ? 'primary' : ''));
}

const decisionOrder = {stale:0,expired:1,pending:2,active:3};

export function memory(ctx, id) {
  const project = getProject(ctx, id);
  if (id && !project) return noProject('memory');
  const title = heading('Memory', 'Keep review context tied to current evidence.',
    project && projectSelector(ctx, project, 'memory'), project && !ctx.demo && button('Add memory', () => addMemory(ctx, project), 'plus','primary'));
  if (!project) return [title, panel(null, null, empty('memory', 'Choose a repository first',
    'Each project keeps its own notes. You can also share policies across one organization’s installation.', connectButton(ctx)))];
  const entries = project.memories || [];
  // Reuse the server observation time and the chart's full timestamp
  // precision. A client clock change must not reorder the renewal queue.
  const observed = instant(project.memoryHealthAsOf);
  const expiries = new Map();
  for (const entry of entries) {
    const expiry = instant(entry.expiresAt);
    if (entry.status === 'active' && expiry !== null && (observed === null || expiry > observed)) expiries.set(entry,expiry);
  }
  function firstExpiry(a,b) {
    const left = expiries.get(a), right = expiries.get(b);
    if (left === right) return 0;
    return right === undefined || (left !== undefined && left < right) ? -1 : 1;
  }
  const counts = Object.fromEntries(Object.keys(statuses).map(key => [key,entries.filter(e => e.status === key).length]));
  const list = h('div', {id:'memory-results'});
  const next = h('div','memory-next');
  const search = h('input', {type:'search', placeholder:'Search notes and paths', 'aria-label':'Search memory', value:ctx.view.query || ''});
  const controls = new Map();
  const status = select('Memory status', [['', 'All statuses'], ...Object.keys(statuses).map(key => [key, capitalize(key)])],
    ctx.view.status || '', filter);
  const order = select('Memory order', [['','Project notes first'],['expiry','Next active expiry'],['decision','Decisions first']],
    ctx.view.order || '', filter);
  const healthView = memoryHealth(ctx, project, {status, search, list, filter});
  // Keep reminders immediately visible. When there is nothing to act on,
  // start with the list and leave the time-window controls one click away.
  const timingCount = h('small','');
  const quiet = counts.active === entries.length && !project.memoryHealth?.verificationDue && !project.memoryHealth?.expiringSoon;
  let timing = healthView.element;
  if (timing && quiet) {
    timing = h('details',{class:'knowledge-timing',open:ctx.view.timingOpen,ontoggle:event => {
      if (event.currentTarget.isConnected) ctx.view.timingOpen = event.currentTarget.open;
    }},h('summary','','Expiry and confirmation filters',timingCount),timing);
  } else if (timing) ctx.view.timingOpen = true;
  function filter() {
    ctx.view.query = search.value;
    ctx.view.status = status.value;
    ctx.view.order = order.value;
    for (const [key,control] of controls) control.setAttribute('aria-pressed', String(key === status.value));
    const term = search.value.trim().toLowerCase();
    const byHealth = entries.filter(healthView.matches);
    timingCount.textContent = byHealth.length < entries.length ? ' · ' + fmt(byHealth.length) + ' of ' + fmt(entries.length) + ' selected' : '';
    const filtered = byHealth.filter(e => (!status.value || e.status === status.value) &&
      [e.text, ...(e.paths || [])].join(' ').toLowerCase().includes(term));
    if (order.value === 'expiry') filtered.sort(firstExpiry);
    if (order.value === 'decision') filtered.sort((a,b) => decisionOrder[a.status] - decisionOrder[b.status] || firstExpiry(a,b));
    list.replaceChildren(filtered.length ? h('ul', 'memory-list', filtered.map(e => memoryRow(ctx, project, e))) :
      empty('search', 'No matching memories', 'Try another status or search term.'));
    const upcoming = filtered.reduce((best,e) => firstExpiry(e,best) < 0 ? e : best,null);
    next.hidden = !upcoming;
    next.replaceChildren();
    if (upcoming) {
      const row = list.querySelectorAll('.memory-entry')[filtered.indexOf(upcoming)];
      const inspect = button('Inspect next expiry',() => {
        const details = row.querySelector('details');
        details.open = true;
        row.scrollIntoView({block:'nearest'});
        details.querySelector('summary').focus({preventScroll:true});
      },'down','small quiet');
      inspect.setAttribute('aria-controls',list.id);
      const scope = upcoming.org ? 'Organization policy' : 'Project note';
      next.append(h('span','inline',icon('calendar',15), (filtered.length < entries.length ? 'In results · ' : '') +
        scope + ' expires ' + date(upcoming.expiresAt)),inspect);
    }
    healthView.sync(filtered.length);
  }
  search.addEventListener('input', filter);
  filter();
  const summary = h('section',{class:'panel knowledge-memory','aria-label':'Project memory overview'},
    health(ctx,project,counts),
    entries.length > 0 && h('div', {class:'status-filters',role:'group','aria-label':'Filter by status'},
      Object.keys(statuses).map(key => {
        const control = button([h('span', 'dot ' + statuses[key]), capitalize(key), h('strong', '', fmt(counts[key]))],
          () => {status.value = status.value === key ? '' : key; filter();}, null, 'status-filter');
        controls.set(key,control);
        control.setAttribute('aria-pressed', String(key === status.value));
        return control;
      })),
    next, timing);
  return [title, (entries.length > 0 || project.memoryHealth?.verificationDue || project.memoryHealth?.expiringSoon) ? summary : null,
    entries.length ? h('section',{class:'panel knowledge-list','aria-label':'Saved memories'}, h('div', 'filters', search, status,order),list) :
      panel(null, null, empty('memory', 'No memories yet',
        'Add a project note with supporting files, or share a time-limited policy with this installation.'))
  ];
}

const nameOf = path => path.split('/').at(-1);
const shorten = (path, limit) => path.length > limit ? '…' + path.slice(1-limit) : path;
const shown = 5;

// Draw the actual one-hop neighborhood, oriented consumer → dependency.
// The lower list keeps every sampled edge reachable even at high fan-out.
function neighborhood(file, incoming, outgoing, kind, choose) {
  const neighbors = list => [...new Set(list)].slice(0, shown);
  const before = neighbors(incoming.map(link => link.from));
  const after = neighbors(outgoing.map(link => link.to));
  const rows = Math.max(2, before.length, after.length);
  const height = rows * 56 + 54;
  const mid = 32 + rows * 28;
  const node = (x,y,path,center,width = 178) => {
    const choosePath = () => choose(path);
    const controls = center ? {} : {role:'button', tabindex:0, 'aria-label':'Inspect ' + path};
    const g = svg('g', {class:'file-node ' + kind(path) + (center ? ' selected' : ''), ...controls, transform:'translate(' + x + ' ' + y + ')'},
      svg('title', {}, path),
      svg('rect', {x:-width/2,y:-19,width,height:38,rx:7}),
      svg('circle', {cx:15-width/2, cy:0, r:3.5}),
      svg('text', {x:26-width/2, y:4}, shorten(nameOf(path), Math.floor((width-37)/7.3))));
    if (!center) {
      g.addEventListener('click', choosePath);
      g.addEventListener('keydown', event => {
        if (['Enter',' '].includes(event.key)) { event.preventDefault(); choosePath(); }
      });
    }
    return g;
  };
  const lines = [], nodes = [];
  for (const [items, left] of [[before,true],[after,false]]) items.forEach((path, index) => {
    const y = mid + (index - (items.length-1)/2)*56;
    const [x1,y1,x2,y2] = left ? [189,y,281,mid] : [459,mid,551,y];
    lines.push(svg('path', {class:'edge', d:'M' + x1 + ' ' + y1 + ' C' + (x1+44) + ' ' + y1 + ' ' + (x2-44) + ' ' + y2 + ' ' + x2 + ' ' + y2}),
      svg('path', {class:'arrow-tip', d:'M' + (x2-8) + ' ' + (y2-4) + ' l8 4 -8 4z'}));
    nodes.push(node(left ? 100 : 640, y, path, false));
  });
  const group = {role:'group', 'aria-label':'Direct connections of ' + file};
  const wide = svg('svg', {class:'wide-graph', viewBox:'0 0 740 ' + height, ...group},
    svg('text',{x:100,y:20}, 'Callers'), svg('text',{x:370,y:20}, 'Selected file'), svg('text',{x:640,y:20}, 'Dependencies'),
    lines, nodes, node(370,mid,file,true));

  // Narrow panes route both groups through a central vertical channel.
  // This keeps the selected node and labels visible without sideways scrolling.
  const topRows = Math.ceil(before.length/2);
  const bottomRows = Math.ceil(after.length/2);
  const center = topRows * 47 + (topRows ? 68 : 28);
  const size = center + (bottomRows ? 83 + bottomRows*47 : 28);
  const compact = svg('svg', {class:'compact-graph', viewBox:'0 0 364 ' + size, ...group});
  const level = (paths, direction) => {
    if (!paths.length) return;
    const up = direction < 0;
    const first = up ? 48 : center + 78;
    const last = first + (Math.ceil(paths.length/2)-1)*47;
    compact.append(svg('text', {x:182, y:up ? 17 : last + 40}, up ? 'Callers' : 'Dependencies'),
      svg('path',{class:'edge', d:'M182 ' + center + ' V' + (up ? first : last)}));
    if (up) compact.append(svg('path',{class:'arrow-tip',d:'M178 ' + (center-27) + ' l4 8 4 -8z'}));
    paths.forEach((path,i) => {
      const right = i % 2;
      const y = first + Math.floor(i/2)*47;
      const single = paths.length === 1;
      const x = single ? 182 : right ? 280 : 84;
      if (!single) {
        compact.append(svg('path',{class:'edge', d:'M182 ' + y + ' H' + x}));
        if (!up) compact.append(svg('path',{class:'arrow-tip',d:'M' + (right ? 193 : 171) + ' ' + (y-4) +
          (right ? 'l8 4 -8 4z' : 'l-8 4 8 4z')}));
      } else if (!up) compact.append(svg('path',{class:'arrow-tip',d:'M178 ' + (y-27) + 'l4 8 4 -8z'}));
      compact.append(node(x, y, path, false, 158));
    });
  };
  level(before,-1);
  level(after,1);
  compact.append(node(182, center, file, true, 204));
  return h('div', 'graph-scroll', wide, compact);
}

// A file may use the same dependency in more than one way. Count the file
// once and retain the kinds of connection alongside the complete path.
function neighbors(name, links, side, option, indexed) {
  const files = new Map();
  for (const link of links) {
    if (!files.has(link[side])) files.set(link[side],new Set());
    if (link.kind) files.get(link[side]).add(link.kind === 'candidate' ? 'tentative Go import' : link.kind);
  }
  const items = [...files].map(([path,kinds]) => h('li','',option(path),h('small','',[...kinds].join(', '))));
  return h('section',{'aria-label':name},
    h('h4','',name + ' · ' + fmt(files.size)),
    files.size ? h('ul','',items.slice(0,shown)) : muted(indexed ? 'None returned' : 'None in this sample'),
    items.length > shown && h('details','',
      h('summary','',fmt(items.length - shown) + ' more ' + name.toLowerCase()),
      h('ul','',items.slice(shown))));
}

function mapSample(report) {
  const changed = new Set(report.changed_paths || []);
  const impacted = new Set(report.impacted_paths || []);
  const links = report.links || [];
  const tests = [...new Set(report.test_paths || [])];
  const paths = [...new Set([...changed, ...impacted, ...(report.paths || []), ...tests, ...links.flatMap(link => [link.from,link.to])])];
  return {changed, impacted, links, tests, paths};
}

function explorer(ctx, project, report, canSearch, {changed, impacted, links, tests, paths}) {
  if (!paths.length && !canSearch) return empty('map','No files in the sample','This report did not return any file paths or links.');
  const previous = ctx.view.mapPosition;
  if (previous?.id !== project.id || previous?.base !== report.base || previous?.head !== report.head ||
      previous?.canSearch !== canSearch) {
    ctx.view.mapPosition = {id:project.id,base:report.base,head:report.head,canSearch,trail:[],group:''};
    delete ctx.view.trace;
    delete ctx.view.lookup;
    delete ctx.view.query;
    delete ctx.view.node;
  }
  const position = ctx.view.mapPosition;
  const groups = new Map([['',paths],['changed',[...changed]],['impacted',[...impacted]],['tests',tests]]);
  const names = {'':'All paths',changed:'Changed',impacted:'Impacted',tests:'Test paths'};
  const group = select('File group', [...groups].filter(([,items]) => items.length)
    .map(([key,items]) => [key,names[key] + ' · ' + fmt(items.length)]),position.group,() => {
      position.group = group.value;
      search.value = '';
      filter();
    });
  const kind = path => changed.has(path) ? 'changed' : impacted.has(path) ? 'impacted' : 'indexed';
  const search = h('input', {type:'search', 'aria-label':'Find file', placeholder:'Find a path…', value:ctx.view.query || '',
    autocomplete:'off',spellcheck:'false'});
  const files = h('div', 'map-files');
  const detail = h('div', 'map-inspector');
  const status = h('small', {role:'status'});
  const submit = button('Search full index', () => lookup(search.value), 'search','small');
  const reset = button('Show sample', () => {search.value = ''; filter();}, null,'quiet small');
  let seq = 0, cached = null, trace = null, stale = false;
  const markStale = () => {
    stale = submit.disabled = true;
    delete ctx.view.trace;
    delete ctx.view.lookup;
    position.trail.length = 0;
    detail.querySelectorAll('.map-navigation button').forEach(el => el.disabled = true);
    if (cached) {
      // A failed consistency check invalidates indexed links, including
      // those available through Back. Keep the original sample usable.
      cached = null;
      search.value = ctx.view.query = '';
      group.value = position.group = '';
      inspect(paths.includes(ctx.view.node) ? ctx.view.node : paths[0]);
      status.textContent = 'The index changed or is unavailable. Refresh before searching.';
    }
  };
  const pathOption = path => h('button', {type:'button', title:path, class:'file-option',
    'aria-pressed':String(path === ctx.view.node), onclick:() => choose(path)},
    h('span', 'dot ' + kind(path)), h('span', '', wrapPath(path)));

  function sample() {
    const term = search.value.trim().toLowerCase();
    return (groups.get(group.value) || paths).filter(path => path.toLowerCase().includes(term));
  }

  // Backtracking uses only responses already obtained for this project
  // and this pair of revisions. It never sends another search or trace.
  function remember() {
    if (!ctx.view.node || stale) return;
    position.trail.push({path:ctx.view.node,query:search.value,group:group.value,cached});
    if (position.trail.length > 16) position.trail.shift();
  }

  function back() {
    if (stale || !files.isConnected || !position.trail.length) return;
    const prior = position.trail.pop();
    search.value = ctx.view.query = prior.query;
    group.value = position.group = prior.group;
    cached = ctx.view.lookup = prior.cached;
    inspect(prior.path);
    detail.querySelector('h3')?.focus({preventScroll:true});
  }

  function showFiles() {
    const filtered = cached ? cached.matches || [] : sample();
    const top = files.scrollTop;
    files.replaceChildren(...filtered.map(pathOption));
    files.scrollTop = top;
    if (!filtered.length) files.append(h('small', '', cached ? 'No matching paths.' : 'No matches in the sample.'));
    reset.hidden = !cached;
    group.hidden = Boolean(cached);
    status.textContent = cached ? 'Index · ' + fmt(filtered.length) + ' of ' + fmt(cached.total) + ' matches' :
      'Sample · ' + fmt(filtered.length) + (filtered.length === 1 ? ' file' : ' files');
  }

  function filter() {
    ctx.view.query = search.value;
    cached = ctx.view.lookup = null;
    files.scrollTop = 0;
    inspect(sample()[0]);
  }

  async function lookup(query, mode = 'search') {
    if (!query || !canSearch || !files.isConnected || stale) return;
    if (numBytes(query) > 320) {
      status.textContent = 'Use a query up to 320 bytes.';
      return;
    }
    const current = ++seq;
    // An exact lookup changes the focus asynchronously. Retire any trace
    // controls immediately so late responses cannot act on the old file.
    trace?.remove();
    delete ctx.view.trace;
    status.textContent = 'Searching…';
    submit.disabled = true;
    const load = detail.querySelector('.map-load');
    if (load) load.disabled = true;
    try {
      const result = await ctx.get('projects/' + encodeURIComponent(project.id) + '/map?' + new URLSearchParams({q:query}));
      if (current !== seq || !files.isConnected) return;
      if (result.base !== report.base || (mode !== 'search' && result.focus !== query)) {
        markStale();
        status.textContent = 'The map changed. Refresh before searching.';
        return;
      }
      if (mode === 'neighbor' && cached) {
        result.matches = cached.matches;
        result.total = cached.total;
      }
      if (mode !== 'search') remember();
      cached = ctx.view.lookup = result;
      if (mode === 'center') search.value = ctx.view.query = query;
      inspect(result.focus);
      if (mode === 'center') detail.querySelector('h3')?.focus();
    } catch (err) {
      if (current === seq && files.isConnected) {
        if (err.status === 409) markStale();
        if (current === seq) inspect(ctx.view.node);
        status.textContent = err.message;
      }
    }
  }

  function choose(path) {
    if (!files.isConnected || ctx.view.node === path) return;
    if (cached && !stale) return lookup(path,'neighbor');
    remember();
    if (!sample().includes(path)) {
      search.value = ctx.view.query = '';
      group.value = position.group = '';
    }
    cached = ctx.view.lookup = null;
    inspect(path);
  }

  function inspect(path) {
    seq++;
    submit.disabled = stale || !search.value.trim();
    if (path !== ctx.view.node) delete ctx.view.trace;
    ctx.view.node = path;
    const focused = detail.contains(document.activeElement);
    const selected = files.contains(document.activeElement);
    showFiles();
    if (!path) {
      detail.replaceChildren(empty('search', 'No matching file',
        canSearch && !cached ? 'Search the full index to include files beyond the sample.' : 'Try a different file or path.'));
      return;
    }
    const incoming = cached ? cached.incoming || [] : links.filter(link => link.to === path);
    const outgoing = cached ? cached.outgoing || [] : links.filter(link => link.from === path);
    const heading = h('h3', {tabindex:-1}, wrapPath(path));
    trace = canSearch ?
      stale ? note('The saved map changed. Refresh the console to trace files again.', 'amber') :
        traceExplorer(ctx, project, report, path, paths, next => lookup(next, 'center'), markStale) : null;
    const connected = incoming.length + outgoing.length > 0;
    const navigation = h('div','map-navigation',
      position.trail.length > 0 && button('Previous file',back,'left','small quiet'),
      h('small','',cached ? 'Saved index' : 'Sampled links'),
      canSearch && !cached && !stale && button('Load indexed links',() => lookup(path,'center'),'search','small map-load'));
    detail.replaceChildren(h('div', 'inspector-title', heading, badge(capitalize(kind(path)), kind(path))),
      navigation,
      cached?.truncated || cached?.partial ? note('Some files or links are omitted. Verify in source.', 'amber') : '',
      connected ? neighborhood(path, incoming, outgoing, kind, choose) :
        h('p', 'panel-copy', cached ? 'No direct links returned for this file.' : 'No direct links to this file in the sample.'),
      connected && h('div', 'edge-lists',
        neighbors('Direct callers',incoming,'from',pathOption,cached),
        neighbors('Dependencies',outgoing,'to',pathOption,cached)),
      trace ?? '',
      !ctx.demo && !changed.has(path) ? button('Add memory for file', () => addMemory(ctx, project, path), 'plus', 'small') : '');
    if (focused) heading.focus({preventScroll:true});
    if (selected) files.querySelector('[aria-pressed=true]')?.focus({preventScroll:true});
  }

  search.addEventListener('input', filter);
  search.addEventListener('keydown', event => {
    if (event.key === 'Enter' && canSearch && !submit.disabled) {
      event.preventDefault();
      lookup(search.value);
    }
  });
  submit.disabled = !search.value.trim();
  if (canSearch && ctx.view.lookup?.base === report.base) cached = ctx.view.lookup;
  const candidates = sample();
  const first = !group.value && !search.value && !changed.size ? links[0]?.from : null;
  inspect(cached ? cached.focus : candidates.includes(ctx.view.node) ? ctx.view.node : first || candidates[0]);
  return [tests.length > 0 && h('details', 'guide test-hints',
    h('summary', '', 'Suggested tests · ' + fmt(tests.length)),
    h('small', '', 'Ranked by static connections to the change. Listing a test does not mean it ran.'),
    h('div', 'test-options', tests.map(path => button(path, () => {
      remember();
      search.value = '';
      ctx.view.query = '';
      position.group = group.value = 'tests';
      cached = ctx.view.lookup = null;
      inspect(path);
      detail.scrollIntoView({block:'nearest'});
      detail.querySelector('h3')?.focus({preventScroll:true});
    }, 'file', 'small')))),
    h('div', 'map-layout', h('div', 'map-browser', group.options.length > 1 && group,search,
      canSearch && h('div', 'map-search', submit, reset), status, files), detail)];
}

function latestUpdate(ctx, project) {
  return ctx.runs.find(r => r.projectId === project.id && r.number === 0);
}

function mapUpdate(ctx, project) {
  const build = latestUpdate(ctx, project);
  if (!build) return null;
  const pending = build.status === 'queued' || build.status === 'running';
  const finished = instant(build.finishedAt), saved = instant(project.mapAt);
  const failed = build.status === 'failed' && (!project.map || (finished !== null && saved !== null && finished > saved));
  if (!pending && !failed) return null;
  return h('div','map-update',h('span','inline',icon(failed ? 'warning' : 'clock',15),
    failed ? 'The last update failed.' : 'A map update is ' + build.status + '.',
    project.map && ' Showing the previous snapshot.'),
    anchor('reviews/' + encodeURIComponent(build.id),'View update','text-link','right'));
}

const impactMap = (report, run) => Boolean(run?.number || report.pr_index || report.head && report.head !== report.base);
const quantity = (n, noun) => fmt(n) + ' ' + noun + (n === 1 ? '' : 's');

function snapshot(ctx, project, run, report, sample) {
  const impact = impactMap(report, run);
  const finished = instant(run?.finishedAt) !== null;
  const stamp = run ? (finished ? run.finishedAt : run.createdAt) : project.mapAt;
  const index = report.pr_index;
  const metrics = impact ?
    [['Changed files',report.changed],['Impacted files',report.impacted],['Base files',report.files],['Base links',report.edges]] :
    [['Indexed files',report.files],['Links',report.edges],['Reused files',report.reused],['Parsed files',report.parsed]];
  const stats = metrics.filter(([,n]) => Number.isFinite(n));
  return h('section',{class:'panel knowledge-snapshot','aria-label':'Map snapshot'},
    h('div','map-meta',
      h('span','inline',icon('branch',15),run ? 'Run snapshot' : h('bdi','',project.branch || 'Default branch')),
      report.base && h('span','inline','Base ',hash(report.base)),
      report.head && h('span','inline','Head ',hash(report.head)),
      h('span','inline',icon('clock',15),instant(stamp) !== null ? [run ? (finished ? 'Finished ' : 'Created ') : 'Updated ',relative(stamp)] : 'Update time unavailable'),
      run && project.map && anchor('map/' + encodeURIComponent(project.id),'Saved branch map','text-link','map')),
    stats.length > 0 && h('dl','map-statistics',stats.map(([label,n]) => h('div','',h('dt','',label),h('dd','',fmt(n))))),
    impact && h('p','map-scope',
      index && h('strong','',index.overlay ? 'Base with PR changes' : 'PR head index',
        ' · ',quantity(index.files,'file'),' · ',quantity(index.edges,'link'),'. '),
      Number.isFinite(report.head_parsed) && quantity(report.head_parsed,'file') + ' newly parsed at the head. ',
      'Saved impact sample · ',quantity(sample.links.length,'link'),' · ',quantity(sample.paths.length,'path'),'. ',
      'Links can come from either side of the change. Impact includes callers up to three links away.'),
    !run && mapUpdate(ctx,project));
}

function mapScope(report, run, canSearch, sample) {
  const {skipped, parse_gaps: gaps, resolution_gap: unresolved, candidate_links: candidates, unresolved_imports: imports} = report;
  const loss = skipped > 0 || gaps > 0 || unresolved;
  const partial = report.partial || loss;
  const impact = impactMap(report, run);
  const paths = sample.paths.length, links = sample.links.length;
  // Older reports also set truncated for index loss. Impact samples combine
  // two revisions and cannot be measured against either revision's totals.
  const sampled = report.truncated && (!partial || (!impact && (paths < report.files || links < report.edges)));
  if (!partial && !sampled && !(candidates > 0 || imports > 0)) return null;
  const counts = !impact && Number.isSafeInteger(report.files) && Number.isSafeInteger(report.edges) &&
    paths <= report.files && links <= report.edges;
  return note([
    partial && 'The dependency index is partial. ',
    skipped > 0 && 'Indexing skipped ' + quantity(skipped,'file') + '. ',
    gaps > 0 && quantity(gaps,'file') + (gaps === 1 ? ' was' : ' were') + ' only partly parsed. ',
    unresolved && 'Ambiguous references or graph limits prevented some links from being resolved. ',
    partial && !loss && 'Some connections may be missing. ',
    impact && loss && 'Gaps can come from either revision. ',
    partial && 'Check important connections in the source. ',
    candidates > 0 && (impact ? 'PR head · ' : '') + quantity(candidates,'tentative Go link') +
      '. External imports matched multiple targets. ',
    imports > 0 && (impact ? 'PR head · ' : '') + quantity(imports,'Go import') +
      ' had no matching package in the same module. Argus made no links to sibling copies. ',
    sampled && (impact ? 'The impact view shows a sample of the change. ' : [
      'This saved map shows a sample. ',
      counts && fmt(paths) + ' of ' + quantity(report.files,'path') + ' and ' +
        fmt(links) + ' of ' + quantity(report.edges,'link') + ' shown. ',
      canSearch && 'Enter a path and choose Search full index to look beyond the sample. '
    ]),
    run?.number > 0 && anchor('reviews/' + encodeURIComponent(run.id), 'View PR review progress', 'text-link', 'right')
  ], partial ? 'amber' : 'blue');
}

export function codeMap(ctx, id) {
  const run = id.startsWith('run:') ? ctx.runs.find(item => item.id === id.slice(4)) : null;
  if (id.startsWith('run:') && !run?.map) return [anchor('reviews', 'All runs', 'back','left'),
    empty('map','Map unavailable','That run has no map in the selected organization.')];
  const project = run ? ctx.projects.find(p => p.id === run.projectId) : getProject(ctx, id);
  if (id && !project) return noProject('map');
  const report = run?.map || project?.map;
  const title = heading(run ? 'Impact map' : 'Code map',
    run ? run.repo + (run.number ? ' #' + run.number : ' · Default branch') : 'Follow a file’s callers and dependencies on the default branch.',
    project && !run && projectSelector(ctx, project, 'map'),
    project && !run && report && (ctx.system.repositoryScan || ctx.demo) &&
      anchor('scan/' + encodeURIComponent(project.id), 'Repository scan', 'button', 'scan'),
    project && !run && runControl(ctx, project, true));
  if (!project) return [title, panel(null, null, empty('map','Add a project to build its map',
    'Index a default branch once and reuse unchanged files across review runs.', connectButton(ctx)))];
  if (!report) return [title, panel(null,null,empty('map','No code map yet',
    'Build a map of ' + project.branch + ' to trace dependencies and check memory evidence. Future scans reuse unchanged files.'),
    mapUpdate(ctx,project))];
  const types = Object.entries(report.languages || {}).sort((a,b) => b[1]-a[1]);
  const sample = mapSample(report);
  const canSearch = Boolean(!ctx.demo && !run && !ctx.failure && report.base && !impactMap(report,run));
  return [
    run && anchor('reviews/' + encodeURIComponent(run.id), 'Back to run', 'back', 'left'), title,
    snapshot(ctx,project,run,report,sample),
    activityScene(run || {id:project.id,map:report},true),
    mapScope(report,run,canSearch,sample),
    h('section','panel knowledge-explorer',
      h('div','panel-top',h('h2','','File explorer'),
        h('div','inline',report.changed_paths?.length > 0 && badge('Changed','changed'),
          report.impacted_paths?.length > 0 && badge('Impacted','impacted'),badge('Indexed','indexed'))),
      explorer(ctx,project,report,canSearch,sample),
      h('p', 'panel-copy', 'Arrows point from callers to dependencies. The diagram shows up to five files per side.')),
    types.length > 0 && h('details','panel knowledge-languages',h('summary','',run?.number ? 'Base languages · ' : 'Languages · ',fmt(types.length)),
      h('div', 'language-list', types.map(([language, count]) =>
        h('div', 'inline', h('strong', '', language), muted(fmt(count))))))];
}
