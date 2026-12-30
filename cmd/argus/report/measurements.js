// Render only measurements from the supplied reports. A static test path,
// absent instrumented line or missing file cannot supply a hit count.
function coverageTotals(label,counts) {
  if (!counts.hit && !counts.missed) return null;
  return element('div','coverage-count',element('span','',label),
    element('strong','hit',counts.hit.toLocaleString('en')+' hit'),
    element('strong',counts.missed?'miss':'',counts.missed.toLocaleString('en')+' missed'));
}

function coverageOverview(parent,c,model,choose) {
  const {groups,scan}=model;
  parent.hidden=false;
  const chooseView=(id,label)=>{
    const total=groups.get(id).rows.length;
    if (!total) return null;
    return viewTests(id,label+' · '+total.toLocaleString('en'),choose);
  };
  const heading=element('div','coverage-heading',
    element('strong','','Test coverage'),element('small','',amount(c.reports,'report')+' · '+c.formats.join(' + ')));
  const filters=element('div','coverage-filters',
    chooseView('missed','Files with misses'),chooseView('unmeasured','Without data'),chooseView('observed','Recorded tests'));
  const counts=element('div','coverage-totals',
    coverageTotals(scan?'Recorded lines':'Recorded lines in edits',c.lines),
    coverageTotals(scan?'Go blocks':'Go blocks touching edits',c.blocks));
  if (!counts.children.length) counts.append(element('span','',c.files.length?
    'No measurements matched this selection.':'No mapped source files in scope.'));
  parent.append(heading,filters,counts);
  const warnings=[];
  if (c.unmatched) warnings.push(c.unmatched+' unmatched');
  if (c.ambiguous) warnings.push(c.ambiguous+' ambiguous');
  if (warnings.length) parent.append(element('small','coverage-warning',
    'Skipped report paths · '+warnings.join(' · ')+'. Check repository paths and source roots.'));
  if (c.outOfRange) parent.append(element('small','coverage-warning',
    'Ignored measurements for '+amount(c.outOfRange,'file')+' with locations past the end. Rerun tests on this revision.'));
  if (c.testReports) parent.append(element('small','coverage-note',c.testPaths?.length?
    'Recorded tests are grouped by test file. Several tests can reach the same location.':
    'No test files matched hits in this view. Check test paths and report settings.'));
  parent.append(element('small','coverage-note',
    'Only recorded measurements count. Test files are excluded. Argus cannot verify the report revision.'));
}

function hitSummary({first,lines,blocks}) {
  return ['First hit at line '+first,lines && amount(lines,'line'),blocks && amount(blocks,'Go block')].filter(Boolean).join(' · ');
}

const coverageState={
  missing:'No report matched this file. Check its full path and the source roots.',
  no_overlap:'No measurements in this selection. Some lines have no counter of their own.',
  out_of_range:'A reported location is past the end of this file. Generate a new report for this snapshot.'
};
function regionText(p) {
  if (p.startColumn) return p.start+'.'+p.startColumn+'–'+p.end+'.'+p.endColumn;
  return p.start===p.end?String(p.start):p.start+'–'+p.end;
}
function coverageDetail(c,block) {
  const area=block('Imported coverage');
  if (c.state!=='measured') {
    area.append(element('p','',coverageState[c.state]));
    return;
  }
  const meta=element('div','coverage-totals',
    coverageTotals('Recorded lines',c.lines),coverageTotals('Go blocks',c.blocks));
  area.append(meta);
  if (c.edited && c.lines.hit+c.lines.missed && c.lines.hit+c.lines.missed<c.edited) {
    area.append(element('small','',amount(c.edited-c.lines.hit-c.lines.missed,'edited line')+
      ' without a line counter. This can include comments and continuation lines.'));
  }
  for (const hit of [false,true]) {
    for (const go of [false,true]) {
      const selected=(c.regions||[]).filter(p=>p.hit===hit && Boolean(p.startColumn)===go);
      if (!selected.length) continue;
      const title=(hit?'Hit':'Missed')+(go?' Go blocks':' lines');
      const row=element('div','coverage-ranges',element('strong',hit?'hit':'miss',title),
        ...selected.map(p=>element('code','',regionText(p))));
      if (selected.length>8) {
        const disclosure=element('details','coverage-more',element('summary','',title+' · '+amount(selected.length,'range')),row);
        disclosure.open=!hit;
        area.append(disclosure);
      } else area.append(row);
    }
  }
  if (c.truncated) area.append(element('small','','Some locations are hidden. The counts include them.'));
  if (c.blocks.hit+c.blocks.missed) area.append(element('small','',
    'Blocks use line.column positions. The end position is exclusive. A block can span several edits.'));
  area.append(element('small','','A hit shows execution. Check that the test asserts the behavior you changed.'));
}

function coverageChecklist(c) {
  if (c.state!=='measured') return ['    '+coverageState[c.state]];
  const rows=[];
  for (const [summary,name,go] of [[c.lines,'lines',false],[c.blocks,'Go blocks',true]]) {
    if (!summary.hit && !summary.missed) continue;
    const locations=(c.regions||[]).filter(p=>!p.hit && Boolean(p.startColumn)===go).map(regionText);
    rows.push('    Recorded '+name+' · '+summary.hit+' hit · '+summary.missed+' missed'+(locations.length?' at '+locations.join(', '):''));
  }
  if (c.truncated) rows.push('    Some locations are hidden.');
  return rows;
}
