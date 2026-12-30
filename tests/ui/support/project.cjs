// The settings and connection suites use the same controls and usage counters.
const signed = 'Signed webhooks';
const manual = 'Manual';
const option = (dialog,name) => dialog.getByRole('radio',{name,exact:true});
const usage = (changes={}) => ({
  used:1,pending:1,limit:4,resetAt:'2027-01-02T00:00:00Z',blocked:false,...changes
});
const commands = dialog => dialog.getByRole('checkbox',{name:/Allow @.* review commands/});
const mapCheck = dialog => dialog.getByRole('checkbox',{name:/Check the code map daily/});

async function poll(page) {
  const response = page.waitForResponse(res=>res.url().endsWith('/api/state'));
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await (await response).finished();
  await page.waitForFunction(() => !document.querySelector('#refresh')?.hasAttribute('aria-busy'));
}

module.exports = {signed,manual,option,usage,commands,mapCheck,poll};
