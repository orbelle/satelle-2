// The only script: it applies the saved colour theme before first paint,
// then shows the theme toggle and the copy buttons, counts ages on and opens
// a row of a list where it is clicked. Every page reads fully without it; it is loaded from the same origin (no inline script).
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
    if (!target || !navigator.clipboard || button.hasAttribute('data-copied')) {
      return;
    }
    navigator.clipboard.writeText(target.textContent).then(function () {
      var label = button.textContent;
      button.textContent = 'Copied';
      button.setAttribute('data-copied', '');
      setTimeout(function () {
        button.textContent = label;
        button.removeAttribute('data-copied');
      }, 1500);
    });
  }

  function age(seconds) {
    var m = Math.floor(seconds / 60);
    var h = Math.floor(m / 60);
    var d = Math.floor(h / 24);
    if (d) {
      return d + 'd ' + h % 24 + 'h';
    }
    if (h) {
      return h + 'h ' + m % 60 + 'm';
    }
    return m ? m + 'm ' + seconds % 60 + 's' : seconds + 's';
  }

  function count() {
    var next = 60;
    document.querySelectorAll('time[data-ago]').forEach(function (time) {
      var seconds = Math.max(0, Math.floor((Date.now() - Date.parse(time.dateTime)) / 1000));
      time.title = time.title || time.textContent;
      time.textContent = age(seconds);
      if (seconds < 3600) {
        next = 1;
      }
    });
    setTimeout(count, next * 1000);
  }

  function unfold(event) {
    var row = event.target.closest('tr.row');
    var own = event.target.closest('a, button');
    if (!row || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
      return;
    }
    if (own && own.tagName === 'BUTTON' || !own && String(getSelection())) {
      return;
    }
    event.preventDefault();
    row.querySelector('.turn').click();
  }

  document.addEventListener('DOMContentLoaded', function () {
    document.addEventListener('click', unfold);
    if (document.querySelector('time[data-ago]')) {
      count();
    }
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
