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
		"fabric client": {"[12:00:00] [main/ERROR]: Failed to start the minecraft server\njava.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'zoomer' at 'a.Zoomer'!\n\tat x\nCaused by: java.lang.RuntimeException: Cannot load class net.minecraft.class_310 in environment type SERVER",
			"client zoomer||"},
		"forge dépendances": {"[12:00:00] [main/ERROR]: Missing or unsupported mandatory dependencies:\n\tMod ID: 'sodium', Requested by: 'iris', Expected range: '[0.6,)', Actual version: '[MISSING]'\n\tMod ID: 'sodium', Requested by: 'extra', Expected range: '[0.6,)', Actual version: '[MISSING]'\n[12:00:00] [main/ERROR]: Missing or unsupported optional dependencies:\n\tMod ID: 'jei', Requested by: 'iris', Expected range: '1', Actual version: '2'",
			"missing iris|| extra|| > sodium|"},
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
