/* Pre-paint FOUC prevention script: include synchronously right after <meta name="color-scheme">. */
(function () {
  try {
    var scheme = localStorage.getItem('color-scheme');
    var meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) {
      meta.content = scheme === 'light' || scheme === 'dark' ? scheme : 'light dark';
    }
    var accent = localStorage.getItem('mwap-accent');
    if (accent && /^(teal|blue|violet|emerald|amber|rose)$/.test(accent)) {
      document.documentElement.dataset.accent = accent;
    }
    var rawMix = Number(localStorage.getItem('mwap-canvas-mix') || '0');
    if (Number.isFinite(rawMix) && rawMix >= 0 && rawMix <= 18) {
      document.documentElement.style.setProperty('--canvas-mix', rawMix + '%');
    }
  } catch (_) {
    /* Storage blocked; CSS defaults to system light/dark cleanly. */
  }
})();
