import {h, icon, button} from './ui.js';

// Keep the category order in sync with policy.SupplyChecklist. A displayed
// path is one example, and parsed dependency rows do not define the scope.
const categories = new Map([
  ['Dependency manifests and locks', ['publishers','versions_integrity']],
  ['Package registry configuration', ['registries']],
  ['Build and release automation', ['build_sources']],
  ['Vendored code and submodules', ['imported_code']],
  ['Invalid changed path', ['path_list']]
]);

const checks = {
  full_diff:['Full revision','I reviewed the entire diff between these commits, including removals and both sides of renames.'],
  publishers:['Package publishers','I checked each changed package and its publisher against an independent upstream source.'],
  versions_integrity:['Versions and integrity','I checked direct and transitive versions, lockfile changes, registry sources and available hashes against trusted records.'],
  registries:['Registry configuration','I checked destinations, mirrors and package scope routing against approved registries.'],
  build_sources:['Build and release sources','I verified action publishers, build tools, image digests and release provenance against trusted sources.'],
  imported_code:['Imported code','I compared vendored files, local patches and submodule revisions with their intended upstream sources.'],
  path_list:['Complete path list','I inspected the original list of changed paths, including entries Argus could not display.']
};

function expectedChecks(rows, offered) {
  if (!Array.isArray(rows) || !rows.length || rows.length > categories.size || !Array.isArray(offered)) return null;
  const names = new Set();
  for (const row of rows) {
    if (!categories.has(row?.name) || names.has(row.name) ||
        row.path !== undefined && typeof row.path !== 'string' ||
        row.reason !== undefined && typeof row.reason !== 'string') return null;
    names.add(row.name);
  }
  const expected = ['full_diff'];
  for (const [name, ids] of categories) if (names.has(name)) expected.push(...ids);
  return expected.length === offered.length && expected.every((id,i) => id === offered[i]) ? expected : null;
}

export function recordedChecks(run) {
  if (run.supplyChecks == null) return h('small','supply-legacy','This earlier record has no per-check details.');
  const ids = expectedChecks(run.supplyChain,run.supplyChecks);
  if (!ids) return h('small','supply-legacy','The recorded checklist could not be matched to this report.');
  return h('ul', {class:'supply-record','aria-label':'Recorded verification checks'},
    ids.map(id => h('li','',icon('check',15),checks[id][0])));
}

export function verificationChecklist(prior, offered, onChange) {
  const ids = expectedChecks(prior.supplyChain,offered);
  if (!ids) return null;
  const boxes = ids.map(id => h('input',{type:'checkbox',value:id,autocomplete:'off',onchange:update}));
  const fields = h('fieldset','supply-verification',
    h('legend','','Independent verification'),
    h('p','','Optional. Leave every box empty for an ordinary review. To record verification, check every applicable item for these exact commits.'),
    ids.map((id,i) => h('label','check-field',boxes[i],h('span','',
      h('strong','',checks[id][0]),h('small','',checks[id][1])))));
  const status = h('div',{class:'stack',role:'status','aria-live':'polite'});
  const jump = button('View checks',() => {
    fields.scrollIntoView({block:'start'});
    boxes[0].focus({preventScroll:true});
  },'down','small quiet');
  const reset = button('Reset checks',() => {
    for (const box of boxes) box.checked = false;
    update();
    jump.focus({preventScroll:true});
  },'refresh','small quiet');
  const summary = h('div','supply-progress',status,jump,reset);
  let retired = false;

  function update() {
    if (retired) return;
    const count = boxes.filter(box => box.checked).length;
    const partial = count > 0 && count < ids.length;
    jump.hidden = count > 0;
    reset.hidden = count === 0;
    summary.classList.toggle('partial',partial);
    status.replaceChildren(h('strong','',count + ' of ' + ids.length + ' checks confirmed'),
      h('small','',partial ? 'Complete all checks or reset to continue.' :
        count ? 'This review will record your verification.' : 'No verification will be recorded.'));
    onChange();
  }

  // An empty selection is an ordinary review. A partial or retired one
  // never submits. Re-read the controls at the point of confirmation.
  function selection() {
    if (retired) return null;
    if (!boxes.some(box => box.checked)) return [];
    if (!boxes.every(box => box.checked && box.isConnected && fields.contains(box) &&
        !box.closest('[hidden]') && !box.matches(':disabled'))) return null;
    return ids.slice();
  }

  function discard() {
    retired = true;
    for (const box of boxes) {
      box.checked = false;
      box.disabled = true;
    }
    jump.disabled = reset.disabled = true;
    fields.remove();
    summary.remove();
  }

  return {fields, summary, update, selection, discard};
}
