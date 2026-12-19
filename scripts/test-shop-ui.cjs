// Optional end-to-end check against the tab-local preview. No database or account needed.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');

async function check(browser, width, colorScheme) {
  const page = await browser.newPage({viewport:{width,height:860},colorScheme});
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.setDefaultTimeout(8000);
  await page.goto((process.env.SITE_ORIGIN || 'http://127.0.0.1:8080') + '/examples/shop');
  await page.waitForSelector('.variants');
  const sizes = page.locator('.variants');
  assert.equal(await sizes.count(), 3);
  for (const [i, price] of ['$24.30','$32.50','$23.50'].entries()) {
    const select = sizes.nth(i);
    assert.equal(await select.inputValue(), String(i+1));
    await select.selectOption(String(i+4));
    const card = page.locator('article').nth(i);
    assert.ok((await card.locator('.info strong').innerText()).endsWith(price));
    assert.equal(await card.locator('a').getAttribute('href'), '/examples/shop/products/' + (i+4));
    await select.selectOption(String(i+1));
  }
  await page.selectOption('#currency','EUR');
  await page.click('article button');
  await sizes.first().selectOption('4');
  await page.selectOption('#sort','name');

  // The arrow needs both an inset from the border and clearance from the longest option.
  const failures = await page.evaluate(() => {
    const ctx = document.createElement('canvas').getContext('2d');
    return [...document.querySelectorAll('select')].filter(select => {
      const css = getComputedStyle(select);
      ctx.font = css.font;
      const room = select.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight);
      return css.appearance !== 'none' || !css.backgroundPosition.includes('12px') ||
        parseFloat(css.paddingRight) < 30 ||
        [...select.options].some(o => ctx.measureText(o.text).width > room + 1);
    }).map(s => s.id || s.className);
  });
  assert.deepEqual(failures, [], 'Clipped controls at ' + width);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));

  await page.click('article:has([aria-label="Variant of Morning Assam"]) button');
  assert.equal(await page.innerText('#total'), '€32.67');
  await page.click('#checkout');
  await page.click('#confirm');
  await page.click('#done');
  await page.reload();
  await page.click('#account');
  await page.waitForSelector('.receipt-line');
  assert.equal(await page.locator('.receipt-line').count(), 2);
  assert.match(await page.innerText('.record-head'), /\$36\.30/);
  page.once('dialog', dialog => dialog.accept());
  await page.getByText('Cancel order',{exact:true}).click();
  await page.waitForSelector('[data-status=cancelled]');
  await page.getByText('Buy again',{exact:true}).click();
  await page.waitForSelector('dialog[open]',{state:'hidden'});
  assert.equal(await page.innerText('#total'), '€32.67');
  assert.deepEqual(errors, []);
  await page.close();
  console.log(width, colorScheme, 'passed');
}

(async () => {
  const browser = await chromium.launch({executablePath:process.env.CHROME_PATH});
  try {
    for (const width of [320, 390, 461, 721, 1467]) {
      for (const theme of ['light','dark']) await check(browser,width,theme);
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
