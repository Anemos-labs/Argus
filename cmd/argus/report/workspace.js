// A path can appear at multiple steps, even if the edits cancel out.
// Keep this list independent from the review and the scan inventory.
function stageLabel(f) {
  return [f.committed && 'Committed',f.staged && 'Staged',f.unstaged && 'Unstaged',
    f.restored && 'No net change'].filter(Boolean).join(' → ');
}

function workspaceOverview(parent,r,files,visit) {
  const w=r.workspace;
  if (!w || w.unavailable || !w.files?.length) return;
  const totals=[];
  if (r.mergeBase) totals.push(w.committed+' committed');
  totals.push(w.staged+' staged');
  if (w.target==='worktree') totals.push(w.unstaged+' unstaged');
  const summary=element('summary','','Staging details',element('span','',totals.join(' · ')));
  if (w.split || w.restored) {
    parent.className='attention';
    summary.append(element('strong','',w.split?amount(w.split,'file')+' edited after staging':
      amount(w.restored,'file')+' with no net change'));
  }
  const body=element('div','stage-body');
  parent.append(summary,body);
  parent.hidden=false;
  if (w.split) body.append(element('p','','Your next commit will include an earlier version of '+(w.split===1?'one file':w.split+' files')+'. Preview it with ',element('code','','argus check --staged'),'.'));
  if (w.restored) body.append(element('p','',amount(w.restored,'file')+(w.restored===1?' matches ':' match ')+
    (r.mergeBase?'the branch point':r.head?'the last commit':'the empty starting point')+' again. Those edits cancel out.'));
  if (w.omitted) body.append(element('p','',amount(w.omitted,'additional path')+
    ' included in the totals. The filters below cover the first '+w.files.length.toLocaleString('en')+' paths.'));

  const controls=element('div','stage-controls');
  const filter=element('select');
  filter.setAttribute('aria-label','Show edits');
  const options=[
    ['All edits',()=>true],['Staged',f=>f.staged],['Unstaged',f=>f.unstaged],
    ['Committed',f=>f.committed],['Edited after staging',f=>f.staged && f.unstaged],['No net change',f=>f.restored]
  ];
  for (const [i,[name,include]] of options.entries()) {
    if (!w.files.some(include)) continue;
    const option=element('option','',name);
    option.value=i;
    filter.append(option);
  }
  filter.value='0';
  const count=element('span');
  count.setAttribute('role','status');
  const search=element('input');
  search.type='search';
  search.placeholder='Filter edits by path';
  search.setAttribute('aria-label',search.placeholder);
  search.autocomplete='off';
  search.spellcheck=false;
  controls.append(filter);
  if (w.files.length>10) controls.append(search);
  controls.append(count);
  const results=element('div','stage-files');
  body.append(controls,results);
  function show() {
    const query=search.value.trim().toLowerCase();
    const [,include]=options[filter.value];
    const rows=w.files.filter(f=>include(f) && f.path.toLowerCase().includes(query));
    count.textContent=amount(rows.length,'file');
    results.replaceChildren();
    if (!rows.length) return results.append(element('p','','No matching edits. Try another path or select All edits.'));
    list(results,rows,f=>{
      const file=files.get(f.path);
      const path=file?button(f.path,()=>visit(file),'text path-link'):element('code','',f.path);
      return element('div','stage-file',path,element('span',f.staged && f.unstaged?'warning':'',stageLabel(f)));
    });
  }
  filter.addEventListener('change',show);
  search.addEventListener('input',show);
  show();
}
