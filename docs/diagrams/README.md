# Diagram generator

`architecture.py` writes the README overview images (`architecture`, `local`, `cloud`, `examples`)
as HTML; `render.js` screenshots each to `docs/<name>.png` with Playwright at 2x. Shared drawing
helpers are in `panel_kit.py`; `macbook.py` and `iphone.py` port the frames from eito.me/ui/macbook-mock and eito.me/ui/iphone-mock (`iphone.py` also draws the chat screens); messaging app logos are in `icons/brands/` (Simple Icons, CC0); the message-mcp logo is `sealgate/message-mcp.svg` (`mm_logo` in `panel_kit.py`), the same file the SealGate catalog uses.

```bash
cd docs/diagrams && python3 architecture.py && while read -r n w h; do node render.js "$n" "$w" "$h" || exit $?; done < overview.sizes
```

`architecture_prototype.py` writes the original hosted + on-device prototype diagram (`docs/architecture-prototype.png`), shown collapsed in the README. `docs/architecture-light.png` is its light-theme version and has no generator.

```bash
cd docs/diagrams && python3 architecture_prototype.py && node render.js architecture-prototype 1700 1060
```

- Palette: Baseline Black `#000000`, Graphene Grey `#9BA4A6`, Core Cyan `#C3FFFD`,
  Wavelength White `#F9F9F9`; Circuit Green / Infra Red only for allowed / blocked.
  Third-party marks (WhatsApp, PostgreSQL) keep their native colors.
- `icons_lib.py` holds the inline line icons and loads the SVGs in `icons/`
  (from eito.me/icons, Wikimedia Commons and the PostgreSQL project), recoloring all
  but the native-color logos.

README panels (`roundtrip`, `quickstart`, `policy`, `ban-risk`) come from `panels.py`:

```bash
cd docs/diagrams && python3 panels.py && while read -r n w h; do node render.js "$n" "$w" "$h" || exit $?; done < panels.sizes
```
