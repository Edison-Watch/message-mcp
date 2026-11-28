// Render architecture.html to PNG: node render.js [out.png]
const { chromium } = require('playwright');
const path = require('path');
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: 1700, height: 1060 }, deviceScaleFactor: 2 });
  await p.goto('file://' + path.join(__dirname, 'architecture.html'));
  await p.screenshot({ path: process.argv[2] || path.join(__dirname, '..', 'architecture.png') });
  await b.close();
})();
