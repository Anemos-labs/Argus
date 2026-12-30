import {h,button} from './ui.js';

// Both review lists use the same filters on small screens. Keep every
// non-default choice visible and removable when the controls collapse.
export function reviewToolbar(view,search,options,summary) {
  const controls=options.filter(Boolean);
  const count=h('span',{'aria-hidden':'true'});
  const toggle=button(['Filters',count],()=>{
    view.filtersOpen=!view.filtersOpen;
    toggle.setAttribute('aria-expanded',String(view.filtersOpen));
  },'settings','run-filter-toggle');
  toggle.setAttribute('aria-expanded',String(Boolean(view.filtersOpen)));
  toggle.setAttribute('aria-controls','run-filters');
  const applied=h('div','run-filter-tags');
  const toolbar=h('div','filters review-filters',search,toggle,
    h('div',{id:'run-filters'},controls),applied,summary);
  function update() {
    const active=controls.filter(input=>input.selectedIndex>0);
    count.textContent=active.length || '';
    applied.replaceChildren(...active.map(input=>{
      const label=input.selectedOptions[0].textContent;
      const remove=button(label,()=>{
        input.selectedIndex=0;
        input.dispatchEvent(new Event('change'));
        toggle.focus();
      },'close','small');
      remove.setAttribute('aria-label','Remove '+label);
      return remove;
    }));
    return active.length;
  }
  return {toolbar,update};
}
