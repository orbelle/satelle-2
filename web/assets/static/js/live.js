(function () {
  function start() {
    var main = document.querySelector('main[data-live]');
    if (!main || !window.fetch || !window.DOMParser) {
      return;
    }
    var poll = main.getAttribute('data-live');
    var seq = main.getAttribute('data-seq');
    function redraw() {
      return fetch(window.location.pathname, { credentials: 'same-origin' }).then(function (r) {
        if (!r.ok) {
          throw new Error(r.status);
        }
        return r.text();
      }).then(function (html) {
        var next = new DOMParser().parseFromString(html, 'text/html').querySelector('main[data-live]');
        if (next) {
          main.innerHTML = next.innerHTML;
          seq = next.getAttribute('data-seq');
          main.setAttribute('data-seq', seq);
        }
      });
    }
    function wait() {
      fetch(poll + '?after=' + encodeURIComponent(seq), { credentials: 'same-origin' }).then(function (r) {
        if (!r.ok) {
          throw new Error(r.status);
        }
        return r.json();
      }).then(function (head) {
        if (String(head.seq) !== seq) {
          return redraw();
        }
      }).then(wait, function () {
        setTimeout(wait, 5000);
      });
    }
    wait();
  }
  document.addEventListener('DOMContentLoaded', start);
})();
