import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {readdirSync} from 'node:fs';

// Split by observed running time. Alphabetical sharding put several of
// the slowest files on the same runner. Keep the Go-backed tests serial.
const groups = [
  ['pause', 'projects', 'registration', 'reviewdelta', 'topology'],
  ['githubreport', 'memoryhealth', 'scan', 'trace', 'triage'],
  ['constellation', 'knowledge', 'live', 'providers'],
  ['console', 'overview', 'pullstatus', 'suites.test', 'supplyverify'],
  ['operations', 'projectlist', 'readiness', 'reviewbudget', 'reviewhistory']
];
const embedded = ['embedded', 'providerloop'];
const files = names => names.map(name => name+'.cjs');
const all = groups.flat();

// Every suite belongs to exactly one job. Catch omissions, renamed files
// and duplicate entries before any of the groups can report success.
const actual = readdirSync(import.meta.dirname).filter(name => name.endsWith('.cjs') && name !== 'browser.cjs');
assert.deepEqual(files([...all, ...embedded]).sort(), actual.sort(), 'Update the browser groups in suites.mjs');

const [selection, ...options] = process.argv.slice(2);
const jobs = groups.map((_, i) => (i+1)+'/'+groups.length);
// Check the actual matrix too. A missing or repeated entry in ci.yml
// would otherwise leave a whole group out of the required check.
const {ARGUS_SUITE_INDEX:index, ARGUS_SUITE_TOTAL:total} = process.env;
if (index !== undefined || total !== undefined) {
  const expected = [...jobs, 'embedded'];
  assert.equal(total, String(expected.length), 'Wrong number of browser jobs in ci.yml');
  assert.equal(expected[index], selection, 'Incorrect browser job in ci.yml');
}
const group = groups[jobs.indexOf(selection)];
const selected = selection === 'all' ? all : selection === 'embedded' ? embedded : group;
if (!selected) throw new Error('Choose all, embedded or a browser group ('+jobs.join(', ')+')');

if (options.length === 1 && options[0] === '--list') {
  console.log(files(selected).join('\n'));
} else {
  const result = spawnSync(process.execPath, [
    '--test', '--test-concurrency='+(group ? 2 : 1), ...options, ...files(selected)
  ], {cwd:import.meta.dirname, stdio:'inherit'});
  if (result.error) throw result.error;
  process.exitCode = result.status ?? 1;
}
