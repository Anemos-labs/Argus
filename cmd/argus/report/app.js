// A self-contained snapshot. The browser never needs access to the checkout.
function scopeSummary(r,scan) {
  if (r.workspace) {
    const staged=r.workspace.target==='staged';
    if (r.mergeBase) return (scan?'Comparing the whole project at the branch point and now. ':'Branch changes since the split. ')+
      (staged?'Includes staged changes only after the last commit.':'Includes staged and unstaged edits to tracked files.');
    if (staged) return 'The whole project as it would look after your next commit.';
    return scan?'The whole project with tracked edits. Untracked files stay out.':'Staged and unstaged edits together. Untracked files stay out.';
  }
  if (r.comparison) return 'Comparing the whole repository at the branch point and the selected commit.';
  if (scan) return 'Files at the selected commit.';
  if (r.followUp) return 'Tracked changes since the reviewed commit.';
  if (r.scope==='base') return 'Committed changes since the merge base.';
  if (r.scope==='staged') return 'Changes ready to commit. Unstaged edits stay out.';
  return 'Edits since staging. Untracked files stay out.';
}

function commitLine(r) {
  return (!r.workspace && (r.scope==='scan' || r.scope==='base')?'Selected commit · ':'HEAD · ')+r.head;
}

function treeLine(r) {
  return r.scope==='scan' && !r.comparison?'Scanned Git tree · '+r.afterTree:'Git trees · '+r.beforeTree+' → '+r.afterTree;
}

function overview(r,scan,gapSummary) {
  const notice=message=>document.getElementById('notices').append(element('p','',message));
  const info=text=>document.getElementById('coverage').append(element('p','',text));
  const {review:v,map:m,patterns:p}=r;
  const subtitle=document.getElementById('subtitle');
  const note=!r.coverage?'No tests or models ran.':r.comparison?'Imported results apply only to the second scan. No tests or models ran.':
    'Results imported from your test runs. Argus ran no tests or models.';
  subtitle.textContent=scopeSummary(r,scan)+' '+note;
  if (r.workspace?.unavailable) notice('Could not separate the edits. Check the staging area in Git.');
  if (r.filtered) notice('Git filters affect '+amount(r.filtered,'path')+'. Argus kept the staged versions. Stage the intended edits and check again.');
  if (gapSummary) notice(gapSummary);
  if (r.gaps && !r.filtered && v?.inventoryComplete && !v.excluded && !v.binary) notice('Review evidence is incomplete. Compare against the Git changes directly.');
  if (m?.partial || m?.previousPartial || m?.importLimit) notice(r.comparison?
    'One or both maps are incomplete. Missing files or links can explain a difference.':
    'The static map is incomplete. Check unlisted dependencies manually.');
  if (v?.removedTests) info(amount(v.removedTests,'test file')+' removed. Check that the same scenarios still run.');
  if (v?.parallelPasses && !r.followUp) info('Estimated review size · '+amount(v.parallelPasses,'parallel pass','parallel passes')+
    ' or '+amount(v.standardPasses,'standard pass','standard passes')+'. Project rules still apply on GitHub.');
  if (v?.trimmed) info('Reduced surrounding text for '+amount(v.trimmed,'file')+'.');
  if (m) info('Static map · '+amount(m.files,'file')+' including '+amount(m.tests,'test file')+' · '+amount(m.links,'link')+' · '+
    (m.skipped+m.excluded)+' skipped or excluded · '+amount(m.unresolved,'unresolved import')+'.');
  if (m?.tentative) info(amount(m.tentative,'possible Go link')+' left out because multiple files matched.');
  const c=v?.context;
  if (c?.unavailable) info('Review input preview unavailable.');
  else if (c) info('Review input preview · '+(c.searchSkipped?'No excerpt search for this sample':amount(c.searchable,'searchable file'))+' · '+(c.passes?.length||0)+' of '+v.parallelPasses+
    ' parallel passes sampled.'+(c.limited || c.passes?.some(x=>x.limited)?' Some map, search or excerpt limits were reached.':''));
  if (c?.onDemand) info('Search includes '+amount(c.onDemand,'file')+' available on demand from Git.');
  if (c?.partlySearchable) info('Argus hid potentially sensitive lines in '+amount(c.partlySearchable,'file')+' outside the changes.');
  if (c?.oversized) info('Related code search skipped '+amount(c.oversized,'file')+' over 8 MiB.');
  if (c?.missingObjects) info('Git could not supply '+amount(c.missingObjects,'file')+' for related code search.');
  if (p) info('Recent edits · '+amount(p.compared,'commit comparison')+' · '+p.broad+' broad changes skipped.'+
    (p.limited?' The history sample reached a limit.':'')+' Files can change together without sharing an import.');
  if (r.followUp) info('Plan based on '+r.followUp.head+'. Test routes focus on the selected findings.');
  if (r.head) info(commitLine(r));
  if (r.baseCommit) info('Base commit · '+r.baseCommit);
  if (r.mergeBase) info('Merge base · '+r.mergeBase);
  if (!scan || r.workspace) info(treeLine(r));
}

function checklist(data,rows,group,viewed) {
  const lines=['Argus · '+data.label,group+' · '+amount(rows.length,'path')];
  const r=data.report;
  if (r.head) lines.push(commitLine(r));
  if (r.workspace?.unavailable) lines.push('Staging details unavailable. Check the staging area in Git.');
  if (r.baseCommit) lines.push('Base commit · '+r.baseCommit);
  if (r.mergeBase && !r.comparison) lines.push('Merge base · '+r.mergeBase);
  if (r.comparison) {
    lines.push('Branch point · '+r.mergeBase);
    if (r.map.partial || r.map.previousPartial) lines.push('One or both maps are incomplete. Verify differences manually.');
  }
  if (r.coverage) lines.push('Imported results · '+r.coverage.formats.join(' + ')+' · Verify the report revision.');
  if (r.scope!=='scan' || r.workspace) lines.push(treeLine(r));
  lines.push('Marks record files viewed. Verify behavior and run the relevant tests.','');
  for (const file of rows) {
    lines.push((viewed.has(file)?'[x] ':'[ ] ')+file.path);
    if (file.workspace) lines.push('    '+stageLabel(file.workspace));
    for (const g of file.gaps) lines.push('    '+(g.line?'Line '+g.line+' · ':'')+data.reasons[g.path]);
    for (const item of file.requirements) lines.push('    Dependency or build change · '+item.name);
    for (const item of file.findings) lines.push('    '+findingState(item));
    if (file.lost) lines.push('    Lost test link · Check whether a test still covers this behavior.');
    if (file.gained) lines.push('    Gained a test link · Run the test to verify coverage.');
    for (const g of file.departed||[]) lines.push('    Left group · '+checkNames[g.kind]);
    for (const c of file.checks) lines.push('    '+(c.status?scanStatus[c.status]+' · ':'')+c.message);
    if (file.measurement) lines.push(...coverageChecklist(file.measurement));
    for (const spot of file.suggestions||[]) lines.push('    Inspect next · '+locationLabel(spot));
    for (const c of file.context) {
      // The related path might be hidden by the current filter.
      const why=c.relatedTo?'Edit at line '+c.changedLine+' shared across passes':
        previewRoute(file,c)?.join(' → ') || data.previewReasons[c.reason];
      lines.push('    Preview · Pass '+c.pass+' · '+sampleKinds[c.kind]+' · '+sampleLines(c)+(why?' · '+why:''));
    }
    for (const item of file.recordedTests||[]) lines.push('    Recorded test · '+item.path+' · '+hitSummary(item.hit));
    for (const item of file.reached||[]) lines.push('    Reached · '+item.path+' · '+hitSummary(item.hit));
    if (file.passes && (r.review.parallelPasses>1 || file.passes[0].reason)) {
      for (const pass of file.passes) lines.push('    Estimated '+pass.label.toLowerCase()+' · '+excerptStatus(pass));
      const across=file.relatedEdits?.filter(link=>link.across).length;
      if (across) lines.push('    Check '+amount(across,'direct link')+' to edits in other passes.');
    }
    lines.push(...testChecklist(file,r));
    if (!file.pick && file.impact?.route.length>1) lines.push('    '+(file.impact.previous?'Previous route · ':'')+file.impact.route.join(' → '));
  }
  return lines.join('\n')+'\n';
}

function openReport(data) {
  const $=id=>document.getElementById(id);
  const {report:r,label}=data;
  const model=indexReport(r,data.unchangedTests);
  const {groups,files,scan}=model;
  const group=$('group'), find=$('find'), remaining=$('remaining'), list=$('list'), detail=$('detail');
  const metrics=document.querySelector('.metrics');
  const viewed=new Set();
  const taskSelection=agentTasks($,data.tasks);
  const pageSize=30;
  const wide=matchMedia('(min-width:721px)');
  let rows=[], index=0, back=[];
  const current=()=>rows[index];
  const active=()=>groups.get(group.value);
  const firstGroup=groups.get('branch')?.rows.length?'branch':r.followUp?'findings':scan?'all':groups.get('checks').rows.length?'checks':'edited';

  $('title').textContent=label;
  $('kind').textContent=scan?'Repository scan':r.followUp?'Fix plan':'Local review';
  overview(r,scan,data.gapSummary);
  workspaceOverview($('workspace'),r,files,openFile);
  const passOptions=element('optgroup');
  passOptions.label='Estimated parallel passes';
  const comparisons=element('optgroup'), inventory=element('optgroup');
  comparisons.label='Since the branch point';
  inventory.label=r.workspace?'Scanned files':'Repository at the selected commit';
  for (const g of groups.values()) {
    if (!g.rows.length && ![firstGroup,'all'].includes(g.id)) continue;
    const option=element('option','',g.n?g.label+' · '+amount(g.rows.length,'file'):g.label);
    option.value=g.id;
    const section=g.n?passOptions:g.comparison?comparisons:r.comparison?inventory:group;
    section.append(option);
  }
  if (comparisons.childElementCount) group.append(comparisons);
  if (inventory.childElementCount) group.append(inventory);
  if (passOptions.childElementCount) group.append(passOptions);
  group.value=firstGroup;
  find.value='';
  remaining.checked=false;
  const singular={findings:'Plan file',all:'Indexed file',edited:'Changed file',shared:'Shared file',
    branch:'Affected file',lost:'Lost test link',gained:'Gained test link',
    tests:scan?'Test file':r.coverage?.testReports || r.testPlan?.viaEmbed?.length?'Static suggestion':'Test to try',callers:'Caller'};
  const keyGroups=r.comparison?['branch','lost','gained','all']:scan?['all','checks','shared','tests']:
    r.followUp?['findings','edited','tests','callers']:['edited','checks','tests','callers'];
  function choose(id) {
    group.value=id;
    find.value='';
    remaining.checked=false;
    filter();
  }
  if (r.coverage) coverageOverview($('imported'),r.coverage,model,choose);
  testOverview($('test-plan'),r,choose,data.unchangedTests);
  comparisonOverview($('comparison'),r,model);
  passOverview($('passes'),r,model,choose);
  for (const id of keyGroups) {
    const {rows:members,label}=groups.get(id);
    const metric=button(element('b','',members.length.toLocaleString('en')),()=>choose(id));
    metric.append(members.length===1 && singular[id] || label);
    metric.dataset.group=id;
    metric.disabled=!members.length;
    metrics.append(metric);
  }
  metrics.hidden=!files.size;
  const indirect=scan?0:groups.get('checks').rows.filter(f=>!f.changed).length;
  if (indirect) {
    $('why').hidden=false;
    $('why').textContent='“To check” includes '+amount(indirect,'related path')+' outside your edits. Follow the links to see how the changes affect them.';
  }

  function status() {
    const counts=amount(rows.length,'path')+' · '+viewed.size+' viewed overall';
    $('count').textContent=counts;
    $('clear').hidden=group.value==='all' && !find.value && !remaining.checked;
    $('download').disabled=!rows.length;
    $('saveCount').textContent=amount(rows.length,'path')+' in this view'+taskSelection(rows);
    for (const metric of document.querySelectorAll('button[data-group]')) metric.setAttribute('aria-pressed',String(group.value===metric.dataset.group));
  }
  function showList(focus) {
    const start=Math.floor(index/pageSize)*pageSize;
    const end=Math.min(start+pageSize,rows.length);
    const scroll=list.scrollTop;
    list.replaceChildren();
    for (let i=start;i<end;i++) {
      const f=rows[i], slash=f.path.lastIndexOf('/');
      const name=element('span','',element('span','filename',f.path.slice(slash+1)),
        slash===-1?null:element('span','folder',f.path.slice(0,slash+1)));
      const b=button(name,()=>select(i,wide.matches?'list':'detail'),'file');
      const done=viewed.has(f);
      const flag=group.value==='priorities' && !done ? testSignal(f) : flagFor(f,done);
      b.setAttribute('aria-label',f.path+(flag?', '+flag:''));
      b.title=f.path;
      if (index===i) b.setAttribute('aria-current','true');
      if (flag) b.append(element('span',done?'mark done':'mark',flag));
      else if (group.value==='observed') b.append(element('small','',amount(f.reached.length,'file')));
      else if (f.pick) b.append(element('small','pick-label','#'+f.pick.rank));
      else if (scan && f.source?.consumers) b.append(element('small','',amount(f.source.consumers,'caller')));
      list.append(b);
    }
    $('paging').hidden=rows.length<=pageSize;
    $('earlier').disabled=start===0;
    $('later').disabled=end===rows.length;
    $('position').textContent=(start+1)+'–'+end+' of '+rows.length;
    list.scrollTop=scroll;
    const selected=list.querySelector('[aria-current]');
    if (selected) {
      if (focus==='list') selected.focus({preventScroll:true});
      const top=selected.getBoundingClientRect().top-list.getBoundingClientRect().top;
      if (top<0 || top+selected.offsetHeight>list.clientHeight) list.scrollTop+=top;
      if (focus==='list') selected.scrollIntoView({block:'nearest'});
    }
  }
  function openFile(file,pass) {
    const i=rows.indexOf(file);
    if (current() && (current()!==file || pass)) back.push({group:group.value,text:find.value,remaining:remaining.checked,selected:current()});
    if (back.length>50) back.shift();
    if (!pass && i!==-1) return select(i,'detail');
    group.value=pass || 'all';
    find.value='';
    remaining.checked=false;
    update(file,'detail');
  }
  function goBack() {
    const state=back.pop();
    group.value=state.group;
    find.value=state.text;
    remaining.checked=state.remaining;
    update(state.selected,'detail');
  }

  function showDetail(focus) {
    detail.replaceChildren();
    const file=current();
    if (!file) {
      const heading=!files.size?(scan?'No indexed files':r.gaps?'No paths to display':'No changes in this comparison'):
        !find.value && remaining.checked?'All paths in this view marked as viewed':'No matching files';
      detail.append(element('h2','',heading));
      if (files.size) {
        detail.append(element('p','','Change the search or show all paths in the report.'),button('Show all paths',clear,'text'));
      } else if (!scan) detail.append(element('p','','Stage new files with git add before checking them.'));
      if (focus) detail.focus();
      return;
    }
    const mark=element('input');
    mark.type='checkbox';
    mark.checked=viewed.has(file);
    mark.addEventListener('change',()=>markFile(mark.checked,'mark'));
    const previous=button('Previous file',()=>select(index-1,'previous'));
    const next=button('Next file',()=>select(index+1,'next'));
    previous.disabled=index===0;
    next.disabled=index===rows.length-1;
    const tools=element('div','tools',rows.length>1?element('div','',previous,next):element('small','',active().label),element('label','',mark,'Viewed'));
    if (back.length) detail.append(button('Back to '+back.at(-1).selected.path,goBack,'text'));
    if (!wide.matches) detail.append(button('Return to files',()=>select(index,'list'),'text'));
    detail.append(tools);
    details(detail,file,model,data,openFile,group.value);
    if (focus && focus!=='list') {
      let target={mark,previous,next}[focus] || detail;
      if (target.disabled) target=detail;
      target.focus({preventScroll:true});
      if (!wide.matches || detail.getBoundingClientRect().top<0) detail.scrollIntoView({block:'start'});
    }
  }
  function select(i,focus) {
    index=Math.max(0,Math.min(i,rows.length-1));
    showList(focus);
    showDetail(focus);
    if (wide.matches && focus==='list' && detail.getBoundingClientRect().top<0) {
      detail.scrollIntoView({block:'start'});
    }
    status();
  }
  function update(requested,focus) {
    const text=find.value.trim().toLowerCase();
    const observed=group.value==='observed';
    find.placeholder=observed?'Filter by test or source path':'Filter paths';
    find.setAttribute('aria-label',find.placeholder);
    rows=active().rows.filter(f=>(!remaining.checked || !viewed.has(f)) &&
      (f.key.includes(text) || observed && f.reached.some(item=>files.get(item.path).key.includes(text))));
    select(requested?rows.indexOf(requested):0,focus);
  }
  function filter() {
    back=[];
    update();
  }
  function clear() {
    find.value='';
    remaining.checked=false;
    group.value='all';
    filter();
    find.focus();
  }
  function markFile(done,focus) {
    const f=current();
    if (done) viewed.add(f);
    else viewed.delete(f);
    if (remaining.checked && done) rows.splice(index,1);
    select(index,focus);
  }
  group.addEventListener('change',filter);
  remaining.addEventListener('change',filter);
  find.addEventListener('input',filter);
  find.addEventListener('keydown',e=>{
    if (rows.length && e.key==='Enter') select(0,'list');
  });
  list.addEventListener('keydown',e=>{
    if (e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.isComposing) return;
    // Only the focused file list handles these shortcuts. Typing in
    // the search box or using browser shortcuts never changes marks.
    const i=(Math.floor(index/pageSize)*pageSize)+[...list.children].indexOf(e.target);
    const keys={ArrowUp:i-1,ArrowDown:i+1,Home:0,End:rows.length-1};
    if (Object.hasOwn(keys,e.key)) {
      e.preventDefault();
      select(keys[e.key],'list');
    } else if (e.key==='v' && !e.repeat) {
      e.preventDefault();
      index=i;
      markFile(!viewed.has(current()),'list');
    }
  });
  $('clear').addEventListener('click',clear);
  $('earlier').addEventListener('click',()=>select((Math.floor(index/pageSize)-1)*pageSize,'list'));
  $('later').addEventListener('click',()=>select((Math.floor(index/pageSize)+1)*pageSize,'list'));
  $('download').addEventListener('click',()=>{
    const blob=new Blob([checklist(data,rows,active().label,viewed)],{type:'text/plain;charset=utf-8'});
    const link=element('a');
    link.href=URL.createObjectURL(blob);
    link.download='argus-checklist.txt';
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(()=>URL.revokeObjectURL(link.href),30000);
  });
  wide.addEventListener('change',()=>showDetail());
  $('explorer').hidden=!files.size;
  $('download').parentElement.hidden=!files.size;
  if (!files.size) {
    if (scan || r.gaps) {
      $('notices').append(element('p','',scan?'There are no indexed files to explore.':
        'No paths could be listed. Check the comparison in Git.'));
    } else {
      const empty=element('section','empty-check',element('h2','','No changes in this comparison.'));
      if (data.next) {
        const {title,command}=data.next;
        const step=element('div','next-step',element('code','',command),copyReference('command',command));
        empty.append(element('div','',title),step);
      }
      $('notices').append(empty);
    }
    $('downloadHint').hidden=true;
  }
  filter();
  $('fallback').hidden=true;
  $('report').hidden=false;
}

openReport(JSON.parse(document.getElementById('data').textContent));
