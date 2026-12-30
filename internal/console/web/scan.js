import {h, icon, anchor, button, heading, panel, badge, empty, note, field, select, hash, relative, fmt} from './ui.js';
import {connectButton, runControl, projectSelector} from './projects.js';
import {sampleScan} from './sample.js';
import {changePlan, fileOrder, planExport, sharedWithoutTest} from './scanplan.js';

const count = (n,word,plural=word+'s')=>fmt(n)+' '+(n===1?word:plural);
const pageSize = 12;
const selectionLimit = 32;
const steps = depth=>count(depth,'link');
const options = (name, items, value, change)=>field(name,select(name,items,String(value),e=>change(e.target.value)));

function saveJSON(data, name) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(data,null,2)+'\n'],{type:'application/json'}));
  const link = h('a',{href:url,download:name});
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(()=>URL.revokeObjectURL(url),30000);
}

function fileLink(project, base, name) {
  const text = h('code','scan-path',name);
  if (!/^[a-z0-9_-]+\/[a-z0-9_.-]+$/i.test(project.repo) || ['.','..'].includes(project.repo.split('/')[1]) ||
      !/^[a-f0-9]{40}([a-f0-9]{24})?$/i.test(base) || name.split('/').some(part=>!part || part==='.' || part==='..')) return text;
  const url = 'https://github.com/'+project.repo+'/blob/'+base+'/'+name.split('/').map(encodeURIComponent).join('/');
  return h('a',{href:url,target:'_blank',rel:'noopener noreferrer',class:'scan-link',title:'View this revision on GitHub'},
    text,icon('external',13));
}

export function repositoryScan(ctx,id) {
  const project = id ? ctx.projects.find(p=>p.id===id) : ctx.projects[0];
  const title = heading('Repository scan','Plan a change and find maintenance work across the saved default branch.',
    project && projectSelector(ctx,project,'scan'));
  if (!project) return [title,panel(null,null,id ?
    empty('projects','Project unavailable','Choose a project in the current organization.',anchor('scan','Choose project','button')) :
    empty('scan','Connect a repository','Build a code map and explore its files before opening a pull request.',connectButton(ctx)))];
  const map = project.map;
  const codeMap = anchor('map/'+encodeURIComponent(project.id),'Code map','button','map');
  const updating = ctx.runs.find(r=>r.projectId===project.id && !r.number && ['running','queued'].includes(r.status));
  const rebuild = updating ? anchor('reviews/'+encodeURIComponent(updating.id),'View map update','button','right') :
    runControl(ctx,project,true,map?.base?'':'primary');
  if (!map?.base || map.head) return [title,panel(null,null,empty('map',updating?'Building the default branch map':'Build a code map first',
    'Argus needs a map of '+project.branch+' to check test links, circular imports and identical files. This uses no model credits.',rebuild,codeMap))];
  if (!ctx.demo && !ctx.system.repositoryScan) return [title,note('This server does not support repository scans. Update Argus and reload the console.','amber')];
  const revision = h('div','scan-revision',
    h('div','inline',icon('scan'),h('strong','',project.branch),hash(map.base),project.mapAt && relative(project.mapAt),
      h('span','muted','· No model credits')),
    h('div','actions',codeMap,rebuild));
  const key = JSON.stringify([project.id,project.repo,project.private,project.branch,project.policyRevision,map.base,project.mapAt,ctx.sessionEpoch,ctx.demo]);
  if (ctx.failure || ctx.view.scan?.key!==key) {
    ctx.view.scan?.cancel.abort();
    delete ctx.view.scan;
  }
  if (ctx.failure) return [title,revision,note('Reconnect to Argus to read the saved code map.','amber')];
  // Reuse the view across unrelated dashboard refreshes. Never reattach a
  // result after a change of session, project, revision or fixture policy.
  if (!ctx.view.scan) {
    const host = h('div','scan-host');
    const state = ctx.view.scan = {key,host,cancel:new AbortController()};
    async function load() {
      if (!host.isConnected) return;
      host.replaceChildren(h('p',{role:'status',class:'scan-revision'},'Reading the saved code map…'));
      try {
        const report = ctx.demo ? sampleScan(map.base) : await ctx.post('projects/'+encodeURIComponent(project.id)+'/map/scan',
          {base:map.base,policyRevision:project.policyRevision},state.cancel.signal);
        if (!host.isConnected || ctx.view.scan!==state) return;
        if (report?.base!==map.base) throw new Error('This report belongs to a different revision. Refresh the page.');
        host.replaceChildren(scanReport(project,report,ctx.demo));
      } catch (err) {
        if (!host.isConnected || ctx.view.scan!==state) return;
        host.replaceChildren(h('div',{role:'alert'},note(err.message,'amber')),
          h('div','actions',button('Try scan again',load,'refresh'),button('Refresh project',()=>ctx.refreshState(),'projects')));
      }
    }
    queueMicrotask(load);
  }
  return [title,revision,ctx.view.scan.host];
}

function scanReport(project,report,demo) {
  const {files,cycles,copies}=report;
  const order=fileOrder(files);
  const link=id=>fileLink(project,report.base,files[id].path);
  const stem='argus-'+report.base.slice(0,12);
  const saveReport=()=>saveJSON({version:1,repository:project.repo,branch:project.branch,...report},stem+'-scan.json');
  const limits = h('details','scan-limits',
    h('summary','',count(files.length,'file')+' scanned · '+count(report.tests,'test file')+' · '+count(report.links,'link')),
    h('p','',fmt(report.indexed)+' indexed entries. '+fmt(report.excluded)+' left out of this scan by file type or path filters. '+
      fmt(report.skipped)+' skipped while building the map. '+fmt(report.unresolved)+' unresolved imports on the map.'),
    h('p','','Argus follows static imports and symbol uses. Dynamic calls, unsupported languages and external tests can be absent. '+
      'Test links suggest what to run. They cannot measure coverage. No code runs or goes to a model.'),
    h('p','','The JSON report includes file paths and relationships for this revision. Keep it with the project.'));
  const intro=h('div','scan-summary',limits,!demo && button('Download JSON',saveReport,'download','small'));
  const gaps=[
    report.skipped && count(report.skipped,'skipped entry','skipped entries'),
    report.unresolved && count(report.unresolved,'unresolved import'),
    report.tentative && count(report.tentative,'tentative link')+' omitted',
    report.parseGaps && count(report.parseGaps,'partly parsed file')
  ].filter(Boolean);
  const warning=report.partial || gaps.length ?
    note('Some connections may be missing. '+(gaps.length ? gaps.join(', ')+'. ' : '')+
      'Check the source before ruling out an impact.','amber') : null;
  if (!files.length) return h('div','scan-body',intro,warning,
    panel(null,null,empty('file','No eligible source files','Check the supported file types and path exclusions for this project.')));
  const selected=new Set();
  const windows=new Map();
  let depth=3, minimum=3, section='files', page=0, kind='all', query='', results, plan;
  const cards=h('div',{class:'scan-cards',role:'group','aria-label':'Explore scan results'});
  const search=h('input',{type:'search',placeholder:'Filter by path','aria-label':'Filter by path',autocomplete:'off',oninput:()=>{
    query=search.value.trim().toLowerCase();page=0;windows.clear();renderList();
  }});
  const filters=h('div','scan-filters');
  const explanation=h('p','scan-description');
  const planBar=h('div','scan-plan-bar');
  const status=h('div',{role:'status',class:'scan-status'});
  const rows=h('div','scan-rows');
  const pager=h('div','scan-pager');
  const body=h('div','scan-body',intro,warning,cards,h('section',{class:'panel scan-results','aria-label':'Scan results'},
    planBar,explanation,h('div','scan-tools',field('Find a file',search),filters),status,rows,pager));

  function redraw() {
    const focus=document.activeElement;
    const label=focus?.getAttribute('aria-label');
    plan=changePlan(files,selected,depth);
    const leads=order.filter(i=>sharedWithoutTest(files[i],depth,minimum));
    const categories=[
      ['files','All files',order,'Select files to see the tests and callers that could be affected. Files with the most direct callers come first.'],
      ['leads','Check tests',leads,'Shared files with no test linked within '+steps(depth)+'. Check for coverage outside the map before writing a test.'],
      ['cycles','Import loops',cycles,'Each group contains files that can reach each other through imports. The example follows one real route back to its start.'],
      ['copies','Identical files',copies,'Each group has identical contents and at least 256 bytes per file. Check whether the copies need to change together.'],
      ['plan','Change plan',[...plan.tests,...plan.callers],'Tests come first. Follow the arrows from each dependent back to a selected file. Run the relevant tests and check callers for behavior changes.']
    ];
    cards.replaceChildren(...categories.map(([key,name,items])=>h('button',{
      type:'button','aria-pressed':String(key===section),'aria-label':name,disabled:key==='plan' && !selected.size,
      onclick:()=>{section=key;kind='all';page=0;query='';search.value='';redraw();}
    },h('span','',name),h('strong','',fmt(items.length)),key==='plan' && h('small','',count(plan.tests.length,'test')))));
    const current=categories.find(([key])=>key===section);
    results=current[2];
    explanation.textContent=current[3];
    const update=fn=>value=>{fn(value);page=0;redraw();};
    const controls=[
      ['files','plan'].includes(section) && options('Show',[['all','All files'],['source','Source only'],['tests','Tests only']],kind,update(v=>kind=v)),
      section==='leads' && options('Minimum callers',[1,2,3,5,10,20].map(n=>[String(n),String(n)]),minimum,update(v=>minimum=Number(v))),
      ['leads','plan'].includes(section) && options('Search depth',[1,2,3,4,5,6].map(n=>[String(n),steps(n)]),depth,update(v=>depth=Number(v)))
    ];
    filters.replaceChildren(...controls.filter(Boolean));
    renderSelection();
    renderList();
    if (label && !focus.isConnected) {
      const el=[...body.querySelectorAll('[aria-label]')].find(el=>el.getAttribute('aria-label')===label);
      if (el && !el.disabled) el.focus({preventScroll:true});
      else cards.querySelector('[aria-pressed=true]')?.focus({preventScroll:true});
    }
  }

  function remove(id) {
    selected.delete(id);
    if (!selected.size && section==='plan') {
      page=0;section='files';kind='all';query='';search.value='';
    }
    redraw();
  }
  function renderSelection() {
    planBar.hidden=!selected.size;
    if (!selected.size) {
      planBar.replaceChildren();
      return;
    }
    const show=()=>{
      page=0;section='plan';kind='all';query='';search.value='';redraw();
      cards.querySelector('[aria-pressed=true]').focus();
    };
    const clear=()=>{
      selected.clear();
      if (section==='plan') {section='files';kind='all';page=0;}
      redraw();
      cards.querySelector('[aria-pressed=true]').focus();
    };
    const savePlan=()=>saveJSON(planExport(project,report,selected,depth,plan),stem+'-plan.json');
    const summary=h('div','scan-selection',
      h('strong','',fmt(selected.size)+' selected'),
      h('span','',count(plan.tests.length,'test')+' · '+count(plan.callers.length,'caller')+' within '+steps(depth)),
      h('div','actions',section!=='plan' ? button('View plan',show,'arrow','small primary') :
        !demo && button('Download plan',savePlan,'download','small primary'),button('Clear',clear,'close','small quiet')));
    const picked=[...selected].map(i=>h('div','scan-pick',link(i),
      h('button',{type:'button',class:'icon-button','aria-label':'Remove '+files[i].path,onclick:()=>remove(i)},icon('close'))));
    const choices=h('div','scan-picked',picked);
    const expanded=planBar.querySelector('details')?.open;
    planBar.replaceChildren(summary,section==='plan' ? choices :
      h('details',{open:Boolean(expanded)},h('summary','','Selected files'),choices));
    if (selected.size>=selectionLimit) planBar.append(h('p',{role:'status'},'Plan limit reached. Remove a file to select another.'));
  }
  function checkbox(i) {
    return h('input',{type:'checkbox','aria-label':'Select '+files[i].path,
      checked:selected.has(i),disabled:!selected.has(i) && selected.size>=selectionLimit,
      onchange:event=>{
        if (!event.target.checked) remove(i);
        else if (selected.size<selectionLimit) {selected.add(i);redraw();}
      }});
  }
  function route(ids) {
    return h('ol',{'aria-label':'Dependency path',class:'scan-route'},ids.map((id,i)=>
      h('li','',i>0 && icon('arrow',14),link(id))));
  }
  function fileRow(i) {
    const f=files[i];
    if (section==='plan') {
      const chain=plan.routes.get(i);
      return h('article','scan-row scan-affected',h('div','inline',badge(f.test?'Test':'Caller',f.test?'indexed':'neutral'),
        h('small','',chain.length===1?'Selected test':steps(chain.length-1))),route(chain));
    }
    return h('article','scan-row scan-file',checkbox(i),h('div','scan-record',link(i),
      h('small','',count(f.consumers,'caller')+' · '+count(f.dependencies,'dependency','dependencies'))),
      f.test ? badge('Test','indexed') : h('span','scan-distance',
        f.testDistance ? 'Test in '+steps(f.testDistance) : 'No test link'));
  }
  function groupRow(item) {
    const ids=item.members || item;
    const loop=section==='cycles';
    // Each group has a separate window. A single component can span the
    // entire map. Show only one matching window at a time, even when open.
    const matches=query ? ids.filter(matchesPath) : ids;
    const content=h('div','scan-group-files');
    let at=windows.get(item) || 0;
    function members() {
      const pageRows=matches.slice(at,at+pageSize).map(i=>h('div','scan-member',checkbox(i),link(i)));
      const turn=delta=>{at+=delta;windows.set(item,at);members();content.focus({preventScroll:true});content.scrollIntoView({block:'nearest'});};
      content.tabIndex=-1;
      content.replaceChildren(...pageRows);
      if (matches.length>pageSize) content.append(h('div','scan-pager',
        at>0 && button('Previous files',()=>turn(-pageSize),'left','small'),
        h('span','',fmt(at+1)+'–'+fmt(Math.min(at+pageSize,matches.length))+' of '+fmt(matches.length)),
        at+pageSize<matches.length && button('Next files',()=>turn(pageSize),'right','small')));
    }
    members();
    const title=loop?'Loop through '+files[ids[0]].path:count(files[ids[0]].bytes,'byte')+' each';
    const preview=loop && item.route.length>9 ? item.route.slice(0,8) : item.route;
    return h('article','scan-row scan-group',
      h('div','inline',badge(count(ids.length,'file')),h('strong','',title)),
      loop && route(preview),
      loop && preview.length<item.route.length && h('small','',fmt(item.route.length-preview.length)+
        ' more steps in this route. The JSON report includes the complete loop.'),
      query && h('small','',count(matches.length,'matching path')+' in this group'),content);
  }
  const lower=files.map(f=>f.path.toLowerCase());
  const matchesPath=i=>lower[i].includes(query);
  function renderList() {
    const grouped=section==='cycles' || section==='copies';
    const found=results.filter(item=>{
      if (grouped) return !query || (item.members || item).some(matchesPath);
      if (kind!=='all' && Boolean(files[item].test)!==(kind==='tests')) return false;
      return !query || matchesPath(item);
    });
    const size=grouped?4:pageSize;
    const last=Math.max(0,Math.ceil(found.length/size)-1);
    page=Math.min(last,page);
    const start=page*size;
    const end=Math.min(start+size,found.length);
    const total=count(found.length,grouped?'group':'file');
    status.textContent=found.length>size ? fmt(start+1)+'–'+fmt(end)+' of '+total : total;
    const change=delta=>{
      page+=delta;renderList();status.focus({preventScroll:true});status.scrollIntoView({block:'nearest'});
    };
    status.tabIndex=-1;
    rows.replaceChildren(...found.slice(start,end).map(grouped?groupRow:fileRow));
    if (!found.length) {
      const reset=()=>{query='';search.value='';kind='all';page=0;redraw();search.focus();};
      const description={
        cycles:'No import loops appear in the scanned source files.',
        copies:'No identical source files meet the size threshold.',
        leads:'No files match these caller and test-link limits. Adjust the filters to check more files.',
        plan:'No linked callers or tests within '+steps(depth)+'. Try a wider search or check the source.'
      };
      rows.append(query || kind!=='all' ? empty('file','No matching paths','Try a different path or file type.',
        button('Reset filters',reset,'refresh','small')) : h('p','scan-description',description[section]));
    }
    pager.hidden=!last;
    pager.replaceChildren(...[page>0 && button('Previous',()=>change(-1),'left','small'),
      h('span','','Page '+fmt(page+1)+' of '+fmt(last+1)),page<last && button('Next',()=>change(1),'right','small')].filter(Boolean));
  }
  redraw();
  return body;
}
