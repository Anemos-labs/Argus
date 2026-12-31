// Keep every candidate. The first round is a ranked subset, with one
// current route per assigned target. Historical paths stay separate.
function indexTests(plan,files) {
  if (!plan) return;
  const packaged=new Set(plan.viaEmbed);
  plan.first.forEach((item,i)=>{
    const file=files.get(item.path);
    const routes=item.routes.filter(p=>p.length>1);
    file.pick={rank:i+1,self:routes.length!==item.routes.length,routes,packaged};
    for (const route of routes) {
      const source=files.get(route.at(-1));
      if (packaged.has(source.path)) source.viaEmbed=true;
      source.firstRoute=route;
      // A multi-source traversal can reach a different target first.
      // Keep the assigned route available even on unchanged plan files.
      const prior=source.tests.findIndex(t=>t.path===item.path && !t.previous);
      if (prior!==-1) source.tests.splice(prior,1);
      source.tests.unshift({path:item.path,route});
    }
  });
  for (const gap of plan.unlinked) files.get(gap.path).testGap=gap;
}

function testGapReason(gap) {
  switch (gap.reason) {
    case 'removed': return 'Removed or renamed. Check the previous behavior in a surviving test.';
    case 'outside_map': return 'This file is outside the code map, so Argus cannot trace its tests.';
    case 'path_filter': return 'Argus skips this file or folder name when looking for tests. Check which tests cover the change.';
    case 'too_far': return 'The nearest test is '+amount(gap.distance,'link')+' away. Follow it in a repository scan.';
    default: return 'No static link to a test. Check dynamic calls and external tests.';
  }
}

function testSignal(f) {
  if (f.missed) return 'Missed';
  if (f.lost) return 'Lost test link';
  if (f.viaEmbed) return 'Go embed only';
  return f.source.testDistance?'Distant test':'No test link';
}

const embedAdvice='All mapped test paths go through Go embedding. Check that a test runs the packaged code.';

function testAction(f) {
  if (f.lost) return {text:'Check the earlier test path. Verify the same behavior still runs with these changes.'};
  if (f.viaEmbed) return {text:embedAdvice};
  if (f.source.testDistance) return {text:f.missed?
    'Check the missed locations. Extend a linked test to exercise the behavior.':
    'Follow the nearest test path and check what its assertions exercise.'};
  const pair=f.pairs.find(p=>p.file.path===f.path && p.other.test);
  if (pair) return {text:'Inspect this test. It changed alongside this file '+amount(pair.shared,'time')+'.',path:pair.other.path};
  if (f.callers.length) return {text:'Check the behavior through this caller.',path:f.callers[0].path};
  return {text:'Look for tests outside the map before adding a case.'};
}

function viewTests(id,label,choose) {
  const item=button(label,()=>{
    choose(id);
    const selected=document.querySelector('#list [aria-current]');
    selected?.focus({preventScroll:true});
    selected?.scrollIntoView({block:'nearest'});
  });
  item.dataset.group=id;
  return item;
}

function testOverview(parent,r,choose,unchanged=[]) {
  if (r.testPriorities?.length) {
    const order=[r.coverage && 'measured misses',r.comparison && 'lost test links',
      'shared or often edited files with a missing, distant or packaging-only test link'].filter(Boolean);
    const note='Check '+order.join(', then ')+'. Ties use recent edits, callers and path.';
    parent.setAttribute('aria-label','Test priorities');
    parent.append(element('div','plan-copy',element('h2','','Where to check tests first'),element('p','',note)),
      element('div','plan-actions',viewTests('priorities','Test priorities · '+r.testPriorities.length,choose)));
    parent.hidden=false;
    return;
  }
  const plan=r.testPlan;
  const loss=r.review?.lostTests;
  const idea=r.review?.testIdea;
  if (!plan && !loss) return;
  if (!plan) {
    parent.append(element('div','plan-copy',element('h2','','Lost test links'),
      element('p','',amount(loss.files,'file')+' lost a path from a test. Actual coverage may be unchanged.')),
      element('div','plan-actions',viewTests('lost','View lost test links',choose)));
    parent.hidden=false;
    return;
  }
  const first=plan.first.length, other=plan.unlinked.length;
  const linked=plan.first.reduce((n,p)=>n+p.routes.length,0);
  // A single obvious test or a change entirely outside the map needs
  // no extra panel. The file picker still includes every group.
  if (!idea && !loss && (!other && r.tests.length===1 && linked===1 && !plan.limited && !plan.viaEmbed?.length ||
      !r.tests.length && plan.unlinked.every(g=>g.reason==='outside_map'))) return;
  const title=!first?'No static test path within '+amount(r.depth,'link'):
    r.coverage?.testReports || plan.viaEmbed?.length?'Static test suggestions · '+first+' of '+r.tests.length:
    first===r.tests.length?amount(first,'test')+' to try':'Start with '+first+' of '+amount(r.tests.length,'test');
  const note=first?linked+' of '+amount(linked+other,'path')+' matched. '+(r.followUp?'Tests in the fix plan':'Changed tests')+
    ' come first. Among equally close tests, prefer those that reach more files.':
    'Check for tests beyond these links or outside the map.';
  const copy=element('div','plan-copy',element('h2','',title),element('p','',note));
  if (plan.viaEmbed?.length) copy.append(element('small','warning',
    amount(plan.viaEmbed.length,'file')+' linked only through Go embedding. Check runtime behavior separately.'));
  if (plan.limited) copy.append(element('small','warning','The search reached its limit. Some equally near tests were left out of the ranking.'));
  const actions=element('div','plan-actions');
  if (idea) {
    copy.append(element('p','',element('strong','',idea.change),document.createTextNode('. '+idea.try)));
    actions.append(viewTests('idea','Show the edit',choose));
  }
  if (loss) {
    copy.append(element('small','warning',amount(loss.files,'file')+' lost a test link'+
      (loss.outside?' ('+loss.outside+' outside the diff)':'')+'. Actual coverage may be unchanged.'));
    actions.append(viewTests('lost','View lost test links',choose));
  }
  if (first) actions.append(viewTests('first','View test order',choose));
  if (unchanged.length) {
    copy.append(element('small','','Compare with unchanged tests that link to the same code as an edited test.'));
    actions.append(viewTests('unchanged','Try '+amount(unchanged.length,'unchanged test'),choose));
  }
  if (other) actions.append(viewTests('unlinked',amount(other,'unmatched path'),choose));
  parent.append(copy,actions);
  parent.hidden=false;
}

function testDetails(f,r,block,pathList,route) {
  const idea=r.review?.testIdea;
  if (idea?.path===f.path) {
    block('What to test · line '+idea.line,element('p','',idea.change+'. '+idea.try));
  }
  if (f.testGap && !f.checks.some(c=>['check_tests','test_link_lost','removed_test'].includes(c.kind))) {
    if (f.testGap.reason!=='outside_map' || !f.gaps.length) {
      block(f.testGap.reason==='outside_map'?'Test links unavailable':'No nearby static test',element('p','',testGapReason(f.testGap)));
    }
  }
  if (!f.pick) return;
  const {rank,self,routes,packaged}=f.pick;
  const summary=block(r.testPlan.first.length>1?'Suggested order · '+rank+' of '+r.testPlan.first.length:'Suggested test');
  if (self) summary.append(element('p','',r.followUp?'The fix plan includes this test.':'This test changed.'));
  if (routes.length) {
    if (!self) summary.append(element('p','','This test has a short path to your changes.'));
    pathList(r.followUp?'Linked files in the fix plan':'Linked changes',routes.map(p=>({path:p.at(-1),route:p})),item=>{
      const line=route(item.route,r.testPlan.steps?.[item.path]);
      return packaged.has(item.path)?element('div','',line,element('small','','Go embed only')):line;
    });
  }
}

function testRouteText(r,paths) {
  const steps=r.testPlan.steps?.[paths.at(-1)];
  if (!steps?.includes('launches')) return paths.join(' → ');
  return paths[0]+steps.map((kind,i)=>'  '+kind+' → '+paths[i+1]).join('');
}

function testChecklist(f,r) {
  const lines=[];
  const idea=r.review?.testIdea;
  if (idea?.path===f.path) lines.push('    Line '+idea.line+' · '+idea.change+'. '+idea.try);
  if (f.viaEmbed && !f.testRank) lines.push('    '+embedAdvice);
  if (f.testRank) {
    const next=testAction(f);
    lines.push('    Test priority '+f.testRank+' of '+r.testPriorities.length+' · '+testSignal(f)+
      (f.edits?' · '+amount(f.edits,'recent edit'):'')+' · '+amount(f.source.consumers,'direct caller'));
    lines.push('    '+next.text+(next.path?' '+next.path:''));
    // Keep the full checklist linear, even for a long chain of imports.
    if (f.source.testDistance>6) lines.push('    Nearest test in '+amount(f.source.testDistance,'link'));
    else if (f.source.testDistance) lines.push('    Nearest test · '+nearestTestPath(r.files,f.source).join(' → '));
  }
  if (f.pick) {
    const {rank,self,routes,packaged}=f.pick;
    lines.push('    Suggested order · '+rank+' of '+r.testPlan.first.length+(self?(r.followUp?' · Test in plan':' · Changed test'):''));
    for (const route of routes) lines.push('    '+testRouteText(r,route)+(packaged.has(route.at(-1))?' · Go embed only':''));
  }
  if (f.firstRoute) lines.push('    Nearest test · '+testRouteText(r,f.firstRoute));
  if (f.testGap) lines.push('    '+testGapReason(f.testGap));
  return lines;
}
