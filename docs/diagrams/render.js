// Render diagrams to PNG at 2x.
//   node render.js                -> docs/architecture.png
//   node render.js <name>         -> docs/<name>.png, sized from overview.sizes or panels.sizes
//   node render.js <name> W H     -> same, with an explicit size
const { chromium } = require('playwright');
const fs = require('fs');
const path = require('path');

function sizeOf(name) {
  for (const f of ['overview.sizes', 'panels.sizes']) {
    const file = path.join(__dirname, f);
    if (!fs.existsSync(file)) continue;
    for (const line of fs.readFileSync(file, 'utf8').split('\n')) {
      const [n, w, h] = line.trim().split(/\s+/);
      if (n === name) return [+w, +h];
    }
  }
  throw new Error(`no size for "${name}" in overview.sizes or panels.sizes; pass W H`);
}

(async () => {
  const name = process.argv[2] || 'architecture';
  const [w, h] = process.argv[4] ? [+process.argv[3], +process.argv[4]] : sizeOf(name);
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: 2 });
  await p.goto('file://' + path.join(__dirname, name + '.html'));
  await p.screenshot({ path: path.join(__dirname, '..', name + '.png') });
  await b.close();
})();
