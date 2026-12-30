import {h, icon, anchor, button, actions, heading, panel, badge, empty, select, muted, hash,
  capitalize, date, relative, fmt, sourceURL, reportLink} from './ui.js';
import {findingLevel, severity, findingPath, savedThreads} from './findings.js';
import {canRate, findingActions, ratingChoice} from './feedback.js';
import {matchButton} from './filehistory.js';
import {earlierMatches} from './matches.js';
import {resultSearch} from './reviewsearch.js';
import {latestReviews} from './triage.js';
import {reviewToolbar} from './reviewfilters.js';

const pageSize=12;
const tones={critical:'red',high:'orange',medium:'amber',low:'blue'};
const closed=run=>['closed','merged'].includes(run.pullState);
const views=[
  ['latest','Latest','Latest reviews of PRs that are open or have unknown status.'],
  ['repeat','Seen before','Latest findings that match code cited in earlier reviews of the same PR. Check what changed before relying on a past rating.'],
  ['open','Open discussions','Unresolved at last sync, including earlier reviews. Open a review to sync with GitHub.'],
  ['followups','Follow-ups','Findings marked for private follow-up, including earlier runs and merged PRs.'],
  ['all','All saved','Every saved occurrence. The same issue can appear in several reviews.']
];

function records(ctx) {
  const projects=new Map(ctx.projects.map(project=>[project.id,project]));
  // Decide which reviews are current before dropping empty or incomplete
  // runs. A failed or clean rerun must never revive an earlier finding.
  const latest=new Set(latestReviews(ctx).map(item=>item.run));
  const groups={latest:[],repeat:[],open:[],followups:[],all:[]};
  const matches=earlierMatches(ctx.runs);
  const gaps={latest:[],all:[]};
  gaps.repeat=gaps.latest;
  const links=new Map();
  for (const run of ctx.runs) {
    const project=projects.get(run.projectId);
    if (!run.id || !project || project.repo!==run.repo || !Number.isSafeInteger(run.number) || run.number<=0) continue;
    const current=latest.has(run) && !closed(run) && run.pullState!=='outdated';
    const retained=['completed','partial'].includes(run.status) && Array.isArray(run.findings);
    if (!retained || run.unsavedFindings>0) {
      gaps.all.push(run);
      if (current) gaps.latest.push(run);
    }
    if (!retained) continue;
    const ratings=new Map((run.feedback || []).map(item=>[item.index,item.outcome]));
    const {entries,synced}=savedThreads(run);
    const syncedAt=synced?Date.parse(run.githubReport.syncedAt):0;
    const requested=Date.parse(run.createdAt) || 0;
    run.findings.forEach((finding,index)=>{
      const thread=entries.get(index);
      const choice=ratings.get(index);
      const rating=ratingChoice(choice) && canRate(run,index) ? choice : 'unrated';
      const row={project,run,index,finding,current,thread,syncedAt,rating,requested,level:findingLevel(finding),match:matches(run,index)};
      groups.all.push(row);
      if (rating==='follow_up') groups.followups.push(row);
      if (current) groups.latest.push(row);
      if (current && row.match) groups.repeat.push(row);
      // A single conversation can appear in several snapshots. Resolve its
      // status by sync time before filtering. Runs arrive newest first.
      if (thread && synced) {
        const key=run.projectId+'#'+run.number+' '+thread.url.toLowerCase();
        const previous=links.get(key);
        if (!previous || syncedAt>previous.syncedAt) links.set(key,row);
      }
    });
  }
  for (const row of links.values()) {
    if (!row.thread.resolved && !closed(row.run)) groups.open.push(row);
  }
  return {groups,gaps};
}

function coverageHint(gaps,project) {
  if (!gaps?.length) return '';
  let clipped=0, waiting=0, missing=0;
  for (const run of gaps) {
    if (project && project!==run.projectId) continue;
    if (['running','queued'].includes(run.status)) waiting++;
    else if (run.unsavedFindings>0) clipped+=run.unsavedFindings;
    else missing++;
  }
  return [
    waiting>0 && fmt(waiting)+(waiting===1?' review pending':' reviews pending'),
    missing>0 && 'Results unavailable for '+fmt(missing)+(missing===1?' run':' runs'),
    clipped>0 && fmt(clipped)+(clipped===1?' finding exceeded':' findings exceeded')+' the saved report limit'
  ].filter(Boolean).map(text=>' '+text+'.').join('');
}

function describe(run,{finding}) {
  return [run.repo,'#'+run.number,run.pullTitle,run.baseRef,run.head,finding.title,finding.category,
    finding.path && finding.path+':'+finding.line].join(' ');
}

// Keep the command palette scoped like the full list, including older
// reviews. An ordinary repo or PR match already has a report shortcut.
export function findingShortcuts(ctx) {
  const cache=new Map();
  let rows;
  return function* (term,reports) {
    rows ||= records(ctx).groups.all;
    const match=resultSearch(term,cache,describe);
    for (const row of rows) {
      const {run,index,finding}=row;
      if (reports.has(run) || !match(run,row)) continue;
      yield {key:'scan',target:findingPath(run,index),name:finding.title || finding.category || 'Finding',
        detail:run.repo+' #'+run.number,location:finding.path && finding.path+':'+finding.line};
    }
  };
}

function locationLink(ctx,run,finding) {
  const {path,line}=finding;
  if (!path) return null;
  const label=h('code','',path+(line?':'+line:''));
  const href=!ctx.demo && sourceURL(run.repo,run.head,path,line);
  return href?h('a',{class:'inbox-source',href,target:'_blank',rel:'noopener noreferrer'},label,icon('external',12)):label;
}

function discussion(ctx,row) {
  const {thread,run,syncedAt}=row;
  if (!thread) return null;
  return h('div','inline inbox-thread',
    !ctx.demo && reportLink(run,thread.url,true),
    !syncedAt ? badge('Unsynced','neutral',false) : [
      thread.resolved ? badge('Resolved','green',false) : badge('Open','blue',false),
      thread.outdated && badge('Outdated','amber',false),
      h('small',{title:date(run.githubReport.syncedAt)},'Synced ',relative(run.githubReport.syncedAt))
    ]);
}

function record(ctx,row) {
  const {project,run,index,finding,current,level}=row;
  const title=anchor(findingPath(run,index),finding.title || finding.category || 'Finding','inbox-title');
  const lifecycle=closed(run)?capitalize(run.pullState):!current?'Earlier':
    run.pullState==='checking'?'Checking GitHub…':ctx.system.pullStatus && run.pullState!=='open'?'PR status unknown':'';
  return h('li','inbox-row',
    badge(capitalize(level),tones[level] || 'neutral'),
    h('div','inbox-body',
      title,
      h('div','inline inbox-origin',
        h('bdi','',run.repo+' #'+run.number),run.pullTitle && h('bdi',{class:'ellipsis',title:run.pullTitle},run.pullTitle),hash(run.head),
        relative(run.createdAt),lifecycle && badge(lifecycle,'neutral',false),
        run.status==='partial' && badge('Partial','amber',false)),
      h('div','inline inbox-location',locationLink(ctx,run,finding),finding.category && h('small','',finding.category)),
      matchButton(ctx,project,run,finding,row.match),
      discussion(ctx,row)),
    findingActions(ctx,project,run,index));
}

function ratingFilter(groups,saved,apply,attrs) {
  const options=['follow_up','helpful','incorrect','duplicate'].map(ratingChoice);
  const rating=select('Private rating',[['','All ratings']],undefined,()=>apply(),attrs);
  function group(label,items) {
    return h('optgroup',{label},items.map(([value,name])=>h('option',{value,selected:saved.rating===value},name)));
  }
  rating.append(group('This finding',[['unrated','Unrated'],...options]));
  if (groups.all.some(row=>row.match?.ratings.length) || saved.rating?.startsWith('earlier_')) {
    rating.append(group('Earlier matches in this PR',[
      ...options.map(([value,name])=>['earlier_'+value,'Earlier · '+name]),
      ['earlier_mixed','Earlier ratings differ']
    ]));
  }
  return rating;
}

function matchesRating(row,value) {
  if (!value || row.rating===value) return true;
  if (!row.match) return false;
  return value==='earlier_mixed' ? row.match.ratings.length>1 :
    row.match.ratings.some(([key])=>value==='earlier_'+key);
}

function placeholder(view,filtered) {
  if (filtered) return empty('search','No matches','Try a different search or clear the filters.');
  if (view==='repeat') return empty('clock','No earlier matches','Matches need comparable reviews of the same PR. Check All saved to see older findings.');
  if (view==='followups') return empty('lock','No follow-ups','Choose Rate finding and mark a finding for follow-up to keep it here.');
  if (view==='open') return empty('reviews','No saved open discussions','Only synced GitHub threads appear here. A review may still have unsynced discussions.');
  return empty('scan','No saved findings',view==='latest'?'Check All saved for earlier reviews or go to All runs to check coverage.':
    'Confirmed findings will appear here when a review saves them.');
}

export function findingsInbox(ctx,runControl) {
  const {groups,gaps}=records(ctx);
  const saved=ctx.view.inbox;
  const cache=new Map();
  const hint=h('span','');
  const list=h('div',{id:'inbox-results'});
  const attrs={'aria-controls':list.id};
  const scope=h('div',{class:'review-scopes inbox-scopes',role:'group','aria-label':'Finding views'},
    views.filter(([key])=>key!=='repeat'||groups.repeat.length||saved.view===key)
    .map(([key,name])=>h('button',{type:'button',value:key,id:'inbox-'+key,...attrs,
      onclick:()=>{saved.view=key; apply();}},name,h('span',{class:'scope-count','aria-hidden':'true'}))));
  const search=h('input',{id:'inbox-search',type:'search','aria-label':'Search saved findings',...attrs,
    placeholder:'Title, file or PR',title:'Search titles, files, categories, commits, #numbers and PR links','data-pull-search':true,
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',
    value:saved.query || '',oninput:()=>apply()});
  const repos=Array.from(new Map(groups.all.map(({project})=>[project.id,project.repo])))
    .sort((a,b)=>a[1].localeCompare(b[1]));
  const project=select('Repository',[['','All repositories'],...repos],saved.project,()=>apply(),attrs);
  const level=select('Finding severity',[['','All severities'],...severity.map(key=>[key,capitalize(key)])],
    saved.level,()=>apply(),attrs);
  const rating=ratingFilter(groups,saved,apply,attrs);
  const order=select('Sort findings',[['severity','Severity first'],['newest','Newest first'],['oldest','Oldest first']],
    saved.order,()=>apply(),attrs);
  const clear=button('Clear filters',()=>{
    search.value=level.value=project.value=rating.value='';
    order.selectedIndex=0;
    apply();
    search.focus();
  },'close','small quiet');
  const status=h('span',{role:'status','aria-atomic':'true'});
  const summary=h('div','inbox-summary',status,clear);
  const {toolbar,update}=reviewToolbar(saved,search,[
    (repos.length>1 || project.value) && project,level,rating,order
  ],summary);
  toolbar.classList.add('inbox-toolbar');

  function apply(page=0) {
    const key=saved.view || 'latest';
    const matches=resultSearch(search.value,cache,describe);
    Object.assign(saved,{query:search.value,project:project.value,level:level.value,rating:rating.value,order:order.value});
    const filtered=Boolean(search.value.trim() || level.value || project.value || rating.value);
    const active=update();
    clear.hidden=!filtered && !active;
    const match=row=>(!level.value || row.level===level.value) &&
      (!project.value || row.project.id===project.value) && matchesRating(row,rating.value) &&
      matches(row.run,row);
    let items;
    for (const tab of scope.children) {
      const rows=groups[tab.value];
      const result=filtered?rows.filter(match):rows;
      const active=tab.value===key;
      if (active) items=result;
      tab.setAttribute('aria-pressed',String(active));
      tab.lastChild.textContent=fmt(result.length);
    }
    hint.textContent=views.find(([id])=>id===key)[2]+coverageHint(gaps[key],project.value);
    items=items.slice().sort((a,b)=>{
      const rank=order.value==='severity' ? severity.indexOf(a.level)-severity.indexOf(b.level) : 0;
      return rank || (order.value==='oldest'?a.requested-b.requested:b.requested-a.requested);
    });
    if (saved.restore) {
      const at=items.findIndex(({run,index})=>findingPath(run,index)===saved.restore);
      if (at>=0) page=Math.floor(at/pageSize);
      delete saved.restore;
    }
    const count=items.length;
    saved.page=Math.max(0,Math.min(page,Math.ceil(count/pageSize)-1));
    const start=saved.page*pageSize;
    const shown=items.slice(start,start+pageSize);
    status.textContent=(count>pageSize?fmt(start+1)+'–'+fmt(start+shown.length)+' of ':'')+
      fmt(count)+(count===1?' finding':' findings');
    if (!count) {
      list.replaceChildren(placeholder(key,filtered));
      return;
    }
    // Keep navigation predictable even if a background update adds rows.
    function move(delta) {
      apply(saved.page+delta);
      const target=list.querySelector('.inbox-title');
      target?.focus({preventScroll:true});
      target?.scrollIntoView({block:'center'});
    }
    const rows=h('ol',{class:'inbox-list','aria-label':'Saved findings',start:start+1},shown.map(row=>record(ctx,row)));
    list.replaceChildren(rows);
    if (count>pageSize) {
      const prev=button('Previous',()=>move(-1),'left','small');
      const next=button('Next',()=>move(1),'right','small');
      prev.disabled=!start;
      next.disabled=start+pageSize>=count;
      list.append(h('div','pager',muted('Page '+fmt(saved.page+1)+' of '+fmt(Math.ceil(count/pageSize))),actions(prev,next)));
    }
  }
  apply(saved.page);
  return [
    heading('Findings',hint,anchor('reviews','All runs','button','reviews'),runControl),
    panel(null,null,scope,toolbar,list)
  ];
}
