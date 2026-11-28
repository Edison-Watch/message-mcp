// Render diagrams to PNG at 2x.
//   node render.js                -> docs/architecture.png
//   node render.js <panel> W H    -> docs/<panel>.png  (panels.py writes <panel>.html)
const { chromium } = require('playwright');
const path = require('path');
(async () => {
  const [name, w, h] = [process.argv[2] || 'architecture', +(process.argv[3] || 1700), +(process.argv[4] || 1060)];
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: 2 });
  await p.goto('file://' + path.join(__dirname, name + '.html'));
  await p.screenshot({ path: path.join(__dirname, '..', name + '.png') });
  await b.close();
})();
