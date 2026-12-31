// Paths are display data, including anything that resembles HTML, an ID or
// a URL. Navigation only selects another row already present in the report.
function element(tag,cls,...parts) {
  const node=document.createElement(tag);
  if (cls) node.className=cls;
  for (const part of parts) if (part!==undefined && part!==null) node.append(part);
  return node;
}
function button(label,action,cls) {
  const b=element('button',cls,label);
  b.type='button';
  b.addEventListener('click',action);
  return b;
}
function amount(n,unit,plural=unit+'s') {
  return n.toLocaleString('en')+' '+(n===1?unit:plural);
}
function flagFor(f,done) {
  if (done) return 'Viewed';
  if (f.gaps.length) return 'Omitted';
  if (f.lost) return 'Lost test link';
  if (f.fresh) return 'New check';
  if (f.regrouped) return 'Changed group';
  if (f.gained) return 'Gained link';
  if (f.departed) return 'Left group';
  if (f.missed) return 'Missed';
  if (f.measurement?.state==='out_of_range') return 'Out of range';
  const flag={check_tests:'No static link',test_link_lost:'Lost test link',shared_path:'Shared',removed_test:'Removed',
    lost_import:'Import',import_cycle:'Loop',identical_files:'Copy'};
  if (f.checks.length) return flag[f.checks[0].kind] || 'Check';
  return '';
}
function findingState(i) {
  const state={unchanged:'Same line',shifted:'Same text, now at line '+i.current,edited:'Line edited',
    line_removed:'Line removed',path_removed:'File removed or renamed'}[i.status] || 'Could not verify this line';
  return 'Line '+i.line+' · '+i.severity+' · '+state;
}
function list(parent,items,render) {
  const rows=element('ul');
  parent.append(rows);
  const more=button('',()=>append(true),'text');
  let count=0;
  function append(moveFocus) {
    const first=count;
    for (const item of items.slice(first,first+10)) {
      rows.append(element('li','',render(item)));
      count++;
    }
    if (count<items.length) {
      more.textContent='Show '+Math.min(10,items.length-count)+' more';
      parent.append(more);
    } else more.remove();
    if (moveFocus) {
      const next=rows.children[first];
      next.tabIndex=-1;
      next.focus();
    }
  }
  append(false);
}

// Expand only the selected file. Materializing every complete path can
// turn a single long chain in a repository scan into a quadratic report.
function nearestTestPath(files,source) {
  const paths=[source.path];
  for (let n=source.testDistance;n>0;n--) {
    const id=source.callers?.find(i=>n===1 ? files[i].test :
      !files[i].test && files[i].testDistance===n-1);
    if (id===undefined) return [];
    source=files[id];
    paths.push(source.path);
  }
  return paths.reverse();
}

const sampleKinds={changed:'Edited code',source:'Related code',test:'Test',caller:'Caller',docs:'Documentation',guidance:'Guidance'};
function locationLabel(s) {
  return 'Pass '+s.pass+' · '+sampleKinds[s.kind]+' · Line '+s.line;
}
// A relative reference for an editor. Never open a path or construct
// a command from a filename. File URLs may lack clipboard permission.
function copyLocation(path,line) {
  return copyReference('location',path+':'+line);
}
function copyReference(kind,value) {
  const status=element('small');
  status.setAttribute('role','status');
  const control=button('Copy '+kind,async()=>{
    status.replaceChildren();
    try {
      await navigator.clipboard.writeText(value);
      status.textContent='Copied';
    } catch {
      if (!status.isConnected) return;
      const text=element('code','',value);
      status.append('Copy this '+kind+' manually ',text);
      if (document.activeElement===control) window.getSelection()?.selectAllChildren(text);
    }
  },'text');
  control.setAttribute('aria-label','Copy '+kind+' '+value);
  return element('span','copy-location',control,status);
}
function sampleLines(c) {
  return c.end>c.start?'Lines '+c.start+'–'+c.end:'Line '+c.start;
}

// Test suggestions already show their current paths. Keep the pass and
// line range in the preview without adding another set of identical links.
function previewRoute(f,c) {
  if (!c.testRoute) return;
  const same=paths=>paths.length===c.testRoute.length && paths.every((p,i)=>p===c.testRoute[i]);
  if (f.pick?.routes.some(same) || !f.pick && f.impact && !f.impact.previous && same(f.impact.route)) return;
  return c.testRoute;
}

function details(parent,f,model,data,visit,selection) {
  const {report:r,reasons}=data;
  function path(p) {
    if (p===f.path || !model.files.has(p)) return element('code','',p);
    return button(p,()=>visit(model.files.get(p)),'text path-link');
  }
  function route(paths,separator='→',render=path) {
    const steps=Array.isArray(separator)?separator:null;
    const line=element('div',steps?'route test-steps':'route');
    if (paths.length>10) {
      list(line,paths,render);
      return line;
    }
    for (const [i,p] of paths.entries()) {
      if (i) line.append(element('span','edge',steps?steps[i-1]:separator));
      line.append(render(p));
    }
    return line;
  }
  function block(title,...content) {
    const area=element('section','block',element('h3','',title),...content);
    parent.append(area);
    return area;
  }
  function pathList(title,items,render) {
    if (!items.length) return;
    const section=block(title+' · '+items.length.toLocaleString('en'));
    if (items.length<=10) return list(section,items,render);
    const input=element('input');
    input.type='search';
    input.placeholder='Filter '+title.toLowerCase();
    input.setAttribute('aria-label',input.placeholder);
    input.autocomplete='off';
    input.spellcheck=false;
    // Keep the selected file and its own link filter when a developer
    // drills into a dependency and comes back to this list.
    f.filters ||= new Map();
    input.value=f.filters.get(title)||'';
    const count=element('small');
    count.setAttribute('role','status');
    const results=element('div');
    section.append(input,count,results);
    function filter() {
      f.filters.set(title,input.value);
      const term=input.value.trim().toLowerCase();
      const found=term?items.filter(i=>(i.path||i).toLowerCase().includes(term)):items;
      count.textContent=term?amount(found.length,'matching path'):'';
      results.replaceChildren();
      list(results,found,render);
    }
    input.addEventListener('input',filter);
    filter();
  }
  function links(title,items) {
    pathList(title,items,item=>{
      if (!item.route) return path(item.path);
      const steps=item.route===f.firstRoute?r.testPlan?.steps?.[f.path]:undefined;
      return element('div','',route(item.route,steps),item.previous?
        element('small','','Previous revision. Check whether this route still exists.'):
        f.firstRoute?.[0]===item.path?element('small','pick-label','Suggested test '+model.files.get(item.path).pick.rank):null);
    });
  }

  const roles=[];
  if (f.changed) roles.push(f.source.deleted?'Removed file':'Changed file');
  if (f.reached) roles.push('Recorded test');
  else if (f.source?.test || f.role==='tests') roles.push('Test');
  if (f.role==='callers') roles.push('Caller');
  if (f.findings.length) roles.push('Fix plan');
  if (f.testRank) roles.push('Test priority '+f.testRank+' of '+r.testPriorities.length);
  if (model.scan && !roles.length) roles.push('Indexed file');
  if (!roles.length) roles.push('Related path');
  parent.append(element('p','kicker',roles.join('  ·  ')),element('h2','',f.path));
  if (f.workspace) parent.append(element('p','stage-label',stageLabel(f.workspace)));
  if (f.suggestions) {
    const section=block('Where to look next');
    for (const spot of f.suggestions) section.append(element('div','line-item',
      element('p','',locationLabel(spot)),copyLocation(spot.path,spot.line)));
    section.append(element('small','','These lines fall outside the preview for the listed pass. Inspect them in your editor.'));
  }
  const src=f.source;
  if (src && (model.scan || src.mapped)) {
    const facts=src.test && !src.consumers?[]:[amount(src.consumers||0,'non-test caller')];
    if (model.scan) facts.push(amount(src.dependencies,'dependency','dependencies'));
    if (f.testRank && f.edits) facts.push(amount(f.edits,'recent edit'));
    if (!src.test) facts.push(f.viaEmbed?'Go embed only':src.testDistance===1?'Direct test link':src.testDistance?
      'Nearest test is '+amount(src.testDistance,'link')+' away':'No static test link');
    if (facts.length) parent.append(element('p','',(src.deleted?'Before removal · ':'')+facts.join('  ·  ')));
  } else if (src && !f.testGap && !f.gaps.length) {
    parent.append(element('p','','Argus cannot trace callers or tests for files outside the map.'));
  }

  if (f.gaps.length) {
    const section=block('Review gaps');
    for (const g of f.gaps) section.append(element('p','alert',
      (g.line?'Line '+g.line+' · ':'')+(reasons[g.reason] || 'Argus could not review this change.')));
  }
  if (f.requirements.length) {
    const section=block('Dependencies and builds');
    for (const req of f.requirements) section.append(element('p','',req.name));
  }
  if (f.findings.length) {
    const section=block('Findings to recheck',element('p','','Verify the behavior. A line edit alone cannot confirm a fix.'));
    list(section,f.findings,findingState);
  }
  if (f.testRank) {
    const next=testAction(f);
    const prompt=element('div','test-advice',element('strong','',testSignal(f)),element('p','',next.text));
    if (next.path) prompt.append(path(next.path));
    parent.append(prompt);
  }
  comparisonDetails(f,model,block,route);
  if (f.measurement) coverageDetail(f.measurement,block);
  const observed=item=>element('div','line-item',path(item.path),element('small','',hitSummary(item.hit)));
  if (f.recordedTests) pathList('Tests that reached this code',f.recordedTests,observed);
  if (f.reached) pathList(model.scan?'Files reached':'Edited files reached',f.reached,observed);
  if (f.checks.length) {
    const section=block('What to check');
    list(section,f.checks,c=>{
      const row=checkDetails(c,model);
      if (c.kind==='test_link_lost' && f.earlierTest) row.append(
        element('small','','Before this change'),route(f.earlierTest,'→',p=>element('code','',p)));
      if (c.related?.length) row.append(route([c.path,...c.related],c.kind==='identical_files'?'=':'→'));
      return row;
    });
    const loop=f.checks.find(c=>c.members?.length>c.related?.length);
    if (loop) pathList('All files in the loop group',loop.members.map(i=>r.files[i].path),path);
  }
  testDetails(f,r,block,pathList,route);
  if (f.impact && !f.pick) {
    const {route:paths,previous}=f.impact;
    if (paths.length>1) block(previous?'Route in the previous revision':'Route to '+(r.followUp?'a selected finding':'an edit'),
      route(paths),previous?element('p','','Check whether this path still applies to the change.'):null);
    else if (r.followUp) block('Test to try',element('p','','This test is in the fix plan. Check the original finding and run the test.'));
    else block('Test to try',element('p','','This test changed. Run it and check the affected behavior.'));
  }
  if (model.scan && src?.testDistance>1) {
    const paths=nearestTestPath(r.files,src);
    if (paths.length) block('Nearest test path',route(paths),
      element('small','','Run the test to check this behavior. A link alone cannot show coverage.'));
  }
  if (f.viaEmbed && !f.testRank) parent.append(element('p','',embedAdvice));
  links(model.scan?'Direct tests':f.recordedTests || f.viaEmbed?'Static test links':'Tests to try',f.tests);
  passDetails(f,model,block,visit,selection);
  links(model.scan?'Direct callers':'Callers to inspect',f.callers);
  pathList('Dependencies',f.dependencies,path);

  if (f.edits || f.pairs.length) {
    const section=block('Recent edits');
    if (f.edits) section.append(element('p','',amount(f.edits,'edit')+' in the sampled history.'));
    if (f.pairs.length) {
      section.append(element('p','','Often edited together. Check whether the other file also needs attention.'));
      list(section,f.pairs,pair=>element('div','line-item',
        path(pair.file.path===f.path?pair.other.path:pair.file.path),
        element('small','',amount(pair.shared,'shared change'))));
    }
  }
  // Share a preview only with the edits actually assigned to its pass.
  // An excerpt is a candidate for the group, not a dependency claim.
  const others=f.passes?.flatMap(p=>p.outside.map(c=>({...c,pass:p.n}))) || [];
  const more=f.passes?.flatMap(p=>(p.suggestions||[]).map(s=>({...s,pass:p.n}))) || [];
  if (more.length) {
    const section=element('details','context-paths block',
      element('summary','',amount(more.length,'more location','more locations')+' to inspect'));
    section.open=!!f.showSuggestions;
    section.addEventListener('toggle',()=>{ if (section.isConnected) f.showSuggestions=section.open; });
    parent.append(section);
    section.append(element('p','','These links suggest where to look beyond the sample for this group of edits.'));
    list(section,more,s=>{
      const jump=button(s.path,()=>visit(model.files.get(s.path),'suggested'),'text path-link');
      jump.setAttribute('aria-label','Inspect '+s.path+' at line '+s.line+' in pass '+s.pass);
      return element('div','line-item',jump,element('small','',locationLabel(s)));
    });
  }
  if (f.context.length || others.length) {
    const section=block('Review input preview',element('p','',f.passes?.length && f.context.length?
      'Reviewers may also read this file when checking other edits.':'The live review may use different lines.'));
    function preview(c,jump) {
      const label='Pass '+c.pass+' · '+(sampleKinds[c.kind]||'Excerpt');
      const reason=c.relatedTo?'Edit at line '+c.changedLine+' linked to '+c.relatedTo:data.previewReasons[c.reason];
      const detail=sampleLines(c)+(reason?' · '+reason:'');
      const paths=jump?c.testRoute:previewRoute(f,c);
      const link=paths && route(paths,'→',p=>p===c.path && jump?jump:path(p));
      return element('div','line-item',link || jump || label,element('small','',(link || jump?label+' · ':'')+detail),
        jump?null:copyLocation(c.path,c.changedLine || c.start));
    }
    if (f.context.length) list(section,f.context,c=>preview(c));
    if (others.length) {
      const sources=element('details','context-paths',
        element('summary','',amount(others.length,'excerpt')+' from outside your edits'));
      sources.open=!!f.showContext;
      sources.addEventListener('toggle',()=>{ if (sources.isConnected) f.showContext=sources.open; });
      section.append(sources);
      if (others.some(c=>c.testRoute)) sources.append(element('p','','Arrows follow file links from a test to an edit. Run the test to check coverage.'));
      list(sources,others,c=>{
        const jump=button(c.path,()=>visit(model.files.get(c.path),'outside'),'text path-link');
        jump.setAttribute('aria-label','Preview '+c.path+' in pass '+c.pass);
        return preview(c,jump);
      });
    }
  }
  if (!parent.querySelector('.block')) {
    block('What to check',element('p','',model.scan?
      'No maintenance checks for this file. Inspect any connections the static map could miss.':
      'No specific checks for this path. Review its behavior and run the relevant tests.'));
  }
  if (f.testGap?.reason==='outside_map') return;
  parent.append(element('p','detail-help',model.scan?
    'Test paths follow static links. Direct caller counts exclude tests.':
    'Argus follows up to three links. Run the tests to check what they cover.'));
}
