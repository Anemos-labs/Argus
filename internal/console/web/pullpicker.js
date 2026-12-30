import {h, icon, button, badge, field, hash, relative, note} from './ui.js';
import {reviewHistoryFor} from './revision.js';
import {reviewStartHint} from './automation.js';

// Read the identity locally. A pasted URL is never fetched or sent as part
// of a request. Only a registered project ID and an integer reach the API.
const link = /^https:\/\/github\.com\/([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)\/pull\/([0-9]+)(?:\/(?:files|changes|checks|commits(?:\/[0-9a-f]{7,64})?))?\/?(?:[?#][^\s\\]*)?$/i;
const reference = /^(?:([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)#|#?)([0-9]+)$/;

export function pullReference(raw) {
  const text=raw.trim();
  if (text.length>4096) return null;
  const match=text.match(reference) || text.match(link);
  if (!match) return null;
  const number=Number(match[2]);
  if (!Number.isInteger(number) || number<1 || number>2147483647) return null;
  return {repo:match[1]?.toLowerCase(),number};
}

export function matchesRepo(ref,project) {
  return Boolean(ref && project && (!ref.repo || project.repo.toLowerCase()===ref.repo));
}

// Hash-prefixed numbers and GitHub references identify an exact PR. Plain
// numbers can still match a commit fragment, filename or line number.
export function resultSearch(term,cache,describe) {
  const tests=term.trim().toLowerCase().split(/\s+/).filter(Boolean).map(word=>{
    const ref=pullReference(word);
    if (ref && (ref.repo || word.startsWith('#'))) return run=>ref.number===run.number && matchesRepo(ref,run);
    return (run,item)=>{
      const key=item || run;
      if (!cache.has(key)) cache.set(key,describe(run,item).toLowerCase());
      return cache.get(key).includes(word);
    };
  });
  return (run,item)=>tests.every(test=>test(run,item));
}

function pullSummary(ctx,project,pull,partial) {
  const history=reviewHistoryFor(ctx.runs,project,pull);
  const start=!history.length && project.automatic && reviewStartHint(ctx,project,pull,partial);
  return h('span', 'pull-summary',
    h('span', 'pull-title', h('code', '', '#' + pull.number), h('bdi', '', pull.title || 'Untitled pull request')),
    h('span', 'pull-details', pull.draft && badge('Draft', 'neutral', false),
      pull.baseRef && h('span', 'inline', icon('branch',14), h('bdi', '', pull.baseRef)),
      pull.head && hash(pull.head), pull.updatedAt && relative(pull.updatedAt)),
    history.map(item=>h('span','pull-history',icon('clock',14),item.label+' · '+item.result)),
    start && h('span','pull-history',icon('clock',14),start.label+' · '+start.detail));
}

// Loading, filtering and selecting a PR never request a preview. Only the
// separate review form can start the commit-bound approval flow.
export function pullPicker(ctx,choose,options,number,previous) {
  const input=h('input',{type:'search',name:'number',autofocus:true,required:true,value:number,
    'aria-describedby':'pr-hint',placeholder:'#42, GitHub link, title, branch or commit',autocapitalize:'off',
    autocomplete:'off',spellcheck:'false'});
  const hint=h('div',{id:'pr-hint',class:'pull-hint',role:'status'});
  const list=h('div','picker-list');
  const status=h('div',{class:'pull-status',role:'status'});
  const partial=h('div','pull-partial');
  const refreshLabel=h('span','','Refresh list');
  const refresh=button(refreshLabel,()=>load(),'refresh','quiet small');
  const section=h('section',{class:'open-pulls','aria-label':'Open pull requests'},
    field('Pull request number, link or search',input),hint,
    h('div','pull-heading',h('h3','inline',icon('reviews',16),'Open pull requests'),refresh),
    status,partial,list);
  let request=0, rows=[], submit, selected;
  const project=()=>options.find(p=>p.id===choose.value);
  function filter() {
    if (!rows.length) return;
    const text=input.value.trim().toLowerCase();
    const ref=pullReference(text);
    const valid=matchesRepo(ref,project());
    const matches=ref ? rows.filter(row=>valid && row.number===ref.number) :
      rows.filter(row=>row.terms.includes(text));
    const direct=valid && !matches.length;
    status.textContent=direct ? '#'+ref.number+' is outside this list. Preview it directly or choose a listed PR.' :
      matches.length ? 'Showing '+matches.length+' of '+rows.length+' · Most recent first' :
      'No matching pull requests.';
    list.replaceChildren(...(direct?rows:matches).map(row=>row.element));
    list.scrollTop=0;
  }
  function update() {
    const text=input.value.trim();
    const ref=pullReference(text);
    const ready=matchesRepo(ref,project());
    submit.disabled=!ready;
    input.removeAttribute('aria-invalid');
    hint.replaceChildren();
    if (ready) {
      hint.append(icon('reviews',14),h('bdi','',project().repo+' #'+ref.number));
    } else if (ref?.repo) {
      input.setAttribute('aria-invalid','true');
      const other=options.find(p=>matchesRepo(ref,p));
      if (other) {
        const change=button('Use '+other.repo+' #'+ref.number,()=>{
          choose.value=other.id;
          choose.dispatchEvent(new Event('change',{bubbles:true}));
          input.value=String(ref.number);
          update();
          input.focus();
        },'right','quiet small');
        hint.append('This PR belongs to another project.',change);
      } else hint.append('This project is unavailable here. Check the organization, project and provider.');
    } else if (/^(?:https?:|[^\s]+:\/\/|github\.com\/|#?[0-9]+$|#)/i.test(text)) {
      input.setAttribute('aria-invalid','true');
      hint.append('Use a positive PR number or a link like https://github.com/owner/repo/pull/42.');
    } else if (text) hint.append('Select a matching PR below to preview it.');
    filter();
  }
  function clear() {
    selected?.setAttribute('aria-pressed','false');
    selected=null;
    previous=null;
    const error=section.closest('form').querySelector('.form-error');
    error.hidden=true;
  }
  input.addEventListener('input',()=>{clear();update();});
  input.addEventListener('keydown',event=>{
    if (event.isComposing) return;
    if (event.key==='Enter') {
      event.preventDefault();
      if (!submit.disabled) submit.focus();
      else list.firstElementChild?.focus();
    } else if (event.key==='ArrowDown' && list.childElementCount) {
      event.preventDefault();
      list.firstElementChild.focus();
    }
  });
  list.addEventListener('keydown',event=>{
    if (!['ArrowUp','ArrowDown'].includes(event.key)) return;
    const item=event.target.closest('.pull-item');
    if (!item) return;
    event.preventDefault();
    if (event.key==='ArrowUp') (item.previousElementSibling || input).focus();
    else (item.nextElementSibling || item).focus();
  });
  async function load() {
    const dialog = section.closest('dialog');
    if (!dialog?.open || dialog.hasAttribute('aria-busy')) return;
    const id = choose.value;
    const current = ++request;
    // Check the request as well as the project. A → B → A can leave an
    // earlier request for A in flight long after a newer list has arrived.
    const live = () => dialog.open && section.isConnected && request === current && choose.value === id;
    rows = [];
    selected = null;
    list.replaceChildren();
    partial.replaceChildren();
    refresh.disabled = true;
    refreshLabel.textContent = 'Refresh list';
    status.textContent = 'Loading open pull requests…';
    list.setAttribute('aria-busy','true');
    try {
      const result = await ctx.get('projects/' + encodeURIComponent(id) + '/pulls');
      if (!live()) return;
      const pulls = result?.pulls;
      if (pulls !== null && !Array.isArray(pulls)) throw new Error('Could not read the open pull request list.');
      rows = (pulls || []).map(pull => {
        const element = h('button',{type:'button',class:'picker-item pull-item','aria-pressed':'false',
          onclick:() => {
            if (!live() || !element.isConnected || dialog.hasAttribute('aria-busy')) return;
            clear();
            selected = element;
            element.setAttribute('aria-pressed','true');
            input.value=String(pull.number);
            previous={head:pull.head,base:pull.base,baseRef:pull.baseRef};
            update();
            submit.focus();
          }},pullSummary(ctx,project(),pull,result.partial),icon('right'));
        const terms = ['#' + pull.number,pull.title,pull.baseRef,pull.head,pull.draft && 'draft']
          .filter(Boolean).join(' ').toLowerCase();
        return {terms,element,number:pull.number};
      });
      if (result.partial) partial.append(note('GitHub returned a partial list. Enter the PR number manually if it is missing.','amber'));
      if (rows.length) filter();
      else status.textContent = result.partial ? 'No pull requests in this response.' : 'No open pull requests in this project.';
    } catch (err) {
      if (!live()) return;
      status.replaceChildren(note(err.message,'red'));
      refreshLabel.textContent = 'Retry';
    } finally {
      if (live()) {
        list.removeAttribute('aria-busy');
        refresh.disabled = false;
      }
    }
  }
  return {
    section,
    start(dialog) {
      submit=dialog.querySelector('button[type=submit]');
      update();
      load();
    },
    reset() {
      input.value='';
      clear();
      rows=[];
      update();
      load();
    },
    read(data,selectedProject) {
      const ref=pullReference(data.get('number'));
      if (!matchesRepo(ref,selectedProject)) throw new Error('Select a pull request for this project.');
      return {number:ref.number,previous};
    }
  };
}
