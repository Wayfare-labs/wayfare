  // Issue #287: apply a stored explicit theme before first paint so a reload
  // never flashes the wrong scheme. "system" (or nothing stored) leaves the
  // data-theme attribute off and the prefers-color-scheme query governs.
  try {
    var t = localStorage.getItem('wayfare-theme');
    if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  } catch (e) {}
