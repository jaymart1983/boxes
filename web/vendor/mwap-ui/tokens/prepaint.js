/* Pre-paint FOUC prevention script: include synchronously right after <meta name="color-scheme">. */
(function () {
  try {
    var themes = {
      'warm-parchment': { mode: 'light', color: '#fbf8f2' },
      'light': { mode: 'light', color: '#f5f6f8' },
      'dark': { mode: 'dark', color: '#0b1220' },
      'lumina': { mode: 'light', color: '#f6f7fb' },
      'obsidian-flow': { mode: 'dark', color: '#090c14' },
      'editorial-minimal': { mode: 'light', color: '#fafaf9' }
    };

    var savedTheme = localStorage.getItem('mwap-theme');
    var themeDef = savedTheme && Object.prototype.hasOwnProperty.call(themes, savedTheme)
      ? themes[savedTheme]
      : null;

    if (themeDef) {
      document.documentElement.dataset.theme = savedTheme;
    } else {
      delete document.documentElement.dataset.theme;
    }

    var storedScheme = localStorage.getItem('color-scheme');
    var effectiveScheme = themeDef
      ? themeDef.mode
      : (storedScheme === 'light' || storedScheme === 'dark' ? storedScheme : 'light dark');

    var meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) {
      meta.content = effectiveScheme;
    }

    var themeColorMeta = document.querySelector('meta[name="theme-color"]');
    if (themeColorMeta && themeDef) {
      themeColorMeta.setAttribute('content', themeDef.color);
    }

    var accent = localStorage.getItem('mwap-accent');
    if (accent && /^(teal|blue|violet|emerald|amber|rose)$/.test(accent)) {
      document.documentElement.dataset.accent = accent;
    }

    var chrome = localStorage.getItem('mwap-chrome');
    if (chrome && /^(top-bar|floating-pill|left-rail|minimal)$/.test(chrome)) {
      document.documentElement.dataset.chrome = chrome;
    } else {
      document.documentElement.dataset.chrome = 'top-bar';
    }

    var rawMix = Number(localStorage.getItem('mwap-canvas-mix') || '0');
    if (Number.isFinite(rawMix) && rawMix >= 0 && rawMix <= 18) {
      document.documentElement.style.setProperty('--canvas-mix', rawMix + '%');
    }
  } catch (_) {
    /* Storage blocked; CSS defaults to system light/dark cleanly. */
  }
})();
