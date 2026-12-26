package diag

import (
	"fmt"
	"strings"
	"testing"
)

func scan(text string) string {
	var s Scanner
	for _, l := range strings.Split(text, "\n") {
		s.Line(l)
	}
	// cette version de Minecraft connaît class_310, pas class_999 ; pour les autres, on ne sait pas
	s.Settle(func(c string) (bool, bool) {
		return c == "net/minecraft/class_310", c == "net/minecraft/class_310" || c == "net/minecraft/class_999$class_1"
	})
	var out []string
	for _, i := range s.Issues() {
		t := i.Kind
		for _, m := range i.Mods {
			t += fmt.Sprintf(" %s|%s|%s%s", m.ID, m.Name, m.File, m.Class)
		}
		for _, m := range i.Needs {
			t += fmt.Sprintf(" > %s|%s", m.ID, m.Name)
		}
		if i.Java > 0 {
			t += fmt.Sprintf(" java%d", i.Java)
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n")
}

func TestScanner(t *testing.T) {
	const h = "[14:12:55] [modloading-worker-0/ERROR] [x/LOADING]: "
	for name, c := range map[string]struct{ in, want string }{
		// ATM10 Sky : les premières lignes, sans gravité, ne désignent personne
		"neoforge client": {`[14:12:40] [main/ERROR]: Attempted to load class com/mojang/blaze3d/platform/Window for invalid dist DEDICATED_SERVER
[14:12:40] [main/WARN]: Error loading class: com/mojang/blaze3d/platform/Window (java.lang.RuntimeException: Attempted to load class com/mojang/blaze3d/platform/Window for invalid dist DEDICATED_SERVER)
` + h + `Failed to create mod instance. ModID: euphoria_patcher, class com.euphoriapatches.euphoria_patcher.neoforge.ClientEuphoriaPatcher
java.lang.RuntimeException: Attempted to load class net/minecraft/client/multiplayer/ClientLevel for invalid dist DEDICATED_SERVER
	at java.base/java.lang.ClassLoader.loadClass(Unknown Source) ~[?:?] {}
[14:13:03] [main/FATAL] [ne.ne.fm.ModLoader/LOADING]: Failed to wait for future Mod Construction, 1 errors found
-- Mod loading issue for: euphoria_patcher --
Details:
	Mod file: /data/mods/EuphoriaPatcher-1.11.2-r5.10-neoforge.jar
	Failure message: Euphoria Patcher (euphoria_patcher) has failed to load correctly
		java.lang.RuntimeException: Attempted to load class net/minecraft/client/multiplayer/ClientLevel for invalid dist DEDICATED_SERVER
-- System Details --
	Mod List:
		zume-1.2.2.jar |Zume |zume |1.2.2 |Manifest: NOSIGNATURE
net.neoforged.fml.ModLoadingException: Loading errors encountered:
	- Euphoria Patcher (euphoria_patcher) has failed to load correctly`,
			"client euphoria_patcher|Euphoria Patcher|EuphoriaPatcher-1.11.2-r5.10-neoforge.jar"},
		"sans gravité": {"[14:12:40] [main/ERROR]: Attempted to load class net/minecraft/client/main/Main for invalid dist DEDICATED_SERVER", ""},
		"un client, un autre": {h + "Failed to create mod instance. ModID: a, class x.A\njava.lang.NoClassDefFoundError: net/minecraft/client/gui/screens/Screen\n" +
			h + "Failed to create mod instance. ModID: b, class x.B\njava.lang.NullPointerException: boum\n" + h + "Attempted to load class net/minecraft/client/X for invalid dist DEDICATED_SERVER",
			"client a||\nfailed b||"},
		"forge 1.12": {"net.minecraftforge.fml.common.LoaderExceptionModCrash: Caught exception from Better Foliage (betterfoliage)\nCaused by: java.lang.NoClassDefFoundError: net/minecraft/client/renderer/BlockRendererDispatcher",
			"client betterfoliage|Better Foliage|"},
		"plugins": {"[16:38:52] [ServerMain/INFO]: Bukkit plugins (2):\n - BlueMap (5.16), Vault (1.7.3)\n - BlueMap (5.16)", ""},
		"fabric client": {"[12:00:00] [main/ERROR]: Failed to start the minecraft server\njava.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'zoomer' at 'a.Zoomer'!\n\tat x\nCaused by: java.lang.RuntimeException: Cannot load class net.minecraft.class_310 in environment type SERVER",
			"client zoomer||"},
		// noms codés : la classe vient-elle du jeu, ou d'une autre version ?
		"fabric noms codés": {"[12:00:00] [main/ERROR]: Failed to start the minecraft server\njava.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'hud' at 'a.Hud'!\n\tat x\nCaused by: java.lang.NoClassDefFoundError: net/minecraft/class_310\n\tat a.Hud\nCaused by: java.lang.ClassNotFoundException: net.minecraft.class_310",
			"client hud||"},
		"fabric autre version": {"java.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'vieux' at 'a.Vieux'!\nCaused by: java.lang.NoClassDefFoundError: net/minecraft/class_999$class_1",
			"missing vieux|| > minecraft|Minecraft"},
		"fabric dans le doute": {"java.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'flou' at 'a.Flou'!\nCaused by: java.lang.NoClassDefFoundError: net/minecraft/class_5",
			"failed flou||"},
		"fabric jeu et java": {"\t - Mod 'Ancien' (ancien) 1.0 requires any 1.19.x version of 'Minecraft' (minecraft), but only the wrong version is present: 1.21.1!\n\t - Mod 'Neuf' (neuf) 1.0 requires version 25 or later of 'OpenJDK 64-Bit Server VM' (java), but only the wrong version is present: 21!\n\t - Mod 'Tiers' (tiers) 1 is incompatible with version 1.21 or later of 'Minecraft' (minecraft), but a matching version is present: 1.21.1!",
			"missing ancien|Ancien| tiers|Tiers| > minecraft|Minecraft\njava neuf|Neuf| java25"},
		"forge autre version": {"\tMod ID: 'minecraft', Requested by: 'ancien', Expected range: '[1.20.1]', Actual version: '1.21.1'", "missing ancien|| > minecraft|Minecraft"},
		"forge dépendances": {"[12:00:00] [main/ERROR]: Missing or unsupported mandatory dependencies:\n\tMod ID: 'sodium', Requested by: 'iris', Expected range: '[0.6,)', Actual version: '[MISSING]'\n\tMod ID: 'sodium', Requested by: 'extra', Expected range: '[0.6,)', Actual version: '[MISSING]'\n[12:00:00] [main/ERROR]: Missing or unsupported optional dependencies:\n\tMod ID: 'jei', Requested by: 'iris', Expected range: '1', Actual version: '2'",
			"missing iris|| extra|| > sodium|"},
		"neoforge dit deux fois": {"[16:47:36] [main/ERROR]: Missing or unsupported mandatory dependencies:\n\tMod ID: 'absent', Requested by: 'a', Expected range: '[2,)', Actual version: '[MISSING]'\n[16:47:47] [main/FATAL]: Error during pre-loading phase\n-- Mod loading issue for: a --\nDetails:\n\tMod file: /data/mods/a.jar\n\tFailure message: Mod a requires absent 2 or above\n-- Mod loading issue for: b --\n\tFailure message: B (b) has failed to load correctly", "missing a|| > absent|\nfailed b|B|"},
		"fabric dépendances": {"\t - Mod 'Iris' (iris) 1.7.2 requires version 0.5.11 of mod 'Sodium' (sodium), but only the wrong version is present: 0.5.8!\n\t - Mod 'Foo' (foo) 1.0 requires any version of bar-lib, which is missing!\n\t - Mod 'A' (a) 1 is incompatible with any version of mod 'B' (b), but a matching version is present: 2!",
			"missing iris|Iris| > sodium|Sodium\nmissing foo|Foo| > bar-lib|\nconflict a|A| b|B|"},
		"doublon": {"Found duplicate mods:\n\tMod ID: 'jei' from mod files: jei-1.jar, jei-2.jar", "duplicate jei||jei-1.jar jei||jei-2.jar"},
		"java":    {"java.lang.UnsupportedClassVersionError: com/foo/Bar has been compiled by a more recent version of the Java Runtime (class file version 69.0), this version…", "java ||com/foo/Bar java25"},
		"mixin":   {"[12:00:00] [main/ERROR]: Mixin apply for mod create failed create.mixins.json:FooMixin from mod create -> net.minecraft.X: err\n[12:00:00] [main/WARN]: Mixin apply failed zume.mixins.json:Foo from mod zume -> x", "mixin create||"},
	} {
		if got := scan(c.in); got != c.want {
			t.Errorf("%s :\n%s\nattendu :\n%s", name, got, c.want)
		}
	}
}
