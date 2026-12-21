if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {});
  });
}

(function initThemeToggle() {
  const KEY = 'screentime_theme';
  const ORDER = ['auto', 'light', 'dark'];
  const ICONS = { auto: '◐', light: '☀', dark: '☾' };

  function getSaved() {
    try {
      const v = localStorage.getItem(KEY);
      return (v === 'light' || v === 'dark') ? v : 'auto';
    } catch (e) {
      return 'auto';
    }
  }

  function applyTheme(mode) {
    if (mode === 'light' || mode === 'dark') {
      document.documentElement.dataset.theme = mode;
    } else {
      delete document.documentElement.dataset.theme;
    }
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      const isDark = mode === 'dark' || (mode === 'auto' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
      meta.setAttribute('content', isDark ? '#0f172a' : '#2563eb');
    }
    document.querySelectorAll('[data-theme-toggle]').forEach((btn) => {
      const label = btn.getAttribute('data-label-' + mode) || mode;
      btn.textContent = ICONS[mode] + ' ' + label;
      btn.setAttribute('aria-label', label);
    });
  }

  applyTheme(getSaved());

  if (window.matchMedia) {
    window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
      if (getSaved() === 'auto') applyTheme('auto');
    });
  }

  document.addEventListener('click', (e) => {
    const toggle = e.target.closest('[data-theme-toggle]');
    if (!toggle) return;
    const cur = getSaved();
    const next = ORDER[(ORDER.indexOf(cur) + 1) % ORDER.length];
    try {
      if (next === 'auto') {
        localStorage.removeItem(KEY);
      } else {
        localStorage.setItem(KEY, next);
      }
    } catch (err) {}
    applyTheme(next);
  });
})();

document.addEventListener('click', (e) => {
  const dayBtn = e.target.closest('[data-chart-day]');
  if (dayBtn) {
    const chart = dayBtn.closest('[data-week-chart]');
    if (!chart) return;
    const idx = dayBtn.getAttribute('data-chart-day');
    chart.querySelectorAll('[data-chart-day]').forEach((b) => {
      const sel = b.getAttribute('data-chart-day') === idx;
      b.classList.toggle('is-selected', sel);
      b.setAttribute('aria-pressed', sel ? 'true' : 'false');
    });
    chart.querySelectorAll('[data-chart-panel]').forEach((p) => {
      p.classList.toggle('is-active', p.getAttribute('data-chart-panel') === idx);
    });
    return;
  }

  const pwBtn = e.target.closest('[data-pw-toggle]');
  if (pwBtn) {
    const input = document.getElementById(pwBtn.getAttribute('data-pw-toggle'));
    if (!input) return;
    const showing = input.type === 'password';
    input.type = showing ? 'text' : 'password';
    pwBtn.classList.toggle('is-visible', showing);
    pwBtn.setAttribute('aria-pressed', showing ? 'true' : 'false');
    const label = pwBtn.getAttribute(showing ? 'data-label-hide' : 'data-label-show') || '';
    if (label) {
      pwBtn.setAttribute('aria-label', label);
      pwBtn.setAttribute('title', label);
    }
    return;
  }

  const btn = e.target.closest('[data-copy-target]');
  if (!btn) return;
  const target = document.getElementById(btn.getAttribute('data-copy-target'));
  if (!target) return;
  navigator.clipboard.writeText(target.textContent.trim()).then(() => {
    const old = btn.textContent;
    btn.textContent = btn.getAttribute('data-copied-label') || 'Copied!';
    setTimeout(() => { btn.textContent = old; }, 1800);
  }).catch(() => {});
});

document.addEventListener('click', (e) => {
  document.querySelectorAll('details.menu-dropdown[open]').forEach((menu) => {
    if (!menu.contains(e.target)) {
      menu.removeAttribute('open');
    }
  });
});

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') {
    document.querySelectorAll('details.menu-dropdown[open]').forEach((menu) => {
      menu.removeAttribute('open');
    });
  }
});
