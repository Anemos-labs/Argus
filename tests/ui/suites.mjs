import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {readdirSync} from 'node:fs';

// Split by observed running time. Alphabetical sharding put several of
// the slowest files on the same runner. Keep the Go-backed tests serial.
const groups = [
  ['pause', 'projects', 'readiness', 'registration', 'reviewdelta'],
  ['githubreport', 'memoryhealth', 'reviewhistory', 'trace', 'triage'],
  ['constellation', 'knowledge', 'live', 'operations', 'providers'],
  ['console', 'overview', 'pullstatus', 'reviewbudget', 'supplyverify', 'topology']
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
const group = groups[jobs.indexOf(selection)];
const selected = selection === 'all' ? all : selection === 'embedded' ? embedded : group;
if (!selected) throw new Error('Choose all, embedded or a browser group ('+jobs.join(', ')+')');

const result = spawnSync(process.execPath, [
  '--test', '--test-concurrency='+(group ? 2 : 1), ...options, ...files(selected)
], {cwd:import.meta.dirname, stdio:'inherit'});
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
