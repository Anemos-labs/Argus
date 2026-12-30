// Cross-reference only current file rows. Previous names and previous
// test routes belong to the branch point, even if a path still exists.
const checkNames={import_cycle:'Import loop',identical_files:'Identical files',shared_path:'Shared file'};
const scanStatus={new:'Newly seen',changed:'Changed members',same:'Same members'};

function indexComparison(r,files) {
  const c=r.comparison;
  if (!c) return;
  const previous=new Map(), retired=[];
  const moves=new Map(Object.entries(c.moves||{}));
  const moved=new Map();
  for (const [path,was] of moves) {
    files.get(path).previousName=was;
    moved.set(was,path);
  }
  for (const path of c.lost||[]) files.get(path).lost=true;
  for (const path of c.gained||[]) files.get(path).gained=true;
  for (const g of c.earlier||[]) {
    if (!g.current?.length) retired.push(g);
    for (const i of g.current||[]) {
      const check=r.checks[i];
      if (!previous.has(check)) previous.set(check,[]);
      previous.get(check).push(g);
    }
    for (const name of g.paths) {
      const f=files.get(moved.get(name)||name);
      if (f && !f.checks.some(check=>check.kind===g.kind)) (f.departed??=[]).push(g);
    }
  }
  const totals={new:0,changed:0,same:0};
  for (const check of r.checks) totals[check.status]++;
  for (const f of files.values()) {
    f.fresh=f.checks.some(c=>c.status==='new');
    f.regrouped=f.checks.some(c=>c.status==='changed');
    f.scanRank=f.lost?0:f.fresh?1:f.regrouped?2:f.gained?3:f.departed?4:5;
  }
  return {previous,retired,totals,moves,steps:new Map(Object.entries(c.earlierSteps||{}))};
}

function comparisonGroups(group,all) {
  const rows=all.filter(f=>f.scanRank<5).sort((a,b)=>a.scanRank-b.scanRank);
  group('branch','Affected files',rows);
  group('lost','Lost test links',rows.filter(f=>f.lost));
  group('gained','Gained test links',rows.filter(f=>f.gained));
  group('new','Newly seen checks',rows.filter(f=>f.fresh));
  group('changed','Changed groups',rows.filter(f=>f.regrouped));
  group('earlier','Left a group',rows.filter(f=>f.departed));
  group('same','Same groups',all.filter(f=>f.checks.some(c=>c.status==='same')));
  group('moves','Exact moves',all.filter(f=>f.previousName));
}

function previousMembers(g) {
  const label=checkNames[g.kind]+' · '+amount(g.paths.length,'file')+' at the branch point';
  const body=element('details','prior-group',element('summary','',element('span','',label),element('bdi','',g.paths[0])));
  list(body,g.paths,p=>element('code','',p));
  return body;
}

function comparisonOverview(parent,r,model) {
  if (!model.comparison) return;
  const {totals,retired,moves}=model.comparison;
  parent.hidden=false;
  const summary=totals.new+' newly seen · '+totals.changed+' changed · '+totals.same+' same · '+retired.length+' earlier only';
  const body=element('div','comparison-notes',
    element('p','','Affected files gained or lost a test route, joined or left a group, or belong to a group whose members changed.'),
    element('p','','Argus matches checks by type and file paths, including unambiguous exact moves. One check can involve several files.'));
  parent.append(element('summary','',element('strong','','Maintenance checks'),element('span','',summary)),body);
  if (retired.length) {
    body.append(element('h3','','Earlier only'),element('p','','These checks have no matching members at the selected commit. Files may have moved or left the map. Verify fixes separately.'));
    list(body,retired,previousMembers);
  }
  if (moves.size) {
    const section=element('details','prior-group',element('summary','',amount(moves.size,'exact move')));
    list(section,[...moves],([path,was])=>element('div','',element('code','',was),' → ',element('code','',path)));
    body.append(section);
  }
  const old=r.comparison.before;
  body.append(element('p','', 'Branch point · '+amount(old.files,'file')+' · '+amount(old.links,'link')+' · '+
    (old.skipped+old.excluded)+' skipped or excluded · '+amount(old.unresolved,'unresolved import')+'.'+
    (old.tentative?' '+amount(old.tentative,'possible Go link')+' left out because multiple files matched.':'')));
}

function comparisonDetails(f,model,block,route) {
  if (!model.comparison) return;
  if (f.previousName) block('Exact move',element('p','','Earlier path · ',element('code','',f.previousName)));
  if (f.lost) {
    const {steps}=model.comparison, names=[];
    let p=f.previousName||f.path;
    while (p && names.length<=steps.size) {
      names.push(p);
      p=steps.get(p);
    }
    const s=block('Lost test link',element('p','','No test in the current map reaches this file. Check whether another test still covers the behavior.'),
      element('p','','Route at the branch point'));
    // A historical path is never a link to a similarly named current file.
    s.append(route(names.reverse(),'→',p=>element('code','',p)));
  }
  if (f.gained) block('Gained a test link',element('p','','A test now reaches this file in the static map. Run it to verify this behavior.'));
  if (f.departed) {
    const s=block('Left a group',element('p','','This file no longer belongs to the following checks.'));
    for (const g of f.departed) s.append(previousMembers(g));
  }
}

function checkDetails(c,model) {
  const node=element('div');
  if (c.status) node.append(element('strong','',checkNames[c.kind]+' · '+scanStatus[c.status]));
  node.append(element('p','',c.message));
  const prior=model.comparison?.previous.get(c);
  if (prior) list(node,prior,previousMembers);
  if (c.members?.length>c.related?.length) node.append(element('small','','One example loop in this group'));
  return node;
}
