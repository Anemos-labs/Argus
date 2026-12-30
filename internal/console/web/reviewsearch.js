import {omittedPaths} from './revision.js';

// Read the identity locally. A pasted URL is never fetched or sent as part
// of a request. Only a registered project ID and an integer reach the API.
const link = /^https:\/\/github\.com\/([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)\/pull\/([0-9]+)(?:\/(?:files|changes|checks|commits(?:\/[0-9a-f]{7,64})?))?\/?(?:[?#][^\s\\]*)?$/i;
const reference = /^(?:([A-Za-z0-9_-]+\/[A-Za-z0-9_.-]+)#|#?)([0-9]+)$/;

export function pullReference(raw) {
  const text=raw.trim();
  if (text.length>4096) return null;
  const match=text.match(reference) || text.match(link);
  if (!match) return null;
  const number=Number(match[2]);
  if (!Number.isInteger(number) || number<1 || number>2147483647) return null;
  return {repo:match[1]?.toLowerCase(),number};
}

export function matchesRepo(ref,project) {
  return Boolean(ref && project && (!ref.repo || project.repo.toLowerCase()===ref.repo));
}

// Hash-prefixed numbers and GitHub references identify an exact PR. Plain
// numbers can still match a commit fragment, filename or line number.
export function resultSearch(term,cache,describe) {
  const tests=term.trim().toLowerCase().split(/\s+/).filter(Boolean).map(word=>{
    const ref=pullReference(word);
    if (ref && (ref.repo || word.startsWith('#'))) return run=>ref.number===run.number && matchesRepo(ref,run);
    return (run,item)=>{
      const key=item || run;
      if (!cache.has(key)) cache.set(key,describe(run,item).toLowerCase());
      return cache.get(key).includes(word);
    };
  });
  return (run,item)=>tests.every(test=>test(run,item));
}

// Only the current tab searches this text. Skip unrelated evidence in Follow-ups.
export function reviewSearchText(run,marked) {
  const terms=[run.repo,run.number ? '#'+run.number : 'Code map',run.pullTitle,run.head,run.base,run.baseRef,
    ...(marked || run.findings || []).map(f=>[f.title,f.line ? f.path+':'+f.line : f.path,f.category].join(' '))];
  if (!marked) terms.push(
    ...omittedPaths(run.coverage).map(item=>item.path),
    ...(run.unconfirmed || []).map(item=>item.path+':'+item.line),
    ...(run.policyFailures || []).map(f=>[f.name,f.path].join(' ')),
    ...(run.supplyChain || []).map(f=>[f.name,f.path].join(' ')));
  return terms.join(' ');
}
