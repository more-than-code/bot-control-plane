// The saved theme before the first paint, the same for every product console. Copy this file into
// the console's static/ and load it in app.html's <head>, naming the product's localStorage key:
//   <script src="%sveltekit.assets%/theme-init.js" data-key="product.theme"></script>
// An external file, so the CSP needs no hash. Same rule as the kit's parseTheme and applyTheme:
// "light" or "dark" (any case, trimmed) wins; anything else is system, which follows the OS.
// After start-up the kit's createTheme takes over, including following the OS.
(function () {
	var root = document.documentElement;
	var script = document.currentScript;
	var key = script && script.getAttribute("data-key");
	var choice = "system";
	try {
		var saved = key ? (localStorage.getItem(key) || "").trim().toLowerCase() : "";
		if (saved === "light" || saved === "dark") choice = saved;
	} catch (e) {}
	var systemDark = !!(window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
	var dark = choice === "dark" || (choice === "system" && systemDark);
	root.classList.toggle("dark", dark);
	root.style.colorScheme = dark ? "dark" : "light";
})();
