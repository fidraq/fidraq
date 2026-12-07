(function () {
  var saved = null;
  try {
    saved = window.localStorage.getItem("fidraq-theme");
  } catch {
    saved = null;
  }
  var dark = saved === "dark" || (saved !== "light" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("dark", dark);
})();
