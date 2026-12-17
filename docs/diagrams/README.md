# Diagram generator

`architecture.py` writes the three README overview images (`architecture`, `modes`, `variants`)
as HTML; `render.js` screenshots each to `docs/<name>.png` with Playwright at 2x. Shared drawing
helpers are in `panel_kit.py`; `macbook.py` ports the frame from eito.me/ui/macbook-mock; messaging app logos are in `icons/brands/` (Simple Icons, CC0).

```bash
cd docs/diagrams && python3 architecture.py && while read n w h; do node render.js $n $w $h; done < overview.sizes
```

- Palette: Baseline Black `#000000`, Graphene Grey `#9BA4A6`, Core Cyan `#C3FFFD`,
  Wavelength White `#F9F9F9`; Circuit Green / Infra Red only for allowed / blocked.
  Third-party marks (WhatsApp, PostgreSQL) keep their native colors.
- `icons_lib.py` holds the inline line icons and loads the SVGs in `icons/`
  (from eito.me/icons, Wikimedia Commons and the PostgreSQL project), recoloring all
  but the native-color logos.

README panels (`roundtrip`, `quickstart`, `policy`, `ban-risk`) come from `panels.py`:

```bash
cd docs/diagrams && python3 panels.py && while read n w h; do node render.js $n $w $h; done < panels.sizes
```
