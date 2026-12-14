// Points the main Download button at the right file for this computer, and highlights its group.
(() => {
  const ua = navigator.userAgent;
  const platform = (navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || '';
  const touchMac = /Mac/.test(platform) && navigator.maxTouchPoints > 1; // iPad asking for the desktop site
  let os = null;
  if (/Android|iPhone|iPad|iPod/.test(ua) || touchMac) os = 'phone';
  else if (/Win/i.test(platform) || /Windows/.test(ua)) os = 'windows';
  else if (/Mac/i.test(platform)) os = 'mac';
  else if (/Linux|X11|CrOS/i.test(platform + ' ' + ua)) os = 'linux';

  const button = document.getElementById('hero-download');
  const label = button.querySelector('span');
  if (os === 'windows') {
    label.textContent = 'Download for Windows';
    button.href = document.querySelector('[data-os="windows"] .dl').href;
  } else if (os === 'mac') {
    label.textContent = 'Download for Mac';
  } else if (os === 'linux') {
    label.textContent = 'Download for Linux';
  } else if (os === 'phone') {
    label.textContent = 'See downloads';
    document.getElementById('hero-note').textContent =
      'Home Clipboard runs on a computer at home. Open this page there to download it. Your phone only needs its browser.';
  }
  const group = os && document.querySelector(`[data-os="${os}"]`);
  if (group) group.classList.add('yours');
})();
