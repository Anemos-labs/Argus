import {h, icon, anchor, button, panel, badge, note, field, select, hash, fmt, date, relative, formDialog} from './ui.js';

const choices = [
  ['helpful','Helpful','green'],
  ['incorrect','Incorrect','red'],
  ['duplicate','Duplicate','neutral'],
  ['follow_up','Follow-up','amber']
];

// Eligibility follows the retained review and its own depth. A subsequent
// change in the project's settings or PR head must not move a rating.
export function canRate(run, index) {
  const finding = run.findings?.[index];
  return finding && Number.isInteger(index) && index>=0 && index < 100 && run.id && run.projectId && run.number > 0 && Date.parse(run.finishedAt) > 0 &&
    ['completed','partial'].includes(run.status) &&
    /^[a-f0-9]{40}([a-f0-9]{24})?$/i.test(run.head) && finding.confirms >= (run.depth === 'deep' ? 3 : 2) &&
    Number.isInteger(finding.line) && finding.line > 0 && Boolean(finding.path?.trim() && finding.title?.trim());
}

// Feedback is tied to the original finding index on one retained revision.
// Never copy it to another run, including one at the same head commit.
export function followUpFindings(run) {
  return (run.feedback || []).filter(item=>item.outcome==='follow_up' && canRate(run,item.index))
    .map(item=>run.findings[item.index]);
}

const descriptions = {
  helpful:'This finding is worth addressing.',
  incorrect:'The review misunderstood the code or the evidence.',
  duplicate:'Another finding already covers this issue.',
  follow_up:'Find this review under Reviews → Follow-ups, even after a newer review. Change or clear the rating when you finish.',
  clear:'Remove the current rating from this finding and the project totals.'
};

function editFeedback(ctx, project, run, index, current) {
  const finding = run.findings[index];
  const options = current ? [...choices,['clear','Clear feedback']] : [['','Choose a rating'],...choices];
  const hint=h('small',{role:'status',id:'rating-help'});
  const describe=()=>{ hint.textContent=descriptions[input.value] || 'Choose Follow-up to return to this finding later.'; };
  const input = select('Rating',options,current?.outcome || '',describe,{name:'outcome',required:true,'aria-describedby':hint.id});
  describe();
  const endpoint = 'projects/' + encodeURIComponent(project.id) + '/runs/' + encodeURIComponent(run.id) + '/feedback';
  formDialog('Finding feedback', [
    h('div','stack',h('span','inline',icon('reviews'), project.repo + ' #' + run.number,hash(run.head)),
      h('strong','',finding.title), h('code','muted',finding.path + ':' + finding.line)),
    h('div','stack',field('Rating',input),hint,
      current && h('small','','Last updated ' + date(current.updatedAt) + '. Saving replaces the existing rating.')),
    note('Only Argus administrators see this feedback. It stays with this run and commit. GitHub comments, merge checks, findings and memories stay unchanged.')
  ],'Save feedback',data => {
    const outcome = data.get('outcome');
    return ctx.change(endpoint,{head:run.head,index,outcome},outcome === 'clear' ? 'Feedback cleared' : 'Feedback saved');
  });
}

export const ratingChoice = outcome => choices.find(([key]) => key === outcome);

export function findingActions(ctx, project, run, index, memoryButton, historyButton) {
  if (!project || !canRate(run,index)) return null;
  const current = run.feedback?.find(entry => entry.index === index);
  const choice = ratingChoice(current?.outcome);
  if (ctx.demo && !choice && !historyButton) return null;
  return h('div','feedback-actions',
    choice && h('span','inline',badge(choice[1],choice[2],false),h('small','',relative(current.updatedAt))),
    !ctx.demo && button(current ? 'Edit feedback' : 'Rate finding',
      () => editFeedback(ctx,project,run,index,current),'lock','small'),
    historyButton, !ctx.demo && memoryButton);
}

export function feedbackSummary(project,runs) {
  const data = project.feedbackSummary;
  if (!data) return null;
  const followUps = runs.filter(run=>followUpFindings(run).length);
  return panel('Finding feedback', h('span','inline muted',icon('lock',14),'Private'),
    h('div','feedback-sample',h('strong','',fmt(data.rated) + ' of ' + fmt(data.eligible) +
      (data.eligible === 1 ? ' eligible finding rated' : ' eligible findings rated')),
      h('small','','One current rating per retained finding, including older commits. This sample does not measure precision.')),
    h('dl','feedback-counts',choices.map(([key,label,tone]) =>
      h('div','',h('dt','inline',h('span','dot ' + tone),label),h('dd','',fmt(data[key === 'follow_up' ? 'followUp' : key]))))),
    followUps.length > 0 && h('details','feedback-next',
      h('summary','','Reviews marked for follow-up'),
      h('ul','file-list',followUps.map(run => h('li','',
        anchor('reviews/' + encodeURIComponent(run.id),'PR #' + run.number,'text-link'),hash(run.head),relative(run.createdAt))))));
}
