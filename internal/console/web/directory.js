import {h,icon,button,select,panel,table,fmt,empty} from './ui.js';
import {automaticUsage,projectDelivery} from './automation.js';
import {savedMode,strictGate,thresholdOf} from './policy.js';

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
  list.addEventListener('click',event=>{
    const link=event.target.closest('a[href^="#/projects/"]');
    if (!link || event.defaultPrevented || event.button || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
    ctx.navigationState.directory={path:link.hash.slice(2),options:{...ctx.view.directory}};
  });
  render();
  const directory=panel(count,clear,controls,list);
  directory.classList.add('project-directory');
  return directory;
}
