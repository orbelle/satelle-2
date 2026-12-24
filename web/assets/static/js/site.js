// The only script: it applies the saved colour theme before first paint,
// then shows the theme toggle and the copy buttons, counts ages on, opens
// a row of a list where it is clicked and refreshes the pages of the factories.
// Every page reads fully without it; it is loaded from the same origin (no inline script).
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

  function copies() {
    if (navigator.clipboard) {
      document.querySelectorAll('[data-copy]').forEach(function (button) { button.hidden = false; });
    }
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

  function ages() {
    var young = false;
    document.querySelectorAll('time[data-ago][datetime]').forEach(function (time) {
      var seconds = Math.max(0, Math.floor((Date.now() - Date.parse(time.dateTime)) / 1000));
      time.title = time.title || time.textContent;
      write(time, age(seconds));
      young = young || seconds < 3600;
    });
    // What ended a day ago leaves the count, though nothing new came.
    document.querySelectorAll('[data-ends]').forEach(function (e) {
      write(e, String((e.getAttribute('data-ends').match(/\d+/g) || []).filter(function (at) { return Date.now() / 1000 - at < 86400; }).length));
    });
    return young;
  }

  var tick;

  function count() {
    clearTimeout(tick);
    tick = setTimeout(count, ages() ? 1000 : 60000);
  }

  // Text that is selected is left, and written the next time.
  function write(node, text) {
    var s = getSelection();
    if (node.textContent !== text && (s.isCollapsed || !s.containsNode(node, true))) {
      node.textContent = text;
    }
  }

  function stamp(time, at) {
    var iso = new Date(at).toISOString().slice(0, 19);
    var text = iso.slice(0, 16).replace('T', ' ') + ' UTC';
    time.dateTime = iso + 'Z';
    if (time.hasAttribute('data-ago')) {
      time.title = text;
    } else {
      write(time, text);
    }
  }

  function unfold(event) {
    var row = event.target.closest('tr.row');
    if (!row || event.target.closest('a, button') || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || String(getSelection())) {
      return;
    }
    var turn = row.querySelector('.turn');
    if (turn) {
      turn.click();
    }
  }

  // A form that holds text, a choice or the keyboard is the person's own.
  // One with data-given comes with text, which is theirs once they change it.
  function typed(form) {
    return form.method === 'post' && Array.from(form.elements).some(function (field) {
      if (field.tagName === 'SELECT') {
        var first = Math.max(0, Array.from(field.options).findLastIndex(function (o) { return o.defaultSelected; }));
        return field === document.activeElement || field.selectedIndex !== first;
      }
      if (field.type === 'radio') {
        return field === document.activeElement || field.checked !== field.defaultChecked;
      }
      return (field.tagName === 'TEXTAREA' || field.tagName === 'INPUT' && !/^(hidden|submit|button)$/.test(field.type)) &&
        (field === document.activeElement || field.value !== (form.hasAttribute('data-given') ? field.defaultValue : ''));
    });
  }

  function own(node) {
    return node.nodeType === 1 && (node.matches('form') ? [node] : Array.from(node.querySelectorAll('form'))).some(typed);
  }

  // What a node is, so that it is found again in the new page.
  function key(node) {
    if (node.nodeType !== 1) {
      return String(node.nodeType);
    }
    var name = node.tagName + '|';
    if (node.id) {
      return '#' + node.id;
    }
    switch (node.tagName) {
      case 'FORM':
        return name + node.getAttribute('action');
      case 'A':
        return name + node.getAttribute('href');
      case 'BUTTON':
        return name + node.name + '|' + node.value;
      case 'INPUT':
        return name + node.type + '|' + node.name;
    }
    var head = node.querySelector(':scope > h2');
    return name + node.className + '|' + (head && head.firstChild ? head.firstChild.textContent : '');
  }

  // Makes the node that is shown like the new one, and says whether a person can see a change.
  function merge(old, now) {
    if (old.nodeType !== 1) {
      if (old.data === now.data) {
        return false;
      }
      old.data = now.data;
      return true;
    }
    if (old.id === 'refresh' || old.hasAttribute('data-theme-toggle') || old.hasAttribute('data-copied') || old.tagName === 'FORM' && typed(old) ||
      old.type !== 'hidden' && old.matches('form[method=get] input')) {
      return false;
    }
    if (old.hasAttribute('data-ago')) {
      if (old.dateTime === now.dateTime) {
        return false;
      }
      stamp(old, Date.parse(now.dateTime));
      return !old.hasAttribute('data-seen');
    }
    var changed = false;
    function set(name, value) {
      if (old.getAttribute(name) === value || name === 'open' && old.tagName === 'DETAILS' || name === 'hidden' && old.hasAttribute('data-copy')) {
        return;
      }
      if (value === null) {
        old.removeAttribute(name);
      } else {
        old.setAttribute(name, value);
      }
      changed = changed || old.type !== 'hidden';
    }
    Array.from(now.attributes).forEach(function (a) { set(a.name, a.value); });
    Array.from(old.attributes).forEach(function (a) { set(a.name, now.getAttribute(a.name)); });
    return children(old, now) || changed;
  }

  function children(old, now) {
    var changed = false;
    var held = new Map();
    var order = [];
    old.childNodes.forEach(function (node) {
      var k = key(node);
      held.set(k, (held.get(k) || []).concat(node));
    });
    now.childNodes.forEach(function (node) {
      var same = (held.get(key(node)) || []).shift();
      if (same) {
        changed = merge(same, node) || changed;
      } else {
        same = document.importNode(node, true);
        changed = true;
      }
      order.push(same);
    });
    Array.from(old.childNodes).forEach(function (node) {
      if (order.includes(node)) {
        return;
      }
      if (own(node)) {
        order.splice(order.indexOf(node.previousSibling) + 1, 0, node);
      } else {
        node.remove();
        changed = true;
      }
    });
    arrange(old, order);
    return changed;
  }

  // Puts the nodes in order without moving the one that holds the keyboard.
  function arrange(parent, order) {
    var pin = order.findIndex(function (node) { return node.contains(document.activeElement); });
    for (var i = pin - 1; i >= 0; i--) {
      if (order[i].nextSibling !== order[i + 1]) {
        parent.insertBefore(order[i], order[i + 1]);
      }
    }
    for (i = pin + 1; i < order.length; i++) {
      var next = i ? order[i - 1].nextSibling : parent.firstChild;
      if (next !== order[i]) {
        parent.insertBefore(order[i], next);
      }
    }
  }

  // Where the page scrolled to by itself, which is no sign of a person.
  var kept;

  // Changes the page, and leaves what is read where it is.
  function still(change) {
    if (!scrollY) {
      change();
      return;
    }
    var seen = [];
    document.querySelectorAll('main h1, main h2, main h3, main p, main li, main dt, main tr, main form').forEach(function (e) {
      var at = e.getBoundingClientRect();
      if (at.height && at.top >= 0 && at.top < innerHeight) {
        seen.push([e, at.top]);
      }
    });
    change();
    // Most of what was in view stays; one row alone may have gone elsewhere.
    var moved = seen.filter(function (e) { return e[0].getClientRects().length; })
      .map(function (e) { return e[0].getBoundingClientRect().top - e[1]; })
      .sort(function (a, b) { return a - b; });
    if (moved.length) {
      scrollBy({ top: moved[Math.floor(moved.length / 2)], behavior: 'instant' });
    }
    kept = scrollY;
  }

  function refresh(bar) {
    var beat = 10000;
    var longest = 300000;
    var patience = 20000;
    var idle = 60000;
    var news = 'New data is shown.';
    var main = document.getElementById('main');
    var link = bar.querySelector('a');
    var button = bar.querySelector('button');
    var time = bar.querySelector('time');
    var told = bar.querySelector('.said');
    var fault = bar.querySelector('p');
    var mark = bar.getAttribute('data-mark');
    var began = Date.now();
    var checked = began;
    var wait = beat;
    var busy = false;
    var held = null;
    var used = began;
    var resting = false;
    var place = '';
    var timer;
    var watcher;

    function shown() {
      time.setAttribute('data-ago', '');
      stamp(time, checked);
      time.parentNode.hidden = false;
      count();
    }

    function plan(pause) {
      clearTimeout(timer);
      if (!resting && !document.hidden && !busy) {
        timer = setTimeout(next, Math.max(0, began + pause - Date.now()));
      }
    }

    // A computer that slept may come here before the watcher does.
    function next() {
      watch();
      if (!resting) {
        ask();
      }
    }

    // Rests once nobody has used the page for a minute.
    function watch() {
      clearTimeout(watcher);
      var left = used + idle - Date.now();
      if (left > 0) {
        watcher = setTimeout(watch, left);
      } else {
        clearTimeout(timer);
        rest(true);
      }
    }

    function rest(on) {
      resting = on;
      button.classList.toggle('paused', on);
      button.title = on ? 'Refresh now, the refresh is paused' : 'Refresh now';
      button.setAttribute('aria-label', button.title);
    }

    function use() {
      used = Date.now();
      if (resting) {
        rest(false);
        watch();
        plan(wait);
      }
    }

    // A browser may send a move when the page moves under a mouse that is still.
    function moved(event) {
      var at = event.screenX + ' ' + event.screenY;
      if (at !== place) {
        place = at;
        use();
      }
    }

    function scrolled(event) {
      if (event.target !== document || scrollY !== kept) {
        use();
      }
    }

    function get(address) {
      var stop = new AbortController();
      var late = setTimeout(function () { stop.abort(); }, patience);
      return fetch(address, { headers: { 'Satelle-Refresh': '1' }, redirect: 'manual', signal: stop.signal }).then(function (answer) {
        if (answer.type === 'opaqueredirect') {
          throw new Error('out');
        }
        if (!answer.ok) {
          throw new Error('fault');
        }
        return answer.text();
      }).finally(function () { clearTimeout(late); });
    }

    function selected() {
      var s = getSelection();
      return Boolean(String(s)) && s.containsNode(main, true);
    }

    // Shows a page that was fetched, once no text is selected.
    function put() {
      if (!held || selected()) {
        return false;
      }
      var now = held;
      var changed = false;
      held = null;
      still(function () {
        var ring = [];
        for (var e = document.activeElement; e && e !== document.body; e = e.parentElement) {
          ring.push(e);
        }
        changed = children(main, now.getElementById('main'));
        changed = children(document.querySelector('.site-header nav'), now.querySelector('.site-header nav')) || changed;
        var focus = ring.find(function (e) { return e.isConnected && e.tabIndex >= 0; }) || ring.length && main;
        if (focus && focus !== document.activeElement) {
          focus.focus({ preventScroll: true });
        }
        copies();
        shown();
      });
      document.title = now.title;
      bar.setAttribute('data-ask', now.getElementById('refresh').getAttribute('data-ask'));
      var token = now.querySelector('#account input[name=form]');
      document.querySelectorAll('input[type=hidden][name=form]').forEach(function (field) {
        field.value = token ? token.value : field.value;
      });
      return changed;
    }

    function take(text) {
      var now = new DOMParser().parseFromString(text, 'text/html');
      var its = now.getElementById('refresh');
      if (!its) {
        throw new Error('fault');
      }
      held = now;
      checked = Date.now();
      return its.getAttribute('data-mark');
    }

    function begin() {
      clearTimeout(timer);
      busy = true;
      began = Date.now();
      button.setAttribute('aria-disabled', 'true');
      told.textContent = '';
    }

    function end(word) {
      busy = false;
      button.removeAttribute('aria-disabled');
      told.textContent = word;
      plan(wait);
    }

    function good() {
      wait = beat;
      if (!fault.hidden) {
        still(function () { fault.hidden = true; });
      }
    }

    // The pause is counted from here, as a server may take long to fail.
    function bad(error) {
      began = Date.now();
      wait = Math.min(longest, wait * 2);
      var text = error.message === 'out' ? 'You are signed out. Sign in in another tab.' : 'The server does not answer.';
      text += ' This page goes on when it can.';
      var first = fault.hidden || fault.textContent !== text;
      still(function () {
        fault.textContent = text;
        fault.hidden = false;
      });
      return first ? text : '';
    }

    function ask() {
      begin();
      get(bar.getAttribute('data-ask')).then(function (text) {
        var said = JSON.parse(text);
        document.querySelectorAll('[data-seen]').forEach(function (e) {
          var at = said.seen[e.getAttribute('data-seen')];
          if (at) {
            stamp(e.matches('time') ? e : e.querySelector('time'), at);
          }
        });
        if (said.mark === mark) {
          checked = Date.now();
          if (!held) {
            shown();
          }
          return false;
        }
        return get(link.href).then(function (page) {
          take(page);
          mark = said.mark;
          return put();
        });
      }).then(function (changed) {
        good();
        end(changed ? news : '');
      }).catch(function (error) { end(bad(error)); });
    }

    function press() {
      if (busy) {
        return;
      }
      begin();
      var pressed = began;
      get(link.href).then(function (page) {
        mark = take(page);
        put();
        good();
        return held ? 'What is new is shown once no text is selected.' : 'The page is up to date.';
      }).catch(function (error) {
        return bad(error) || fault.textContent;
      }).then(function (word) {
        setTimeout(function () { end(word); }, Math.max(0, pressed + 1000 - Date.now()));
      });
    }

    button.hidden = false;
    link.hidden = true;
    button.addEventListener('click', press);
    ['mousedown', 'click', 'keydown', 'keyup', 'wheel', 'touchstart', 'touchmove'].forEach(function (sign) {
      document.addEventListener(sign, use, { capture: true, passive: true });
    });
    document.addEventListener('mousemove', moved, { capture: true, passive: true });
    document.addEventListener('scroll', scrolled, { capture: true, passive: true });
    document.addEventListener('visibilitychange', function () {
      watch();
      plan(wait);
    });
    document.addEventListener('selectionchange', function () {
      if (put() && !busy) {
        told.textContent = news;
      }
    });
    addEventListener('pageshow', function (event) {
      if (event.persisted) {
        use();
        old();
      }
    });

    // A page that the browser kept may be of any age.
    function old() {
      time.parentNode.hidden = true;
      plan(0);
    }

    watch();
    var way = performance.getEntriesByType('navigation')[0];
    if (way && way.type === 'back_forward') {
      old();
    } else {
      shown();
      plan(beat);
    }
  }

  document.addEventListener('DOMContentLoaded', function () {
    document.addEventListener('click', unfold);
    var bar = document.getElementById('refresh');
    if (bar) {
      refresh(bar);
    }
    if (document.querySelector('time[data-ago]')) {
      count();
    }
    var toggle = document.querySelector('[data-theme-toggle]');
    if (toggle) {
      toggle.hidden = false;
      toggle.addEventListener('click', toggleTheme);
    }
    copies();
    if (navigator.clipboard) {
      document.addEventListener('click', function (event) {
        var button = event.target.closest('[data-copy]');
        if (button) {
          copy(button);
        }
      });
    }
  });
})();
