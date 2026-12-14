// Applies this device's light/dark choice before the page is drawn, so it never flashes the wrong colours.
// "auto" (the default) follows the device's own setting. The choice is kept per device, in this browser.
(() => {
  const KEY = 'hc-theme';
  const root = document.documentElement;
  const deviceDark = matchMedia('(prefers-color-scheme: dark)');
  let unsaved = null; // used when the browser won't let pages save anything (some private modes)

  const get = () => {
    let v;
    try { v = localStorage.getItem(KEY); } catch { v = unsaved; }
    return v === 'light' || v === 'dark' ? v : 'auto';
  };
  const apply = () => {
    const choice = get();
    if (choice === 'auto') delete root.dataset.theme;
    else root.dataset.theme = choice;
    const dark = choice === 'dark' || (choice === 'auto' && deviceDark.matches);
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.content = dark ? '#171A21' : '#FFFFFF';
  };
  const set = (choice) => {
    unsaved = choice;
    try {
      if (choice === 'light' || choice === 'dark') localStorage.setItem(KEY, choice);
      else localStorage.removeItem(KEY);
    } catch { /* can't save: the choice lasts until the page is closed */ }
    apply();
  };

  apply();
  deviceDark.addEventListener('change', apply);
  addEventListener('storage', (e) => { if (e.key === KEY) apply(); }); // changed in another tab
  window.homeClipboardTheme = { get, set };
})();
