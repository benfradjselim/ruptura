// Records the README demo (assets/demo.gif) as timed PNG frames from the local
// demo mode: engine with --demo on :8080, UI dev server (npx vite) on :5173.
//   node record.js OUT_DIR && python3 makegif.py OUT_DIR ../../assets/demo.gif 900
const { chromium } = require('playwright');
const fs = require('fs');
const out = process.argv[2];
fs.mkdirSync(out, { recursive: true });
const W = 1200, H = 750;
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: W, height: H } });
  await p.goto('http://localhost:5173/');
  await p.fill('input[type=text]', 'admin');
  await p.fill('input[type=password]', 'ruptura-local-dev');
  await p.press('input[type=password]', 'Enter');
  await p.waitForSelector('text=ruptures in sight');
  await p.click('text=FLEET');
  await p.waitForSelector('text=kafka-connect');
  await p.waitForTimeout(1200);
  const label = async text => p.evaluate(t => {
    let el = document.getElementById('demo-step');
    if (!el) {
      el = document.createElement('div');
      el.id = 'demo-step';
      el.style.cssText = 'position:fixed;left:24px;bottom:20px;z-index:99999;padding:10px 16px;' +
        'background:rgba(8,14,24,.92);border:1px solid #22d3ee;color:#e6f6ff;font:600 18px "IBM Plex Mono",monospace;';
      document.body.appendChild(el);
    }
    el.textContent = t;
  }, text);
  const frames = [];
  let recording = true;
  const t0 = Date.now();
  const loop = (async () => {
    let i = 0;
    while (recording) {
      const f = `${out}/f${String(i).padStart(4, '0')}.png`;
      await p.screenshot({ path: f });
      frames.push([f, Date.now() - t0]);
      i++;
    }
  })();
  const wait = ms => p.waitForTimeout(ms);
  await label('1 · checkout leaks memory: Ruptura forecasts the failure');
  await wait(3500);
  await label('2 · Healthy neighbours stay silent');
  await p.hover('text=postgres');
  await wait(3000);
  await p.click('text=RUPTURE HORIZON');
  await p.waitForSelector('button[aria-label="Details of checkout"]');
  await label('3 · The time left before the OOM kill');
  await wait(2500);
  await p.click('button[aria-label="Details of checkout"]');
  await label('4 · Memory rising to its limit: saturation, named');
  await wait(4000);
  await p.evaluate(() => {
    const h = [...document.querySelectorAll('h2,h3,h4,p,div,span')].find(e => /^what to do$/i.test(e.textContent.trim()) && e.children.length === 0);
    const next = h && h.nextElementSibling;
    if (!h || !next) return;
    const a = h.getBoundingClientRect(), b = next.getBoundingClientRect();
    const box = document.createElement('div');
    box.style.cssText = `position:fixed;z-index:99998;pointer-events:none;border:2px solid #22d3ee;` +
      `left:${Math.min(a.left, b.left) - 8}px;top:${a.top - 6}px;width:${Math.max(a.right, b.right) - Math.min(a.left, b.left) + 16}px;height:${b.bottom - a.top + 12}px;`;
    document.body.appendChild(box);
  });
  await label('5 · And what to do before the kill');
  await wait(3500);
  recording = false;
  await loop;
  fs.writeFileSync(`${out}/frames.json`, JSON.stringify(frames));
  console.log('frames', frames.length, 'ms', frames[frames.length - 1][1]);
  await b.close();
})();
