// The only script: it applies the saved colour theme before first paint,
// then shows the theme toggle and the copy buttons. Every page reads fully
// without it; it is loaded from the same origin (no inline script).
(function () {
  var root = document.documentElement;
  try {
    var saved = localStorage.getItem('satelle-theme');
    if (saved === 'dark' || saved === 'light') {
      root.setAttribute('data-theme', saved);
    } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
      root.setAttribute('data-theme', 'dark');
    }
  } catch (e) {
    /* storage unavailable: the light theme stays */
  }

  function toggleTheme() {
    var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    try {
      localStorage.setItem('satelle-theme', next);
    } catch (e) {
      /* the theme still applies for this page view */
    }
  }

  function copy(button) {
    var target = document.getElementById(button.getAttribute('data-copy'));
    if (!target || !navigator.clipboard) {
      return;
    }
    navigator.clipboard.writeText(target.textContent).then(function () {
      var label = button.textContent;
      button.textContent = 'Copied';
      setTimeout(function () { button.textContent = label; }, 1500);
    });
  }

  document.addEventListener('DOMContentLoaded', function () {
    var toggle = document.querySelector('[data-theme-toggle]');
    if (toggle) {
      toggle.hidden = false;
      toggle.addEventListener('click', toggleTheme);
    }
    if (navigator.clipboard) {
      document.querySelectorAll('[data-copy]').forEach(function (button) {
        button.hidden = false;
        button.addEventListener('click', function () { copy(button); });
      });
    }
  });
})();
