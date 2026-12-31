import {h, icon, anchor, button, heading, panel, badge, empty, note, field, select, hash, relative, fmt, saveJSON} from './ui.js';
import {connectButton, runControl, projectSelector} from './projects.js';
import {sampleScan} from './sample.js';
import {localReport} from './localreport.js';
import {changePlan, fileOrder, nearestTest, planExport, sharedWithoutTest, testPriorities} from './scanplan.js';
import {coverageTools, missedSummary, recordedHits} from './scancoverage.js';
import {changeDetails, changeRows, changeSummary, scanChanges} from './scanchanges.js';
import {fileLink, historySuggestions, scanHistory} from './patterns.js';

const count = (n,word,plural=word+'s')=>fmt(n)+' '+(n===1?word:plural);
const pageSize = 12;
const selectionLimit = 32;
const steps = depth=>count(depth,'link');
const options = (name, items, value, change)=>field(name,select(name,items,String(value),e=>change(e.target.value)));

export function repositoryScan(ctx,id) {
  const project = id ? ctx.projects.find(p=>p.id===id) : ctx.projects[0];
  const title = heading('Repository scan','Plan a change or find where to add tests on the saved default branch.',
    project && projectSelector(ctx,project,'scan'));
  title.classList.add('scan-title');
  if (!project) return [title,panel(null,null,id ?
    empty('projects','Project unavailable','Choose a project in the current organization.',anchor('scan','Choose project','button')) :
    empty('scan','Connect a repository','Build a code map and explore its files before opening a pull request.',connectButton(ctx)))];
  const map = project.map;
  const codeMap = anchor('map/'+encodeURIComponent(project.id),'Code map','button','map');
  const updating = ctx.runs.find(r=>r.projectId===project.id && !r.number && ['running','queued'].includes(r.status));
  const rebuild = updating ? anchor('reviews/'+encodeURIComponent(updating.id),'View map update','button','right') :
    runControl(ctx,project,true,map?.base?'':'primary');
  if (!map?.base || map.head) return [title,panel(null,null,empty('map',updating?'Building the default branch map':'Build a code map first',
    'Argus needs a map of '+project.branch+' to check test links, circular imports and identical files. This uses no model credits.',rebuild,codeMap)),
    !ctx.demo && localReport('scan')];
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
        host.replaceChildren(scanReport(project,report,ctx.demo,ctx.example?.selection,state.cancel.signal));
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

function scanReport(project,report,demo,selection,signal) {
  const {files,cycles,copies}=report;
  const order=fileOrder(files);
  const link=id=>fileLink(demo?'':project.repo,report.base,files[id].path);
  const history=scanHistory(report);
  const changes=scanChanges(report,demo);
  const stem='argus-'+report.base.slice(0,12);
  const saveReport=()=>saveJSON({version:1,repository:project.repo,branch:project.branch,...report},stem+'-scan.json');
  const limits = h('details','scan-limits',
    h('summary','',count(files.length,'file')+' scanned · '+count(report.tests,'test file')+' · '+count(report.links,'link')),
    h('p','',fmt(report.indexed)+' indexed entries. '+fmt(report.excluded)+' left out of this scan by file type or path filters. '+
      fmt(report.skipped)+' skipped while building the map. '+fmt(report.unresolved)+' unresolved imports on the map.'),
    h('p','','Argus follows imports, code references, embedded files and Node.js script launches. It can miss dynamic calls and external tests. '+
      'Test links suggest what to run. They cannot measure coverage. No code runs or goes to a model.'),
    h('p','','Test priorities include files with at least three callers or three recent edits and no test within three links, '+
      'or only test paths through Go embedding. Files with no link come first. Local results put missed lines or blocks first.'),
    h('p','',history ? history.description+' Frequent edits come from the first-parent history of this revision.' :
      'No repeated edits are available for this map. A standalone refresh uses one revision. Run argus scan locally to check the available history.'),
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
    changes && changeSummary(changes),
    panel(null,null,empty('file','No eligible source files','Check the supported file types and path exclusions for this project.')));
  const selected=new Set();
  const windows=new Map();
  let depth=3, minimum=3, section='files', page=0, kind='all', query='', results, plan;
  let measurements, testList='ranked', priorities=testPriorities(report,history);
  if (demo && selection) {
    const index=files.findIndex(file=>file.path===selection);
    if (index>=0) { selected.add(index); section='plan'; }
  }
  const cards=h('div',{class:'scan-cards',role:'group','aria-label':'Explore scan results'});
  cards.classList.toggle('with-history',Boolean(history));
  const search=h('input',{type:'search',placeholder:'Filter by path','aria-label':'Filter by path',autocomplete:'off',oninput:()=>{
    query=search.value.trim().toLowerCase();page=0;windows.clear();renderList();
  }});
  const filters=h('div','scan-filters');
  const coverage=!demo && coverageTools(report,signal,result=>{
    measurements=result;
    priorities=testPriorities(report,history,measurements);
    testList='ranked';
    query=search.value='';
    page=0;
    windows.clear();
    redraw();
    if (coverage.host.hidden) search.focus();
  },()=>{
    section='leads';
    kind='all';
    testList='observed';
    query=search.value='';
    page=0;
    windows.clear();
    redraw();
    search.focus();
  });
  const explanation=h('p','scan-description');
  const planBar=h('div','scan-plan-bar');
  const status=h('div',{role:'status',class:'scan-status'});
  const rows=h('div','scan-rows');
  const pager=h('div','scan-pager');
  const suggestions=h('section',{class:'scan-hints','aria-label':'Related edits'});
  const body=h('div','scan-body',intro,warning,!demo && localReport('scan'),cards,h('section',{class:'panel scan-results','aria-label':'Scan results'},
    planBar,explanation,h('div','scan-tools',field('Find a file',search),filters),coverage?.host,status,rows,pager,suggestions));

  function redraw() {
    const focus=document.activeElement;
    const label=focus?.getAttribute('aria-label');
    plan=changePlan(files,selected,depth);
    plan.suggestions=historySuggestions(history,selected,plan);
    const extra=plan.suggestions.length;
    const custom=testList==='custom';
    const leads=custom ? order.filter(i=>sharedWithoutTest(files[i],depth,minimum)) :
      testList==='observed' ? measurements.observed : priorities;
    const priorityText=measurements?'Misses first. Then check shared or often edited files that lack results and have only distant, missing or packaging links.':
      'Check '+(history?'often edited or ':'')+'shared files with distant, missing or packaging-only test links.';
    const categories=[
      changes && ['changes','Compare scans',changes.groups.get(section==='changes'?kind:'all'),changes.description],
      ['files','All files',order,'Open a test link to see the path to a file. Select files to plan a change across their tests and callers.'],
      ['leads','Check tests',leads,custom?'Shared files with no test within '+steps(depth)+' or only Go embedding links. This filter uses the map alone.':
        testList==='observed'?'Test files ordered by how many source files they reached. Search either path. Counts can overlap.':priorityText],
      ['cycles','Import loops',cycles,'Each group contains files that can reach each other through imports. The example follows one real route back to its start.'],
      ['copies','Identical files',copies,'Each group has identical contents and at least 256 bytes per file. Check whether the copies need to change together.'],
      history && ['history','Often edited',history.order,history.description+
        ' These files changed at least three times. Select a file to check for related edits beyond its imports.'],
      ['plan','Change plan',[...plan.tests,...plan.callers],extra && !plan.tests.length && !plan.callers.length ?
        'No linked tests or callers within '+steps(depth)+'. Check files that changed together.' :
        'Follow each route back to a selected file. Run the relevant tests and check callers for behavior changes.']
    ].filter(Boolean);
    cards.replaceChildren(...categories.map(([key,name,items])=>{
      const attrs={
        type:'button','aria-pressed':String(key===section),'aria-label':name,disabled:key==='plan' && !selected.size,
        onclick:()=>{
          section=key;kind='all';page=0;query='';search.value='';redraw();
          if (matchMedia('(max-width:760px)').matches && rows.getBoundingClientRect().top>innerHeight-120) {
            cards.scrollIntoView({block:'start'});
          }
        }
      };
      if (key==='changes') return changeSummary(changes,attrs);
      return h('button',attrs,h('span','',name),h('strong','',fmt(items.length+(key==='plan'?extra:0))),
        key==='plan' && h('small','',extra ? fmt(extra)+' suggested' : count(plan.tests.length,'test')));
    }));
    const current=categories.find(([key])=>key===section);
    results=current[2];
    explanation.textContent=current[3];
    const update=fn=>value=>{fn(value);page=0;redraw();};
    const controls=[
      section==='changes' && options('Change',changes.filters,kind,update(v=>kind=v)),
      ['files','plan','history'].includes(section) && options('Show',[['all','All files'],['source','Source only'],['tests','Tests only']],kind,update(v=>kind=v)),
      section==='leads' && options('Test list',[['ranked','Priorities'],['custom','By callers'],
        ...(measurements?.observed.length?[['observed','Recorded tests']]:[])],testList,update(v=>testList=v)),
      section==='leads' && custom && options('Minimum callers',[1,2,3,5,10,20].map(n=>[String(n),String(n)]),minimum,update(v=>minimum=Number(v))),
      (section==='plan'|| section==='leads' && custom) && options('Search depth',[1,2,3,4,5,6].map(n=>[String(n),steps(n)]),depth,update(v=>depth=Number(v)))
    ];
    if (coverage) {
      coverage.host.hidden=!(section==='leads' && !custom || section==='files' && measurements);
      coverage.tests.hidden=!measurements?.observed.length || section==='leads' && testList==='observed';
    }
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
      h('span','',plan.suggestions.length && !plan.tests.length && !plan.callers.length ?
        count(plan.suggestions.length,'suggestion')+' from edit history' :
        count(plan.tests.length,'test')+' · '+count(plan.callers.length,'caller')+' within '+steps(depth)+
        (plan.suggestions.length?' · '+fmt(plan.suggestions.length)+' suggested':'')),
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
  function testLink(i) {
    const f=files[i];
    if (f.test) return [badge('Test','indexed')];
    if (!f.testDistance) return [h('small','muted','No test link')];
    const label=f.testViaEmbed?'Go embed only':f.testDistance===1?'Direct test':'Test in '+steps(f.testDistance);
    const panel=h('div',{id:'test-path-'+i,class:'scan-nearest',hidden:true});
    const toggle=h('button',{type:'button',class:'scan-distance','aria-expanded':'false',
      'aria-controls':panel.id,'aria-label':label+' for '+f.path,
      onclick:()=>show(panel.hidden)},icon('branch',15),label,icon('down',14));
    function show(open) {
      toggle.setAttribute('aria-expanded',String(open));
      panel.hidden=!open;
      if (!open) {windows.delete(i);panel.replaceChildren();return;}
      const ids=nearestTest(files,i);
      if (!ids.length) {
        panel.replaceChildren(h('small','','This scan is missing part of the path. Refresh the map to check it again.'));
        return;
      }
      function draw(start,move) {
        windows.set(i,start);
        const end=Math.min(start+pageSize,ids.length);
        const turn=delta=>draw(Math.max(0,start+delta*(pageSize-1)),true);
        const title=h('strong',{tabindex:-1},'Nearest test path');
        panel.replaceChildren(title,route(ids.slice(start,end)),h('small','',f.testViaEmbed?
          'Every mapped test path includes Go embedding. Check how the packaged file behaves at runtime.':
          'Run the test to check this behavior. A link alone cannot show coverage.'));
        if (ids.length>pageSize) panel.append(h('div','inline',
          start>0 && button('Earlier files',()=>turn(-1),'left','small'),
          h('small','',fmt(start+1)+'–'+fmt(end)+' of '+count(ids.length,'file')),
          end<ids.length && button('Later files',()=>turn(1),'right','small')));
        if (move) title.focus();
      }
      draw(windows.get(i)||0,false);
    }
    if (windows.has(i)) show(true);
    return [toggle,panel];
  }
  function fileRow(i) {
    const f=files[i];
    const hits=measurements?.data.get(i)?.byTest;
    if (section==='changes') {
      const {change}=changes.rows.get(i);
      return h('article',{class:'scan-row scan-file scan-change','aria-label':f.path},checkbox(i),
        h('div','scan-record',link(i),changeDetails(changes,f,i),
          recordedHits(project,report,hits || measurements?.reached.get(i),link,f.test)),
        change==='lost'?h('small','scan-lost','Lost test link'):testLink(i));
    }
    if (section==='leads' && testList==='observed') {
      const all=measurements.reached.get(i);
      const shown=query && !matchesPath(i)?all.filter(hit=>matchesPath(hit.id)):all;
      return h('article',{class:'scan-row scan-file','aria-label':f.path},checkbox(i),
        h('div','scan-record',link(i),recordedHits(project,report,shown,link,true,all.length)),
        badge('Test','indexed'));
    }
    if (section==='leads' && testList==='ranked') {
      const n=history?.edits.get(i);
      const measured=measurements?.data.get(i);
      const test=history?.together.get(i)?.find(row=>files[row.id].test);
      const caller=f.callers?.find(id=>!files[id].test);
      const hint=test ? ['Test edited alongside this file ',fmt(test.shared),' of ',fmt(n),' times · ',link(test.id)] :
        caller!==undefined ? ['Caller to check · ',link(caller)] : 'Look for external tests before adding a case.';
      return h('article',{class:'scan-row scan-file scan-priority','aria-label':f.path},checkbox(i),
        h('div','scan-record',link(i),
          measured && missedSummary(project,report,i,measured),
          recordedHits(project,report,hits,link),
          h('small','',[n && count(n,'recent edit'),count(f.consumers,'direct caller'),
            measurements && !measured && 'No matching measurement'].filter(Boolean).join(' · ')),
          !f.testDistance && h('div','scan-pair',hint)),
        testLink(i));
    }
    if (section==='history') {
      const edits=history.edits.get(i);
      const related=history.together.get(i);
      const pair=({id,shared})=>h('div','scan-pair',
        h('span','',fmt(shared)+' of '+fmt(edits)+' with '),link(id));
      return h('article','scan-row scan-file scan-history',checkbox(i),
        h('div','scan-record',link(i),
          h('small','',f.test?'Test file':count(f.consumers,'caller')+' · '+
            (f.testViaEmbed?'Go embed only':f.testDistance?'Test in '+steps(f.testDistance):'No test link')),
          related.slice(0,2).map(pair),
          related.length>2 && h('details','',h('summary','',fmt(related.length-2)+' more related files'),related.slice(2).map(pair))),
        h('div','scan-edits',count(edits,'edit'),h('progress',{max:history.edits.get(history.order[0]),
          value:edits,'aria-hidden':'true'})));
    }
    if (section==='plan') {
      const chain=plan.routes.get(i);
      return h('article','scan-row scan-affected',h('div','inline',badge(f.test?'Test':'Caller',f.test?'indexed':'neutral'),
        h('small','',chain.length===1?'Selected test':steps(chain.length-1))),route(chain));
    }
    return h('article','scan-row scan-file',checkbox(i),h('div','scan-record',link(i),
      h('small','',count(f.consumers,'caller')+' · '+count(f.dependencies,'dependency','dependencies')),
      section==='files' && recordedHits(project,report,hits || measurements?.reached.get(i),link,f.test)),
      testLink(i));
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
  const matchesKind=i=>kind==='all' || Boolean(files[i].test)===(kind==='tests');
  function renderSuggestions() {
    const related=section==='plan' ? plan.suggestions.filter(({id})=>matchesKind(id) && matchesPath(id)) : [];
    suggestions.hidden=!related.length;
    suggestions.replaceChildren();
    if (!related.length) return 0;
    suggestions.append(h('h3','','Often changed together'),
      h('p','',history.description),
      ...related.map(({id,from,shared,edits})=>{
        const add=button('Add to plan',()=>{
          if (selected.size>=selectionLimit) return;
          selected.add(id);
          redraw();
          planBar.querySelectorAll('.scan-pick button')[selected.size-1]?.focus();
        },'plus','small');
        add.disabled=selected.size>=selectionLimit;
        add.setAttribute('aria-label','Add to plan '+files[id].path);
        return h('div','scan-related',h('div','scan-record',
          h('div','inline',files[id].test && badge('Test','indexed'),link(id)),
          h('small','','Changed in '+fmt(shared)+' of '+fmt(edits)+' edits to ',link(from))),add);
      }));
    return related.length;
  }
  function renderList() {
    const suggested=renderSuggestions();
    const grouped=section==='cycles' || section==='copies';
    const found=results.filter(item=>{
      if (grouped) return !query || (item.members || item).some(matchesPath);
      if (section==='changes') {
        const {gap}=changes.rows.get(item);
        return !query || matchesPath(item) || gap && (matchesPath(gap.end) || gap.start!==undefined && matchesPath(gap.start));
      }
      if (!matchesKind(item)) return false;
      return !query || matchesPath(item) || section==='leads' && testList==='observed' &&
        measurements.reached.get(item).some(hit=>matchesPath(hit.id));
    });
    const size=grouped?4:pageSize;
    const last=Math.max(0,Math.ceil(found.length/size)-1);
    page=Math.min(last,page);
    const start=page*size;
    const end=Math.min(start+size,found.length);
    const total=count(found.length,grouped?'group':'file');
    const matches=found.length>size ? fmt(start+1)+'–'+fmt(end)+' of '+total : total;
    status.textContent=suggested ? (found.length ? matches+' · ' : '')+count(suggested,'suggestion') : matches;
    const change=delta=>{
      page+=delta;renderList();status.focus({preventScroll:true});status.scrollIntoView({block:'nearest'});
    };
    status.tabIndex=-1;
    const subset=found.slice(start,end);
    rows.replaceChildren(...(section==='changes'?changeRows(changes,subset,link,fileRow):subset.map(grouped?groupRow:fileRow)));
    if (!found.length && !suggested) {
      const reset=()=>{query='';search.value='';kind='all';page=0;redraw();search.focus();};
      const description={
        cycles:'No import loops appear in the scanned source files.',
        copies:'No identical source files meet the size threshold.',
        leads:testList==='ranked'?'No test priorities surfaced. Choose By callers to look for other files.':
          'No files match these caller and test-link limits. Adjust the filters to check more files.',
        plan:'No linked callers or tests within '+steps(depth)+'. Try a wider search or check the source.'
      };
      rows.append(query || kind!=='all' ? empty('file','No matching paths',section==='changes'?'Try a different path or change.':'Try a different path or file type.',
        button('Reset filters',reset,'refresh','small')) : h('p','scan-description',description[section]));
    }
    pager.hidden=!last;
    pager.replaceChildren(...[page>0 && button('Previous',()=>change(-1),'left','small'),
      h('span','','Page '+fmt(page+1)+' of '+fmt(last+1)),page<last && button('Next',()=>change(1),'right','small')].filter(Boolean));
  }
  redraw();
  return body;
}
