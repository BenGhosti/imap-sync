(function () {
  "use strict";

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      var ta = document.createElement("textarea");
      ta.value = text;
      ta.setAttribute("readonly", "");
      ta.style.position = "fixed";
      ta.style.top = "-1000px";
      document.body.appendChild(ta);
      ta.select();
      try {
        document.execCommand("copy") ? resolve() : reject(new Error("copy failed"));
      } catch (err) {
        reject(err);
      } finally {
        document.body.removeChild(ta);
      }
    });
  }

  function flashButton(btn, label) {
    var original = btn.textContent;
    btn.textContent = label;
    btn.disabled = true;
    window.setTimeout(function () {
      btn.textContent = original;
      btn.disabled = false;
    }, 1400);
  }

  document.addEventListener("click", function (event) {
    var toggle = event.target.closest("[data-toggle-password]");
    if (toggle) {
      var input = document.querySelector(toggle.getAttribute("data-toggle-password"));
      if (input) {
        var show = input.type === "password";
        input.type = show ? "text" : "password";
        toggle.textContent = show ? "Hide" : "Show";
        toggle.setAttribute("aria-label", show ? "Hide password" : "Show password");
      }
      return;
    }

    var copy = event.target.closest("[data-copy]");
    if (copy) {
      var node = document.querySelector(copy.getAttribute("data-copy"));
      if (node) {
        copyText(node.textContent.trim()).then(function () {
          flashButton(copy, "Copied");
        }).catch(function () {
          flashButton(copy, "Failed");
        });
      }
      return;
    }

    var copyCodes = event.target.closest("[data-copy-codes]");
    if (copyCodes) {
      var codes = Array.prototype.map.call(
        document.querySelectorAll(".recovery-code"),
        function (el) { return el.textContent.trim(); }
      ).join("\n");
      copyText(codes).then(function () {
        flashButton(copyCodes, "Copied");
      }).catch(function () {
        flashButton(copyCodes, "Failed");
      });
      return;
    }

    var dismiss = event.target.closest("[data-dismiss]");
    if (dismiss) {
      var flash = dismiss.closest(".flash");
      if (flash) flash.remove();
    }
  });

  document.querySelectorAll("[data-autohide]").forEach(function (el) {
    window.setTimeout(function () {
      el.style.transition = "opacity .3s ease";
      el.style.opacity = "0";
      window.setTimeout(function () { el.remove(); }, 350);
    }, 6000);
  });

  document.addEventListener("submit", function (event) {
    var form = event.target.closest("form[data-confirm]");
    if (form && !window.confirm(form.getAttribute("data-confirm"))) {
      event.preventDefault();
    }
  });

  document.addEventListener("change", function (event) {
    if (!event.target || event.target.name !== "security" || !event.target.form) {
      return;
    }
    var port = event.target.form.querySelector('input[name="port"]');
    if (!port) {
      return;
    }
    if (event.target.value === "tls" && port.value === "143") {
      port.value = "993";
    } else if (event.target.value !== "tls" && port.value === "993") {
      port.value = "143";
    }
  });

  function applyProviderVisibility(form) {
    if (!form) return;
    var select = form.querySelector('select[name="provider"]');
    var provider = select ? select.value : "imap";
    form.querySelectorAll("[data-provider]").forEach(function (node) {
      node.style.display = node.getAttribute("data-provider") === provider ? "" : "none";
    });
  }

  document.querySelectorAll("form[data-provider-form]").forEach(applyProviderVisibility);

  document.addEventListener("change", function (event) {
    if (event.target && event.target.name === "provider" && event.target.form) {
      applyProviderVisibility(event.target.form);
    }
  });
})();
