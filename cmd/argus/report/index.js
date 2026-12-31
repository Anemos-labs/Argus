'use strict';

// Keep one row per exact path across views. A previous route and a current
// route must never be spliced into a dependency chain that did not exist.
function indexReport(report,unchanged=[]) {
  const files=new Map();
  function file(path) {
    if (!files.has(path)) files.set(path,{
      path, key:path.toLowerCase(), checks:[], gaps:[], requirements:[], findings:[], context:[],
      tests:[], callers:[], dependencies:[], pairs:[]
    });
    return files.get(path);
  }
  const scan=report.scope==='scan';
  const inventory=report.files || [];
  for (const f of inventory) {
    const row=file(f.path);
    row.source=f;
    row.edits=f.recentEdits;
  }
  for (const f of inventory) {
    const target=file(f.path);
    for (const i of f.callers || []) {
      const caller=inventory[i];
      target[caller.test?'tests':'callers'].push({path:caller.path});
      file(caller.path).dependencies.push(f.path);
    }
  }
  for (const c of report.changes) {
    const f=file(c.path);
    f.changed=true;
    f.source=c;
  }
  for (const key of ['tests','callers']) {
    for (const impact of report[key]) {
      const source=file(impact.path);
      source.impact=impact;
      source.role=key;
      if (impact.route.length>1) file(impact.route.at(-1))[key].push(impact);
    }
  }
  for (const check of report.checks) {
    const members=check.members?.map(i=>inventory[i].path) || [check.path,...(check.related||[])];
    for (const path of new Set(members)) file(path).checks.push(check);
  }
  // Historical route names must not create current files or links.
  for (const e of report.review?.lostTests?.examples || []) {
    const row=files.get(e.path);
    if (row) row.earlierTest=e.route;
  }
  for (const item of report.followUp?.findings || []) file(item.path).findings.push(item);
  for (const item of report.review?.omissions || []) if (item.path) file(item.path).gaps.push(item);
  for (const item of report.review?.requirements || []) if (item.path) file(item.path).requirements.push(item);
  for (const pass of report.review?.context?.passes || []) {
    for (const sample of pass.excerpts || []) file(sample.path).context.push({...sample,pass:pass.number});
    for (const spot of pass.suggestions || []) (file(spot.path).suggestions??=[]).push({...spot,pass:pass.number});
  }
  for (const item of report.patterns?.often || []) file(item.path).edits=item.edits;
  for (const pair of report.patterns?.together || []) {
    file(pair.file.path).pairs.push(pair);
    file(pair.other.path).pairs.push(pair);
  }

  for (const c of report.coverage?.files || []) {
    const row=file(c.path);
    row.measurement=c;
    row.missed=c.lines.missed+c.blocks.missed>0;
    // A measured test need not have a route in the static map. Link
    // only the mapped paths in the report, never the raw test IDs.
    for (const hit of c.tests || []) {
      const test=file(report.coverage.testPaths[hit.test]);
      (row.recordedTests ||= []).push({path:test.path,hit});
      (test.reached ||= []).push({path:row.path,hit});
    }
  }
  const comparison=indexComparison(report,files);
  indexTests(report.testPlan,files);
  for (const step of report.workspace?.files || []) {
    const row=files.get(step.path);
    if (row) row.workspace=step;
  }
  const all=[...files.values()];
  for (const f of all) {
    if (f.source?.testViaEmbed) f.viaEmbed=true;
    const route=f.source?.testRoute;
    if (route && !f.tests.some(t=>t.path===route[0])) f.tests.unshift({path:route[0],route});
    f.needsCheck=Boolean(f.checks.length || f.gaps.length || f.missed || f.lost);
    f.priority=f.gaps.length?0:f.missed?1:f.checks.length?2:f.changed?3:4;
  }
  // Do not sort the original file array. Callers are indices into it.
  const order=(a,b)=>a.path<b.path?-1:a.path>b.path?1:0;
  const shared=(a,b)=>(b.source?.consumers||0)-(a.source?.consumers||0)||order(a,b);
  all.sort((a,b)=>a.priority-b.priority || (scan?shared(a,b):order(a,b)));
  const groups=new Map();
  function group(id,label,rows,comparison=false) {
    groups.set(id,{id,label,rows,comparison});
  }
  if (report.followUp) group('findings','Plan files',all.filter(f=>f.findings.length));
  if (comparison) comparisonGroups((id,label,rows)=>group(id,label,rows,true),all);
  if (scan) group('all','Indexed files',all);
  else group('edited','Changed files',all.filter(f=>f.changed));
  group('checks','To check',all.filter(f=>f.needsCheck));
  if (!scan && report.review?.testIdea) {
    group('idea','What to test',all.filter(f=>f.changed && f.path===report.review.testIdea.path));
  }
  if (!scan && report.review?.lostTests) {
    group('lost','Lost test links',all.filter(f=>f.checks.some(c=>c.kind==='test_link_lost')));
  }
  if (report.coverage) {
    group('missed','Files with misses',all.filter(f=>f.missed));
    group('unmeasured','Without data',all.filter(f=>f.measurement && f.measurement.state!=='measured'));
    group('observed','Recorded tests',all.filter(f=>f.reached).sort((a,b)=>b.reached.length-a.reached.length||order(a,b)));
  }
  if (scan) {
    const priorities=(report.testPriorities || []).map((i,rank)=>{
      const row=file(inventory[i].path);
      row.testRank=rank+1;
      return row;
    });
    group('priorities','Test priorities',priorities);
    group('shared','Shared files',all.filter(f=>f.source?.consumers).sort(shared));
    group('tests','Test files',all.filter(f=>f.source?.test));
    group('loops','Import loops',all.filter(f=>f.checks.some(c=>c.kind==='import_cycle')));
    group('copies','Identical files',all.filter(f=>f.checks.some(c=>c.kind==='identical_files')));
  } else {
    const first=report.testPlan?.first.map(p=>files.get(p.path)) || [];
    const more=report.tests.map(i=>files.get(i.path)).filter(f=>!f.pick);
    const distinguish=report.coverage?.testReports || report.testPlan?.viaEmbed?.length;
    group('tests',distinguish?'Static suggestions':'Tests to try',[...first,...more]);
    if (first.length) group('first',distinguish?'First static suggestions':'Tests to run first',first);
    if (unchanged.length) group('unchanged','Unchanged tests to try',unchanged.map(t=>files.get(t.path)));
    if (report.testPlan?.unlinked.length) group('unlinked','No nearby static test',report.testPlan.unlinked.map(g=>files.get(g.path)));
    group('callers','Callers',report.callers.map(i=>files.get(i.path)));
    group('gaps','Review gaps',all.filter(f=>f.gaps.length));
    const preview=all.filter(f=>f.context.length);
    group('context','Review input',preview);
    group('outside','Context outside edits',preview.filter(f=>!f.changed));
    group('suggested','More places to inspect',all.filter(f=>f.suggestions));
  }
  group('pairs','Edited together',all.filter(f=>f.pairs.length));
  if (scan) group('often','Often edited',all.filter(f=>f.edits).sort((a,b)=>b.edits-a.edits||order(a,b)));
  else group('all','All paths',all);
  const passes=indexPasses(report,files,groups,all);
  return {files,groups,scan,passes,comparison};
}
