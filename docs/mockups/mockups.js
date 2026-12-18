/* Mockup-only helper: the theme toggle in the corner. The product ships the
 * same two token sets from web/src/styles/tokens.css and a real theme switch;
 * here it just flips data-theme so each mockup can be viewed either way. */
(() => {
  const root = document.documentElement;
  const btn = document.querySelector('.theme-toggle');
  if (!btn) return;
  const sync = () => {
    btn.textContent = root.dataset.theme === 'dark' ? 'Light' : 'Dark';
  };
  btn.addEventListener('click', () => {
    root.dataset.theme = root.dataset.theme === 'dark' ? 'light' : 'dark';
    sync();
  });
  sync();
})();
