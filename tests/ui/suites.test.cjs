const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const {readdirSync} = require('node:fs');
const {test} = require('node:test');

// Exercise the same entry point as CI without starting a nested test run.
function list(selection, index, total=6) {
  const env = index === undefined ? {} : {
    ARGUS_SUITE_INDEX:String(index), ARGUS_SUITE_TOTAL:String(total)
  };
  const result = spawnSync(process.execPath,['suites.mjs',selection,'--list'],{
    cwd:__dirname, env, encoding:'utf8', timeout:10000
  });
  if (result.error) throw result.error;
  return result;
}

test('the CI matrix covers each browser suite once and keeps Go-backed tests separate',()=>{
  function files(...args) {
    const result = list(...args);
    assert.equal(result.status,0,result.stderr);
    return result.stdout.trim().split('\n');
  }
  const browser = Array.from({length:5},(_,i)=>files((i+1)+'/5',i)).flat();
  const embedded = files('embedded',5);
  assert.deepEqual(browser,files('all'));
  assert.deepEqual(embedded,['embedded.cjs','providerloop.cjs']);
  const available = readdirSync(__dirname).filter(name=>name.endsWith('.cjs') && name!=='browser.cjs');
  assert.deepEqual([...browser,...embedded].sort(),available.sort());
});

test('missing and repeated browser jobs fail before any tests run',()=>{
  for (const args of [['1/5',0,5],['1/5',1],['embedded',0],['all',3],['2/4',1]]) {
    const result = list(...args);
    assert.equal(result.status,1);
    assert.match(result.stderr,/browser jobs? in ci\.yml/);
    assert.equal(result.stdout,'');
  }
});
