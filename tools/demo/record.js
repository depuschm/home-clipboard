// Records the README demo from the running app: a desktop window and a phone side by side.
// Writes one screenshot per device per frame, plus frames.json with each frame's duration and
// where to draw the pointer, a tap or the dragged picture. compose.py turns that into the GIF.
//
//   node record.js <PIN> <output folder>      (BASE=https://localhost:8443 by default)

const { chromium, devices } = require('playwright');
const fs = require('fs'), path = require('path');

const [PIN, OUT] = process.argv.slice(2);
if (!PIN || !OUT) {
  console.error('usage: node record.js <PIN> <output folder>');
  process.exit(2);
}
const BASE = process.env.BASE || 'https://localhost:8443';
const DESK = { width: 900, height: 620 }, PHONE = { width: 390, height: 720 };
const FILES = path.join(__dirname, 'files');
const MESSAGE = 'Pick up on the way home: oat milk, lemons, basil';

fs.rmSync(OUT, { recursive: true, force: true });
fs.mkdirSync(OUT, { recursive: true });
const frames = [];
let n = 0;
let cursor = { x: 640, y: 210 }; // desktop pointer, in desktop page pixels
let d, p;

async function snap(ms, extra = {}) {
  const id = String(++n).padStart(4, '0');
  await d.screenshot({ path: `${OUT}/d${id}.png` });
  await p.screenshot({ path: `${OUT}/p${id}.png` });
  frames.push({ desk: `d${id}.png`, phone: `p${id}.png`, ms, cursor: extra.noCursor ? null : { ...cursor }, ...extra });
}
const ease = (t) => (t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2);
const center = async (loc) => { const b = await loc.boundingBox(); return { x: b.x + b.width / 2, y: b.y + b.height / 2 }; };
async function moveTo(to, steps, ms, extra = {}, each = async () => {}) {
  const from = { ...cursor };
  for (let i = 1; i <= steps; i++) {
    const e = ease(i / steps);
    cursor = { x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e };
    await each();
    await snap(ms, extra);
  }
}
async function signIn(page, name) {
  await page.goto(BASE);
  await page.waitForSelector('#login:not([hidden])');
  if (name) await page.fill('#login-name', name);
  await page.fill('#login-pin', PIN);
  await page.click('#login-form button[type=submit]');
  await page.waitForSelector('#app:not([hidden])');
}
const firstCard = (page) => page.locator('#feed article.card').first();
const firstImageLoaded = () => { const i = document.querySelector('#feed article.card img'); return i && i.complete && i.naturalWidth > 0; };

(async () => {
  const browser = await chromium.launch({ args: ['--hide-scrollbars'] });
  const dctx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: DESK, deviceScaleFactor: 1 });
  const pctx = await browser.newContext({ ...devices['iPhone 13'], viewport: PHONE, deviceScaleFactor: 1, ignoreHTTPSErrors: true });
  for (const c of [dctx, pctx]) await c.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: BASE });
  d = await dctx.newPage();
  p = await pctx.newPage();
  const errors = [];
  for (const pg of [d, p]) pg.on('console', (m) => m.type() === 'error' && errors.push(m.text()));

  await signIn(d, 'Desktop');
  await signIn(p, null); // the phone's name is guessed: "iPhone"
  // something already in the feed
  await d.setInputFiles('#file-input', path.join(FILES, 'packing-list.md'));
  await p.waitForFunction(() => document.querySelectorAll('#feed article.card').length === 1);
  await d.waitForTimeout(400);

  // 1. start
  await snap(1400);

  // 2. type on the phone and send
  const msg = p.locator('#msg');
  await snap(260, { tap: await center(msg) });
  await msg.tap();
  for (let i = 0; i < MESSAGE.length; i += 3) {
    await msg.pressSequentially(MESSAGE.slice(i, i + 3));
    await snap(55);
  }
  await snap(450);
  const send = p.locator('button.send');
  await snap(260, { tap: await center(send) });
  await send.tap();
  for (const pg of [d, p]) {
    await pg.waitForFunction((m) => document.querySelector('#feed article.card')?.textContent.includes(m), MESSAGE);
  }
  await d.waitForTimeout(150);
  await snap(1100);

  // 3. copy it on the desktop
  const copy = firstCard(d).getByRole('button', { name: 'Copy' }).first();
  await moveTo(await center(copy), 8, 40);
  await snap(120);
  await copy.click();
  await d.waitForTimeout(60);
  await snap(1300);
  const copied = await d.evaluate(() => navigator.clipboard.readText());
  if (copied !== MESSAGE) throw new Error(`desktop clipboard holds ${JSON.stringify(copied)}`);

  // 4. drag a picture onto the desktop page
  const img = fs.readFileSync(path.join(FILES, 'IMG_2041.png')).toString('base64');
  const dt = await d.evaluateHandle((b64) => {
    const t = new DataTransfer();
    t.items.add(new File([Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))], 'IMG_2041.png', { type: 'image/png' }));
    return t;
  }, img);
  await moveTo({ x: 150, y: DESK.height + 70 }, 6, 40, { noCursor: true }); // off the bottom of the window
  await snap(250, { drag: true });
  let entered = false;
  await moveTo({ x: 420, y: 430 }, 12, 45, { drag: true }, async () => {
    if (entered || cursor.y >= DESK.height - 4) return;
    entered = true;
    await d.dispatchEvent('#feed', 'dragenter', { dataTransfer: dt });
    await d.dispatchEvent('#feed', 'dragover', { dataTransfer: dt });
  });
  await snap(500, { drag: true });
  await d.dispatchEvent('#drop', 'drop', { dataTransfer: dt });
  await p.waitForFunction(() => document.querySelector('#feed article.card')?.textContent.includes('IMG_2041'));
  await d.waitForFunction(firstImageLoaded);
  await p.waitForFunction(firstImageLoaded);
  await d.waitForTimeout(150);
  await snap(1300);

  // 5. copy the picture on the phone
  const copyImg = firstCard(p).getByRole('button', { name: 'Copy image' });
  const box = await copyImg.boundingBox();
  if (box.y + box.height > PHONE.height - 140) throw new Error('Copy image is hidden under the composer');
  await snap(280, { tap: await center(copyImg) });
  await copyImg.tap();
  await p.waitForTimeout(250);
  await snap(1500);
  const types = await p.evaluate(async () => (await navigator.clipboard.read()).flatMap((i) => i.types));
  if (!types.includes('image/png')) throw new Error(`phone clipboard holds ${types.join(', ') || 'nothing'}`);

  // 6. end
  await snap(1200);
  if (errors.length) throw new Error('the page logged errors:\n' + errors.join('\n'));
  fs.writeFileSync(`${OUT}/frames.json`, JSON.stringify({ desk: DESK, phone: PHONE, frames }));
  console.log(`recorded ${frames.length} frames, ${frames.reduce((s, f) => s + f.ms, 0) / 1000} s`);
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
