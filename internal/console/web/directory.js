import {h,icon,iconButton,button,select,panel,table,fmt,empty} from './ui.js';
import {automaticUsage,projectDelivery} from './automation.js';
import {savedMode,strictGate,thresholdOf} from './policy.js';

const repositoryKey=p=>p.installation+'/'+p.repo.toLowerCase();

// Installation discovery spans every connected account, even with a project
// scope active. Keep the complete inventory searchable and bound the DOM.
export function repositoryPicker(inventory,registered,query,open) {
  const keys=new Set(registered.map(repositoryKey));
  const ids=new Set(registered.map(p=>p.id));
  const available=inventory.filter(p=>!keys.has(repositoryKey(p)) && !(p.id && ids.has(p.id)))
    .map(project=>({project,name:project.repo.toLowerCase()}))
    .sort((a,b)=>a.name.localeCompare(b.name));
  const search=h('input',{type:'search',autofocus:true,value:query,
    placeholder:'Find an owner or repository',autocomplete:'off',autocapitalize:'off',spellcheck:'false',oninput:filter});
  const previous=iconButton('left','Previous repositories',()=>render(start-limit));
  const next=iconButton('right','Next repositories',()=>render(start+limit));
  const pages=h('div','repo-pages',previous,next);
  const summary=h('small',{role:'status'});
  const list=h('select',{name:'index',size:Math.min(6,Math.max(3,available.length)),required:true,
    'aria-label':'GitHub repositories',onchange:selectRepository});
  const detail=h('div',{class:'repo-detail',role:'status'});
  const existing=h('div','repo-existing');
  const missing=h('p','repo-missing','Check the GitHub App’s repository access and any pending organization approval. Archived or disabled repositories are hidden.');
  const region=h('div','repo-inventory',h('div','repo-heading',summary,pages),list,detail,existing,missing);
  const limit=50;
  let matches, start, confirm;
  search.addEventListener('keydown',event=>{
    if (event.key!=='Enter' || event.isComposing) return;
    event.preventDefault();
    if (!list.hidden) list.focus();
  });
  function selectRepository() {
    const project=list.selectedIndex>=0 && matches[start+list.selectedIndex]?.project;
    confirm.disabled=!project;
    detail.hidden=confirm.disabled;
    if (!detail.hidden) detail.replaceChildren(h('strong','',project.repo),
      h('span','muted',project.private?'Private':'Public',project.branch?' · '+project.branch:''));
  }
  function render(offset) {
    const paging=document.activeElement===previous || document.activeElement===next;
    start=offset;
    const total=matches.length, end=Math.min(total,start+limit);
    pages.hidden=total<=limit;
    previous.disabled=start===0;
    next.disabled=end>=total;
    summary.textContent=total>limit ? fmt(start+1)+'–'+fmt(end)+' of '+fmt(total)+' available' :
      total ? fmt(total)+' available' : '';
    list.replaceChildren(...matches.slice(start,end).map(({project:p},i)=>
      h('option',{value:start+i},p.repo+(p.private?' · Private':' · Public'))));
    list.hidden=list.disabled=!total;
    list.selectedIndex=-1;
    list.scrollTop=0;
    selectRepository();
    if (paging && document.activeElement!==previous && document.activeElement!==next) list.focus();
  }
  function filter() {
    const term=search.value.trim().toLowerCase();
    matches=term ? available.filter(p=>p.name.includes(term)) : available;
    const added=term ? registered.filter(p=>p.repo.toLowerCase().includes(term)) : [];
    existing.hidden=!added.length;
    existing.replaceChildren();
    if (added.length) {
      if (matches.length) existing.append(h('small','',fmt(added.length)+' already added'));
      const links=added.length>3 ? added.filter(p=>p.repo.toLowerCase()===term) : added;
      if (!links.length) existing.append(h('small','','Narrow your search to open a project.'));
      for (const p of links) existing.append(button('Open '+p.repo,()=>open(p),'projects','small'));
    }
    missing.hidden=Boolean(matches.length || added.length);
    render(0);
    if (!matches.length) summary.textContent=added.length ? fmt(added.length)+' already added' : term?'No matching repositories':'No new repositories';
  }
  return {
    search,region,
    start(button) { confirm=button; filter(); },
    read(data,projects) {
      const value=data.get('index');
      const project=value!==null && value===list.value && matches[Number(value)]?.project;
      if (!project) throw new Error('Select a repository first.');
      if (projects.some(p=>repositoryKey(p)===repositoryKey(project) || (project.id && p.id===project.id))) {
        throw new Error('This project was already added. Refresh repositories to open it.');
      }
      return project;
    }
  };
}

// Compare only the current organization's registered projects. Search terms
// and filters live in memory and never become part of a URL or an API call.
export function projectDirectory(ctx,row) {
  const selection=ctx.view.directory || {};
  ctx.view.revalidateAt=Infinity;
  const projects=ctx.projects.map(p=>{
    const [label,tone,reason]=projectDelivery(ctx,p);
    const states=[p.enabled?'enabled':'paused'];
    if (p.enabled && p.private && automaticUsage(p)?.blocked) states.push('capped');
    const commandsOff=p.enabled && p.private && p.allowCommands && !ctx.system.webhook;
    if (commandsOff || (tone==='amber' && reason!=='quota')) states.push('attention');
    const provider=p.models?.length ? 'Heimdallm' : 'Astra';
    const visibility=typeof p.private==='boolean' ? (p.private?'private':'public') : '';
    const terms=[p.repo,p.branch,provider,visibility].join(' ').toLowerCase();
    return {p,provider,terms,states,warning:tone==='amber'?label:'',overdue:reason==='overdue'};
  });
  const search=h('input',{type:'search',placeholder:'Find a project',value:selection.query,
    'aria-label':'Filter projects','aria-description':'Match a repository, branch, visibility or provider.',
    autocomplete:'off',autocapitalize:'off',spellcheck:'false',oninput:render});
  const statuses=[['','All statuses'],['attention','Needs attention'],['capped','Starts capped'],['enabled','Enabled'],['paused','Paused']];
  const state=select('Project status',statuses.map(([id,label])=>[id,id ?
    label+' ('+fmt(projects.filter(item=>item.states.includes(id)).length)+')' : label]),selection.status,render);
  const mode=select('Project review mode',[
    ['','All review modes'],['manual','Manual'],['polling','Checks GitHub'],['signed','Signed webhooks']
  ],selection.mode,render);
  const rule=select('Project merge rule',[
    ['','All merge rules'],['off','Check off'],['high','Critical and high'],['all','Any confirmed'],['strict','Strict mode']
  ],selection.rule,render);
  const clear=button('Clear filters',()=>{
    search.value=state.value=mode.value=rule.value='';
    render();
    search.focus();
  },'close','small quiet');
  const selected=h('small','directory-applied');
  const toggle=button('Filters',()=>{
    ctx.view.directory.expanded=!ctx.view.directory.expanded;
    updateFilters();
  },'down','directory-toggle');
  toggle.setAttribute('aria-controls','directory-options');
  const controls=h('div',{class:'directory-filters',role:'group','aria-label':'Project filters'},
    h('div','directory-search',icon('search',16),search),toggle,
    h('div',{class:'directory-options',id:'directory-options'},state,mode,rule),selected);
  const count=h('span',{role:'status','aria-atomic':'true'});
  const list=h('div','directory-list');
  function updateFilters() {
    const open=Boolean(ctx.view.directory.expanded);
    toggle.setAttribute('aria-expanded',String(open));
    controls.toggleAttribute('data-expanded',open);
    selected.textContent=[state,mode,rule].filter(control=>control.value)
      .map(control=>control.selectedOptions[0].textContent).join(' · ');
  }
  function render() {
    const terms=search.value.toLowerCase().trim().split(/\s+/);
    ctx.view.directory={query:search.value,status:state.value,mode:mode.value,rule:rule.value,
      expanded:ctx.view.directory?.expanded};
    updateFilters();
    const rows=projects.filter(({p,states,terms:haystack})=>
      (!state.value || states.includes(state.value)) &&
      (!mode.value || savedMode(p)===mode.value) &&
      (!rule.value || (rule.value==='strict' ? strictGate(p.gate) : thresholdOf(p.gate)===rule.value)) &&
      terms.every(term=>haystack.includes(term)));
    clear.hidden=!(search.value || state.value || mode.value || rule.value);
    count.textContent=(clear.hidden?'':fmt(rows.length)+' of ')+fmt(projects.length)+
      (projects.length===1?' repository':' repositories');
    list.replaceChildren(rows.length ?
      table(['Repository','Reviews','Policy','Context','Actions'],rows.map(row),'projects-table') :
      empty('search','No matching projects','Try another repository name or clear the filters.'));
  }
  render();
  const directory=panel(count,clear,controls,list);
  directory.classList.add('project-directory');
  return directory;
}
