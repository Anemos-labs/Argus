import {h, icon, iconButton, select} from './ui.js';

// Only explicit display preferences persist. Never put workspace identifiers,
// search terms, credentials or API responses in browser storage.
const root = document.documentElement;
const themes = [['dark','Dark'],['light','Light'],['system','System']];
function preference(key, allowed) {
  try {
    const saved = localStorage.getItem('argus.' + key);
    if (allowed.includes(saved)) return saved;
  } catch { /* A private browsing policy can disable storage. */ }
  return allowed[0];
}
function apply(key, value) {
  root.dataset[key] = value;
  try { localStorage.setItem('argus.' + key, value); } catch { /* Keep the choice in this tab. */ }
}
root.dataset.theme = preference('theme', themes.map(option => option[0]));
root.dataset.sidebar = preference('sidebar', ['open','compact']);

const preferred = matchMedia('(prefers-color-scheme: light)');
function syncTheme() {
  const theme = root.dataset.theme;
  const scheme = theme === 'system' ? (preferred.matches ? 'light' : 'dark') : theme;
  if (scheme === root.dataset.scheme) return;
  // Keep the hover animation from briefly drawing dark text on a dark
  // surface (or light text on white) while the system palette changes.
  root.classList.add('changing-scheme');
  root.dataset.scheme = scheme;
  getComputedStyle(root).colorScheme;
  root.classList.remove('changing-scheme');
}
syncTheme();
preferred.addEventListener('change',syncTheme);

export function themeControl() {
  const control = select('Color theme', themes, root.dataset.theme, event => {
    apply('theme', event.target.value);
    syncTheme();
    for (const other of document.querySelectorAll('.theme-control select')) other.value = root.dataset.theme;
  });
  return h('label', {class:'theme-control',title:'Color theme'}, icon('theme',17),
    h('span','','Theme'), control);
}

export function sidebarControl() {
  const toggle = iconButton('sidebar', 'Collapse sidebar', () => {
    apply('sidebar', root.dataset.sidebar === 'compact' ? 'open' : 'compact');
    update();
  }, 'sidebar-toggle');
  function update() {
    const open = root.dataset.sidebar !== 'compact';
    toggle.title = open ? 'Collapse sidebar' : 'Expand sidebar';
    toggle.setAttribute('aria-label',toggle.title);
    toggle.setAttribute('aria-expanded',String(open));
    toggle.setAttribute('aria-controls','sidebar');
  }
  update();
  return toggle;
}
