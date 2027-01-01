// The only script: it applies the saved colour theme before first paint,
// then shows the theme toggle and the copy buttons, makes each ID on the pages
// of the factories copy itself, writes the times of an opened blocker or limit in
// the zone of the reader, counts ages on, lets a press anywhere on a row
// of a list open its item, leads back to the place in a list, keeps the lists
// that this tab has shown until the person signs out, so that the arrow back
// shows them at once, keeps the pages that this browser has shown last in the
// same sign-in, and shows them under an overlay while the server reads the
// factory, reads the numbers of the list of factories, refreshes their pages,
// says what became of a click while the server does not answer, shows the page
// that was clicked with what was kept of it or with a skeleton until it comes,
// and adds pictures and files that are pasted, dropped or chosen to an answer
// or a message.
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

  function local(at) {
    function two(n) { return String(n).padStart(2, '0'); }
    return { day: [at.getFullYear(), two(at.getMonth() + 1), two(at.getDate())].join('-'), clock: two(at.getHours()) + ':' + two(at.getMinutes()) };
  }

  // The moment that a clock in a zone shows, or NaN for a zone that the browser does not know.
  function inZone(zone, asUTC) {
    try {
      var parts = {};
      new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' })
        .formatToParts(new Date(asUTC)).forEach(function (part) { parts[part.type] = Number(part.value); });
      return asUTC - (Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute, parts.second) - asUTC);
    } catch (e) {
      return NaN;
    }
  }

  // The times in the words of a page, each with what reads it. One without a
  // date is shown as a clock alone. One without a year is of the year nearest to near.
  var months = 'Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec';
  var wordings = [
    [/(?<![\w\/=.-])(\d{4}-\d\d-\d\d)[T ](\d\d:\d\d)(:\d\d)?(?:[.,]\d+)? ?(Z|UTC|[+-]\d\d:?\d\d)\b(?: UTC\b)?/g, function (m) {
      var zone = /^[+-]/.test(m[4]) ? m[4].slice(0, 3) + ':' + m[4].slice(-2) : 'Z';
      return { at: Date.parse(m[1] + 'T' + m[2] + (m[3] || ':00') + zone), dated: true };
    }],
    [new RegExp('(?<![\\w:-])(\\d{1,2}) (' + months + ') (?:(\\d{4}) )?(\\d\\d):(\\d\\d)(?::\\d\\d)? UTC\\b', 'g'), function (m, near) {
      var year = new Date(near).getUTCFullYear();
      var all = (m[3] ? [Number(m[3])] : [year - 1, year, year + 1]).map(function (y) { return Date.UTC(y, months.split('|').indexOf(m[2]), m[1], m[4], m[5]); });
      return { at: all.sort(function (a, b) { return Math.abs(a - near) - Math.abs(b - near); })[0], dated: true };
    }],
    [/(?<![\w:.-])([01]\d|2[0-3]):([0-5]\d)(?::[0-5]\d)? UTC\b/g, function (m, near) {
      return { at: new Date(near).setUTCHours(m[1], m[2], 0, 0) };
    }],
    [/(?<![\w:.-])(1[0-2]|[1-9])(?::([0-5]\d))?([ap])m \(([A-Za-z]+(?:[\/_+-][A-Za-z0-9]+)*)\)/g, function (m, near) {
      return { at: inZone(m[4], new Date(near).setUTCHours(m[1] % 12 + (m[3] === 'p' ? 12 : 0), m[2] || 0, 0, 0)) };
    }]
  ];

  // Writes each time of an opened blocker or limit in the zone of the reader,
  // and keeps what was written as its title. A fetched page gets it before it is merged.
  function zones(page) {
    var panel = page.querySelector('[data-near]');
    if (!panel) {
      return;
    }
    var near = Date.parse(panel.getAttribute('data-near'));
    var view = panel.closest('.entries');
    view.querySelectorAll('time[datetime]').forEach(function (time) {
      var at = local(new Date(time.dateTime));
      if (time.hasAttribute('data-ago')) {
        time.title = at.day + ' ' + at.clock;
      } else {
        time.title = time.textContent;
        time.textContent = at.day + ' ' + at.clock;
      }
    });
    wordings.forEach(function (wording) {
      var walk = page.createTreeWalker(view, NodeFilter.SHOW_TEXT);
      var texts = [];
      while (walk.nextNode()) {
        if (walk.currentNode.data.search(wording[0]) >= 0 && !walk.currentNode.parentElement.closest('.fresh, nav, button, input, textarea, select, datalist, time, pre, code, [data-id]')) {
          texts.push(walk.currentNode);
        }
      }
      texts.forEach(function (text) {
        var parts = page.createDocumentFragment();
        var from = 0;
        Array.from(text.data.matchAll(wording[0])).forEach(function (found) {
          var read = wording[1](found, near);
          if (isNaN(read.at)) {
            return;
          }
          var at = local(new Date(read.at));
          var time = page.createElement('time');
          time.title = found[0];
          time.textContent = read.dated ? at.day + ' ' + at.clock : at.clock;
          parts.append(text.data.slice(from, found.index), time);
          from = found.index + found[0].length;
        });
        parts.append(text.data.slice(from));
        text.replaceWith(parts);
      });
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
    var due = [];
    document.querySelectorAll('time[data-ago][datetime]').forEach(function (time) {
      var seconds = Math.max(0, Math.floor((Date.now() - Date.parse(time.dateTime)) / 1000));
      time.title = time.title || time.textContent;
      due.push([time, age(seconds)]);
      young = young || seconds < 3600;
    });
    // What ended a day ago leaves the count, though nothing new came.
    document.querySelectorAll('[data-ends]').forEach(function (e) {
      due.push([e, String((e.getAttribute('data-ends').match(/\d+/g) || []).filter(function (at) { return Date.now() / 1000 - at < 86400; }).length)]);
    });
    // To read the selection after a write lays the page out again, so all is read first.
    due.filter(function (d) { return free(d[0], d[1]); }).forEach(function (d) { d[0].textContent = d[1]; });
    return young;
  }

  var tick;

  function count() {
    clearTimeout(tick);
    tick = setTimeout(count, ages() ? 1000 : 60000);
  }

  // Text that is selected is left, and written the next time.
  function free(node, text) {
    var s = getSelection();
    return node.textContent !== text && (s.isCollapsed || !s.containsNode(node, true));
  }

  function write(node, text) {
    if (free(node, text)) {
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

  function openRow(event) {
    var row = event.target.closest('tr.row');
    if (!row || event.target.closest('a, button, [data-id]') || !plain(event) || String(getSelection())) {
      return;
    }
    var title = row.querySelector('a.title');
    if (title) {
      title.click();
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
      old.title = now.title || old.title;
      return !old.hasAttribute('data-seen');
    }
    var changed = false;
    function set(name, value) {
      if (old.getAttribute(name) === value || name === 'open' && old.tagName === 'DETAILS' || name === 'hidden' && old.hasAttribute('data-copy') || name === 'data-taken') {
        return;
      }
      if (value === null) {
        old.removeAttribute(name);
      } else {
        old.setAttribute(name, value);
      }
      changed = changed || old.type !== 'hidden' && name !== 'data-version';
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

  // Changes the page, and leaves what is read where it is.
  function still(change) {
    if (!scrollY) {
      change();
      document.getElementById('main').style.minHeight = '';
      return;
    }
    var seen = [];
    document.querySelectorAll('main h1, main h2, main h3, main p, main li, main dt, main tr, main form').forEach(function (e) {
      var at = e.getBoundingClientRect();
      if (at.height && at.top >= 0 && at.top < innerHeight && !e.closest('nav')) {
        seen.push([e, at.top]);
      }
    });
    change();
    // Most of what was in view stays; one row alone may have gone elsewhere.
    var moved = seen.filter(function (e) { return e[0].getClientRects().length; })
      .map(function (e) { return e[0].getBoundingClientRect().top - e[1]; })
      .sort(function (a, b) { return a - b; });
    if (moved.length) {
      reach(scrollY + moved[Math.floor(moved.length / 2)]);
    }
    kept = scrollY;
  }

  // The places in the last lists of this tab, which their items lead back to.
  function places() {
    try {
      return JSON.parse(sessionStorage.getItem('satelle-places')) || [];
    } catch (e) {
      return [];
    }
  }

  function save(all) {
    store(lists, 'satelle-places', JSON.stringify(all.slice(0, 10)));
  }

  // What is kept: the lists of this tab for the way back, and for all tabs of
  // this browser the data that each page showed last. Each is a line about it,
  // and then its page. A storage that cannot be used throws where it is named.
  var lists = { prefix: 'satelle-list ', most: Infinity, storage: function () { return sessionStorage; } };
  var pages = { prefix: 'satelle-page ', most: 2000000, storage: function () { return localStorage; } };

  function drop(shelf, name) {
    try {
      shelf.storage().removeItem(name);
    } catch (e) {
      /* nothing is kept there */
    }
  }

  // One that cannot be read goes, and does not hide the others.
  function record(shelf, name) {
    try {
      var text = shelf.storage().getItem(name);
      var end = text.indexOf('\n');
      var about = JSON.parse(text.slice(0, end));
      about.name = name;
      about.size = name.length + text.length;
      about.page = text.slice(end + 1);
      return about;
    } catch (e) {
      drop(shelf, name);
      return null;
    }
  }

  function records(shelf) {
    try {
      return Object.keys(shelf.storage()).filter(function (name) { return name.indexOf(shelf.prefix) === 0; })
        .map(function (name) { return record(shelf, name); }).filter(Boolean);
    } catch (e) {
      return [];
    }
  }

  // A full storage gives up what was left longest ago. Without room for a list
  // the arrow is a link, and leads to the list and not to the place in it.
  function store(shelf, name, value) {
    var full = name.length + value.length;
    if (full > shelf.most) {
      drop(shelf, name);
      return;
    }
    var all = records(shelf).sort(function (a, b) { return a.left - b.left; });
    all.forEach(function (one) { full += one.name === name ? 0 : one.size; });
    for (;;) {
      try {
        if (full <= shelf.most) {
          shelf.storage().setItem(name, value);
          return;
        }
      } catch (e) {
        /* the oldest makes room */
      }
      var oldest = all.shift();
      if (!oldest) {
        return;
      }
      drop(shelf, oldest.name);
      full -= oldest.name === name ? 0 : oldest.size;
    }
  }

  // The address of the page that is shown, the pages that were shown in this
  // document before, whether the server said that the person is signed out, and
  // what shows another page here.
  var shownAt = here();
  var views = new Map();
  var out = false;
  var turn = null;

  // What the forms of a page send, which is another one for each session.
  function session(page) {
    var field = page.querySelector('#account input[name=form]');
    return field ? field.value : '';
  }

  // Leaves only what was kept in the given session.
  function forget(but) {
    save(places().map(function (place) {
      if (place.texts && place.texts.form !== but) {
        delete place.texts;
      }
      return place;
    }));
    [lists, pages].forEach(function (shelf) {
      records(shelf).forEach(function (one) {
        if (one.form !== but) {
          drop(shelf, one.name);
        }
      });
    });
    views.forEach(function (view, address) {
      if (session(view.page) !== but) {
        views.delete(address);
      }
    });
  }

  // Every tab learns which sessions were ended. Each has a line of its own, as
  // another person may sign in and out while a tab still shows the first one.
  var ended = 'satelle-out ';

  function signOut(event) {
    if (event.defaultPrevented || !event.target.closest('#account')) {
      return;
    }
    try {
      localStorage.setItem(ended + session(document), '');
    } catch (e) {
      /* the next page that is loaded forgets the lists too */
    }
    out = true;
    forget('');
  }

  // Another tab signed out: what it could not reach here goes too.
  function signedOut(event) {
    if (event.key === ended + session(document)) {
      forget('');
    }
  }

  function live() {
    try {
      return !out && localStorage.getItem(ended + session(document)) === null;
    } catch (e) {
      return false;
    }
  }

  // The server sends a page before its content, and the menu with its numbers
  // comes with the content. Each of the two has a version, by which the server
  // says at a refresh whether it changed. The source is what the server sent of
  // the page that is shown, before this script changed anything in it.
  var parts = { content: '.entries', menu: '.views' };
  var source = null;
  var arrive = null;

  // A browser without scripts is given whole pages by this cookie.
  if (/(^|; )satelle-plain=/.test(document.cookie)) {
    document.cookie = 'satelle-plain=; Max-Age=0; Path=/f/';
  }

  function loading() {
    return document.querySelector('#main [data-loading]');
  }

  // Keeps the page that is left when it is a list that the server confirmed, and that the browser may keep.
  function keep(place) {
    var bar = document.querySelector('.mail #refresh');
    if (!bar || !kind(document) || loading() || document.querySelector('[data-reading]') || bar.querySelector('time').parentNode.hidden || !place && document.querySelector('a.back') || !live()) {
      return;
    }
    var about = { form: session(document), left: Date.now(), place: place };
    store(lists, lists.prefix + listAt(shownAt), JSON.stringify(about) + '\n' + root.outerHTML);
  }

  // Which page the server says that it is, or nothing for one that the browser may not keep.
  function kind(page) {
    return page.body.getAttribute('data-keep') || '';
  }

  // Keeps the data that is shown, as the server sent it at the given time.
  function hold(html, at) {
    if (kind(document) && session(document) && live() && !loading() && !document.querySelector('[data-reading]')) {
      var about = { form: session(document), left: at, kind: kind(document), title: document.title };
      store(pages, pages.prefix + shownAt, JSON.stringify(about) + '\n' + html);
    }
  }

  // What is kept of the page that is shown is as young as the last answer that confirmed it.
  function confirm() {
    var time = document.querySelector('#refresh time');
    var one = time && !time.parentNode.hidden && !document.querySelector('[data-reading]') && live() && record(pages, pages.prefix + shownAt);
    if (one && one.form === session(document) && one.left < Date.parse(time.dateTime)) {
      store(pages, one.name, JSON.stringify({ form: one.form, left: Date.parse(time.dateTime), kind: one.kind, title: one.title }) + '\n' + one.page);
    }
  }

  // Leaves nothing of a page that the server refuses.
  function refused() {
    drop(pages, pages.prefix + shownAt);
    drop(lists, lists.prefix + listAt(shownAt));
    views.delete(shownAt);
  }

  // Lays the overlay over the data that is shown, which is from the given time,
  // or only brings its words up to date. It says so to a screen reader once,
  // and later than it is there, as nobody hears what comes with the page itself.
  var told = 'The data shown is from before. New data is being read.';

  function lay(words, at) {
    var main = document.getElementById('main');
    var over = main.querySelector('.before');
    if (over) {
      write(over.firstChild, words);
      return;
    }
    over = document.createElement('div');
    over.className = 'before';
    over.setAttribute('data-reading', '');
    var says = document.createElement('p');
    var since = document.createElement('p');
    says.textContent = words;
    since.textContent = 'What you see is from before.';
    if (at) {
      var time = document.createElement('time');
      var ago = document.createElement('time');
      ago.setAttribute('data-ago', '');
      stamp(time, at);
      stamp(ago, at);
      since.replaceChildren('What you see is from before: from ', time, ', ', ago, ' ago.');
    }
    over.append(says, since);
    main.append(over);
    count();
    setTimeout(function () {
      if (main.querySelector('.before')) {
        speaker.textContent = told;
      }
    }, 100);
  }

  function lift() {
    var over = document.querySelector('.before');
    if (over) {
      over.remove();
    }
    if (speaker.textContent === told) {
      speaker.textContent = '';
    }
  }

  // What the server says of how far the factory is read, in a page without its data.
  function reading(page) {
    var words = page.querySelector('#main [data-reading]:not(.before) > p');
    return words ? words.textContent : '';
  }

  // Shows what this browser kept of the page that is opened, when the server
  // is still reading the factory, and says from when it is. Else keeps the page.
  function opens() {
    var main = document.getElementById('main');
    var way = performance.getEntriesByType('navigation')[0];
    if (document.body.hasAttribute('data-refused')) {
      refused();
    }
    var words = main && reading(document);
    if (!words) {
      source = main && main.querySelector('.mail') ? main.cloneNode(true) : null;
      if (main && !(way && way.type === 'back_forward')) {
        hold(main.innerHTML, Date.now());
      }
      return 0;
    }
    var one = kind(document) && live() && record(pages, pages.prefix + shownAt);
    if (!one || one.form !== session(document) || one.kind !== kind(document)) {
      return 0;
    }
    var page = new DOMParser().parseFromString(one.page, 'text/html');
    var bar = document.getElementById('refresh');
    var its = page.getElementById('refresh');
    if (its) {
      its.replaceWith(bar);
    } else {
      page.body.prepend(bar.parentNode);
    }
    main.replaceChildren.apply(main, Array.from(page.body.childNodes));
    document.title = one.title;
    lay(words, one.left);
    return one.left;
  }

  // The address of a list, without the item that it is asked for and the order of its filters.
  function listAt(address) {
    var at = new URL(address, document.URL);
    at.searchParams.delete('in');
    at.searchParams.delete('at');
    at.searchParams.sort();
    return at.pathname.replace(/\/now$/, '/') + '?' + at.searchParams;
  }

  function plain(event) {
    return !(event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey);
  }

  function here() {
    var at = new URL(document.URL);
    return at.pathname + at.search;
  }

  function leave() {
    unveil();
    hush();
    confirm();
    var rows = Array.from(document.querySelectorAll('tr.row[id]'));
    if (!rows.length) {
      keep(null);
      if (!loading() && document.querySelector('.entries')) {
        save([{ at: listAt(shownAt), top: scrollY, texts: texts() }].concat(places().filter(function (other) { return other.at !== listAt(shownAt); })));
      }
      return;
    }
    function top(row) { return row.getBoundingClientRect().top; }
    var row = rows.find(function (e) { return top(e) >= 0; }) || rows[rows.length - 1];
    var at = listAt(shownAt);
    var place = { at: at, row: row.id, top: top(row), texts: texts() };
    save([place].concat(places().filter(function (other) { return other.at !== at; })));
    keep(place);
  }

  function come(event) {
    if (event.persisted) {
      return;
    }
    var all = places();
    var place = all.find(function (e) { return e.at === listAt(here()); });
    var way = performance.getEntriesByType('navigation')[0];
    var again = place && place.back || way && /^(reload|back_forward)$/.test(way.type);
    if (place && place.back) {
      delete place.back;
      save(all);
    }
    if (again && place && loading()) {
      arrive = function () {
        retype(place.texts);
        land(place);
      };
    } else if (again && place) {
      land(place);
    }
  }

  // What the person typed or chose in the forms of this page, by the field. The
  // browser brings it back itself, but not into content that comes after the page.
  function written() {
    var found = [];
    var count = {};
    document.querySelectorAll('.entries form').forEach(function (form) {
      Array.from(form.elements).forEach(function (field) {
        if (form.method !== 'post' || !field.name || field.autocomplete === 'off' || /^(hidden|submit|button|file|password|fieldset)$/.test(field.type)) {
          return;
        }
        var tick = /^(radio|checkbox)$/.test(field.type);
        var key = [form.getAttribute('action'), field.name, tick ? field.value : ''].join(' ');
        count[key] = (count[key] || 0) + 1;
        found.push({ field: field, key: key + ' ' + count[key], what: tick ? 'checked' : 'value' });
      });
    });
    return found;
  }

  function texts() {
    var all = written().filter(function (e) {
      var field = e.field;
      if (field.tagName === 'SELECT') {
        return !field.selectedOptions.length || !field.selectedOptions[0].defaultSelected && field.selectedIndex !== 0;
      }
      return field[e.what] !== (e.what === 'checked' ? field.defaultChecked : field.defaultValue);
    });
    return all.length && live() ? { form: session(document), all: all.map(function (e) { return [e.key, e.field[e.what]]; }) } : undefined;
  }

  function retype(texts) {
    var all = new Map(texts && texts.form === session(document) ? texts.all : []);
    written().forEach(function (e) {
      if (all.has(e.key)) {
        e.field[e.what] = all.get(e.key);
        e.field.dispatchEvent(new Event('input', { bubbles: true }));
      }
    });
  }

  // Does what the browser does once it has read a page, for the content that came after it.
  function arrived() {
    var aim = document.getElementById(decodeURIComponent(location.hash.slice(1)));
    var first = document.querySelector('#main [autofocus]');
    if (arrive) {
      arrive();
    } else if (aim && !scrollY) {
      aim.scrollIntoView({ behavior: 'instant' });
      kept = scrollY;
    }
    arrive = null;
    if (first && document.activeElement === document.body) {
      first.focus({ preventScroll: true });
    }
  }

  // Scrolls to a place in the list, and to the row of the item that was open when that is out of view.
  function land(place) {
    if (!place.row) {
      reach(place.top);
      return;
    }
    var row = document.getElementById(place.row);
    if (!row) {
      return;
    }
    reach(scrollY + row.getBoundingClientRect().top - place.top);
    var opened = document.getElementById(decodeURIComponent(location.hash.slice(1)));
    var item = opened && opened.closest('tr.row');
    var at = item && item.getBoundingClientRect();
    if (at && (at.top < 0 || at.bottom > innerHeight)) {
      item.scrollIntoView({ behavior: 'instant', block: 'center' });
      kept = scrollY;
    }
  }

  function goBack(event) {
    var arrow = event.target.closest('a.back');
    if (!arrow || !plain(event)) {
      return;
    }
    // The list that the click came from is still there, below the page that was clicked.
    if (aside && listAt(arrow.href) === listAt(shownAt)) {
      event.preventDefault();
      window.stop();
      unveil();
      calm();
      return;
    }
    if (turn && live()) {
      var list = records(lists).find(function (e) { return e.name === lists.prefix + listAt(arrow.href) && e.form === session(document); });
      if (list) {
        event.preventDefault();
        leave();
        // A list that was seen again, and not confirmed then, has a newer place than its copy.
        var place = places().find(function (e) { return e.at === listAt(arrow.href); }) || list.place;
        history.pushState(null, '', arrow.href);
        stood = null;
        var page = new DOMParser().parseFromString(list.page, 'text/html');
        turn(page, page.querySelector('.mail'), function () {
          reach(0);
          if (place) {
            land(place);
          }
        });
        return;
      }
    }
    comesBack(arrow.href);
  }

  // The list at this address is loaded next, and goes to its place.
  function comesBack(address) {
    var all = places();
    all.forEach(function (place) {
      place.back = place.at === listAt(address);
    });
    save(all);
  }

  // The browser goes back and forward between the pages that were shown in this
  // document, and between the two entries of one page.
  function step() {
    var before = stood;
    stood = history.state;
    if (here() === shownAt) {
      if (!before || !stood || before.pair !== stood.pair || before.second === stood.second) {
        return;
      }
      if (aimed && before.second) {
        pause(true);
        window.stop();
        unveil();
        pause(false);
        calm();
      } else {
        history.go(stood.second ? 1 : -1);
      }
      return;
    }
    var view = views.get(here());
    if (!turn || !view || !live()) {
      comesBack(here());
      location.replace(here());
      return;
    }
    leave();
    turn(view.page, view.mail, function () { reach(view.top); });
  }

  // How long the page waits for an answer, in milliseconds.
  var patience = 20000;

  // The line that says what became of the last click, and whether a form that
  // was sent still waits for its answer.
  var line = document.createElement('div');
  line.className = 'taken';
  line.setAttribute('role', 'status');
  var sent = false;
  var late = [];

  // The address that the last click waits for, the entry of the history that the
  // page stands at, what was put away for the page that was clicked, and what
  // holds the refresh of the page.
  var aimed = '';
  var stood = history.state;
  var aside = null;
  var pause = function () {};

  function settle() {
    late.forEach(clearTimeout);
    late = [];
  }

  function calm() {
    settle();
    sent = false;
    aimed = '';
    line.textContent = '';
    mark('');
  }

  function silence(words, label, address) {
    var link = document.createElement('a');
    link.href = address;
    link.textContent = label;
    line.replaceChildren(words + ' ', link);
    return link;
  }

  // Marks the entry of the list of factories that leads to the address, and no other.
  function mark(address) {
    document.querySelectorAll('#factories a').forEach(function (entry) {
      entry.toggleAttribute('data-taken', entry.href === address);
    });
  }

  // Says that the click was taken, and later that no answer came. Then it stops
  // the loading, as an error page of a proxy would take what was typed.
  function waitFor(address, bytes) {
    settle();
    aimed = address;
    mark(address);
    line.textContent = 'Waiting for the server.';
    late = [setTimeout(function () {
      if (address) {
        silence('The server does not answer.', 'Try again', address);
      } else {
        silence('The server does not answer. It is not known whether this was done.', 'See the page as it is now', here()).target = '_blank';
      }
    }, 5000), setTimeout(function () {
      sent = false;
      window.stop();
    }, patience + (bytes || 0) / 65536 * 1000)];
  }

  function follow(event) {
    var link = event.target.closest('a[href]');
    if (!link || event.defaultPrevented || !plain(event) || link.target || link.hasAttribute('download') || !/^https?:$/.test(link.protocol) ||
      link.hash && link.href.split('#')[0] === document.URL.split('#')[0]) {
      return;
    }
    waitFor(link.href);
    if (link.origin === location.origin && base(shownAt) && base(link.pathname) === base(shownAt) && !link.querySelector('img')) {
      if (link.href.split('#')[0] !== document.URL.split('#')[0]) {
        pair();
      }
      late.push(setTimeout(function () { veil(link.pathname + link.search); }, 1000));
    }
  }

  // The address of the factory that a page belongs to.
  function base(address) {
    return (address.match(/^\/f\/[^\/]+\//) || [''])[0];
  }

  // Gives the page a second entry in the history, so that going back while
  // another page is awaited leads to it. Firefox needs it within the click.
  function pair() {
    if (stood && stood.second) {
      return;
    }
    var name = Date.now() + ' ' + Math.random();
    history.replaceState({ pair: name, second: false }, '');
    history.pushState({ pair: name, second: true }, '');
    stood = history.state;
  }

  // The entry of the menu that leads to the address, the most exact one first.
  function entryOf(address) {
    var at = new URL(address, document.URL);
    var most = -1;
    var found = null;
    document.querySelectorAll('.views a').forEach(function (entry) {
      var asked = Array.from(new URL(entry.href).searchParams);
      if (entry.pathname === at.pathname && asked.length > most && asked.every(function (one) { return at.searchParams.getAll(one[0]).join('\n') === one[1]; })) {
        most = asked.length;
        found = entry;
      }
    });
    return found;
  }

  function choose(entry) {
    document.querySelectorAll('.views [aria-current]').forEach(function (other) { other.removeAttribute('aria-current'); });
    if (entry) {
      entry.setAttribute('aria-current', 'page');
    }
  }

  function bone(name) {
    var part = document.createElement('div');
    part.className = name;
    part.setAttribute('aria-hidden', 'true');
    return part;
  }

  // The layout of a page of which nothing is kept, as the server draws it for
  // one that it cannot show yet. Active has a link beside its title. Who does not
  // see the factory has no search, and at that address their own requests.
  function skeleton(address, title) {
    var parts = [];
    if (title) {
      var name = document.createElement('h1');
      name.textContent = title;
      parts.push(name);
      if (address.split('?')[0] === base(address) && document.querySelector('.find')) {
        var row = document.createElement('div');
        var link = document.createElement('a');
        row.className = 'heading';
        link.className = 'to-status';
        link.href = base(address) + 'status';
        link.textContent = 'Status';
        row.append(name, ' ', link);
        parts = [row];
      }
    } else {
      var tools = bone('to-items');
      var tool = document.createElement('span');
      tool.className = 'bone';
      tools.append(tool);
      parts.push(tools, bone('unnamed bone'));
    }
    var bones = bone('bones');
    for (var i = 0; i < 4; i++) {
      bones.append(bone('bone'));
    }
    return parts.concat(bones);
  }

  // Shows the page that was clicked before its answer is there: what this
  // browser kept of it under the overlay, or its layout. What was shown is put
  // away as it is. This asks the server for nothing: a picture that was kept
  // loses its address before it is put into the page, and shows its name.
  function veil(address) {
    if (aside && aside.address === address) {
      return;
    }
    var main = document.getElementById('main');
    var part = main.querySelector('.entries') || main;
    var bar = document.getElementById('refresh');
    var copy = bar && bar.cloneNode(true);
    var one = live() && record(pages, pages.prefix + address);
    var page = one && one.form === session(document) && new DOMParser().parseFromString(one.page, 'text/html');
    var from = page && (page.querySelector('.entries') || page.body);
    if (from && (from === page.body) !== (part === main)) {
      from = null;
    }
    if (!aside) {
      pause(true);
      aside = { part: part, nodes: Array.from(part.childNodes), over: part === main ? null : main.querySelector('.before'), title: document.title,
        top: scrollY, height: main.style.minHeight, focus: document.activeElement, entry: document.querySelector('.views [aria-current]') };
    }
    aside.address = address;
    lift();
    if (copy) {
      copy.inert = true;
      copy.querySelectorAll('span, p').forEach(function (word) { word.hidden = true; });
    }
    var entry = entryOf(address);
    var title = entry ? entry.parentNode.getAttribute('data-title') || entry.firstChild.data.trim() : '';
    if (from) {
      from.querySelectorAll('img').forEach(function (picture) { picture.removeAttribute('src'); });
      from.querySelectorAll('form, button, input, select, textarea').forEach(function (field) { field.inert = true; });
      var its = page.getElementById('refresh');
      if (its && copy) {
        its.replaceWith(copy);
      }
      part.replaceChildren.apply(part, Array.from(from.childNodes));
    } else {
      part.replaceChildren.apply(part, (copy && part !== main ? [copy] : []).concat(skeleton(address, title)));
    }
    main.style.minHeight = '';
    var factory = document.querySelector('.site-header .factory');
    document.title = from ? one.title : [title, factory ? factory.title : ''].filter(Boolean).join(' · ');
    choose(entry);
    zones(document);
    ids(document);
    copies();
    if (from) {
      lay('The server has not sent this page yet.', one.left);
    }
    if (document.activeElement === document.body) {
      main.focus({ preventScroll: true });
    }
    scrollTo({ top: 0, behavior: 'instant' });
    kept = scrollY;
  }

  // Puts back what the page showed before the click.
  function unveil() {
    if (!aside) {
      return;
    }
    var was = aside;
    var main = document.getElementById('main');
    aside = null;
    lift();
    was.part.replaceChildren.apply(was.part, was.nodes);
    if (was.over) {
      main.append(was.over);
    }
    main.style.minHeight = was.height;
    document.title = was.title;
    choose(was.entry);
    if (was.focus && was.focus !== document.activeElement) {
      was.focus.focus({ preventScroll: true });
    }
    scrollTo({ top: was.top, behavior: 'instant' });
    kept = scrollY;
    count();
    pause(false);
  }

  // A second form would end the first, of which nobody knows whether it was done.
  function send(event) {
    var form = event.target;
    if (sent) {
      event.preventDefault();
      return;
    }
    var fields = new FormData(form, event.submitter);
    if (form.method === 'get') {
      var at = new URL(form.getAttribute('action'), document.URL);
      at.search = new URLSearchParams(fields);
      waitFor(at.href);
      return;
    }
    sent = true;
    waitFor('', Array.from(fields.values()).reduce(function (sum, value) { return sum + (value.size || 0); }, 0));
  }

  function request(address, asks) {
    var stop = new AbortController();
    var late = setTimeout(function () { stop.abort(); }, patience);
    return fetch(address, { headers: asks || { 'Satelle-Refresh': '1' }, redirect: 'manual', signal: stop.signal }).then(function (answer) {
      if (answer.type === 'opaqueredirect') {
        throw new Error('out');
      }
      if (answer.status === 403 || answer.status === 404 || answer.status === 410) {
        throw new Error('gone');
      }
      if (!answer.ok) {
        throw new Error('fault');
      }
      return answer.text();
    }).finally(function () { clearTimeout(late); });
  }

  // The data that an overlay stands over is from the time that is given.
  function refresh(bar, since) {
    var beat = 10000;
    var longest = 300000;
    var idle = 60000;
    var news = 'New data is shown.';
    var unread = 'This part cannot be read now. It is asked for again.';
    var main = document.getElementById('main');
    var link = bar.querySelector('a');
    var button = bar.querySelector('button');
    var time = bar.querySelector('time');
    var word = bar.querySelector('.said');
    var fault = bar.querySelector('p');
    var mark = bar.getAttribute('data-mark');
    var began = Date.now();
    var checked = since || began;
    var wait = loading() ? 1000 : beat;
    var busy = false;
    var asking = 0;
    var held = null;
    var raw = '';
    // Some pages have no bar once the data has come. A page that was refused shows no data.
    var barless = Boolean(bar.closest('div[hidden]'));
    var emptied = false;
    var used = began;
    var resting = false;
    var paused = false;
    var place = '';
    var timer;
    var watcher;

    function shown() {
      time.setAttribute('data-ago', '');
      stamp(time, checked);
      time.parentNode.hidden = false;
      count();
    }

    // A page that has no bar once its data has come asks no more then.
    function gone() {
      return barless && !bar.isConnected;
    }

    function over() {
      return Boolean(main.querySelector('.before'));
    }

    // Whether the data that is shown stays, as the page that came has none.
    function stays(now) {
      return Boolean(reading(now)) && !reading(document) && !loading() && !emptied && session(now) === session(document) &&
        (!kind(now) || !kind(document) || kind(now) === kind(document));
    }

    // From when the data is that is shown. A page that the browser kept does not show it.
    function shownSince() {
      if (!time.parentNode.hidden) {
        return Date.parse(time.dateTime);
      }
      var one = record(pages, pages.prefix + shownAt);
      return one ? one.left : 0;
    }

    function plan(rests) {
      clearTimeout(timer);
      if (!gone() && !resting && !paused && !document.hidden && !busy) {
        timer = setTimeout(next, Math.max(0, began + rests - Date.now()));
      }
    }

    // A computer that slept may come here before the watcher does.
    function next() {
      watch();
      if (!resting) {
        ask();
      }
    }

    // Rests once nobody has used the page for a minute. One that says how far its factory is read goes on.
    function watch() {
      clearTimeout(watcher);
      if (gone()) {
        return;
      }
      var left = used + idle - Date.now();
      if (left <= 0 && main.querySelector('[data-reading], [data-loading]')) {
        left = idle;
      }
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
    function get(address, asks) {
      var mine = asking;
      function newest(then) {
        return function (value) { return mine === asking ? then(value) : new Promise(function () {}); };
      }
      return request(address, asks).then(newest(function (text) { return text; }), newest(function (error) { throw error; }));
    }

    function selected() {
      var s = getSelection();
      return Boolean(String(s)) && s.containsNode(main, true);
    }

    // Shows a page that was fetched, once no text is selected. One without data only says how far the factory is read.
    function put() {
      if (!held || paused) {
        return false;
      }
      var now = held;
      if (stays(now)) {
        held = null;
        confirm();
        lay(reading(now), shownSince());
        bar.setAttribute('data-ask', now.getElementById('refresh').getAttribute('data-ask'));
        return false;
      }
      if (selected()) {
        if (over()) {
          lay('What is new is shown once no text is selected.');
        }
        return false;
      }
      var changed = false;
      var waits = loading();
      held = null;
      still(function () {
        var ring = [];
        for (var e = document.activeElement; e && e !== document.body; e = e.parentElement) {
          ring.push(e);
        }
        changed = children(main, now.getElementById('main'));
        changed = children(document.querySelector('.site-header nav'), now.querySelector('.site-header nav')) || changed;
        if (last.node && !last.node.isConnected) {
          claim(last.node);
        }
        var focus = ring.find(function (e) { return e.isConnected && (e.tabIndex >= 0 || e.autofocus); }) || ring.length && main;
        if (focus && focus !== document.activeElement) {
          focus.focus({ preventScroll: true });
        }
        copies();
        if (!loading()) {
          shown();
        }
      });
      emptied = false;
      lift();
      document.title = now.title;
      document.body.setAttribute('data-keep', kind(now));
      if (now.getElementById('refresh')) {
        bar.setAttribute('data-ask', now.getElementById('refresh').getAttribute('data-ask'));
      }
      var token = now.querySelector('#account input[name=form]');
      document.querySelectorAll('input[type=hidden][name=form]').forEach(function (field) {
        field.value = token ? token.value : field.value;
      });
      forget(session(document));
      hold(raw, checked);
      if (waits && !loading()) {
        arrived();
      }
      return changed && !waits;
    }

    // Takes what the server sent. A part that it left out is the one that came before.
    function take(text) {
      var now = new DOMParser().parseFromString(text, 'text/html');
      var next = now.getElementById('main');
      next.querySelectorAll('[data-left]').forEach(function (gap) {
        if (gap.matches('.entries')) {
          now.title = document.title;
        }
        gap.replaceWith(now.importNode(source.querySelector('.' + gap.className), true));
      });
      var its = now.getElementById('refresh');
      if (!its && !barless) {
        throw new Error('fault');
      }
      source = next.querySelector('.mail') ? next.cloneNode(true) : null;
      raw = next.innerHTML;
      zones(now);
      ids(now);
      held = now;
      out = false;
      if (!stays(now)) {
        checked = Date.now();
      }
      return its ? its.getAttribute('data-mark') : '';
    }

    function version(part) {
      var place = (source || main).querySelector(parts[part]);
      return !over() && !emptied && place && place.getAttribute('data-version') || '';
    }

    // The address that says what changed since the versions that are here.
    function asks(now) {
      var at = new URL(bar.getAttribute('data-ask'), document.URL);
      Object.keys(parts).forEach(function (part) {
        if (version(part)) {
          at.searchParams.set(part, version(part));
        }
      });
      if (now) {
        at.searchParams.set('now', '1');
      }
      return at.href;
    }

    // Fetches these parts, or the page as one when none is named. Where both
    // cannot be read each is asked for alone, as the other may be there.
    function bring(names, first) {
      var head = first ? {} : { 'Satelle-Refresh': '1' };
      function one(named) {
        if (named.length) {
          head['Satelle-Sections'] = named.join();
        }
        return get(link.href, head).then(take);
      }
      return one(names).catch(function (error) {
        error.part = error.message === 'fault' && names[0] || '';
        if (!error.part || names.length === 1 || !source) {
          throw error;
        }
        return one(['menu']).then(put).catch(function () {
          return one(['content']).then(put).then(function () { error.part = 'menu'; });
        }).catch(function () {}).then(function () { throw error; });
      });
    }

    // Which parts are to be fetched, and nothing when all is as it was. The
    // release before knows no parts, and says only whether anything changed.
    function due(said) {
      var lacks = source && !reading(document) && source.querySelector('.views .bone') ? ['menu'] : [];
      var names = said.due;
      if (!names && said.mark !== mark || names && names.length && !source) {
        return [];
      }
      names = (names || []).concat(lacks);
      return names.length ? names : null;
    }

    function load() {
      begin();
      bring(Object.keys(parts).filter(function (part) { return !version(part); }), true).then(function (its) {
        mark = its;
        put();
        good();
        end('');
      }).catch(function (error) { end(bad(error)); });
    }

    function begin() {
      clearTimeout(timer);
      busy = true;
      asking++;
      began = Date.now();
      button.setAttribute('aria-disabled', 'true');
      word.textContent = '';
    }

    function end(says) {
      busy = false;
      button.removeAttribute('aria-disabled');
      word.textContent = says;
      plan(wait);
    }

    // While a page that was clicked is shown, nothing is asked for the page
    // before, and an answer under way is dropped.
    pause = function (on) {
      paused = on;
      clearTimeout(timer);
      if (on && busy) {
        asking++;
        end('');
      }
      if (!on) {
        plan(loading() ? 0 : wait);
      }
    };

    // Shows another page in this document. The one that was shown is held as it is, with what was typed in it.
    turn = function (page, mail, scroll) {
      // The page that an earlier click asked for would take the place of this one.
      if (late.length) {
        window.stop();
      }
      lift();
      emptied = false;
      source = null;
      views.set(shownAt, { page: document.cloneNode(true), mail: main.querySelector('.mail'), top: scrollY });
      shownAt = here();
      var its = page.getElementById('refresh');
      var then = its.querySelector('time');
      mail.querySelectorAll('#refresh').forEach(function (copy) { copy.remove(); });
      mail.querySelector('.entries').prepend(bar);
      main.querySelector('.mail').replaceWith(mail);
      children(document.querySelector('.site-header nav'), page.querySelector('.site-header nav'));
      var list = document.getElementById('factories');
      if (list && page.getElementById('factories')) {
        // An open list would show the numbers of the page that was kept.
        if (list.matches(':popover-open')) {
          list.hidePopover();
        }
        merge(list, page.getElementById('factories'));
      }
      // The list of a page that was kept may still mark an entry.
      calm();
      document.title = page.title;
      document.body.setAttribute('data-keep', kind(page));
      bar.setAttribute('data-ask', its.getAttribute('data-ask'));
      held = null;
      mark = '';
      wait = beat;
      time.parentNode.hidden = then.parentNode.hidden;
      if (!then.parentNode.hidden) {
        checked = Date.parse(then.dateTime);
        shown();
      }
      copies();
      main.focus({ preventScroll: true });
      scroll();
      ask();
    };

    function good() {
      out = false;
      wait = beat;
      main.querySelectorAll('.views > .tone-held').forEach(function (says) { says.remove(); });
      if (!fault.hidden) {
        still(function () { fault.hidden = true; });
      }
    }

    // Takes the data from the screen, and leaves the bar that says why.
    function empty() {
      for (var part = bar; part !== main; part = part.parentNode) {
        part.hidden = false;
        Array.from(part.parentNode.childNodes).forEach(function (node) {
          if (node !== part) {
            node.remove();
          }
        });
      }
      main.style.minHeight = '';
      document.title = 'Satelle';
      lift();
      emptied = true;
      source = null;
      held = null;
      mark = '';
    }

    // The pause is counted from here, as a server may take long to fail.
    // The page that was waited for may be at another address, to which only a load leads.
    function bad(error) {
      var place = loading();
      if (place && /^(gone|out)$/.test(error.message)) {
        var whole = new URL(document.URL);
        whole.searchParams.set('whole', '1');
        location.replace(whole.href);
        return '';
      }
      if (error.message === 'gone') {
        refused();
        if (over()) {
          empty();
        }
      }
      if (error.message === 'out' && main.querySelector('[data-reading]') && !(over() && own(main))) {
        location.replace(link.href);
        return '';
      }
      began = Date.now();
      wait = Math.min(longest, wait * 2);
      if (error.message === 'out') {
        out = true;
        forget('');
      }
      var text = error.message === 'out' ? 'You are signed out. Sign in in another tab.' :
        error.message === 'gone' && emptied ? 'The server refuses this page, or it is not there.' : 'The server does not answer.';
      text += ' This page goes on when it can.';
      if (place) {
        write(place.querySelector('p'), unread);
      }
      if (error.part === 'menu') {
        var says = document.createElement('p');
        says.className = 'tone-held';
        says.setAttribute('role', 'status');
        says.textContent = unread;
        main.querySelectorAll('.views > .tone-held').forEach(function (old) { old.remove(); });
        main.querySelector('.views').append(says);
        return '';
      }
      if (error.part) {
        if (place) {
          return '';
        }
        text = unread;
      }
      var first = fault.hidden || fault.textContent !== text;
      still(function () {
        fault.textContent = text;
        fault.hidden = false;
      });
      return first ? text : '';
    }

    function ask() {
      if (loading()) {
        load();
        return;
      }
      begin();
      get(asks()).then(function (text) {
        var said = JSON.parse(text);
        document.querySelectorAll('[data-seen]').forEach(function (e) {
          var at = said.seen[e.getAttribute('data-seen')];
          if (at && !over()) {
            stamp(e.matches('time') ? e : e.querySelector('time'), at);
          }
        });
        var names = due(said);
        if (!names) {
          mark = said.mark;
          if (held || !over()) {
            checked = Date.now();
          }
          if (!held && !over()) {
            shown();
          }
          return false;
        }
        // The page that comes here has no bar, so it is loaded where nothing is shown that a merge would keep.
        if (barless && reading(document)) {
          location.replace(link.href);
          return false;
        }
        return bring(names).then(function () {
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
      if (loading()) {
        load();
        return;
      }
      begin();
      var pressed = began;
      var mine = asking;
      (version('content') ? get(asks(true)) : Promise.resolve('{}')).then(function (text) {
        var said = JSON.parse(text);
        var names = said.due ? due(said) : [];
        if (names) {
          return bring(names).then(function (its) { mark = said.mark || its; });
        }
        mark = said.mark;
        checked = Date.now();
        if (!held) {
          shown();
        }
      }).then(function () {
        put();
        good();
        return held ? 'What is new is shown once no text is selected.' : over() ? 'This factory is still being read.' : 'The page is up to date.';
      }).catch(function (error) {
        return bad(error) || fault.textContent;
      }).then(function (says) {
        setTimeout(function () {
          if (mine === asking) {
            end(says);
          }
        }, Math.max(0, pressed + 1000 - Date.now()));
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
        word.textContent = news;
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
    if (loading()) {
      load();
      return;
    }
    var way = performance.getEntriesByType('navigation')[0];
    var back = way && way.type === 'back_forward';
    if (back && !over()) {
      old();
    } else {
      shown();
      plan(back ? 0 : beat);
    }
  }

  // The list of the factories gets its numbers each time that it opens. While
  // they cannot be read it has the names alone, and asks again.
  function switcher() {
    var list = document.getElementById('factories');
    var asked = 0;
    var due = false;
    var timer;
    if (!list) {
      return;
    }
    function ask() {
      if (!due || document.hidden) {
        return;
      }
      var mine = asked;
      due = false;
      clearTimeout(timer);
      request(list.getAttribute('data-ask')).then(function (text) {
        if (mine === asked) {
          children(list, new DOMParser().parseFromString(text, 'text/html').getElementById('factories'));
        }
      }).catch(function () {
        if (mine === asked) {
          due = true;
          timer = setTimeout(ask, 10000);
        }
      });
    }
    list.addEventListener('beforetoggle', function (event) {
      asked++;
      clearTimeout(timer);
      due = event.newState === 'open';
      if (due) {
        list.querySelectorAll('.factory-stand').forEach(function (stand) { stand.remove(); });
      }
      ask();
    });
    document.addEventListener('visibilitychange', ask);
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

  // The question of an action that has a page of its own is the title of that page.
  function filesOf(node) {
    var part = node.nodeType === 1 && (node.closest('.action') || node.closest('form') ||
      node.closest('.item-title') && document.querySelector('.action:not(:has(.question))'));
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

  // A file that is dropped beside the form would open in place of the page, and take what was typed.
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
    forget(session(document));
    var since = opens();
    zones(document);
    ids(document);
    if (factory()) {
      document.body.append(speaker, line);
      document.addEventListener('click', clickId);
      document.addEventListener('keydown', pressId);
    }
    document.addEventListener('click', openRow);
    document.addEventListener('click', goBack);
    if (factory()) {
      document.addEventListener('click', follow);
      document.addEventListener('submit', send);
      addEventListener('pageshow', function (event) {
        if (event.persisted) {
          calm();
          stood = history.state;
        }
      });
    }
    document.addEventListener('submit', signOut);
    addEventListener('storage', signedOut);
    addEventListener('popstate', step);
    // The browser may keep this page as it is left, so nothing of the click may
    // change it after that.
    addEventListener('pagehide', function () {
      leave();
      settle();
    });
    addEventListener('pageshow', come);
    var bar = document.getElementById('refresh');
    if (bar) {
      refresh(bar, since);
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
