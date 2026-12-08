/* ES5 only: IE11 Mobile (Windows Phone 8.1). No arrow functions, let/const,
   template literals, fetch or Promises. */
(function () {
  var POLL_MS = 15000;
  var SESSION = String(new Date().getTime()).slice(-7);
  var appVersion = null;
  var cardVersion = null;
  var serverDeltaMs = 0;
  var lastOk = new Date().getTime();

  function $(id) { return document.getElementById(id); }
  function pad(n) { return n < 10 ? "0" + n : String(n); }

  /* Size everything from the real window height: 1rem = 1% of it.
     CSS vh units misbehave in IE11 Mobile full screen. */
  var lastH = 0;
  function fitToWindow() {
    var h = window.innerHeight || document.documentElement.clientHeight;
    var w = window.innerWidth || document.documentElement.clientWidth;
    /* Keep tiles from overflowing on a narrow (portrait) window. */
    var unit = Math.min(h / 100, w / 167);
    if (h !== lastH || !document.documentElement.style.fontSize) {
      document.documentElement.style.fontSize = unit.toFixed(3) + "px";
      lastH = h;
    }
  }

  /* Measure what the browser thinks 100vh is, for the /api/status report. */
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

  function getJSON(url, cb) {
    var r = new XMLHttpRequest();
    var sep = url.indexOf("?") >= 0 ? "&" : "?";
    r.open("GET", url + sep + "_=" + new Date().getTime(), true);
    r.timeout = 10000;
    r.onreadystatechange = function () {
      if (r.readyState !== 4) { return; }
      if (r.status !== 200) { cb(null); return; }
      var j = null;
      try { j = JSON.parse(r.responseText); } catch (e) { j = null; }
      cb(j);
    };
    r.send();
  }

  /* Each city's local time is server UTC time plus that city's offset. */
  function updateClocks() {
    var nowUtc = new Date().getTime() + serverDeltaMs;
    var els = document.querySelectorAll("[data-off]");
    for (var i = 0; i < els.length; i++) {
      var off = parseInt(els[i].getAttribute("data-off"), 10) || 0;
      var d = new Date(nowUtc + off * 1000);
      els[i].innerHTML = pad(d.getUTCHours()) + ":" + pad(d.getUTCMinutes());
    }
  }

  function poll() {
    fitToWindow();
    getJSON("/api/display?session=" + SESSION + diag(), function (j) {
      if (!j) { return; }
      lastOk = new Date().getTime();
      serverDeltaMs = j.serverEpochMs - new Date().getTime();
      if (appVersion === null) {
        appVersion = j.app;
      } else if (j.app !== appVersion) {
        window.location.reload(true); /* new page code deployed */
        return;
      }
      if (j.card && j.card.version !== cardVersion) {
        cardVersion = j.card.version;
        $("stage").innerHTML = j.card.html;
      }
      updateClocks();
    });
  }

  function tick() {
    fitToWindow(); /* cheap; catches size changes the events miss */
    updateClocks();
    var down = new Date().getTime() - lastOk > POLL_MS * 3;
    $("dot").className = down ? "dot on" : "dot";
  }

  var hintTimer = null;
  function showTapHint() {
    $("tap").className = "";
    if (hintTimer) { clearTimeout(hintTimer); }
    hintTimer = setTimeout(function () {
      if ($("tap").className !== "gone") { $("tap").className = "quiet"; }
    }, 6000);
  }

  /* One tap: full screen, and unlock audio for later alarms. */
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
  /* Leaving full screen brings the hint back. */
  if (document.addEventListener) {
    document.addEventListener("MSFullscreenChange", function () {
      if (!document.msFullscreenElement) { showTapHint(); }
      fitToWindow();
      setTimeout(fitToWindow, 300);
      setTimeout(poll, 1500); /* report the new size straight away */
    }, false);
    window.addEventListener("resize", fitToWindow, false);
  }

  fitToWindow();
  showTapHint();
  poll();
  setInterval(poll, POLL_MS);
  setInterval(tick, 1000);
})();
