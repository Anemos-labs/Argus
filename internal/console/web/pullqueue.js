import {h,icon,anchor,button,heading,panel,select,badge,empty,note,hash,relative,fmt,modal,pullURL} from './ui.js';
import {blocked,reviewNotice} from './projects.js';
import {providerChanging,reviewStartHint} from './automation.js';
import {reviewToolbar,openPath} from './reviewfilters.js';
import {resultSearch} from './reviewsearch.js';
import {localAction} from './localreport.js';
import {reviewHistoryFor,validRunId,previewReview} from './revision.js';
import {latestReviews,reviewTasks} from './triage.js';
import {batchSize,eligibleProjects,prepareLists,loadLists} from './openlists.js';

const groups=[['all','All'],['new','Needs review'],['attention','Needs attention'],
  ['active','In progress'],['reviewed','Reviewed'],['draft','Drafts']];
const pageSize=15;
const keyOf=(id,number)=>id+'#'+number;
const rowId=item=>'open-row-'+encodeURIComponent(item.project.id)+'-'+item.number;
const describe=p=>[p.repo,p.number,p.title,p.baseRef,p.head,p.base].join(' ');

// Group once per dashboard snapshot. A PR number alone is never an identity.
// The GitHub list has its own timestamps and can disagree with a cached PR
// status. Never use a different revision's check to fill in the gap.
function savedReviews(ctx) {
  const repos=new Map(ctx.projects.map(p=>[p.id,p.repo]));
  const runs=new Map();
  for (const run of ctx.runs) {
    if (!run.number || repos.get(run.projectId)!==run.repo || !validRunId(run.id)) continue;
    const key=keyOf(run.projectId,run.number);
    if (!runs.has(key)) runs.set(key,[]);
    runs.get(key).push(run);
  }
  const earlier=new Map();
  for (const {run,previous} of latestReviews(ctx)) {
    if (previous && validRunId(previous.run.id)) earlier.set(run,previous);
  }
  return (project,pull)=>{
    const history=runs.get(keyOf(project.id,pull.number)) || [];
    const [match]=reviewHistoryFor(history,project,pull);
    // Prefer a PR-level job even while it resolves its base. A historical
    // match must not override a more recent report on another revision.
    const active=match?.run.status==='running' || match?.run.status==='queued';
    const run=active ? match.run : history[0];
    const status=classify(pull,run,match?.run===run && match,earlier.get(run));
    return {...pull,repo:project.repo,project,run,...status,group:pull.draft?'draft':status.group};
  };
}

function classify(pull,run,match,previous) {
  if (!run) return {label:'No saved review',group:'new',tone:'neutral',preview:true};
  if (run.status==='running' || run.status==='queued') {
    const other=['head','base','baseRef'].some(k=>run[k] && run[k]!==pull[k]);
    return {label:run.status==='running'?'Running':'Queued',group:'active',tone:'blue',action:match.action,
      detail:other?'Different revision':''};
  }
  if (!match || ['merged','closed','outdated'].includes(run.pullState)) {
    const label=!run.baseRef || !run.head || !run.base ? 'Revision unknown' :
      run.baseRef!==pull.baseRef ? 'Target branch changed' :
      run.head!==pull.head ? 'Head changed' : run.base!==pull.base ? 'Base changed' : 'Recheck revision';
    return {label,group:'new',tone:'amber',action:'Earlier report',preview:true};
  }
  const {reasons}=reviewTasks({run,previous});
  const needs=reasons.length>0;
  const primary=reasons[0]?.key==='latest' ? previous?.reasons[0] : reasons[0];
  const label=primary && ['Check passed','Completed','Earlier review'].includes(match.result) ?
    primary.label : match.result;
  const detail=reasons.find(r=>r.key==='discussions' && r.label!==label) ||
    reasons.find(r=>r.label.startsWith('Action required ·'));
  return {label,detail:detail?.label,group:needs?'attention':'reviewed',tone:needs ? primary?.tone || 'neutral' : 'green',
    action:match.action,previous:previous?.run};
}

async function preview(ctx,item) {
  const {project,number}=item;
  const content=h('div','dialog-content',h('p',{role:'status'},'Checking ',project.repo,' #'+number,' on GitHub…'));
  const dialog=modal('Checking revision',content);
  const cancel=new AbortController();
  const leave=()=>dialog.close();
  // The source button can disappear while GitHub is answering, or move to
  // In progress after approval. Return to its updated action when possible.
  const returnToQueue=()=>{
    if (location.hash!=='#/'+openPath || document.querySelector('dialog[open]')) return;
    const row=document.getElementById(rowId(item));
    const target=row?.querySelector('.pull-queue-actions :is(button,a)') || document.getElementById('open-search');
    target?.focus({preventScroll:true});
    target?.scrollIntoView({block:'nearest'});
  };
  window.addEventListener('hashchange',leave);
  window.addEventListener('pagehide',leave);
  dialog.addEventListener('close',()=>{
    cancel.abort();
    window.removeEventListener('hashchange',leave);
    window.removeEventListener('pagehide',leave);
    returnToQueue();
  },{once:true});
  try {
    await previewReview(ctx,project,number,dialog,item,{signal:cancel.signal,returnToQueue});
    leave();
  } catch (error) {
    if (dialog.open) content.replaceChildren(h('p',{role:'alert'},error.message),button('Close',leave));
  }
}

function openRow(ctx,item) {
  const {project,repo,number,title,head,baseRef,draft,updatedAt,label,tone,action,run,previous}=item;
  const ref=repo+' #'+number;
  const url=!ctx.demo && pullURL(item);
  const source=url ? h('a',{href:url,target:'_blank',rel:'noopener noreferrer',class:'pull-queue-ref'},
    h('bdi','',ref),icon('external',13)) : h('bdi','pull-queue-ref',ref);
  const report=(run,text)=>anchor('reviews/'+encodeURIComponent(run.id),text,'text-link');
  const disabled=blocked(ctx,'review',project);
  const setup=ctx.system.modelPause?.paused ? 'Reviews paused' : providerChanging(ctx.system) ? 'Setting up provider' :
    (project.models?.length ? 'Heimdallm' : 'Astra')+' unavailable';
  const hint=item.preview && reviewStartHint(ctx,project,item,ctx.view.openPulls.lists.get(project.id)?.partial);
  const state=hint && !run ? hint : {label,tone};
  const detail=item.detail || hint?.detail;
  const local=item.preview && !ctx.demo && localAction(item);
  const start=item.preview && !ctx.demo && (disabled ?
    h('span',{title:disabled},anchor('settings',setup,'text-link')) :
    button('Preview review',()=>preview(ctx,item),'eye','small'));
  const row=h('li',{class:'pull-queue-row',id:rowId(item)},
    h('div','pull-queue-info',
      h('div','inline',source,relative(updatedAt)),
      h('strong','',h('bdi','',title)),
      h('div','inline',icon('commit',14),hash(head),icon('arrow',13),h('bdi','',baseRef))),
    h('div','pull-queue-state',draft && state.label!=='Draft' && badge('Draft','neutral',false),badge(state.label,state.tone,false),
      detail && h('small','',detail)),
    h('div','pull-queue-actions',start,local,action && report(run,action),previous && report(previous,'Earlier discussions')));
  source.id=row.id+'-ref';
  for (const el of row.querySelectorAll('.pull-queue-actions :is(button,a)')) {
    el.id=row.id+'-'+(el===local?'local':el.hash || el.localName);
    el.setAttribute('aria-describedby',source.id);
  }
  return row;
}

function listState(ctx,view,projects,selection,read) {
  const {lists,job}=view;
  const unloaded=selection.filter(p=>!lists.has(p.id));
  const paused=ctx.projects.length-projects.length;
  const checked=selection.length-unloaded.length;
  let loaded=checked;
  const notes=[];
  const next=Math.min(batchSize,unloaded.length);
  const actions=[];
  let oldest,complete=checked===selection.length;
  if (job) {
    actions.push(button('Stop loading',()=>job.abort(),'stop','small'));
  } else if (!ctx.demo) {
    if (next) {
      const name=view.project ? 'Load project' : 'Load '+next+(next===1?' more project':' more projects');
      actions.push(button(name,()=>read(unloaded),'right','small'));
    }
    if (checked || !view.project) {
      const label=checked>batchSize?'Refresh from first 5':'Refresh list';
      actions.push(button(label,()=>read(selection,true),'refresh','small quiet'));
    }
  }
  if (view.notice) notes.push(h('p','',view.notice));
  for (const project of selection) {
    const result=lists.get(project.id);
    if (!result) continue;
    if (result.checkedAt && (!oldest || result.checkedAt<oldest)) oldest=result.checkedAt;
    if (!result.error && !result.partial) continue;
    complete=false;
    if (result.error) loaded--;
    const issue=result.error || (result.pulls.length===100 ? 'Partial list. Showing the latest 100 PRs.' :
      'Partial list. PRs moved while loading.');
    notes.push(h('div','pull-queue-issue',h('span','',h('bdi','',project.repo),' · ',issue),
      !job && button('Retry '+project.repo,()=>read([project]),'refresh','quiet small')));
  }
  const status=job ? ['Loading ',h('bdi','',job.repo),'…'] :
    [fmt(loaded)+' of '+fmt(selection.length)+' '+(selection.length===1?'project':'projects')+' loaded',
      paused && !view.project ? ' · '+fmt(paused)+' disabled' : '',
      oldest && h('span',{class:'inline muted',title:'Time of the oldest loaded list'},icon('clock',13),relative(oldest))];
  if (actions.length) actions[0].id='open-load';
  const banner=h('div','pull-queue-banner',h('div','pull-queue-summary',
    h('span','inline',icon('reviews'),status),h('div','actions',actions)),
    notes.length>0 && note(notes,'amber'));
  return {banner,complete:complete && !job && !view.notice};
}

function entries(ctx,rows,complete,filtered,apply) {
  const view=ctx.view.openPulls;
  if (!rows.length) {
    if (view.job) return empty('clock','Checking GitHub','Results appear as each project finishes.');
    if (!complete) return empty('reviews','List incomplete','Check the projects above before ruling out an open PR.');
    if (filtered) return empty('search','No matching PRs','Try another search or clear the filters.');
    return empty('reviews','No open PRs','GitHub returned no open pull requests for these projects.');
  }
  const start=view.page*pageSize;
  const shown=rows.slice(start,start+pageSize);
  const list=h('ol',{class:'pull-queue-list','aria-label':'Open pull requests',start:start+1},
    shown.map(row=>openRow(ctx,row)));
  if (rows.length<=pageSize) return list;
  function move(delta) {
    apply(view.page+delta);
    const next=document.getElementById('open-results');
    next?.focus({preventScroll:true});
    next?.scrollIntoView({block:'start'});
  }
  const prev=button('Previous',()=>move(-1),'left','small');
  const next=button('Next',()=>move(1),'right','small');
  prev.disabled=!start;
  next.disabled=start+pageSize>=rows.length;
  return h('div','',list,h('div','pager','Page '+fmt(view.page+1)+' of '+fmt(Math.ceil(rows.length/pageSize)),
    h('div','actions',prev,next)));
}

export function pullQueue(ctx,runControl) {
  const view=ctx.view.openPulls;
  const projects=eligibleProjects(ctx);
  const first=prepareLists(ctx,projects);
  const title=heading('Open PRs','See what Argus reviewed and why a review hasn’t started.',
    anchor('reviews','All runs','button','clock'),runControl);
  const notice=reviewNotice(ctx);
  if (!ctx.system.github || ctx.system.offline || ctx.failure) {
    return [title,notice,empty('reviews','GitHub unavailable','Reconnect before checking for open PRs.')];
  }
  if (!projects.length) return [title,empty('reviews','No enabled projects',
    'Open a project to enable reviews for its repository.',anchor('projects','Projects','button','projects'))];
  const queue=h('div',{id:'open-results',tabindex:-1});
  const summary=h('div',{class:'pull-queue-progress',role:'status','aria-atomic':'true'});
  const attrs={'aria-controls':queue.id};
  const tabs=h('div',{class:'review-scopes pull-queue-scopes',role:'group','aria-label':'Open PR views'},
    groups.map(([id,name])=>h('button',{type:'button',id:'open-'+id,value:id,...attrs,
      onclick:()=>{view.group=id;apply();}},name,h('span',{class:'scope-count','aria-hidden':'true'}))));
  const search=h('input',{id:'open-search',type:'search','aria-label':'Search open PRs',...attrs,
    placeholder:'Title, PR or commit',title:'Search loaded repositories, PR titles, PR links, commits and target branches',
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',value:view.query,oninput:()=>apply()});
  const project=select('Filter open PRs by project',[['','All projects'],...projects.map(p=>[p.id,p.repo])],
    view.project,()=>apply(),attrs);
  const order=select('Sort open PRs',[['action','By action'],['new','Recently updated'],['old','Least recently updated']],
    view.order,()=>apply(),attrs);
  const clear=button('Clear filters',()=>{
    search.value=project.value='';
    order.selectedIndex=0;
    view.group='all';
    apply();
    search.focus();
  },'close','small quiet');
  const status=h('span',{role:'status','aria-atomic':'true'});
  const {toolbar,update}=reviewToolbar(view,search,[projects.length>1 && project,order],h('div','inbox-summary',status,clear));
  toolbar.classList.add('inbox-toolbar');
  const priorities=new Map(groups.map(([id],index)=>[id,index]));
  const history=savedReviews(ctx);
  const cache=new WeakMap();
  const derived=new WeakMap();

  function paint() { apply(view.page); }
  function read(selected,refresh=false) {
    if (view.job || !queue.isConnected) return;
    if (refresh) for (const p of selected) view.lists.delete(p.id);
    loadLists(ctx,selected,paint);
  }
  function apply(page=0) {
    const focused=document.activeElement;
    const inRow=queue.contains(focused);
    const inControls=summary.contains(focused);
    Object.assign(view,{query:search.value,project:project.value,order:order.value});
    const active=update();
    const filtered=Boolean(view.query.trim() || view.group!=='all');
    clear.hidden=!filtered && !active;
    const selection=projects.filter(p=>!view.project || view.project===p.id);
    const {banner,complete}=listState(ctx,view,projects,selection,read);
    summary.replaceChildren(banner);
    const matches=resultSearch(view.query,cache,describe);
    const all=[];
    for (const p of selection) {
      for (const pull of view.lists.get(p.id)?.pulls || []) {
        if (!derived.has(pull)) derived.set(pull,history(p,pull));
        const row=derived.get(pull);
        if (matches(row)) all.push(row);
      }
    }
    for (const tab of tabs.children) {
      tab.setAttribute('aria-pressed',String(view.group===tab.value));
      tab.lastChild.textContent=fmt(tab.value==='all'?all.length:all.filter(p=>p.group===tab.value).length);
    }
    const rows=view.group==='all'?all:all.filter(p=>p.group===view.group);
    rows.sort((a,b)=>{
      const rank=view.order==='action' ? priorities.get(a.group)-priorities.get(b.group) : 0;
      return rank || (view.order==='old'?1:-1)*(Date.parse(a.updatedAt)-Date.parse(b.updatedAt)) ||
        a.repo.localeCompare(b.repo) || b.number-a.number;
    });
    view.page=Math.max(0,Math.min(page,Math.ceil(rows.length/pageSize)-1));
    status.textContent=fmt(rows.length)+(rows.length===1?' PR':' PRs')+(complete?'':' in loaded results');
    queue.replaceChildren(entries(ctx,rows,complete,filtered,apply));
    if ((inRow || inControls) && !focused.isConnected) {
      const next=document.getElementById(focused.id) || (inControls && document.getElementById('open-load')) || search;
      next.focus({preventScroll:true});
    }
  }
  if (view.job) view.job.paint=paint;
  paint();
  if (first) queueMicrotask(()=>read(projects));
  return [title,notice,panel(null,null,summary,tabs,toolbar,queue)];
}
