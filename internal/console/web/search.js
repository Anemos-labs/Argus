import {h, icon, anchor, button, modal, muted, capitalize} from './ui.js';
import {blocked, editProject, runDialog} from './projects.js';
import {checkLabel} from './revision.js';
import {matchesRepo, pullReference} from './reviewsearch.js';
import {findingShortcuts} from './findinginbox.js';
import {inboxPath,openPath,canListPulls} from './reviewfilters.js';

function report(run) {
  const check=run.status==='completed' && checkLabel(run);
  return {
    name:run.repo + (run.number ? ' #'+run.number : ' · Code map'),
    key:run.number?'reviews':'map',target:'reviews/'+encodeURIComponent(run.id),
    detail:[run.head?.slice(0,8),check || capitalize(run.status)].filter(Boolean).join(' · '),
    extras:[run.pullTitle,run.baseRef,run.head,run.status].join(' '),
    run
  };
}

// Actions may open an editor or prefill a request, never save settings or
// request an approval. Use fresh project data after a background refresh.
export function searchConsole(context,pages) {
  const ctx=context();
  if (!ctx) return;
  const input=h('input',{type:'search','aria-label':'Search console',autofocus:true,
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',placeholder:'Project, finding, file or PR link'});
  const list=h('div','results');
  const status=h('span',{role:'status'});
  const toggle=button('Actions',()=>{
    input.value=input.value.startsWith('>')?'':'> ';
    filter();
    input.focus();
  },'right','small quiet');
  const dialog=modal('Search',h('div','palette',
    h('div','search-input',icon('search'),input,h('kbd','','Esc')),
    h('div','search-scope',h('bdi','ellipsis',ctx.scope || 'All organizations'),status,
      !ctx.demo && ctx.projects.length>0 && toggle),list),'search-dialog');
  const projects=ctx.projects.map(p=>({name:p.repo,key:'projects',project:p,
    target:'projects/'+encodeURIComponent(p.id),detail:'Project'}));
  let runs=ctx.runs.map(report);
  let shortcuts=findingShortcuts(ctx);
  const items=[
    ...Object.entries(pages).map(([key,[name]])=>({name,key,target:key,detail:'Page'})),
    {name:'Findings',key:'scan',target:inboxPath,detail:'Saved findings'},
    ...(canListPulls(ctx)?[{name:'Open PRs',key:'reviews',target:openPath,detail:'GitHub',extras:'pull requests needs review'}]:[]),
    ...projects
  ];
  function review(p,number) {
    return {name:number?'Review '+p.repo+' #'+number:'Review a PR · '+p.repo,key:'play',
      detail:number?'Open picker':'Choose PR',project:p,number,extras:'run review'};
  }
  const actions=ctx.demo?[]:ctx.projects.flatMap(p=>[
    !blocked(ctx,'review',p) && review(p),
    {name:'Edit settings · '+p.repo,key:'settings',detail:'Project',project:p,extras:'policy triggers models rules'}
  ].filter(Boolean));
  function open(item) {
    const now=context();
    const p=now?.projects.find(p=>p.id===item.project.id && p.repo===item.project.repo);
    if (!p || now.demo || now.scope!==ctx.scope || ctx.sessionEpoch!==now.sessionEpoch) {
      status.textContent='Project changed. Reopen search.';
      return;
    }
    if (item.key==='play') {
      const reason=blocked(now,'review',p);
      if (reason) { status.textContent=reason;return; }
    }
    dialog.close();
    if (item.key==='play') runDialog(now,p,false,item.number);
    else editProject(now,p);
  }
  function result(item) {
    const name=h('bdi','ellipsis',item.name);
    const el=item.target?anchor(item.target,name,'result',item.key):
      button(name,()=>open(item),item.key,'result');
    if (item.target) el.addEventListener('click',()=>dialog.close());
    el.title=item.name;
    if (item.run?.pullTitle) {
      name.append(h('small','ellipsis result-title',h('bdi','',item.run.pullTitle)));
      el.title+=' · '+item.run.pullTitle;
    }
    if (item.location) {
      name.append(h('small','ellipsis',item.location));
      el.title+=' · '+item.location;
    }
    el.append(muted(item.detail));
    return el;
  }
  function filter() {
    const text=input.value.trim().toLowerCase();
    const commands=text.startsWith('>');
    toggle.setAttribute('aria-pressed',String(commands));
    const term=commands?text.slice(1).trim():text;
    const ref=pullReference(term);
    let results, count;
    if (ref && (ref.repo || term.startsWith('#') || commands)) {
      // Show only this PR's saved reports. Never infer a repository from a
      // bare number or search across an organization boundary.
      const matches=commands?[]:runs.filter(({run})=>run.number===ref.number && matchesRepo(ref,run));
      const choices=ctx.demo?[]:ctx.projects.filter(p=>matchesRepo(ref,p) && !blocked(ctx,'review',p));
      const requests=choices.map(p=>review(p,ref.number));
      results=[...matches.slice(0,1),...requests,...matches.slice(1)];
      if (!commands && ref.repo && !requests.length) results.push(...projects.filter(item=>matchesRepo(ref,item.project)));
    } else {
      const words=term.split(/\s+/);
      const matches=item=>{
        const haystack=[item.name,item.detail,item.extras].join(' ').toLowerCase();
        return words.every(word=>haystack.includes(word));
      };
      results=commands?actions.filter(matches):[...items,...runs].filter(matches);
      if (term && !commands) {
        const reports=new Set(results.map(item=>item.run));
        count=results.length;
        for (const item of shortcuts(term,reports)) {
          if (count++<40) results.push(item);
        }
        const options=actions.filter(matches);
        results.push(...options);
        count+=options.length;
      }
    }
    count ??= results.length;
    status.textContent=count>40?'First 40 of '+count:count+(count===1?' result':' results');
    list.replaceChildren(...results.slice(0,40).map(result));
    list.scrollTop=0;
    if (!results.length) list.append(h('p','muted',commands?'No matching actions.':'No matches in this workspace.'));
  }
  input.addEventListener('input',filter);
  dialog.addEventListener('pull-status',()=>{
    const now=context();
    if (!now || now.scope!==ctx.scope || ctx.sessionEpoch!==now.sessionEpoch || now.demo!==ctx.demo) return;
    runs=now.runs.map(report);
    shortcuts=findingShortcuts(now);
    // Never replace a result under the keyboard cursor.
    if (document.activeElement===input) filter();
  });
  dialog.addEventListener('keydown',event=>{
    if (event.isComposing) return;
    const matches=[input,...list.querySelectorAll('.result')];
    const index=matches.indexOf(document.activeElement);
    if (index<0 || matches.length<2) return;
    if (event.key==='ArrowDown' || event.key==='ArrowUp') {
      event.preventDefault();
      matches[(index+(event.key==='ArrowDown'?1:-1)+matches.length)%matches.length].focus();
    } else if (event.key==='Enter' && index===0) {
      event.preventDefault();
      matches[1].click();
    }
  });
  filter();
  input.focus();
}
