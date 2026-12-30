import {h, icon, badge, field, select, button} from './ui.js';

export function readRules(data) {
  const names = new Set();
  const when = data.getAll('when');
  const require = data.getAll('require');
  const validPath = path => path.trim() === path && new TextEncoder().encode(path).length <= 256 && !path.includes('\\') &&
    path.split('/').every(part => part && part !== '.' && part !== '..' && (!part.includes('**') || part === '**'));
  return data.getAll('name').map((raw, index) => {
    const name = raw.trim();
    if (!name || [...name].length > 80 || names.has(name.toLowerCase())) {
      throw new Error('Rule names must be unique and contain 1–80 characters.');
    }
    names.add(name.toLowerCase());
    if (!validPath(when[index]) || (require[index] && !validPath(require[index]))) {
      throw new Error('Check the relative paths in “' + name + '”. Each pattern must fit in 256 bytes.');
    }
    return {name, when:when[index], require:require[index]};
  });
}

const templates = {
  tests:{name:'Include tests for source changes',when:'src/**',require:'tests/**'},
  docs:{name:'Document API changes',when:'api/**',require:'docs/**'},
  workflows:{name:'Review workflow changes',when:'.github/workflows/**',require:''}
};

const results = new Map([
  ['satisfied',['Requirement met','green']],
  ['manual',['Manual review','amber']],
  ['missing',['Companion missing','orange']],
  ['unmatched',['No trigger','neutral']]
]);

// Only an explicit test sends this example to the same-origin evaluator.
// These fields have no form names and never become part of the saved policy.
function ruleTest(ctx) {
  const paths = placeholder => h('textarea',{rows:3,class:'mono',placeholder,spellcheck:'false',
    autocomplete:'off',autocapitalize:'off',maxlength:34000,oninput:invalidate});
  const changed=paths('src/cart.ts\ntests/cart.test.ts');
  const removed=paths('src/legacy.ts');
  const output=h('div',{class:'rule-results',role:'status','aria-atomic':'true'});
  const test=button('Test paths',check,'play','small');
  const element=h('details','rule-test',h('summary','','Test these rules on sample paths'),
    h('div','stack',h('p','policy-help','Enter 1–64 repository paths, one per line. Argus checks names on this server without opening files or saving the example.'),
      h('div','fields',field('Added or modified paths',changed),field('Removed paths',removed)),
      h('small','','A removed path can trigger a rule. Only a different added or modified file can satisfy it.'),
      test,output));
  let version=0;
  function invalidate() {
    version++;
    output.replaceChildren();
    test.removeAttribute('aria-disabled');
  }
  function lines(input) { return input.value.split(/\r?\n/).filter(value=>value.trim()); }
  async function check() {
    if (test.hasAttribute('aria-disabled')) return;
    const request=++version;
    const form=element.closest('form');
    // A simultaneous settings save owns the native disabled state.
    test.setAttribute('aria-disabled','true');
    output.textContent='Checking sample paths…';
    const current=()=>request===version && element.isConnected;
    try {
      const rules=readRules(new FormData(form));
      const example={rules,changed:lines(changed),removed:lines(removed)};
      const count=example.changed.length+example.removed.length;
      if (!count || count>64) throw new Error('Enter 1–64 sample paths.');
      const data=await ctx.post('rules/preview',example);
      if (!current()) return;
      if (!Array.isArray(data?.results) || data.results.length!==rules.length ||
        !data.results.every(code=>results.has(code))) throw new Error('The preview is unavailable. Try again.');
      output.replaceChildren(h('ul',{'aria-label':'Sample path results'},
        data.results.map((code,i)=>h('li','',h('span','',rules[i].name),badge(...results.get(code),false)))));
    } catch (err) {
      if (current()) output.replaceChildren(h('p','red',err.message));
    } finally {
      if (current()) test.removeAttribute('aria-disabled');
    }
  }
  return {element,invalidate};
}

export function ruleEditor(ctx,project) {
  const rows=h('div','rule-list');
  const tester=ctx.system.rulePreview ? ruleTest(ctx) : null;
  const selectExample=select('Rule template',[
    ['','Blank rule'],['tests','Source → tests'],['docs','API → docs'],['workflows','Review workflows']
  ],'',null);
  const add=button('Add rule',()=>{
    append(templates[selectExample.value],true);
    selectExample.value='';
  },'plus','small');
  const title=h('span','field-name');
  function changed() {
    title.textContent='Path rules · '+rows.childElementCount+' / 16';
    add.disabled=selectExample.disabled=rows.childElementCount>=16;
    if (tester) {
      tester.invalidate();
      tester.element.hidden=!rows.childElementCount;
    }
    rows.dispatchEvent(new Event('policychange',{bubbles:true}));
  }
  function append(rule,focus=false) {
    if (rows.childElementCount>=16) return;
    const input=(label,name,value,placeholder)=>field(label,h('input',{
      type:'text',name,value:value || '',placeholder,required:name!=='require',
      maxlength:name==='name'?160:256,spellcheck:'false',autocomplete:'off',autocapitalize:'off'
    }));
    const remove=button('Remove',()=>{row.remove();changed();add.focus();},'close','small quiet danger-text');
    const row=h('fieldset','rule',h('legend','','Path rule'),
      input('Rule name','name',rule?.name,'Require tests for service changes'),
      h('div','fields',input('When this changes','when',rule?.when,'service/**'),
        input('Require a separate change','require',rule?.require,'Blank for manual review')),
      remove);
    rows.append(row);
    if (focus) {
      changed();
      row.querySelector('input').focus();
    }
  }
  for (const rule of project.rules || []) append(rule);
  if (tester) rows.addEventListener('input',tester.invalidate);
  changed();
  return h('section','rule-editor',
    h('div','rule-header',title,h('div','actions',selectExample,add)),
    h('small','','Choose which files must change together. Leave the second path empty to flag a change for manual review.'),
    h('details','rule-hint',h('summary','inline',icon('info',14),'How patterns work'),
      h('small','','Paths are case-sensitive. Use * for any text or ? for one character within a folder. A whole ** segment matches across folders. For example, src/**/*.ts matches src/cart.ts and src/shop/cart.ts.')),
    rows,tester?.element);
}
