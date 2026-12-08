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
    getJSON("/api/display?session=" + SESSION, function (j) {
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
    updateClocks();
    var down = new Date().getTime() - lastOk > POLL_MS * 3;
    $("dot").className = down ? "dot on" : "dot";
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
      if (!document.msFullscreenElement) { $("tap").className = ""; }
    }, false);
  }

  poll();
  setInterval(poll, POLL_MS);
  setInterval(tick, 1000);
})();
