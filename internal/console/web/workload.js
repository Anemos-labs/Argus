import {h, icon, fmt, duration} from './ui.js';
import {comparableRuns, usageSummary, dollars} from './usage.js';

const amount=(n,word,many=word+'s')=>fmt(n)+' '+(n===1?word:many);
const valid=n=>Number.isSafeInteger(n) && n>=0;
const time=seconds=>seconds>0 && seconds<1 ? '<1s' : duration(seconds);

// The five blocks show the balance of additions and deletions. Text gives
// both exact counts. Never turn missing line data into an empty diff.
export function changeSize({size}) {
  if (!size || !valid(size.files)) return null;
  const {files,commits,additions,deletions}=size;
  const lines=files>0 && valid(additions) && valid(deletions);
  const balance=lines && additions+deletions ?
    Math.round(5*additions/(additions+deletions)) : null;
  return h('div',{class:'change-size',role:'group','aria-label':'GitHub change size'},
    h('strong','inline',icon('file',15),amount(files,'changed file')),
    valid(commits) && commits>0 && h('span','',amount(commits,'commit')),
    lines && h('div','line-balance',
      h('span',{class:'added',title:amount(additions,'line')+' added'},'+'+fmt(additions)),
      h('span',{class:'removed',title:amount(deletions,'line')+' removed'},'−'+fmt(deletions)),
      balance!==null && h('span',{class:'line-blocks','aria-hidden':'true'},
        Array.from({length:5},(_,i)=>h('i',i<balance?'added':'removed')))));
}

export function pastUsage(run) {
  const summary=usageSummary([run]);
  const fields=[
    summary.seconds && time(summary.seconds.total)+' active',
    summary.passes && amount(summary.passes.total,'pass','passes'),
    summary.turns && amount(summary.turns.total,'provider turn'),
    summary.cost && dollars(summary.cost.total)+' reported'
  ].filter(Boolean);
  return fields.length ? h('small','attempt-usage',fields.join(' · ')) : null;
}

function workloadComparison(history) {
  const stats=usageSummary(history);
  const sample=(value,label,format=fmt)=>value && h('div','',h('dt','',label),h('dd','',format(value.median)),
    value.count<stats.attempts && h('small','',value.count+' of '+stats.attempts+' reported'));
  const label=stats.attempts===1 ? '1 similar PR' : fmt(stats.attempts)+' similar PRs';
  return h('details','workload-history',
    h('summary','',label+' · '+time(stats.seconds.median)+(stats.attempts>1?' median':'')+' active time'),
    h('div','workload-evidence',
      h('dl','',sample(stats.passes,'Passes started'),sample(stats.turns,'Provider turns'),
        sample(stats.tokens,'Total tokens'),sample(stats.cost,'Reported USD',dollars)),
      h('p','',stats.attempts===1 ? 'One completed review. ' : 'Medians across completed reviews, one per PR. ',
        'Same project, file count, reviewer settings and sharing options. Only fully verified reviews qualify. ',
        'GitHub and Argus can count renamed files differently. Size, queue time and provider charges can vary.'),
      h('small','',history.slice(0,8).map(r=>'#'+r.number).join(', '),
        history.length>8 && ' and '+fmt(history.length-8)+' more')));
}

export function priorWorkload(ctx,project,preview) {
  if (!valid(preview.size?.files) || !preview.size.files) return null;
  const history=comparableRuns(ctx.runs,project,preview);
  return history.length ? workloadComparison(history) : null;
}

export function reviewerPlan(project,preview) {
  const finals=project.models.length;
  if (preview.size?.files===1) {
    return h('p','','One pass uses 8 reviewers and '+amount(finals,'final check')+
      '. A context lookup can add one request. The '+fmt(project.team)+
      '-reviewer limit is shared across files. Large files can need more passes.');
  }
  return h('p','','A one-pass PR gets 8 reviewers and '+amount(finals,'final check')+
    '. Larger changes share up to '+fmt(project.team)+' concurrent reviewers, at most 8 per file. Each pass can add a context lookup.',
    valid(preview.size?.files) && preview.size.files>1 &&
      ' Argus groups related edits when they fit. Separating edits with reduced context can add one pass.');
}
