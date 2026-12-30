import {h, anchor, icon} from './ui.js';

// Example links are meaningful only in the synthetic, unfiltered workspace.
// Following the same route from a regular list must leave that screen alone.
const cases = [
  {
    id:'merge', glyph:'reviews', question:'What blocks this PR?', path:'reviews/run-2',
    context:'checkout #830', title:'A retry can record an order twice',
    text:'Three findings were confirmed. The high-severity one fails this check. A separate rule requires a test change.',
    action:'Inspect the failed check',
    hint:'Filter the findings to High and check service.go at line 22. The “Require service tests” rule still applies even after the bug is fixed.',
    picture:()=>h('div','example-check',
      h('span','',icon('warning',16),'1 high'),h('span','',icon('file',16),'Missing test change'),
      h('strong','',icon('close',16),'Check failed'))
  },
  {
    id:'tests', glyph:'scan', question:'What should I test?', path:'scan/sample-2',
    context:'checkout · main', title:'A pricing change touches orders',
    text:'A service uses the pricing code. Follow its callers to find a test worth running before opening a PR.',
    action:'Trace the test path', selection:'src/orders/pricing.go',
    hint:'Start with service_test.go. The arrows show how it reaches pricing.go through service.go. Set search depth to one link to see why a direct search misses this test.',
    picture:()=>h('div','example-route',['service_test.go','service.go','pricing.go'].map((file,i)=>[
      i>0 && icon('arrow',14),h('code','',file)]))
  },
  {
    id:'progress', glyph:'clock', question:'Why is it still running?', path:'reviews/run-0',
    context:'orbit-api #832', title:'Two reviewers are still working',
    text:'Six of eight reviewers have replied about one file. Argus checks their evidence before marking the file verified.',
    action:'See reviewer progress',
    hint:'Look for pricing.go in Run progress. The team limit is 128, but this one file needs only eight reviewers. This sample stays frozen.',
    picture:()=>h('div','example-workers',Array.from({length:8},(_,i)=>
      h('span',i<6?'done':'',icon(i<6?'check':'clock',15))))
  }
];

const url = item=>item.path+'?example='+item.id;

export function exampleFor(page,detail,query) {
  const id=new URLSearchParams(query).get('example');
  return cases.find(item=>item.id===id && item.path===page+'/'+detail);
}

export function examples(data) {
  const display=h('div',{class:'example-display','aria-live':'polite','aria-atomic':'true'});
  function show(item) {
    data.exampleID=item.id;
    display.replaceChildren(h('div','example-context',item.context),h('h3','',item.title),
      h('p','',item.text),h('div',{class:'example-illustration','aria-hidden':'true'},item.picture()),
      anchor(url(item),[item.action,icon('arrow',16)],'button primary'));
  }
  const active=cases.find(item=>item.id===data.exampleID) || cases[0];
  const choices=h('fieldset','example-questions',h('legend','','Try an example'),
    cases.map(item=>h('label','',
      h('input',{type:'radio',name:'example',value:item.id,checked:active===item,onchange:()=>show(item)}),
      h('span','',icon(item.glyph,18),item.question,icon('right',15)))));
  show(active);
  return h('section',{class:'examples','aria-label':'Review examples'},choices,display);
}

export function exampleGuide(item) {
  const next=cases[cases.indexOf(item)+1];
  return h('aside',{class:'example-guide','aria-label':'Example guide'},icon(item.glyph,21),
    h('div','',h('strong','',item.question),h('p','',item.hint)),
    next ? anchor(url(next),[next.question,icon('right',15)],'text-link') :
      anchor('overview','Back to examples','text-link','overview'));
}
