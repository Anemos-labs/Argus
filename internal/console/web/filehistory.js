import {h, icon, modal, anchor, button, select, badge, date, fmt, hash, sourceURL, reportLink} from './ui.js';
import {canRate, ratingChoice} from './feedback.js';
import {findingPath, savedThreads} from './findings.js';
import {discussionSummary} from './reviewcontext.js';
import {projectNoteButton} from './knowledge.js';

// Use only the organization's retained snapshots already in this console.
// Keep original finding indices through every sort and filter. Matching a
// path and line number does not establish source identity across reviews.
function byPath(ctx,project,current) {
  const none=new Map();
  const at=ctx.runs.indexOf(current);
  const start=Date.parse(current.createdAt);
  if (at<0 || !current.number || !project || project.id!==current.projectId || !start ||
      typeof current.repo!=='string' || project.repo?.toLowerCase()!==current.repo.toLowerCase() ||
      !Array.isArray(current.findings) || !current.findings.length) return none;
  const paths=new Map(current.findings.map(f=>[f.path,[]]));
  for (const run of ctx.runs.slice(at+1)) {
    if (run.projectId!==project.id || run.id===current.id || run.repo?.toLowerCase()!==current.repo.toLowerCase() ||
        !!run.restricted!==!!current.restricted || !Number.isSafeInteger(run.number) || run.number<1 ||
        !Array.isArray(run.findings) || !(Date.parse(run.finishedAt)<=start) ||
        !(Date.parse(run.createdAt)<=Date.parse(run.finishedAt))) continue;
    const ratings=new Map((run.feedback || []).map(item=>[item.index,ratingChoice(item.outcome)]));
    const {entries:threads}=savedThreads(run);
    run.findings.forEach((finding,index)=>{
      if (!paths.has(finding.path) || !canRate(run,index)) return;
      paths.get(finding.path).push({run,index,finding,rating:ratings.get(index),thread:threads.get(index)});
    });
  }
  return paths;
}

export function fileHistory(ctx,project,current) {
  const paths=byPath(ctx,project,current);
  return finding=>{
    const records=paths.get(finding.path);
    if (!records?.length) return null;
    return button('File history · '+fmt(records.length),()=>show(ctx,current,finding,records),'clock','small quiet');
  };
}

export function matchButton(ctx,project,current,finding,match) {
  if (!match || !project || project.id!==current.projectId || project.repo?.toLowerCase()!==current.repo?.toLowerCase()) return null;
  const label=match.count===1?'Seen in 1 earlier review':'Seen in '+fmt(match.count)+' earlier reviews';
  return h('button',{type:'button',class:'earlier-match','aria-haspopup':'dialog',onclick:()=>{
    const records=byPath(ctx,project,current).get(finding.path);
    if (records?.length) show(ctx,current,finding,records,match,project);
  }},icon('clock',14),h('span','',label),
    match.ratings.length>0 && h('span','earlier-rating',icon('lock',12),
      match.ratings.length>1?'Earlier ratings differ':'Previously marked '+match.ratings[0][1]));
}

function entry(ctx,current,location,{run,index,finding,rating,thread},matched) {
  const source=!ctx.demo && sourceURL(run.repo,run.head,finding.path,finding.line);
  const line='Line '+fmt(finding.line);
  const discussion=!ctx.demo && reportLink(run,thread?.url,true);
  const synced=discussion && Number.isFinite(Date.parse(run.githubReport.syncedAt));
  return h('li','file-record',
    h('div','inline',anchor(findingPath(run,index),'PR #'+run.number,'text-link'),
      current.number===run.number && !matched && badge('Same PR','blue',false),hash(run.head),
      matched && run.head.toLowerCase()===current.head.toLowerCase() && badge('Same commit','neutral',false),
      run.status==='partial' && badge('Partial','amber',false),
      h('time',{datetime:run.finishedAt},date(run.finishedAt))),
    h('strong','',finding.title),
    h('div','inline',
      source?h('a',{class:'text-link',href:source,target:'_blank',rel:'noopener noreferrer'},line,icon('external',13)):h('span','',line),
      matched ? badge(location.line===finding.line?'Same source line':'Possible move','blue',false) :
        location.line===finding.line && badge('Same line number','neutral',false),
      finding.category && h('span','muted',finding.category),
      rating && badge(rating[1],rating[2],false)),
    discussion && h('div','inline',discussion,
      synced && h('small','',(thread.resolved?'Resolved':'Open')+(thread.outdated?' · Outdated':'')+' as of '+date(run.githubReport.syncedAt))));
}

function show(ctx,current,finding,records,match,project) {
  const chain=new Map();
  for (let prior=match; prior; prior=prior.earlier) chain.set(prior.run,prior.index);
  const matched=row=>chain.get(row.run)===row.index;
  const options=[
    ['file','Entire file',()=>true],
    ['line','Line '+fmt(finding.line),row=>row.finding.line===finding.line],
    ['pr','PR #'+current.number,row=>row.run.number===current.number],
    ['feedback','Rated findings',row=>!!row.rating]
  ];
  if (match) options.unshift(['matching','Matching code in this PR',matched]);
  const filter=select('Filter earlier findings',options.map(([id,text,test])=>[id,text+' ('+fmt(records.filter(test).length)+')']),
    options[0][0],()=>{offset=0; render();});
  const list=h('ol',{'class':'file-records','aria-label':'Earlier findings'});
  const info=h('span',{role:'status'});
  const size=6;
  let offset=0;
  const previous=button('Previous',()=>move(-size),'left','small');
  const next=button('Next',()=>move(size),null,'small');
  const paging=h('div','actions',previous,next);
  const help=h('small','');
  const summary=discussionSummary(current.sources);
  const context=h('small','',summary || (!current.discussionContext?'Discussion context was off for this review.':''),
    summary && current.sources.decisions>0 && !current.sources.discussionUnavailable && ' Argus saves the count without identifying which replies were included.');
  const write=match?.ratings.length && project?.private && !current.restricted &&
    projectNoteButton(ctx,project,finding.path,()=>dialog.close());
  const dialog=modal('File history',[
    h('div','dialog-content',
      h('div','stack',h('code','',finding.path+':'+finding.line),help,context),
      h('div','file-record-filter',filter,info),
      list,write || null),
    h('div','dialog-actions',h('small','inline',icon('lock',14),'Local history'),paging,button('Done',()=>dialog.close(),null,'primary small'))
  ],'file-history');
  function move(delta) {
    offset+=delta;
    render();
    dialog.scrollTop=0;
    filter.focus();
  }
  function render() {
    if (write) write.hidden=filter.value!=='matching';
    context.hidden=filter.value!=='matching' || !context.textContent;
    help.textContent=filter.value==='matching' ?
      'These reviews cite the same code and category in PR #'+current.number+'. Behavior may have changed. Ratings stay private to Argus.' :
      'Earlier confirmed findings on this path in '+current.repo+'. A line number can refer to different code after an edit.';
    const include=options.find(([id])=>id===filter.value)[2];
    const rows=records.filter(include);
    const page=rows.slice(offset,offset+size);
    const n=rows.length;
    info.textContent=n ? fmt(offset+1)+'–'+fmt(offset+page.length)+' of '+fmt(n) : 'No earlier findings match';
    list.hidden=!n;
    paging.hidden=n<=size;
    previous.disabled=offset===0;
    next.disabled=offset+size>=n;
    list.replaceChildren(...page.map(record=>entry(ctx,current,finding,record,matched(record))));
  }
  render();
  const close=()=>dialog.close();
  // Release modal focus before the router focuses the linked finding.
  dialog.addEventListener('click',event=>{
    if (event.target.closest('a[href^="#/reviews/"]') && !event.button && !event.ctrlKey &&
        !event.metaKey && !event.shiftKey && !event.altKey) close();
  });
  window.addEventListener('hashchange',close);
  dialog.addEventListener('close',()=>window.removeEventListener('hashchange',close),{once:true});
}
