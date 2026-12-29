(function () {
  document.documentElement.toggleAttribute("data-host-sessions", new URLSearchParams(location.search).has("host-sessions"));
  try {
    var t = localStorage.getItem("xdesk_theme_mode") || "system";
    var dark = t === "dark" || (t !== "light" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
    if (dark) document.documentElement.classList.add("dark");
  } catch (e) {}
})();
