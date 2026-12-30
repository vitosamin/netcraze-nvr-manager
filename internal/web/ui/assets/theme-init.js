(function () {
  try {
    var saved = localStorage.getItem("nvr-theme");
    if (saved === "light" || saved === "dark") {
      document.documentElement.setAttribute("data-theme", saved);
    }
  } catch (e) {
    /* storage can be disabled */
  }
})();
