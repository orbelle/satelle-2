// The only script: it applies the saved colour theme before first paint,
// then shows the theme toggle and the copy buttons, makes each ID on the pages
// of the factories copy itself, counts ages on, opens a row of a list where it
// is without moving it, leads back to the place in a list, reads the numbers
// of the list of factories, refreshes their pages, and adds pictures and files
// that are pasted, dropped or chosen to an answer.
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

  function factory() {
    return here().indexOf('/f/') === 0;
  }

  // Makes each ID in a page of a factory something that copies: those that the
  // server marked, and those in the words of a sentence. A fetched page gets it
  // before it is merged, so that a refresh finds both alike.
  function ids(page) {
    var main = page.querySelector('main.dash');
    if (!main || !factory()) {
      return;
    }
    var form = /\b(action )(\d+)\b|\b[a-z]{3}_[0-9a-f]{8}\b/g;
    var walk = page.createTreeWalker(main, NodeFilter.SHOW_TEXT);
    var texts = [];
    while (walk.nextNode()) {
      if (walk.currentNode.data.search(form) >= 0 && !walk.currentNode.parentElement.closest('a, button, textarea, select, datalist, summary, [data-id]')) {
        texts.push(walk.currentNode);
      }
    }
    texts.forEach(function (text) {
      var parts = page.createDocumentFragment();
      var from = 0;
      Array.from(text.data.matchAll(form)).forEach(function (found) {
        var id = page.createElement('span');
        id.textContent = found[2] || found[0];
        id.setAttribute('data-id', id.textContent);
        parts.append(text.data.slice(from, found.index) + (found[1] || ''), id);
        from = found.index + found[0].length;
      });
      parts.append(text.data.slice(from));
      text.replaceWith(parts);
    });
    main.querySelectorAll('[data-id]').forEach(function (id) {
      var does = 'Copy ' + id.getAttribute('data-id');
      id.className = 'copies';
      id.tabIndex = 0;
      id.setAttribute('role', 'button');
      id.setAttribute('aria-label', does);
      id.title = does;
    });
  }

  // The ID that was copied last, the place that says so, and what a screen reader is told.
  var last = { id: '', node: null, timer: 0, times: 0 };
  var speaker = document.createElement('span');
  speaker.className = 'said';
  speaker.setAttribute('role', 'status');

  function hush() {
    clearTimeout(last.timer);
    if (last.node) {
      last.node.removeAttribute('data-copied');
      last.node = null;
    }
    speaker.textContent = '';
  }

  // The place of the ID that was copied last. A refresh may have put its row elsewhere.
  function whereabouts(node) {
    return node.isConnected ? node : Array.from(document.querySelectorAll('.copies')).find(function (e) {
      return e.getAttribute('data-id') === last.id && e.getClientRects().length;
    });
  }

  function claim(node) {
    last.node = whereabouts(node) || null;
    if (last.node) {
      last.node.setAttribute('data-copied', '');
    }
  }

  function copyId(node) {
    var mine = ++last.times;
    var id = last.id = node.getAttribute('data-id');
    function tell(words) {
      speaker.textContent = words;
      last.timer = setTimeout(hush, 1500);
    }
    hush();
    new Promise(function (done) { done(navigator.clipboard.writeText(id)); }).then(function () {
      if (mine === last.times) {
        claim(node);
        tell('Copied ' + id);
      }
    }, function () {
      var shown = mine === last.times && whereabouts(node);
      if (shown) {
        getSelection().selectAllChildren(shown);
        tell('Not copied. ' + id + ' is selected.');
      }
    });
  }

  // A drag that selected other text is no click on the ID.
  function clickId(event) {
    var id = event.target.closest('.copies');
    if (!id) {
      return;
    }
    event.preventDefault();
    var selected = String(getSelection()).trim();
    if (!selected || selected === id.getAttribute('data-id')) {
      copyId(id);
    }
  }

  function pressId(event) {
    if (!event.target.matches('.copies') || event.key !== 'Enter' && event.key !== ' ') {
      return;
    }
    event.preventDefault();
    if (!event.repeat) {
      copyId(event.target);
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
    if (!row || event.target.closest('a, button, [data-id]') || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || String(getSelection())) {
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
      if (field.type === 'radio' || field.type === 'checkbox') {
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
    if (node.hasAttribute('data-id')) {
      return name + node.getAttribute('data-id');
    }
    if (node.id) {
      return '#' + node.id;
    }
    switch (node.tagName) {
      case 'FORM':
        return name + node.getAttribute('action');
      case 'A':
        return name + node.getAttribute('href');
      case 'BUTTON':
        // The button of a row has another name once the row is open.
        return name + (node.classList.contains('turn') ? '' : node.name) + '|' + node.value;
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

  // Scrolls there, and makes a page that is too short for it just long enough.
  function reach(height) {
    var main = document.getElementById('main');
    main.style.minHeight = '';
    var lacks = height + innerHeight - root.scrollHeight;
    if (lacks > 0) {
      main.style.minHeight = parseFloat(getComputedStyle(main).height) + lacks + 'px';
    }
    scrollTo({ top: height, behavior: 'instant' });
    kept = scrollY;
  }

  // Changes the page, and leaves what is read where it is: the line, if one is given.
  function still(change, line) {
    if (!scrollY && !line) {
      change();
      document.getElementById('main').style.minHeight = '';
      return;
    }
    var place = line && line.getBoundingClientRect().top;
    var seen = [];
    document.querySelectorAll('main h1, main h2, main h3, main p, main li, main dt, main tr, main form').forEach(function (e) {
      var at = e.getBoundingClientRect();
      if (at.height && at.top >= 0 && at.top < innerHeight && !e.closest('nav')) {
        seen.push([e, at.top]);
      }
    });
    change();
    if (line && line.isConnected) {
      reach(scrollY + line.getBoundingClientRect().top - place);
      return;
    }
    // Most of what was in view stays; one row alone may have gone elsewhere.
    var moved = seen.filter(function (e) { return e[0].getClientRects().length; })
      .map(function (e) { return e[0].getBoundingClientRect().top - e[1]; })
      .sort(function (a, b) { return a - b; });
    if (moved.length) {
      reach(scrollY + moved[Math.floor(moved.length / 2)]);
    }
    kept = scrollY;
  }

  // The place in the last list of this tab, which its story leads back to.
  function lastPlace() {
    try {
      return JSON.parse(sessionStorage.getItem('satelle-place'));
    } catch (e) {
      return null;
    }
  }

  function save(place) {
    try {
      sessionStorage.setItem('satelle-place', JSON.stringify(place));
    } catch (e) {
      /* the way back leads to the list, and not to the place in it */
    }
  }

  function here() {
    var at = new URL(document.URL);
    return at.pathname + at.search;
  }

  function leave() {
    var rows = Array.from(document.querySelectorAll('tr.row[id]'));
    if (!rows.length || document.querySelector('.back')) {
      return;
    }
    function top(row) { return row.getBoundingClientRect().top; }
    var row = rows.find(function (e) { return top(e) >= 0; }) || rows[rows.length - 1];
    save({ at: here(), row: row.id, top: top(row) });
  }

  function come(event) {
    if (event.persisted) {
      return;
    }
    var place = lastPlace();
    var way = performance.getEntriesByType('navigation')[0];
    var again = place && place.back || way && /^(reload|back_forward)$/.test(way.type);
    if (place && place.back) {
      delete place.back;
      save(place);
    }
    var row = again && place && place.at === here() && document.getElementById(place.row);
    if (row) {
      reach(scrollY + row.getBoundingClientRect().top - place.top);
      return;
    }
    var at = new URL(document.URL);
    var open = at.searchParams.getAll('open').pop();
    var turn = Array.from(document.querySelectorAll('.turn[name=shut]')).find(function (e) { return e.value === open; });
    row = !at.hash && turn && turn.closest('tr');
    if (row && row.getBoundingClientRect().bottom > innerHeight * 2 / 3) {
      row.scrollIntoView({ behavior: 'instant' });
      kept = scrollY;
    }
  }

  function goBack(event) {
    var arrow = event.target.closest('a.back');
    var place = lastPlace();
    if (!arrow || !place || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
      place.at.indexOf(new URL('.', arrow.href).pathname) !== 0) {
      return;
    }
    place.back = true;
    save(place);
    arrow.href = place.at;
  }

  function request(address) {
    var stop = new AbortController();
    var late = setTimeout(function () { stop.abort(); }, 20000);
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

  function refresh(bar) {
    var beat = 10000;
    var longest = 300000;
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
    var asking = 0;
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

    // An answer that something newer was asked after never comes.
    function get(address) {
      var mine = asking;
      function newest(then) {
        return function (value) { return mine === asking ? then(value) : new Promise(function () {}); };
      }
      return request(address).then(newest(function (text) { return text; }), newest(function (error) { throw error; }));
    }

    function selected() {
      var s = getSelection();
      return Boolean(String(s)) && s.containsNode(main, true);
    }

    // Shows a page that was fetched, once no text is selected or a line was pressed.
    function put(line) {
      if (!held || !line && selected()) {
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
        // What was typed in a row goes with it once the person closes it.
        main.querySelectorAll('.turn[name=open]').forEach(function (turn) {
          var detail = turn.closest('tr').nextElementSibling;
          if (detail) {
            detail.remove();
          }
        });
        changed = children(main, now.getElementById('main'));
        changed = children(document.querySelector('.site-header nav'), now.querySelector('.site-header nav')) || changed;
        if (last.node && !last.node.isConnected) {
          claim(last.node);
        }
        var focus = ring.find(function (e) { return e.isConnected && e.tabIndex >= 0; }) || ring.length && main;
        if (focus && focus !== document.activeElement) {
          focus.focus({ preventScroll: true });
        }
        copies();
        shown();
      }, line);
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
      ids(now);
      held = now;
      checked = Date.now();
      return its.getAttribute('data-mark');
    }

    function begin() {
      clearTimeout(timer);
      busy = true;
      asking++;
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
      var mine = asking;
      get(link.href).then(function (page) {
        mark = take(page);
        put();
        good();
        return held ? 'What is new is shown once no text is selected.' : 'The page is up to date.';
      }).catch(function (error) {
        return bad(error) || fault.textContent;
      }).then(function (word) {
        setTimeout(function () {
          if (mine === asking) {
            end(word);
          }
        }, Math.max(0, pressed + 1000 - Date.now()));
      });
    }

    // Opens or closes a row in the page that is shown, and leaves its line where it is.
    function turn(event) {
      var by = event.submitter;
      if (!by || !by.classList.contains('turn')) {
        return;
      }
      event.preventDefault();
      var line = by.closest('tr');
      var asked = new URLSearchParams();
      Array.from(by.form.elements).forEach(function (field) {
        if (field.tagName === 'INPUT' && field.name) {
          asked.append(field.name, field.defaultValue);
        }
      });
      document.querySelectorAll('.turn[name=shut]').forEach(function (other) {
        if (!line.parentNode.contains(other)) {
          asked.append('open', other.value);
        }
      });
      asked.append(by.name, by.value);
      var address = new URL(by.form.action);
      address.search = asked;
      address.hash = by.getAttribute('formaction');
      history.replaceState(history.state, '', address);
      by.setAttribute('aria-expanded', by.name === 'open');
      by.name = by.name === 'open' ? 'shut' : 'open';
      begin();
      get(link.href).then(function (page) {
        mark = take(page);
        put(line);
        good();
        end('');
      }).catch(function (error) {
        // The row opens with the next page that comes.
        mark = '';
        end(bad(error));
      });
    }

    button.hidden = false;
    link.hidden = true;
    document.addEventListener('submit', turn);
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

  // The list of the factories gets its numbers each time that it opens.
  function switcher() {
    var list = document.getElementById('factories');
    var asked = 0;
    if (!list) {
      return;
    }
    list.addEventListener('toggle', function (event) {
      if (event.newState !== 'open') {
        return;
      }
      var mine = ++asked;
      request(list.getAttribute('data-ask')).then(function (text) {
        if (mine === asked) {
          children(list, new DOMParser().parseFromString(text, 'text/html').getElementById('factories'));
        }
      }).catch(function () {
        if (mine === asked) {
          list.querySelector('[role=status]').hidden = false;
        }
      });
    });
  }

  // The files of each file field. The field holds the same ones, so that the form sends them.
  var added = new WeakMap();
  var small = new WeakMap();

  function sized(bytes) {
    if (bytes < 1024) {
      return bytes + ' bytes';
    }
    if (bytes < 1048576) {
      return Math.floor(bytes / 1024) + ' KiB';
    }
    return (bytes / 1048576).toFixed(bytes % 1048576 ? 1 : 0) + ' MiB';
  }

  function filesOf(node) {
    var part = node.nodeType === 1 && (node.closest('.action') || node.closest('form'));
    return part ? part.querySelector('.attach input[type=file]') : null;
  }

  function picture(file) {
    var canvas = small.get(file);
    if (!canvas) {
      canvas = document.createElement('canvas');
      canvas.hidden = true;
      canvas.setAttribute('aria-hidden', 'true');
      small.set(file, canvas);
      createImageBitmap(file, { resizeHeight: 96 }).then(function (bits) {
        canvas.width = bits.width;
        canvas.height = bits.height;
        canvas.getContext('2d').drawImage(bits, 0, 0);
        canvas.hidden = false;
      }).catch(function () { /* the name and the size say which file it is */ });
    }
    return canvas;
  }

  function list(field, files, words) {
    var all = new DataTransfer();
    files.forEach(function (file) { all.items.add(file); });
    field.files = all.files;
    added.set(field, files);
    var part = field.closest('.attach');
    var lines = part.querySelector('.added');
    lines.replaceChildren.apply(lines, files.map(function (file) {
      var line = document.createElement('li');
      var name = document.createElement('span');
      var size = document.createElement('small');
      var out = document.createElement('button');
      name.textContent = file.name;
      size.textContent = sized(file.size);
      out.type = 'button';
      out.textContent = 'Take out';
      out.setAttribute('aria-label', 'Take out ' + file.name);
      if (/^image\//.test(file.type)) {
        line.append(picture(file));
      }
      line.append(name, size, out);
      return line;
    }));
    part.querySelector('[role=status]').textContent = words;
  }

  // The server gives equal names a number in the same way.
  function numbered(file, files) {
    var dot = file.name.lastIndexOf('.');
    var end = dot > 0 ? file.name.slice(dot) : '';
    var name = file.name;
    function taken(other) { return other.name === name; }
    for (var n = 2; files.some(taken); n++) {
      name = file.name.slice(0, file.name.length - end.length) + ' (' + n + ')' + end;
    }
    return name === file.name ? file : new File([file], name, { type: file.type, lastModified: file.lastModified });
  }

  function add(field, more, folders) {
    var most = Number(field.getAttribute('data-most'));
    var largest = Number(field.getAttribute('data-largest'));
    var files = (added.get(field) || []).slice();
    var came = [];
    var large = [];
    var beyond = [];
    more.forEach(function (file) {
      if (file.size > largest) {
        large.push(file.name);
      } else if (files.length === most) {
        beyond.push(file.name);
      } else {
        file = numbered(file, files);
        files.push(file);
        came.push(file.name);
      }
    });
    var words = came.length ? ['Added ' + came.join(', ') + '. ' + files.length + ' of ' + most + '.'] : [];
    if (large.length) {
      words.push('Not added, larger than ' + sized(largest) + ': ' + large.join(', ') + '.');
    }
    if (beyond.length) {
      words.push('Not added, more than ' + most + ' files: ' + beyond.join(', ') + '.');
    }
    if (folders) {
      words.push('A folder cannot be added.');
    }
    list(field, files, words.join(' '));
  }

  function chosen(event) {
    if (event.target.matches('.attach input[type=file]')) {
      add(event.target, Array.from(event.target.files));
    }
  }

  // Words that are copied with a picture of them are pasted as words.
  function pasted(event) {
    var field = filesOf(event.target);
    var files = Array.from(event.clipboardData.files);
    if (field && files.length && !event.clipboardData.types.includes('text/plain')) {
      event.preventDefault();
      add(field, files);
    }
  }

  // A file that is dropped beside the action would open in place of the page, and take what was typed.
  function dragged(event) {
    if (!event.dataTransfer.types.includes('Files') || !document.querySelector('.attach')) {
      return;
    }
    var field = filesOf(event.target);
    event.preventDefault();
    event.dataTransfer.dropEffect = field ? 'copy' : 'none';
    over(event.type === 'drop' ? null : field);
    if (field && event.type === 'drop') {
      var kinds = Array.from(event.dataTransfer.items).filter(function (item) { return item.kind === 'file'; });
      var files = kinds.filter(function (item) {
        var entry = item.webkitGetAsEntry();
        return !entry || !entry.isDirectory;
      });
      add(field, files.map(function (item) { return item.getAsFile(); }).filter(Boolean), files.length < kinds.length);
    }
  }

  function over(field) {
    document.querySelectorAll('.attach').forEach(function (part) {
      part.classList.toggle('over', Boolean(field) && part.contains(field));
    });
  }

  function takeOut(event) {
    var button = event.target.closest('.added button');
    if (!button) {
      return;
    }
    var part = button.closest('.attach');
    var field = part.querySelector('input[type=file]');
    var files = added.get(field).slice();
    var at = Array.from(part.querySelectorAll('.added button')).indexOf(button);
    var gone = files.splice(at, 1)[0];
    list(field, files, 'Taken out ' + gone.name + '. ' + files.length + ' of ' + field.getAttribute('data-most') + '.');
    var left = part.querySelectorAll('.added button');
    (left[Math.min(at, left.length - 1)] || field).focus();
  }

  // A browser that comes back to a form may hold its files again.
  function again() {
    document.querySelectorAll('.attach input[type=file]').forEach(function (field) {
      if (field.files.length && !added.has(field)) {
        list(field, Array.from(field.files), '');
      }
    });
  }

  document.addEventListener('DOMContentLoaded', function () {
    switcher();
    document.addEventListener('change', chosen);
    document.addEventListener('paste', pasted);
    document.addEventListener('dragover', dragged);
    document.addEventListener('drop', dragged);
    document.addEventListener('dragleave', function (event) {
      if (!event.relatedTarget) {
        over(null);
      }
    });
    document.addEventListener('click', takeOut);
    addEventListener('pageshow', again);
    ids(document);
    if (factory()) {
      document.body.append(speaker);
      document.addEventListener('click', clickId);
      document.addEventListener('keydown', pressId);
    }
    document.addEventListener('click', unfold);
    document.addEventListener('click', goBack);
    addEventListener('pagehide', leave);
    addEventListener('pageshow', come);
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
