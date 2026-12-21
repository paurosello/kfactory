// Light or dark theme for the homepage and the docs. Loaded in <head> so the page paints in the
// right theme: the reader's choice from the [data-kf-theme] button, kept in localStorage, else the
// system setting. It sets data-theme on <html>, which the hugo-book theme and our styles both read.
(function () {
  var root = document.documentElement;
  var key = 'kf-theme';
  var system = window.matchMedia('(prefers-color-scheme: dark)');

  function saved() {
    try { return localStorage.getItem(key); } catch (e) { return null; }
  }

  function apply(theme) {
    root.setAttribute('data-theme', theme);
    var buttons = document.querySelectorAll('[data-kf-theme]');
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].setAttribute('aria-pressed', String(theme === 'dark'));
      buttons[i].title = theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme';
    }
  }

  apply(saved() || (system.matches ? 'dark' : 'light'));

  system.addEventListener('change', function (e) {
    if (!saved()) apply(e.matches ? 'dark' : 'light');
  });

  document.addEventListener('DOMContentLoaded', function () {
    apply(root.getAttribute('data-theme'));
  });

  document.addEventListener('click', function (e) {
    var button = e.target.closest && e.target.closest('[data-kf-theme]');
    if (!button) return;
    var theme = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
    try { localStorage.setItem(key, theme); } catch (err) {}
    apply(theme);
  });
})();
