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

  // <form data-confirm="Question?">: ask before submitting.
  document.addEventListener("submit", function (e) {
    var form = e.target.closest("form[data-confirm]");
    if (form && !window.confirm(form.getAttribute("data-confirm"))) e.preventDefault();
  });

  // <button data-confirm="Question?">: ask before this one button submits.
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("button[data-confirm]");
    if (btn && !window.confirm(btn.getAttribute("data-confirm"))) e.preventDefault();
  });

  // <button data-print>: open the print dialog (thank-you letters).
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-print]")) window.print();
  });

  // <input data-filter="list-id">: hide [data-filter-item] elements inside #list-id
  // whose text doesn't match; hide [data-filter-group] wrappers left empty.
  document.addEventListener("input", function (e) {
    var input = e.target.closest("input[data-filter]");
    if (!input) return;
    var id = input.getAttribute("data-filter");
    var root = document.getElementById(id);
    if (!root) return;
    var q = input.value.trim().toLowerCase();
    var shown = 0;
    root.querySelectorAll("[data-filter-item]").forEach(function (el) {
      var hit = !q || el.getAttribute("data-filter-item").toLowerCase().indexOf(q) !== -1;
      el.hidden = !hit;
      if (hit) shown++;
    });
    root.querySelectorAll("[data-filter-group]").forEach(function (g) {
      g.hidden = !g.querySelector("[data-filter-item]:not([hidden])");
    });
    var empty = document.querySelector('[data-filter-empty="' + id + '"]');
    if (empty) empty.hidden = shown > 0;
  });

  // <select data-autosubmit>: submit its form on change (filters).
  document.addEventListener("change", function (e) {
    var sel = e.target.closest("select[data-autosubmit]");
    if (sel && sel.form) sel.form.requestSubmit ? sel.form.requestSubmit() : sel.form.submit();
  });

  // <select data-left-toggle="id">: show #id when the chosen option has data-left.
  document.addEventListener("change", function (e) {
    var sel = e.target.closest("select[data-left-toggle]");
    if (!sel) return;
    var target = document.getElementById(sel.getAttribute("data-left-toggle"));
    var opt = sel.options[sel.selectedIndex];
    if (target) target.hidden = !(opt && opt.hasAttribute("data-left"));
  });

  // <select data-other-toggle="id">: show element #id when "other" is chosen.
  document.addEventListener("change", function (e) {
    var sel = e.target.closest("select[data-other-toggle]");
    if (!sel) return;
    var target = document.getElementById(sel.getAttribute("data-other-toggle"));
    if (target) target.hidden = sel.value !== "other";
  });
})();
