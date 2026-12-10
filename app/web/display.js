/* ES5 only: IE11 Mobile (Windows Phone 8.1). No arrow functions, let/const,
   template literals, fetch or Promises. */
(function () {
  var MAX_POLL_MS = 15000;
  var SESSION = String(new Date().getTime()).slice(-7);
  var appVersion = null;
  var cardVersion = null;
  var serverDeltaMs = 0;  /* server clock minus phone clock */
  var serverTzMin = null; /* the Pi's UTC offset; the phone's own zone is wrong */
  var lastOk = new Date().getTime();
  var pollTimer = null;
  var beeped = {};        /* phase ends we have already chimed for */

  var DAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  var MONTHS = ["January", "February", "March", "April", "May", "June", "July",
    "August", "September", "October", "November", "December"];

  function $(id) { return document.getElementById(id); }
  function pad(n) { return n < 10 ? "0" + n : String(n); }
  function serverNow() { return new Date().getTime() + serverDeltaMs; }

  /* ---------- sizing: 1rem = 1% of the real window height ----------
     CSS vh units misbehave in IE11 Mobile full screen. */
  var lastH = 0;
  function fitToWindow() {
    var h = window.innerHeight || document.documentElement.clientHeight;
    var w = window.innerWidth || document.documentElement.clientWidth;
    var unit = Math.min(h / 100, w / 167); /* keep tiles inside a narrow window */
    if (h !== lastH || !document.documentElement.style.fontSize) {
      document.documentElement.style.fontSize = unit.toFixed(3) + "px";
      lastH = h;
    }
  }

  /* What the browser measures, for /api/status. */
  function diag() {
    var probe = document.createElement("div");
    probe.style.cssText = "position:absolute;top:0;left:-9999px;width:1px;height:100vh";
    document.body.appendChild(probe);
    var vh100 = probe.offsetHeight;
    document.body.removeChild(probe);
    var fs = document.msFullscreenElement || document.fullscreenElement ? 1 : 0;
    return "&vp=" + window.innerWidth + "x" + window.innerHeight + "&vh100=" + vh100 + "&fs=" + fs +
      "&rem=" + document.documentElement.style.fontSize;
  }

  /* ---------- talking to the Pi ---------- */
  function request(method, url, body, cb) {
    var r = new XMLHttpRequest();
    var sep = url.indexOf("?") >= 0 ? "&" : "?";
    r.open(method, url + sep + "_=" + new Date().getTime(), true);
    r.timeout = 10000;
    r.onreadystatechange = function () {
      if (r.readyState !== 4) { return; }
      var j = null;
      if (r.status === 200) {
        try { j = JSON.parse(r.responseText); } catch (e) { j = null; }
      }
      cb(j);
    };
    if (body !== null) {
      r.setRequestHeader("Content-Type", "application/json");
      r.send(JSON.stringify(body));
    } else {
      r.send();
    }
  }

  function schedulePoll(ms) {
    if (pollTimer) { clearTimeout(pollTimer); }
    pollTimer = setTimeout(poll, ms);
  }

  function apply(j) {
    if (!j) { schedulePoll(5000); return; }
    lastOk = new Date().getTime();
    serverDeltaMs = j.serverEpochMs - new Date().getTime();
    serverTzMin = j.utcOffsetMin;
    if (appVersion === null) {
      appVersion = j.app;
    } else if (j.app !== appVersion) {
      window.location.reload(true); /* new page code deployed */
      return;
    }
    var c = j.card;
    if (c && c.version !== cardVersion) {
      cardVersion = c.version;
      var scrolled = saveScroll();
      $("stage").innerHTML = c.html;
      restoreScroll(scrolled);
      renderDots(c.screenIndex, c.screenCount);
    }
    if (c) { patchLive(c.values, c.widths); }
    updateTime();
    schedulePoll(Math.min(Math.max(c && c.nextPollMs ? c.nextPollMs : MAX_POLL_MS, 1000), MAX_POLL_MS));
  }

  /* Scrolling lists ([data-scroll]) keep their place when the card redraws. */
  function saveScroll() {
    var out = {};
    each("[data-scroll]", function (el) { out[el.getAttribute("data-scroll")] = el.scrollTop; });
    return out;
  }
  function restoreScroll(saved) {
    each("[data-scroll]", function (el) {
      var top = saved[el.getAttribute("data-scroll")];
      if (top) { el.scrollTop = top; }
    });
  }

  /* Numbers that change often (temperatures, usage) update in place, so the
     card is not redrawn and its animations keep running. */
  function patchLive(values, widths) {
    var k;
    if (values) {
      for (k in values) {
        if (values.hasOwnProperty(k)) {
          each("[data-k='" + k + "']", function (el) {
            if (el.innerHTML !== values[k]) { el.innerHTML = values[k]; }
          });
        }
      }
    }
    if (widths) {
      for (k in widths) {
        if (widths.hasOwnProperty(k)) {
          each("[data-w='" + k + "']", function (el) { el.style.width = widths[k] + "%"; });
        }
      }
    }
  }

  function poll() {
    fitToWindow();
    request("GET", "/api/display?session=" + SESSION + diag(), null, apply);
  }

  function sendAction(action) {
    request("POST", "/api/action", { action: action }, apply);
  }

  function renderDots(index, count) {
    var html = "";
    for (var i = 0; i < count; i++) { html += "<span" + (i === index ? " class='on'" : "") + "></span>"; }
    $("dots").innerHTML = count > 1 ? html : "";
  }

  /* ---------- everything that ticks ---------- */
  function mmss(ms) {
    var s = Math.ceil(ms / 1000); /* round up, so 0:00 means done */
    if (s < 0) { s = 0; }
    return Math.floor(s / 60) + ":" + pad(s % 60);
  }

  function each(selector, fn) {
    var els = document.querySelectorAll(selector);
    for (var i = 0; i < els.length; i++) { fn(els[i]); }
  }

  function updateTime() {
    var now = serverNow();
    /* weather tiles: server UTC time plus each city's offset */
    each("[data-off]", function (el) {
      var d = new Date(now + (parseInt(el.getAttribute("data-off"), 10) || 0) * 1000);
      el.innerHTML = pad(d.getUTCHours()) + ":" + pad(d.getUTCMinutes());
    });
    /* desk clock: the Pi's local time */
    var tz = serverTzMin === null ? -new Date().getTimezoneOffset() : serverTzMin;
    var local = new Date(now + tz * 60000); /* read with UTC getters */
    each("[data-clock]", function (el) {
      var kind = el.getAttribute("data-clock");
      if (kind === "hm") { el.innerHTML = pad(local.getUTCHours()) + ":" + pad(local.getUTCMinutes()); }
      else if (kind === "s") { el.innerHTML = pad(local.getUTCSeconds()); }
      else if (kind === "date") {
        el.innerHTML = (DAYS[local.getUTCDay()].slice(0, 3) + " · " +
          MONTHS[local.getUTCMonth()].slice(0, 3) + " " + local.getUTCDate()).toUpperCase();
      }
    });
    each("[data-flipclock]", function (el) { updateFlipClock(el, local); });
    /* pomodoro countdowns and progress bar */
    each("[data-end]", function (el) {
      var end = parseInt(el.getAttribute("data-end"), 10);
      var left = end - now;
      el.innerHTML = mmss(left);
      if (left <= 0 && !beeped[end]) {
        beeped[end] = true;
        chime();
        schedulePoll(400); /* fetch the next phase */
      }
    });
    each("[data-bar-end]", function (el) {
      var end = parseInt(el.getAttribute("data-bar-end"), 10);
      var total = parseInt(el.getAttribute("data-bar-total"), 10) || 1;
      var pct = 100 * (total - (end - now)) / total;
      el.style.width = Math.max(0, Math.min(100, pct)).toFixed(1) + "%";
    });
  }

  /* ---------- split-flap clock ----------
     Each card has static top/bottom halves plus two flaps. On a change the top
     flap (old value) folds down, then the bottom flap (new value) drops in. */
  function setText(card, sel, text) {
    var el = card.querySelector(sel + " b");
    if (el && el.innerHTML !== text) { el.innerHTML = text; }
  }
  function setFlip(card, val) {
    var old = card.getAttribute("data-v");
    if (old === val) { return; }
    card.setAttribute("data-v", val);
    if (old === null) { /* first draw: no animation */
      setText(card, ".t", val); setText(card, ".b", val);
      return;
    }
    setText(card, ".h.t", val);  /* revealed as the old top folds away */
    setText(card, ".h.b", old);  /* still showing until the new bottom lands */
    setText(card, ".ft", old);
    setText(card, ".fb", val);
    card.className = "flip";
    void card.offsetWidth;       /* restart the CSS animation */
    card.className = "flip go";
    setTimeout(function () {
      if (card.getAttribute("data-v") === val) {
        setText(card, ".h.b", val);
        card.className = "flip";
      }
    }, 650);
  }
  function updateFlipClock(root, local) {
    each("[data-flip]", function (card) {
      if (!root.contains(card)) { return; }
      setFlip(card, card.getAttribute("data-flip") === "h" ? pad(local.getUTCHours()) : pad(local.getUTCMinutes()));
    });
  }

  function tick() {
    fitToWindow(); /* cheap; catches size changes the events miss */
    updateTime();
    $("dot").className = new Date().getTime() - lastOk > MAX_POLL_MS * 3 ? "dot on" : "dot";
  }

  /* Three beeps. Works only after the first tap has unlocked audio. */
  function chime() {
    var n = 0;
    function one() {
      try {
        var a = document.createElement("audio");
        a.src = "/static/beep.mp3";
        a.play();
      } catch (e) { /* no audio */ }
      n += 1;
      if (n < 3) { setTimeout(one, 700); }
    }
    one();
  }

  /* ---------- touch: swipe to change screen, tap for actions ---------- */
  var downX = null, downY = null;
  function point(e) {
    if (e.touches && e.touches.length) { return e.touches[0]; }
    if (e.changedTouches && e.changedTouches.length) { return e.changedTouches[0]; }
    return e;
  }
  function onDown(e) {
    var p = point(e);
    downX = p.clientX; downY = p.clientY;
  }
  function onUp(e) {
    if (downX === null) { return; }
    var p = point(e);
    var dx = p.clientX - downX, dy = p.clientY - downY;
    downX = null;
    var minSwipe = window.innerWidth * 0.12;
    if (Math.abs(dx) > minSwipe && Math.abs(dx) > Math.abs(dy) * 1.5) {
      sendAction(dx < 0 ? "next" : "prev");
      return;
    }
    if (Math.abs(dx) < 12 && Math.abs(dy) < 12) {
      /* A tap: the innermost element with data-action wins (a button before its pane). */
      var el = e.target;
      while (el && el !== document.body) {
        var action = el.getAttribute && el.getAttribute("data-action");
        if (action) {
          if (el.className.indexOf("btn") >= 0) { el.className += " pressed"; }
          sendAction(action);
          return;
        }
        el = el.parentNode;
      }
    }
  }
  /* The browser took the gesture over (a list scrolling): not a tap or swipe. */
  function onCancel() { downX = null; }
  if (window.PointerEvent) {
    document.addEventListener("pointerdown", onDown, false);
    document.addEventListener("pointerup", onUp, false);
    document.addEventListener("pointercancel", onCancel, false);
  } else if (window.MSPointerEvent) {
    document.addEventListener("MSPointerDown", onDown, false);
    document.addEventListener("MSPointerUp", onUp, false);
    document.addEventListener("MSPointerCancel", onCancel, false);
  } else {
    document.addEventListener("mousedown", onDown, false);
    document.addEventListener("mouseup", onUp, false);
  }

  /* ---------- first tap: full screen and unlock audio ---------- */
  var hintTimer = null;
  function showTapHint() {
    $("tap").className = "";
    if (hintTimer) { clearTimeout(hintTimer); }
    hintTimer = setTimeout(function () {
      if ($("tap").className !== "gone") { $("tap").className = "quiet"; }
    }, 6000);
  }
  $("tap").onclick = function () {
    var el = document.documentElement;
    try {
      if (el.msRequestFullscreen) { el.msRequestFullscreen(); }
      else if (el.requestFullscreen) { el.requestFullscreen(); }
    } catch (e) { /* stay windowed */ }
    try {
      var a = document.createElement("audio");
      a.src = "/static/silence.mp3";
      a.play();
    } catch (e2) { /* no audio */ }
    $("tap").className = "gone";
  };
  document.addEventListener("MSFullscreenChange", function () {
    if (!document.msFullscreenElement) { showTapHint(); }
    fitToWindow();
    setTimeout(fitToWindow, 300);
    schedulePoll(1500); /* report the new size straight away */
  }, false);
  window.addEventListener("resize", fitToWindow, false);

  fitToWindow();
  showTapHint();
  poll();
  setInterval(tick, 500);
})();
