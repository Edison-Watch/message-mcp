# Make aiohttp sessions honor HTTPS_PROXY (needed inside the sandbox).
try:
    import aiohttp
    _orig = aiohttp.ClientSession.__init__
    def _init(self, *a, **kw):
        kw.setdefault("trust_env", True)
        _orig(self, *a, **kw)
    aiohttp.ClientSession.__init__ = _init
except Exception:
    pass
