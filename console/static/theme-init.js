// The theme before the first paint (spec-console-embedded D6, §12 A8). bot_ui_theme is system, light or dark; any
// other value, or none, is system. System follows the OS while the choice stays system.
(function () {
	var root = document.documentElement;
	var match = /(?:^|;\s*)bot_ui_theme=(system|light|dark)(?:;|$)/.exec(document.cookie);
	var theme = match ? match[1] : 'system';
	if (theme === 'dark') root.classList.add('dark');
	if (theme === 'system') root.setAttribute('data-theme', 'system');
	var media = window.matchMedia('(prefers-color-scheme: dark)');
	function apply() {
		if (root.getAttribute('data-theme') === 'system') {
			root.classList.toggle('dark', media.matches);
		}
	}
	apply();
	media.addEventListener('change', apply);
})();
