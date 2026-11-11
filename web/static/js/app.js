// Open Rescue: small progressive enhancements. Every page works without this file.
(function () {
  "use strict";

  // <button data-copy="input-id">: copy the input's value. navigator.clipboard
  // needs HTTPS or localhost, so fall back to selecting + execCommand on LAN http.
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-copy]");
    if (!btn) return;
    var input = document.getElementById(btn.getAttribute("data-copy"));
    if (!input) return;
    var label = btn.querySelector("span") || btn;
    var done = function () {
      label.textContent = "Copied!";
      setTimeout(function () { label.textContent = "Copy"; }, 2000);
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(input.value).then(done, function () { legacyCopy(input) && done(); });
    } else if (legacyCopy(input)) {
      done();
    }
  });

  function legacyCopy(input) {
    input.focus();
    input.select();
    try { return document.execCommand("copy"); } catch (_) { return false; }
  }

  // <select data-other-toggle="id">: show element #id when "other" is chosen.
  document.addEventListener("change", function (e) {
    var sel = e.target.closest("select[data-other-toggle]");
    if (!sel) return;
    var target = document.getElementById(sel.getAttribute("data-other-toggle"));
    if (target) target.hidden = sel.value !== "other";
  });
})();
