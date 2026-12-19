// Optional end-to-end check against the tab-local preview. No database or account needed.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');

async function check(browser, width, colorScheme) {
  const page = await browser.newPage({viewport:{width,height:860},colorScheme});
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('request', request => {
    if (request.method() !== 'GET' || request.url().includes('/api/admin/')) errors.push(request.url());
  });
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
  await page.click('#manage');
  await page.waitForSelector('.stock-row');
  assert.equal(await page.locator('.stock-row').count(), 6);
  await page.getByLabel('Stock level').selectOption('Low stock');
  assert.equal(await page.locator('.stock-row').count(), 1);
  await page.click('.stock-row summary');
  await page.getByLabel('Units on hand').fill('8');
  await page.getByLabel('Alert threshold').fill('5');
  await page.click('.stock-row button');
  await page.waitForSelector('.stock-row',{state:'hidden'});
  await page.getByRole('button',{name:'Sales',exact:true}).click();
  await page.waitForSelector('text=No completed orders in this period.');
  await page.getByRole('button',{name:'Close',exact:true}).click();

  await page.click('#checkout');
  await page.click('#confirm');
  await page.click('#done');
  await page.reload();
  await page.click('#manage');
  await page.getByLabel('Search variants').fill('Amber Rooibos · 250');
  await page.click('.stock-row summary');
  assert.equal(await page.getByLabel('Units on hand').inputValue(), '8');
  assert.equal(await page.getByLabel('Alert threshold').inputValue(), '5');
  await page.getByRole('button',{name:'Sales',exact:true}).click();
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button',{name:'Complete order #2'}).click();
  await page.waitForSelector('.sales-chart');
  assert.deepEqual(await page.locator('.metrics strong').allTextContents(), ['$36.30','1','2','$36.30','0','1']);
  assert.equal(await page.locator('.seller').count(), 2);
  for (const days of [7,30,90]) {
    await page.getByLabel('Reporting period').selectOption(String(days));
    assert.equal(await page.locator('.sales-chart progress').count(), days);
    assert.ok(await page.locator('dialog.manager').evaluate(el => el.scrollWidth <= el.clientWidth));
  }
  await page.getByRole('button',{name:'Promotions',exact:true}).click();
  const form = page.locator('.promotion-form');
  await form.getByLabel('Promo code').fill('NEW15');
  await form.getByLabel('Discount (%)').fill('15');
  await form.getByLabel('Min. USD').fill('15');
  await form.getByText('Create code').click();
  await page.waitForSelector('text=NEW15 created.');
  await page.getByRole('button',{name:'Close',exact:true}).click();
  await page.selectOption('#currency','USD');
  await page.click('article button');
  await page.click('#checkout');
  await page.fill('#promo','new15');
  await page.click('#apply-code');
  await page.waitForSelector('#notice:has-text("requires a subtotal")');
  await page.fill('#promo','tea10');
  await page.click('#apply-code');
  await page.check('#spend');
  assert.equal(await page.innerText('#due'),'$10.44');
  await page.click('#confirm');
  await page.click('#done');
  await page.reload();
  await page.click('#account');
  await page.waitForSelector('.rewards-card:has-text("0 points")');
  page.once('dialog', dialog => dialog.accept());
  await page.getByText('Cancel order',{exact:true}).click();
  await page.waitForSelector('.rewards-card:has-text("36 points")');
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
