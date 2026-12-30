import {h,button,anchor,capitalize} from './ui.js';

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

export const inboxPath='reviews?view=findings';
export const openPath='reviews?view=open';
export const canListPulls=ctx=>ctx.system.github && !ctx.system.offline && ctx.projects.some(p=>p.enabled);
export const openLink=ctx=>canListPulls(ctx) && anchor(openPath,'Open PRs','button','reviews');

// The dashboard and its drill-downs use the same local calendar days, even
// when a daylight saving change makes the interval longer or shorter.
export const reviewRanges = ['7','14','30'].map(days=>[days,'Last '+days+' days']);
export function reviewPeriod(days) {
  if (!reviewRanges.some(([value])=>value===days)) return {until:Infinity,includes:()=>true};
  const end = new Date();
  end.setHours(24,0,0,0);
  const start = new Date(end);
  start.setDate(start.getDate()-Number(days));
  const includes = run => {
    const requested = Date.parse(run.createdAt);
    return requested>=start && requested<end;
  };
  return {until:end.getTime(),includes};
}

// Only known filter choices belong in the fragment. Search text can include
// private paths or findings and stays in the current view.
export const filters = {
  scope:[['','Current'],['all','All history'],['closed','Closed & merged'],['followups','Follow-ups']],
  type:[['','All runs'],['review','PR reviews'],['map','Code maps']],
  days:[['','All dates'],...reviewRanges],
  status:[['','All statuses'],['active','Running or queued'],['finished','All passes finished'],
    ...['queued','running','completed','failed','partial','canceled','skipped'].map(x=>[x,capitalize(x)])],
  focus:[['','All outcomes'],['attention','Latest check issues'],['supply','Dependencies and builds'],
    ['action','Action required'],['failed','Check failed'],['passed','Check passed'],['neutral','Neutral · Not blocking'],['rules','Safeguard failures'],
    ['critical','High or critical'],['findings','Any findings'],['unconfirmed','Unconfirmed concerns'],['usage','Reported usage']]
};

function validFilter(key,value) {
  return filters[key].some(([choice])=>choice===value) ? value : '';
}

export function reviewFilters(query) {
  const params = new URLSearchParams(query);
  return Object.fromEntries(Object.keys(filters).map(key=>[key,validFilter(key,params.get(key))]));
}

export function reviewsPath(view) {
  if (view.inbox) return inboxPath;
  if (view.openPulls) return openPath;
  const params = new URLSearchParams();
  for (const key of Object.keys(filters)) {
    const value = validFilter(key,view[key]);
    if (value) params.set(key,value);
  }
  const query = params.toString();
  return 'reviews' + (query ? '?'+query : '');
}
